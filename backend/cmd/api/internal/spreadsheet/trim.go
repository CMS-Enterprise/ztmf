package spreadsheet

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

// maxUnzipBytes bounds the export's unzipped size; the whole NIST catalog is about 5 MB.
const maxUnzipBytes = 64 << 20

// openOptions keeps a hostile or broken file from unzipping without bound.
var openOptions = excelize.Options{UnzipSizeLimit: maxUnzipBytes}

// CatalogOf is the catalog a decoder ring export names as its title, e.g. "CMS ARS 5.2".
func CatalogOf(f *excelize.File) (string, error) {
	props, err := f.GetDocProps()
	if err != nil {
		return "", err
	}
	return props.Title, nil
}

// OpenTrimmed opens decoder ring's whole-catalog export with only the picked
// controls left on its data sheets (each one found by a header row starting
// "Control"), and its About sheet describing them, as decoder ring's own export
// of those picks would. Rows go in one pass over each sheet's XML; a sheet with
// parts that pass can't renumber falls back to excelize, which is slower.
func OpenTrimmed(xlsx []byte, picks []string) (*excelize.File, error) {
	f, err := excelize.OpenReader(bytes.NewReader(xlsx), openOptions)
	if err != nil {
		return nil, err
	}
	// excelize spills a large sheet to temp files that only Close removes.
	returned := false
	defer func() {
		if !returned && f != nil {
			f.Close()
		}
	}()
	picked := map[string]bool{}
	for _, p := range picks {
		picked[p] = true
	}
	keep := map[string][]int{}    // sheet: its rows to keep, in order
	filter := map[string]string{} // sheet: its autofilter's range without the last row, e.g. "A1:J"
	controls := 0
	for _, sheet := range f.GetSheetList() {
		rows, err := f.GetRows(sheet)
		if err != nil {
			return nil, err
		}
		header := headerRow(rows)
		if header < 0 {
			continue
		}
		var kept []int
		for i, r := range rows {
			if i <= header || (len(r) > 0 && picked[r[0]]) {
				kept = append(kept, i+1)
			}
		}
		keep[sheet] = kept
		if sheet == controlsSheet {
			controls = len(kept) - header - 1
		}
		width := len(rows[header])
		last, _ := excelize.ColumnNumberToName(width)
		filter[sheet] = fmt.Sprintf("A%d:%s", header+1, last)
	}

	trimmed, err := trimSheets(xlsx, f, keep)
	if err != nil {
		return nil, err
	}
	if trimmed != nil {
		f.Close()
		if f, err = excelize.OpenReader(bytes.NewReader(trimmed), openOptions); err != nil {
			return nil, err
		}
	} else if err := removeRows(f, keep); err != nil {
		return nil, err
	}
	for sheet, kept := range keep {
		if hasFilter(f, sheet) {
			if err := f.AutoFilter(sheet, fmt.Sprintf("%s%d", filter[sheet], len(kept)), nil); err != nil {
				return nil, err
			}
		}
	}
	if err := describePicks(f, picks, controls); err != nil {
		return nil, err
	}
	returned = true
	return f, nil
}

// headerRow is the row index of a data sheet's header, which starts "Control"
// within its first three rows, or -1.
func headerRow(rows [][]string) int {
	for i := 0; i < min(3, len(rows)); i++ {
		if len(rows[i]) > 0 && rows[i][0] == "Control" {
			return i
		}
	}
	return -1
}

func hasFilter(f *excelize.File, sheet string) bool {
	return slices.ContainsFunc(f.GetDefinedName(), func(n excelize.DefinedName) bool {
		return n.Name == "_xlnm._FilterDatabase" && n.Scope == sheet
	})
}

