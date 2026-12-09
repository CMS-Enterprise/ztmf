package spreadsheet

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func TestAddSystemControlsToDecoderRingsExports(t *testing.T) {
	for _, catalog := range []string{"ars", "nist"} {
		t.Run(catalog, func(t *testing.T) {
			pick, err := excelize.OpenFile("testdata/decoder-ring-export-" + catalog + ".xlsx")
			if err != nil {
				t.Fatal(err)
			}
			whole, err := os.ReadFile("testdata/decoder-ring-export-" + catalog + "-all.xlsx")
			if err != nil {
				t.Fatal(err)
			}
			f, err := OpenTrimmed(whole, picksOf(t, pick))
			if err != nil {
				t.Fatal(err)
			}
			rows := []ControlRow{
				{Pillar: "Identity", Question: "Q1", Answer: "Initial", Control: "AC-03"},
				{Pillar: "Identity", Question: "Q1", Answer: "Initial", Control: "AC-02", Href: "http://dr.test/control/AC-02", NextLevel: true},
			}
			err = AddSystemControls(f, ControlsContext{System: "DS2", DataCall: "FY26", Fips: "Moderate", Exported: time.Date(2026, 11, 24, 16, 43, 0, 0, time.UTC)}, rows)
			if err != nil {
				t.Fatal(err)
			}
			// Round trip, as a reader opens it.
			var buf bytes.Buffer
			if err := f.Write(&buf); err != nil {
				t.Fatal(err)
			}
			if f, err = excelize.OpenReader(&buf); err != nil {
				t.Fatal(err)
			}

			if active := f.GetSheetName(f.GetActiveSheetIndex()); active != questionsSheet {
				t.Errorf("opens on %q, want %q", active, questionsSheet)
			}
			// Filters and print titles still name their own sheets.
			for _, n := range f.GetDefinedName() {
				if n.Scope != "Workbook" && !strings.Contains(n.RefersTo, "'"+n.Scope+"'!") && !strings.HasPrefix(n.RefersTo, n.Scope+"!") {
					t.Errorf("%s scoped to %q refers to %s", n.Name, n.Scope, n.RefersTo)
				}
			}
			// The next-level row is listed first.
			if v, _ := f.GetCellValue(questionsSheet, "G2"); v != "AC-02" {
				t.Errorf("G2 = %q, want the next-level AC-02 first", v)
			}
			if v, _ := f.GetCellValue(questionsSheet, "K2"); v != "Yes" {
				t.Errorf("AC-02's next level = %q", v)
			}
			if v, _ := f.GetCellValue(questionsSheet, "K3"); v != "No" {
				t.Errorf("AC-03's next level = %q, want No", v)
			}
			if !filled(t, f, questionsSheet, "A2") || filled(t, f, questionsSheet, "A3") {
				t.Error("want the next-level row filled and the other not")
			}
			ok, link, _ := f.GetCellHyperLink(questionsSheet, "G2")
			at := controlsRowOf(t, f, "AC-02")
			if !ok || link != fmt.Sprintf("Controls!A%d", at) {
				t.Errorf("G2 links to %q, want AC-02's Controls row %d", link, at)
			}
			printTitles := false
			for _, n := range f.GetDefinedName() {
				printTitles = printTitles || (n.Name == "_xlnm.Print_Titles" && n.Scope == questionsSheet)
			}
			if !printTitles {
				t.Error("the questions sheet does not repeat its header when printed")
			}

			header, _ := f.GetRows(controlsSheet)
			last := len(header[0])
			col, _ := excelize.ColumnNumberToName(last)
			if header[0][last-1] != "Next level for this system" {
				t.Fatalf("Controls header ends %q", header[0][last-1])
			}
			if v, _ := f.GetCellValue(controlsSheet, fmt.Sprintf("%s%d", col, at)); v != "Yes" || !filled(t, f, controlsSheet, fmt.Sprintf("A%d", at)) {
				t.Errorf("AC-02 on Controls: next level %q, filled %v", v, filled(t, f, controlsSheet, fmt.Sprintf("A%d", at)))
			}
			ia := controlsRowOf(t, f, "AC-03")
			if v, _ := f.GetCellValue(controlsSheet, fmt.Sprintf("%s%d", col, ia)); v != "No" || filled(t, f, controlsSheet, fmt.Sprintf("A%d", ia)) {
				t.Errorf("AC-03 on Controls: next level %q, want No and unfilled", v)
			}

			about := map[string]string{}
			rows2, _ := f.GetRows(aboutSheet)
			for _, r := range rows2 {
				if len(r) > 1 {
					about[r[0]] = r[1]
				}
			}
			if _, ok := about["Question"]; ok {
				t.Error("About names a question, though the export is every question's")
			}
			if about["ZTMF system"] != "DS2" || about["Next level"] != "1 control across 1 question" {
				t.Errorf("About: system %q, next level %q", about["ZTMF system"], about["Next level"])
			}
			// Decoder ring's own time can be a cached export's.
			if about["Exported from ZTMF"] != "2026-11-24 16:43 UTC" {
				t.Errorf("About's ZTMF export time = %q", about["Exported from ZTMF"])
			}
			if about["Enhancements"] == "Base controls only" {
				t.Error("About still says base controls only, though picked enhancements are listed")
			}
		})
	}
}

func TestAddSystemControlsWithoutDecoderRingsSheets(t *testing.T) {
	f := excelize.NewFile()
	err := AddSystemControls(f, ControlsContext{}, []ControlRow{{Control: "AC-02", NextLevel: true}})
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := f.GetCellValue(questionsSheet, "G2"); v != "AC-02" {
		t.Errorf("G2 = %q, want the control listed anyway", v)
	}
}

func controlsRowOf(t *testing.T, f *excelize.File, control string) int {
	t.Helper()
	rows, _ := f.GetRows(controlsSheet)
	for i, r := range rows {
		if len(r) > 0 && r[0] == control {
			return i + 1
		}
	}
	t.Fatalf("%s is not on the Controls sheet", control)
	return 0
}

func filled(t *testing.T, f *excelize.File, sheet, cell string) bool {
	t.Helper()
	id, err := f.GetCellStyle(sheet, cell)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.GetStyle(id)
	if err != nil {
		t.Fatal(err)
	}
	// GetStyle drops the colour of a fill added to decoder ring's style table,
	// though the file carries it; decoder ring fills no cells, so any solid fill is ours.
	return s.Fill.Pattern == 1
}

func TestAddSystemControlsForOneQuestion(t *testing.T) {
	f, err := excelize.OpenFile("testdata/decoder-ring-export-ars.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	if err := AddSystemControls(f, ControlsContext{System: "DS2", Question: "Q1"}, []ControlRow{{Question: "Q1", Control: "AC-02"}}); err != nil {
		t.Fatal(err)
	}
	rows, _ := f.GetRows(aboutSheet)
	for _, r := range rows {
		if len(r) > 1 && r[0] == "Question" && r[1] == "Q1" {
			return
		}
	}
	t.Error("About does not name the question")
}
