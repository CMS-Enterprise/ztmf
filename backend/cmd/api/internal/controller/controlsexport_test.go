package controller

import (
	"slices"
	"testing"

	"github.com/CMS-Enterprise/ztmf/backend/internal/decoderring"
	"github.com/CMS-Enterprise/ztmf/backend/internal/model"
)

func ctl(n string, maturities []string, baselines ...string) decoderring.Control {
	if len(baselines) == 0 {
		baselines = []string{"Low", "Moderate", "High"}
	}
	return decoderring.Control{ControlNumber: n, Title: n, Maturities: maturities, Baselines: baselines}
}

// The cases of the UI's nextLevelControls tests (decoderRingLogic.test.ts), so the
// export and the Pillar Scores page mark the same controls.
func TestIsNextLevelMatchesTheUI(t *testing.T) {
	controls := []decoderring.Control{
		ctl("TRAD", []string{"TRADITIONAL"}),
		ctl("INIT", []string{"INITIAL"}),
		ctl("ADV", []string{"ADVANCED"}),
		ctl("OPT", []string{"OPTIMAL"}),
		ctl("ADV-HIGH-ONLY", []string{"ADVANCED"}, "High"),
	}
	no, unrecorded := false, (*bool)(nil)
	moderate := controlProfile{level: "Moderate", hva: &no}
	next := func(cs []decoderring.Control, p controlProfile, score int) []string {
		var out []string
		for _, c := range cs {
			if isNextLevel(c, p, score) {
				out = append(out, c.ControlNumber)
			}
		}
		return out
	}

	if got := next(controls, moderate, 1); !slices.Equal(got, []string{"INIT", "ADV"}) {
		t.Errorf("Moderate answered 1: %v, want INIT ADV", got)
	}
	if got := next(controls, moderate, 3); got != nil {
		t.Errorf("at the target: %v, want none", got)
	}
	if got := next(controls, controlProfile{level: "High", hva: &no}, 3); !slices.Equal(got, []string{"OPT"}) {
		t.Errorf("High answered 3: %v, want OPT", got)
	}
	yes := true
	if got := next(controls, controlProfile{level: "Low", hva: &yes}, 2); !slices.Equal(got, []string{"ADV", "OPT"}) {
		t.Errorf("Low HVA answered 2: %v, want ADV OPT (an HVA targets Optimal)", got)
	}
	if got := targetFor(controlProfile{level: "Low", hva: &yes}); got != 4 {
		t.Errorf("Low HVA target: %d, want 4", got)
	}
	unsure := []decoderring.Control{ctl("PRIVACY", []string{"INITIAL"}, "Privacy"), ctl("HVA", []string{"INITIAL"}, "HVA")}
	if got := next(unsure, controlProfile{level: "Low", hva: unrecorded}, 1); got != nil {
		t.Errorf("unknown need: %v, want none", got)
	}
}

func TestRequirementFor(t *testing.T) {
	yes, no := true, false
	tests := []struct {
		baselines []string
		hva       *bool
		want      string
	}{
		{[]string{"Moderate"}, &no, "required"},
		{[]string{"HVA"}, &yes, "required"},
		{[]string{"HVA"}, &no, "not-required"},
		{[]string{"HVA"}, nil, "unknown"},
		{[]string{"Privacy"}, &no, "unknown"},
		{[]string{"High", "Supplemental"}, &no, "not-required"},
	}
	for _, tt := range tests {
		if got := requirementFor(tt.baselines, controlProfile{level: "Moderate", hva: tt.hva}); got != tt.want {
			t.Errorf("%v hva=%v: %s, want %s", tt.baselines, tt.hva, got, tt.want)
		}
	}
	if profileFor(nil, nil) != nil || profileFor(ptr("moderate"), nil) != nil {
		t.Error("want no profile without an exact FIPS level")
	}
}

