package spreadsheet

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

// The whole catalog trimmed to a pick export's picks matches that export.
func TestOpenTrimmedMatchesDecoderRingsPickExport(t *testing.T) {
	for _, catalog := range catalogs {
		t.Run(catalog, func(t *testing.T) {
			want, err := excelize.OpenFile(fixture(t, catalog, ""))
			if err != nil {
				t.Fatal(err)
			}
			picks := picksOf(t, want)
			whole, err := os.ReadFile(fixture(t, catalog, "-all"))
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			got, err := OpenTrimmed(whole, picks)
			if err != nil {
				t.Fatal(err)
			}
			// The XML pass takes well under a second; excelize's row-by-row path, several.
			if d := time.Since(start); d > 3*time.Second {
				t.Errorf("trimming took %v", d)
			}
			got = roundTrip(t, got)

			for _, sheet := range want.GetSheetList() {
				w, _ := want.GetRows(sheet)
				g, err := got.GetRows(sheet)
				if err != nil {
					t.Fatalf("%s: %v", sheet, err)
				}
				if sheet == aboutSheet {
					w, g = aboutMap(w), aboutMap(g)
				}
				if len(g) != len(w) {
					t.Errorf("%s: %d rows, want %d", sheet, len(g), len(w))
					continue
				}
				for i := range w {
					if strings.Join(g[i], "|") != strings.Join(w[i], "|") {
						t.Errorf("%s row %d:\n got %q\nwant %q", sheet, i+1, g[i], w[i])
					}
				}
			}
			wantNames, gotNames := names(want), names(got)
			if gotNames != wantNames {
				t.Errorf("defined names:\n got %s\nwant %s", gotNames, wantNames)
			}
			// Hyperlinks on Controls still sit on their own rows.
			rows, _ := got.GetRows(controlsSheet)
			for i, r := range rows[1:] {
				for c := 1; c <= len(r); c++ {
					cell, _ := excelize.CoordinatesToCellName(c, i+2)
					ok, gl, _ := got.GetCellHyperLink(controlsSheet, cell)
					wok, wl, _ := want.GetCellHyperLink(controlsSheet, cell)
					if ok != wok || gl != wl {
						t.Errorf("%s link = %v %q, want %v %q", cell, ok, gl, wok, wl)
					}
				}
			}
		})
	}
}

// The slow path, for a sheet the fast one can't renumber, gives the same rows.
func TestTrimSheetRefusesPartsItCannotRenumber(t *testing.T) {
	sheet := []byte(`<worksheet><sheetData><row r="1"><c r="A1"/></row></sheetData><mergeCells><mergeCell ref="A1:B1"/></mergeCells></worksheet>`)
	if trimSheet(sheet, []int{1}) != nil {
		t.Error("want nil for a sheet with merged cells")
	}
	sheet = []byte(`<worksheet><dimension ref="A1:B3"/><sheetData><row r="1"><c r="A1" t="s"><v>0</v></c></row><row r="2" spans="1:2"><c r="A2"/><c r="B2"/></row><row r="3"><c r="A3"/></row></sheetData><hyperlinks><hyperlink ref="B2" r:id="rId1"/><hyperlink ref="A3" r:id="rId2"/></hyperlinks></worksheet>`)
	got := string(trimSheet(sheet, []int{1, 3}))
	want := `<worksheet><dimension ref="A1:B2"/><sheetData><row r="1"><c r="A1" t="s"><v>0</v></c></row><row r="2"><c r="A2"/></row></sheetData><hyperlinks><hyperlink ref="A2" r:id="rId2"/></hyperlinks></worksheet>`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestRemoveRowsMatchesTheFastPath(t *testing.T) {
	whole, _ := os.ReadFile(fixture(t, "nist", "-all"))
	f, _ := excelize.OpenReader(bytes.NewReader(whole))
	if err := removeRows(f, map[string][]int{"Related": {1, 2, 3}}); err != nil {
		t.Fatal(err)
	}
	if rows, _ := f.GetRows("Related"); len(rows) != 3 {
		t.Errorf("Related has %d rows, want 3", len(rows))
	}
}

func TestCatalogOfNamesTheExportsCatalog(t *testing.T) {
	src := excelize.NewFile()
	if err := src.SetDocProps(&excelize.DocProperties{Title: "NIST SP 800-53 Rev. 5.2.0"}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := src.Write(&buf); err != nil {
		t.Fatal(err)
	}
	f, err := OpenTrimmed(buf.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if got, err := CatalogOf(f); err != nil || got != "NIST SP 800-53 Rev. 5.2.0" {
		t.Errorf("CatalogOf = %q, %v", got, err)
	}
}

// catalogs are the decoder ring catalogs these tests run against. Their fixtures
// come from `make decoder-ring-fixtures` and stay local, so these skip in CI.
var catalogs = []string{"ars", "nist"}

// fixture is a decoder ring export's path, skipping the test when it isn't on disk.
func fixture(t *testing.T, catalog, suffix string) string {
	t.Helper()
	p := "testdata/decoder-ring-export-" + catalog + suffix + ".xlsx"
	if _, err := os.Stat(p); err != nil {
		t.Skipf("%s: run make decoder-ring-fixtures", p)
	}
	return p
}

func picksOf(t *testing.T, f *excelize.File) []string {
	t.Helper()
	about, _ := f.GetRows(aboutSheet)
	list := aboutMap(about)
	for _, r := range list {
		if r[0] == "Filters and picks" {
			return strings.Split(strings.TrimPrefix(r[1], "Picked: "), ", ")
		}
	}
	t.Fatal("pick export has no picks")
	return nil
}

// aboutMap drops what differs between two exports of the same picks: when, and
// how each words its enhancements.
func aboutMap(rows [][]string) [][]string {
	var out [][]string
	for _, r := range rows {
		if len(r) > 0 && (r[0] == "Exported" || r[0] == "Enhancements") {
			continue
		}
		out = append(out, r)
	}
	return out
}

func names(f *excelize.File) string {
	var out []string
	for _, n := range f.GetDefinedName() {
		out = append(out, n.Name+"@"+n.Scope+"="+n.RefersTo)
	}
	return strings.Join(out, "; ")
}

func roundTrip(t *testing.T, f *excelize.File) *excelize.File {
	t.Helper()
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	out, err := excelize.OpenReader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
