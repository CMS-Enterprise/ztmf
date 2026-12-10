package spreadsheet

import (
	"archive/zip"
	"bytes"
	"fmt"
	"path"
	"regexp"
	"strconv"

	"github.com/xuri/excelize/v2"
)

const sharedStringsPart = "xl/sharedStrings.xml"

var (
	sharedCellRe   = regexp.MustCompile(`(<c\b[^>]*\bt="s"[^>]*>\s*<v>)(\d+)(</v>)`)
	stringItemRe   = regexp.MustCompile(`(?s)<si\b[^>]*/>|<si\b[^>]*>.*?</si>`)
	sstOpenRe      = regexp.MustCompile(`(?s)^.*?<sst\b[^>]*>`)
	sstCountRe     = regexp.MustCompile(`\s(count|uniqueCount)="\d+"`)
	hyperlinksRe   = regexp.MustCompile(`(?s)<hyperlinks\b[^>]*>.*?</hyperlinks>|<hyperlinks\b[^>]*/>`)
	relIDRe        = regexp.MustCompile(`\b\w+:id="([^"]+)"`)
	hyperlinkRelRe = regexp.MustCompile(`<Relationship\b[^>]*\bType="[^"]*/hyperlink"[^>]*?(?:/>|>\s*</Relationship>)`)
	relIDAttrRe    = regexp.MustCompile(`\bId="([^"]+)"`)
)

// Write saves f holding only what its cells use: the shared strings they show and
// the hyperlinks they keep, so rows trimmed from decoder ring's whole-catalog
// export leave nothing behind. Without links, every hyperlink goes too.
func Write(f *excelize.File, links bool) ([]byte, error) {
	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return compact(buf.Bytes(), links)
}

func compact(xlsx []byte, links bool) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(xlsx), int64(len(xlsx)))
	if err != nil {
		return nil, err
	}
	paths, err := sheetPaths(zr)
	if err != nil {
		return nil, err
	}
	parts := map[string][]byte{}
	var total int64
	for _, e := range zr.File {
		body, err := readEntry(e, maxUnzipBytes-total)
		if err != nil {
			return nil, err
		}
		total += int64(len(body))
		parts[e.Name] = body
	}

	var sheets []string
	for _, e := range zr.File {
		for _, p := range paths {
			if e.Name == p {
				sheets = append(sheets, p)
			}
		}
	}
	if !links {
		for _, p := range sheets {
			parts[p] = hyperlinksRe.ReplaceAll(parts[p], nil)
		}
	}
	if sst, ok := parts[sharedStringsPart]; ok {
		if err := compactStrings(parts, sheets, sst); err != nil {
			return nil, err
		}
	}
	for _, p := range sheets {
		rels := path.Join(path.Dir(p), "_rels", path.Base(p)+".rels")
		if body, ok := parts[rels]; ok {
			parts[rels] = dropUnusedHyperlinks(body, parts[p])
		}
	}

	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, e := range zr.File {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.Name, Method: zip.Deflate})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(parts[e.Name]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// compactStrings keeps the shared strings some sheet's cell shows, renumbered in
// the order the sheets first use them.
func compactStrings(parts map[string][]byte, sheets []string, sst []byte) error {
	items := stringItemRe.FindAll(sst, -1)
	open := sstOpenRe.Find(sst)
	if open == nil {
		return fmt.Errorf("shared strings have no <sst> element")
	}
	renumber := map[int]int{}
	var kept [][]byte
	refs := 0
	for _, p := range sheets {
		var bad error
		parts[p] = sharedCellRe.ReplaceAllFunc(parts[p], func(cell []byte) []byte {
			m := sharedCellRe.FindSubmatch(cell)
			old, _ := strconv.Atoi(string(m[2]))
			if old >= len(items) {
				bad = fmt.Errorf("%s: shared string %d of %d", p, old, len(items))
				return cell
			}
			n, ok := renumber[old]
			if !ok {
				n = len(kept)
				renumber[old] = n
				kept = append(kept, items[old])
			}
			refs++
			return append(append(append([]byte{}, m[1]...), strconv.Itoa(n)...), m[3]...)
		})
		if bad != nil {
			return bad
		}
	}
	head := bytes.TrimSuffix(sstCountRe.ReplaceAll(open, nil), []byte(">"))
	head = append(bytes.TrimSuffix(head, []byte("/")), fmt.Sprintf(` count="%d" uniqueCount="%d">`, refs, len(kept))...)
	out := append([]byte{}, head...)
	for _, it := range kept {
		out = append(out, it...)
	}
	parts[sharedStringsPart] = append(out, "</sst>"...)
	return nil
}

// dropUnusedHyperlinks removes the hyperlink relationships the sheet no longer names.
func dropUnusedHyperlinks(rels, sheet []byte) []byte {
	used := map[string]bool{}
	for _, m := range relIDRe.FindAllSubmatch(sheet, -1) {
		used[string(m[1])] = true
	}
	return hyperlinkRelRe.ReplaceAllFunc(rels, func(rel []byte) []byte {
		if m := relIDAttrRe.FindSubmatch(rel); m != nil && used[string(m[1])] {
			return rel
		}
		return nil
	})
}