func TestControlRows(t *testing.T) {
	one, initial := 1, "Initial"
	m := &decoderring.Mappings{Functions: map[string][]decoderring.Control{
		"identity.access-management": {ctl("AC-02", []string{"INITIAL"}), ctl("AC-03", []string{"OPTIMAL"})},
		"identity.risk-assessments":  {ctl("AC-02", []string{"INITIAL"})},
	}}
	answers := []*model.Answer{
		{FunctionID: 1, Pillar: "Identity", Question: "Q1", Score: &one, OptionName: &initial},
		{FunctionID: 1, Pillar: "Identity", Question: "Q1", Score: &one}, // a duplicate answer
		{FunctionID: 2, Pillar: "Identity", Question: "Q2"},              // not answered
	}
	links := map[int32][]string{1: {"identity.access-management"}, 2: {"identity.risk-assessments"}}
	no := false

	rows, picks := controlRows(answers, links, m, "http://dr.test", &controlProfile{level: "Moderate", hva: &no}, false)

	if len(rows) != 3 {
		t.Fatalf("rows = %+v, want Q1's two controls and Q2's one", rows)
	}
	if !slices.Equal(picks, []string{"AC-02", "AC-03"}) {
		t.Errorf("picks = %v", picks)
	}
	if r := rows[0]; r.Control != "AC-02" || !r.NextLevel || r.Answer != "Initial" || r.AnswerMaturity != "Traditional" || r.Target != "Advanced" || r.Required != "Yes" || r.Href != "http://dr.test/control/AC-02" {
		t.Errorf("Q1 AC-02 = %+v", r)
	}
	if rows[1].NextLevel {
		t.Error("AC-03 is tagged Optimal, above Moderate's Advanced target")
	}
	if r := rows[2]; r.Answer != "Not answered" || r.NextLevel {
		t.Errorf("Q2 = %+v, want not answered and no next level", r)
	}

	rows, _ = controlRows(answers, links, m, "", nil, true)
	if len(rows) != 3 || rows[0].NextLevel || rows[0].Required != "Unknown (no FIPS level)" {
		t.Errorf("without FIPS, every control counts as needed: %+v", rows)
	}
}

func TestExportFileName(t *testing.T) {
	if got := exportFileName("SSD-EX", "AccessManagement", "FY2027"); got != "SSD-EX-AccessManagement-controls-FY2027.xlsx" {
		t.Errorf("one function: %q", got)
	}
	if got := exportFileName("SSD-EX", "", "FY2027 Imperial Zero Trust Data Call"); got != "SSD-EX-controls-FY2027-Imperial-Zero-Trust-Data-Call.xlsx" {
		t.Errorf("got %q", got)
	}
	if got := exportFileName("A/B", "", `"x"; y`); got != "A-B-controls-x-y.xlsx" {
		t.Errorf("unsafe characters: got %q", got)
	}
}

func ptr[T any](v T) *T { return &v }

func TestOnlyFunction(t *testing.T) {
	answers := []*model.Answer{{FunctionID: 1}, {FunctionID: 2}, {FunctionID: 2}}
	if got := onlyFunction(answers, 2); len(got) != 2 || got[0] != answers[1] {
		t.Errorf("function 2 = %v, want its two answers", got)
	}
	if got := onlyFunction(answers, 3); len(got) != 0 {
		t.Errorf("unanswered function = %v, want none", got)
	}
}

func TestControlRowsNeededOnly(t *testing.T) {
	m := &decoderring.Mappings{Functions: map[string][]decoderring.Control{
		"identity.access-management": {ctl("AC-02", []string{"INITIAL"}), ctl("AC-03", []string{"INITIAL"}, "High")},
	}}
	answers := []*model.Answer{{FunctionID: 1, Pillar: "Identity", Question: "Q1"}}
	links := map[int32][]string{1: {"identity.access-management"}}
	no := false
	moderate := &controlProfile{level: "Moderate", hva: &no}

	if _, picks := controlRows(answers, links, m, "", moderate, true); !slices.Equal(picks, []string{"AC-02"}) {
		t.Errorf("needed only: picks = %v, want AC-03 (High only) left out", picks)
	}
	if _, picks := controlRows(answers, links, m, "", moderate, false); !slices.Equal(picks, []string{"AC-02", "AC-03"}) {
		t.Errorf("all: picks = %v", picks)
	}
}
