package spreadsheet

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// A trimmed export carries only the kept rows' text and links, not the catalog's.
func TestWriteKeepsOnlyWhatTheKeptRowsUse(t *testing.T) {
	for _, catalog := range catalogs {
		t.Run(catalog, func(t *testing.T) {
			whole, err := os.ReadFile(fixture(t, catalog, "-all"))
			if err != nil {
				t.Fatal(err)
			}
			// excelize's slow path runs on the smaller pick export.
			small, err := os.ReadFile(fixture(t, catalog, ""))
			if err != nil {
				t.Fatal(err)
			}
			for _, fast := range []bool{true, false} {
				src := whole
				if !fast {
					src = small
				}
				f := trimTo(t, src, firstControl(t, src), fast)
				out, err := Write(f, true)
				if err != nil {
					t.Fatal(err)
				}
				strs, rels := sharedStrings(t, out), hyperlinkRels(t, out)
				if want := cellStrings(t, out); !slices.Equal(strs, want) {
					t.Errorf("fast=%v: %d shared strings, want only the %d the cells show", fast, len(strs), len(want))
				}
				// NIST's controls have no page in the app to link to.
				want := 1
				if catalog == "nist" {
					want = 0
				}
				if rels["Controls"] != want {
					t.Errorf("fast=%v: Controls keeps %d hyperlinks, want %d", fast, rels["Controls"], want)
				}
			}
		})
	}
}

// Without links, the file names no decoder ring address.
func TestRemoveDecoderRingLinks(t *testing.T) {
	for _, catalog := range catalogs {
		t.Run(catalog, func(t *testing.T) {
			whole, err := os.ReadFile(fixture(t, catalog, "-all"))
			if err != nil {
				t.Fatal(err)
			}
			f := trimTo(t, whole, firstControl(t, whole), true)
			if err := RemoveDecoderRingLinks(f); err != nil {
				t.Fatal(err)
			}
			out, err := Write(f, false)
			if err != nil {
				t.Fatal(err)
			}
			for sheet, n := range hyperlinkRels(t, out) {
				if n > 0 {
					t.Errorf("%s keeps %d hyperlinks", sheet, n)
				}
			}
			g, _ := excelize.OpenReader(bytes.NewReader(out))
			rows, _ := g.GetRows(controlsSheet)
			if h := headerRow(rows); h < 0 || slices.Contains(rows[h], "Link") {
				t.Error("Controls still has its Link column")
			}
			about, _ := g.GetRows(aboutSheet)
			if slices.ContainsFunc(about, func(r []string) bool { return len(r) > 0 && r[0] == "Open this export in the app" }) {
				t.Error("About still links to the export in the app")
			}
		})
	}
}

func trimTo(t *testing.T, whole []byte, pick string, fast bool) *excelize.File {
	t.Helper()
	if fast {
		f, err := OpenTrimmed(whole, []string{pick})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	f, err := excelize.OpenReader(bytes.NewReader(whole))
	if err != nil {
		t.Fatal(err)
	}
	keep := map[string][]int{}
	for _, sheet := range f.GetSheetList() {
		rows, _ := f.GetRows(sheet)
		h := headerRow(rows)
		if h < 0 {
			continue
		}
		for i, r := range rows {
			if i <= h || (len(r) > 0 && r[0] == pick) {
				keep[sheet] = append(keep[sheet], i+1)
			}
		}
	}
	if err := removeRows(f, keep); err != nil {
		t.Fatal(err)
	}
	return f
}

func firstControl(t *testing.T, xlsx []byte) string {
	t.Helper()
	f, err := excelize.OpenReader(bytes.NewReader(xlsx))
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := f.GetRows(controlsSheet)
	h := headerRow(rows)
	if h < 0 || len(rows) <= h+1 {
		t.Fatal("export has no controls")
	}
	return rows[h+1][0]
}

func parts(t *testing.T, xlsx []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(xlsx), int64(len(xlsx)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, e := range zr.File {
		rc, _ := e.Open()
		out[e.Name], _ = io.ReadAll(rc)
		rc.Close()
	}
	return out
}

// sharedStrings is the file's string table, sorted.
func sharedStrings(t *testing.T, xlsx []byte) []string {
	t.Helper()
	items := stringItemRe.FindAll(parts(t, xlsx)[sharedStringsPart], -1)
	var out []string
	for _, it := range items {
		out = append(out, itemText(it))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

var textRe = regexp.MustCompile(`(?s)<t\b[^>]*>(.*?)</t>`)

func itemText(item []byte) string {
	var b strings.Builder
	for _, m := range textRe.FindAllSubmatch(item, -1) {
		b.Write(m[1])
	}
	return b.String()
}

// cellStrings is every distinct shared string some cell shows, sorted.
func cellStrings(t *testing.T, xlsx []byte) []string {
	t.Helper()
	p := parts(t, xlsx)
	items := stringItemRe.FindAll(p[sharedStringsPart], -1)
	seen := map[string]bool{}
	for name, body := range p {
		if !strings.HasPrefix(name, "xl/worksheets/sheet") {
			continue
		}
		for _, m := range sharedCellRe.FindAllSubmatch(body, -1) {
			i := 0
			for _, c := range m[2] {
				i = i*10 + int(c-'0')
			}
			seen[itemText(items[i])] = true
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

// hyperlinkRels counts each sheet's hyperlink relationships.
func hyperlinkRels(t *testing.T, xlsx []byte) map[string]int {
	t.Helper()
	zr, _ := zip.NewReader(bytes.NewReader(xlsx), int64(len(xlsx)))
	paths, err := sheetPaths(zr)
	if err != nil {
		t.Fatal(err)
	}
	p := parts(t, xlsx)
	out := map[string]int{}
	for sheet, part := range paths {
		rels := strings.Replace(part, "worksheets/", "worksheets/_rels/", 1) + ".rels"
		out[sheet] = len(hyperlinkRelRe.FindAll(p[rels], -1))
	}
	return out
}