// removeRows is the slow way: excelize renumbers everything after each row.
func removeRows(f *excelize.File, keep map[string][]int) error {
	for sheet, kept := range keep {
		rows, err := f.GetRows(sheet)
		if err != nil {
			return err
		}
		for r := len(rows); r >= 1; r-- {
			if _, found := slices.BinarySearch(kept, r); !found {
				if err := f.RemoveRow(sheet, r); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

var (
	rowRe       = regexp.MustCompile(`(?s)<row\b[^>]*?\br="(\d+)"[^>]*?(?:/>|>.*?</row>)`)
	cellRefRe   = regexp.MustCompile(`(<c\b[^>]*?\br=")([A-Z]+)\d+(")`)
	rowAttrRe   = regexp.MustCompile(`^(<row\b[^>]*?\br=")\d+(")`)
	hyperlinkRe = regexp.MustCompile(`<hyperlink\b[^>]*?\bref="([A-Z]+)(\d+)"[^>]*?/>`)
	dimensionRe = regexp.MustCompile(`(<dimension\b[^>]*?\bref="[A-Z]+\d+:[A-Z]+)\d+(")`)
	// Parts that name rows this pass doesn't renumber.
	unhandledRe = regexp.MustCompile(`<(mergeCell|conditionalFormatting|dataValidation|tablePart|drawing|legacyDrawing|rowBreaks|f)\b`)
)

// trimSheets rewrites each trimmed sheet's XML to its kept rows, renumbered.
// It returns nil, nil when some sheet has parts it can't renumber.
func trimSheets(xlsx []byte, f *excelize.File, keep map[string][]int) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(xlsx), int64(len(xlsx)))
	if err != nil {
		return nil, err
	}
	paths, err := sheetPaths(zr)
	if err != nil {
		return nil, err
	}
	byPath := map[string][]int{}
	for sheet, kept := range keep {
		p, ok := paths[sheet]
		if !ok {
			return nil, nil
		}
		byPath[p] = kept
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	var total int64
	for _, entry := range zr.File {
		body, err := readEntry(entry, maxUnzipBytes-total)
		if err != nil {
			return nil, err
		}
		total += int64(len(body))
		if kept, ok := byPath[entry.Name]; ok {
			if body = trimSheet(body, kept); body == nil {
				return nil, nil
			}
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: entry.Name, Method: zip.Deflate})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(body); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func readEntry(entry *zip.File, limit int64) ([]byte, error) {
	rc, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	body, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("export unzips to more than %d bytes", maxUnzipBytes)
	}
	return body, nil
}

// trimSheet keeps the rows numbered in kept, renumbered from 1, or returns nil
// if the sheet has parts naming rows that this doesn't renumber.
func trimSheet(sheet []byte, kept []int) []byte {
	if unhandledRe.Match(sheet) {
		return nil
	}
	renumber := make(map[int]int, len(kept))
	for i, r := range kept {
		renumber[r] = i + 1
	}
	sheet = rowRe.ReplaceAllFunc(sheet, func(row []byte) []byte {
		old, _ := strconv.Atoi(string(rowRe.FindSubmatch(row)[1]))
		n, keep := renumber[old]
		if !keep {
			return nil
		}
		num := []byte(strconv.Itoa(n))
		row = rowAttrRe.ReplaceAll(row, append(append([]byte("${1}"), num...), "${2}"...))
		return cellRefRe.ReplaceAll(row, append(append([]byte("${1}${2}"), num...), "${3}"...))
	})
	sheet = hyperlinkRe.ReplaceAllFunc(sheet, func(link []byte) []byte {
		m := hyperlinkRe.FindSubmatch(link)
		old, _ := strconv.Atoi(string(m[2]))
		n, keep := renumber[old]
		if !keep {
			return nil
		}
		return bytes.Replace(link, []byte(`ref="`+string(m[1])+string(m[2])+`"`), []byte(`ref="`+string(m[1])+strconv.Itoa(n)+`"`), 1)
	})
	return dimensionRe.ReplaceAll(sheet, []byte("${1}"+strconv.Itoa(len(kept))+"${2}"))
}

// sheetPaths maps each sheet's name to its part in the zip.
func sheetPaths(zr *zip.Reader) (map[string]string, error) {
	read := func(name string, v any) error {
		for _, e := range zr.File {
			if e.Name == name {
				body, err := readEntry(e, maxUnzipBytes)
				if err != nil {
					return err
				}
				return xml.Unmarshal(body, v)
			}
		}
		return fmt.Errorf("export has no %s", name)
	}
	var wb struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			ID   string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	var rels struct {
		Rels []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := read("xl/workbook.xml", &wb); err != nil {
		return nil, err
	}
	if err := read("xl/_rels/workbook.xml.rels", &rels); err != nil {
		return nil, err
	}
	targets := map[string]string{}
	for _, r := range rels.Rels {
		t := r.Target
		if strings.HasPrefix(t, "/") {
			t = strings.TrimPrefix(t, "/")
		} else {
			t = path.Join("xl", t)
		}
		targets[r.ID] = t
	}
	out := map[string]string{}
	for _, s := range wb.Sheets {
		out[s.Name] = targets[s.ID]
	}
	return out, nil
}

// describePicks rewrites decoder ring's About rows for the whole catalog to
// describe the picks, as its export of them would.
func describePicks(f *excelize.File, picks []string, controls int) error {
	about, err := f.GetRows(aboutSheet)
	if err != nil {
		return nil // no About sheet
	}
	sorted := slices.Sorted(slices.Values(picks))
	list := strings.Join(sorted, ",")
	for i, r := range about {
		if len(r) < 2 {
			continue
		}
		cell := fmt.Sprintf("B%d", i+1)
		var err error
		switch r[0] {
		case "Filters and picks":
			err = f.SetCellValue(aboutSheet, cell, "Picked: "+strings.Join(sorted, ", "))
		case "Enhancements":
			err = f.SetCellValue(aboutSheet, cell, "Only the picked enhancements")
		case "Controls":
			err = f.SetCellValue(aboutSheet, cell, strconv.Itoa(controls))
		case "Open this export in the app":
			// NIST's row says it has no page in the app instead of linking to one.
			if !strings.HasPrefix(r[1], "http") {
				continue
			}
			base, _, _ := strings.Cut(r[1], "?")
			link := base + "?pick=" + list + "&enhancements=without"
			if err = f.SetCellValue(aboutSheet, cell, link); err == nil {
				err = f.SetCellHyperLink(aboutSheet, cell, link, "External")
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// RemoveDecoderRingLinks takes decoder ring's addresses out of its sheets, for a
// user who can't reach it: the Controls sheet's Link column and About's link to
// the export in the app. Write without links drops the hyperlinks themselves.
func RemoveDecoderRingLinks(f *excelize.File) error {
	if rows, err := f.GetRows(controlsSheet); err == nil {
		if h := headerRow(rows); h >= 0 {
			if i := slices.Index(rows[h], "Link"); i >= 0 {
				col, _ := excelize.ColumnNumberToName(i + 1)
				if err := f.RemoveCol(controlsSheet, col); err != nil {
					return err
				}
			}
		}
	}
	about, err := f.GetRows(aboutSheet)
	if err != nil {
		return nil // no About sheet
	}
	for i, r := range about {
		if len(r) > 0 && r[0] == "Open this export in the app" {
			return f.RemoveRow(aboutSheet, i+1)
		}
	}
	return nil
}
