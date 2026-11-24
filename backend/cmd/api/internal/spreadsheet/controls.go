package spreadsheet

import (
	"fmt"
	"slices"
	"time"

	"github.com/xuri/excelize/v2"
)

// ControlRow is one of a question's decoder ring controls (ztmf-misc#446).
type ControlRow struct {
	Pillar, Question, Function, Answer string
	AnswerMaturity, Target             string
	Control, Title, Maturities         string
	Required, CISA, Href               string
	NextLevel                          bool
}

// ControlsContext names the system and data call an export is for.
type ControlsContext struct {
	System, DataCall, Fips string
	// Set when the export is one question's.
	Question string
	Exported time.Time
}

const (
	questionsSheet = "ZTMF questions"
	controlsSheet  = "Controls"
	aboutSheet     = "About"
	nextLevelFill  = "E8EEFA"
)

var questionsHeader = []string{
	"Pillar", "Question", "Function", "Answer", "Answer maturity", "FIPS target", "Control", "Name",
	"Tagged maturity", "Required for this system", "Next level", "CISA", "Decoder Ring",
}

var questionsWidths = []float64{14, 50, 28, 16, 14, 12, 12, 40, 22, 14, 11, 22, 40}

const (
	controlCol = "G"
	hrefCol    = "M"
)

// AddSystemControls adds a system's questions to decoder ring's export of their
// controls: a sheet listing each question's controls, opened first, next-level rows
// filled there and on decoder ring's Controls sheet, and the system on its About
// sheet. Decoder ring's sheets are found by name and header text; one laid out
// otherwise is left as it is.
func AddSystemControls(f *excelize.File, c ControlsContext, rows []ControlRow) error {
	fl := filler{f: f, styles: map[int]int{}}
	nextLevel := map[string]bool{}
	for _, r := range rows {
		if r.NextLevel {
			nextLevel[r.Control] = true
		}
	}
	controlRow, headerStyle, err := markControls(f, &fl, nextLevel)
	if err != nil {
		return err
	}
	if err := writeQuestions(f, &fl, rows, controlRow, headerStyle); err != nil {
		return err
	}
	return addAbout(f, c, rows)
}

// markControls adds a next-level column to decoder ring's Controls sheet and
// fills those rows. It returns each control's row and the header's style.
func markControls(f *excelize.File, fl *filler, nextLevel map[string]bool) (map[string]int, int, error) {
	controlRow := map[string]int{}
	rows, err := f.GetRows(controlsSheet)
	if err != nil {
		return controlRow, 0, nil // no Controls sheet
	}
	header := -1
	for i := 0; i < min(3, len(rows)); i++ {
		if len(rows[i]) > 0 && rows[i][0] == "Control" {
			header = i
			break
		}
	}
	if header < 0 {
		return controlRow, 0, nil
	}
	headerCell := fmt.Sprintf("A%d", header+1)
	headerStyle, err := f.GetCellStyle(controlsSheet, headerCell)
	if err != nil {
		return nil, 0, err
	}
	width := len(rows[header]) + 1
	col, err := excelize.ColumnNumberToName(width)
	if err != nil {
		return nil, 0, err
	}
	if err := setCell(f, controlsSheet, col, header+1, "Next level for this system", headerStyle); err != nil {
		return nil, 0, err
	}
	for i := header + 1; i < len(rows); i++ {
		if len(rows[i]) == 0 {
			continue
		}
		controlRow[rows[i][0]] = i + 1
		if err := f.SetCellValue(controlsSheet, fmt.Sprintf("%s%d", col, i+1), yesNo(nextLevel[rows[i][0]])); err != nil {
			return nil, 0, err
		}
		if !nextLevel[rows[i][0]] {
			continue
		}
		if err := fl.fillRow(controlsSheet, i+1, width); err != nil {
			return nil, 0, err
		}
	}
	if err := f.SetColWidth(controlsSheet, col, col, 18); err != nil {
		return nil, 0, err
	}
	if err := f.AutoFilter(controlsSheet, fmt.Sprintf("A%d:%s%d", header+1, col, len(rows)), nil); err != nil {
		return nil, 0, err
	}
	return controlRow, headerStyle, nil
}

// writeQuestions adds the questions sheet, next-level rows first, and opens the
// workbook on it. It goes last: decoder ring's filters and print titles name
// their sheets by position, so a sheet put before them would point them at the
// wrong ones.
func writeQuestions(f *excelize.File, fl *filler, rows []ControlRow, controlRow map[string]int, headerStyle int) error {
	if _, err := f.NewSheet(questionsSheet); err != nil {
		return err
	}
	if headerStyle == 0 {
		var err error
		if headerStyle, err = f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}}); err != nil {
			return err
		}
	}
	body, err := f.NewStyle(&excelize.Style{Alignment: &excelize.Alignment{WrapText: true, Vertical: "top"}})
	if err != nil {
		return err
	}
	link, err := f.NewStyle(&excelize.Style{
		Alignment: &excelize.Alignment{Vertical: "top"},
		Font:      &excelize.Font{Color: "0563C1", Underline: "single"},
	})
	if err != nil {
		return err
	}
	last, _ := excelize.ColumnNumberToName(len(questionsHeader))
	for i, h := range questionsHeader {
		col, _ := excelize.ColumnNumberToName(i + 1)
		if err := setCell(f, questionsSheet, col, 1, h, headerStyle); err != nil {
			return err
		}
		if err := f.SetColWidth(questionsSheet, col, col, questionsWidths[i]); err != nil {
			return err
		}
	}
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(a, b ControlRow) int {
		return boolRank(b.NextLevel) - boolRank(a.NextLevel)
	})
	for i, r := range rows {
		n := i + 2
		values := []string{r.Pillar, r.Question, r.Function, r.Answer, r.AnswerMaturity, r.Target, r.Control, r.Title,
			r.Maturities, r.Required, yesNo(r.NextLevel), r.CISA, r.Href}
		if err := f.SetSheetRow(questionsSheet, fmt.Sprintf("A%d", n), &values); err != nil {
			return err
		}
		if err := f.SetCellStyle(questionsSheet, fmt.Sprintf("A%d", n), fmt.Sprintf("%s%d", last, n), body); err != nil {
			return err
		}
		if at, ok := controlRow[r.Control]; ok {
			if err := setLink(f, fmt.Sprintf("%s%d", controlCol, n), fmt.Sprintf("%s!A%d", controlsSheet, at), "Location", link); err != nil {
				return err
			}
		}
		if r.Href != "" {
			if err := setLink(f, fmt.Sprintf("%s%d", hrefCol, n), r.Href, "External", link); err != nil {
				return err
			}
		}
		if r.NextLevel {
			if err := fl.fillRow(questionsSheet, n, len(questionsHeader)); err != nil {
				return err
			}
		}
	}
	if err := f.SetPanes(questionsSheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
		return err
	}
	if err := f.AutoFilter(questionsSheet, fmt.Sprintf("A1:%s%d", last, len(rows)+1), nil); err != nil {
		return err
	}
	if err := f.SetDefinedName(&excelize.DefinedName{Name: "_xlnm.Print_Titles", RefersTo: "'" + questionsSheet + "'!$1:$1", Scope: questionsSheet}); err != nil {
		return err
	}
	idx, err := f.GetSheetIndex(questionsSheet)
	if err != nil {
		return err
	}
	f.SetActiveSheet(idx)
	return nil
}

// addAbout appends the system and its next level to the About sheet, styled as
// decoder ring's rows, and corrects decoder ring's enhancements line for picks.
func addAbout(f *excelize.File, c ControlsContext, rows []ControlRow) error {
	about, err := f.GetRows(aboutSheet)
	if err != nil {
		return nil // no About sheet
	}
	heading, _ := f.GetCellStyle(aboutSheet, "A1")
	label, _ := f.GetCellStyle(aboutSheet, "A2")
	value, _ := f.GetCellStyle(aboutSheet, "B2")
	for i, r := range about {
		// Picked enhancements are included; "without" only skips the rest.
		if len(r) > 1 && r[0] == "Enhancements" && r[1] == "Base controls only" {
			if err := f.SetCellValue(aboutSheet, fmt.Sprintf("B%d", i+1), "Only the picked enhancements"); err != nil {
				return err
			}
		}
	}
	at := len(about) + 2
	if err := setCell(f, aboutSheet, "A", at, "From ZTMF", heading); err != nil {
		return err
	}
	pairs := [][2]string{
		{"ZTMF system", c.System},
		{"Data call", c.DataCall},
		{"Question", c.Question},
		{"FIPS", c.Fips},
		{"Next level", nextLevelSummary(rows)},
		{"Exported from ZTMF", c.Exported.UTC().Format("2006-01-02 15:04 UTC")},
		{"What next level means", "Controls this system needs that Decoder Ring tags above the question's answer and up to the maturity its FIPS level expects (Low: Initial, Moderate: Advanced, High: Optimal). Listed first and filled on the ZTMF questions sheet, and filled on the Controls sheet. A tag points to where to look; it is not a CISA requirement."},
	}
	if c.Question == "" {
		pairs = slices.DeleteFunc(pairs, func(p [2]string) bool { return p[0] == "Question" })
	}
	for i, p := range pairs {
		if err := setCell(f, aboutSheet, "A", at+1+i, p[0], label); err != nil {
			return err
		}
		if err := setCell(f, aboutSheet, "B", at+1+i, p[1], value); err != nil {
			return err
		}
	}
	return nil
}

// nextLevelSummary is e.g. "2 controls across 1 question".
func nextLevelSummary(rows []ControlRow) string {
	controls, questions := map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		if r.NextLevel {
			controls[r.Control], questions[r.Question] = true, true
		}
	}
	if len(controls) == 0 {
		return "None"
	}
	return fmt.Sprintf("%s across %s", plural(len(controls), "control"), plural(len(questions), "question"))
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func yesNo(b bool) string {
	if b {
		return "Yes"
	}
	return "No"
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

func setLink(f *excelize.File, cell, target, kind string, style int) error {
	if err := f.SetCellHyperLink(questionsSheet, cell, target, kind); err != nil {
		return err
	}
	return f.SetCellStyle(questionsSheet, cell, cell, style)
}

func setCell(f *excelize.File, sheet, col string, row int, value string, style int) error {
	cell := fmt.Sprintf("%s%d", col, row)
	if err := f.SetCellValue(sheet, cell, value); err != nil {
		return err
	}
	return f.SetCellStyle(sheet, cell, cell, style)
}

// filler fills cells with the next-level colour, keeping each cell's own style.
type filler struct {
	f      *excelize.File
	styles map[int]int
}

func (fl *filler) fillRow(sheet string, row, width int) error {
	for c := 1; c <= width; c++ {
		cell, _ := excelize.CoordinatesToCellName(c, row)
		id, err := fl.f.GetCellStyle(sheet, cell)
		if err != nil {
			return err
		}
		filled, ok := fl.styles[id]
		if !ok {
			style, err := fl.f.GetStyle(id)
			if err != nil {
				return err
			}
			style.Fill = excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{nextLevelFill}}
			if filled, err = fl.f.NewStyle(style); err != nil {
				return err
			}
			fl.styles[id] = filled
		}
		if err := fl.f.SetCellStyle(sheet, cell, cell, filled); err != nil {
			return err
		}
	}
	return nil
}
