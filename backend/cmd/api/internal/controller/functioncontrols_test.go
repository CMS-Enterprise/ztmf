package controller

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/CMS-Enterprise/ztmf/backend/internal/config"
	"slices"
	"strings"
	"testing"

	"github.com/CMS-Enterprise/ztmf/backend/internal/decoderring"
	"github.com/CMS-Enterprise/ztmf/backend/internal/model"
)

type fakeMappings struct {
	m     *decoderring.Mappings
	stale bool
	err   error
}

func (f fakeMappings) Mappings(context.Context) (*decoderring.Mappings, bool, error) {
	return f.m, f.stale, f.err
}

// controlsFor reads src as ListSystemControls does, for one function.
func controlsFor(src mappingsSource, publicURL string, ztmmIDs []string) (SystemControls, FunctionControls) {
	read, m := readMappings(context.Background(), src, publicURL)
	return read, functionControls(m, publicURL, ztmmIDs)
}

func TestFunctionControlsMergesFunctions(t *testing.T) {
	parent := "AC-02"
	src := fakeMappings{m: &decoderring.Mappings{
		CatalogKey:   "test-catalog",
		CatalogLabel: "Test catalog",
		Functions: map[string][]decoderring.Control{
			"identity.access-management": {
				{ControlNumber: "AC-02(01)", Title: "Automated Account Management", ParentControlNumber: &parent, Maturities: []string{"ADVANCED"}},
				{ControlNumber: "AC-02", Title: "Account Management", Maturities: []string{"INITIAL"}, Baselines: []string{"Low", "Moderate"}},
			},
			"identity.risk-assessments": {
				{ControlNumber: "AC-02", Title: "Account Management", Maturities: []string{"OPTIMAL", "TRADITIONAL"}},
			},
			"data.logging": {{ControlNumber: "AU-02", Title: "Event Logging"}},
		},
	}}

	read, got := controlsFor(src, "http://dr.test", []string{"identity.access-management", "identity.risk-assessments"})

	if read.Status != "ok" || read.CatalogLabel != "Test catalog" || read.PublicURL != "http://dr.test" {
		t.Fatalf("status=%q label=%q publicUrl=%q", read.Status, read.CatalogLabel, read.PublicURL)
	}
	if len(got.Controls) != 2 || got.Controls[0].ControlNumber != "AC-02" || got.Controls[1].ControlNumber != "AC-02(01)" {
		t.Fatalf("controls = %+v, want AC-02 then AC-02(01)", got.Controls)
	}
	if m := got.Controls[0].Maturities; !slices.Equal(m, []string{"TRADITIONAL", "INITIAL", "OPTIMAL"}) {
		t.Errorf("AC-02 maturities = %v, want both functions' merged in ladder order", m)
	}
	if b := got.Controls[0].Baselines; len(b) != 2 {
		t.Errorf("AC-02 baselines = %v, want them passed through", b)
	}
	if h := got.Controls[1].Href; h != "http://dr.test/control/AC-02?enh=01" {
		t.Errorf("href = %q", h)
	}
	// The merge must not write through to decoder ring's cached slices.
	if m := src.m.Functions["identity.access-management"][1].Maturities; len(m) != 1 {
		t.Errorf("cached maturities changed to %v", m)
	}
}

func TestFunctionControlsStatuses(t *testing.T) {
	ok := &decoderring.Mappings{Functions: map[string][]decoderring.Control{}}
	tests := []struct {
		name string
		src  mappingsSource
		want string
	}{
		{"feature off", nil, "disabled"},
		{"unreachable, nothing cached", fakeMappings{err: errors.New("down")}, "unavailable"},
		{"unreachable, last good copy", fakeMappings{m: ok, stale: true}, "stale"},
		{"reachable", fakeMappings{m: ok}, "ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			read, got := controlsFor(tt.src, "", []string{"x"})
			if read.Status != tt.want || got.Controls == nil {
				t.Errorf("status = %q controls nil = %v, want %q and an empty list", read.Status, got.Controls == nil, tt.want)
			}
		})
	}
}

func TestFunctionControlsSendsListsNotNull(t *testing.T) {
	src := fakeMappings{m: &decoderring.Mappings{Functions: map[string][]decoderring.Control{
		"data.logging": {{ControlNumber: "AU-02", Title: "Event Logging"}},
	}}}
	_, got := controlsFor(src, "", []string{"data.logging"})
	body, err := json.Marshal(got.Controls[0])
	if err != nil {
		t.Fatal(err)
	}
	if s := string(body); !strings.Contains(s, `"maturities":[]`) || !strings.Contains(s, `"baselines":[]`) {
		t.Errorf("control = %s, want maturities and baselines as empty lists", s)
	}
}

func TestFunctionControlsKeepsTheStrongestDesignation(t *testing.T) {
	key, supporting := "KEY", "SUPPORTING"
	src := fakeMappings{m: &decoderring.Mappings{Functions: map[string][]decoderring.Control{
		"identity.authentication-users": {{ControlNumber: "IA-02", Designation: &supporting}},
		"identity.access-management":    {{ControlNumber: "IA-02", Designation: &key}},
	}}}
	_, got := controlsFor(src, "", []string{"identity.authentication-users", "identity.access-management"})
	if d := got.Controls[0].Designation; d == nil || *d != "KEY" {
		t.Errorf("designation = %v, want KEY", d)
	}
}

func TestFunctionControlsTakesIfApplicableFromTheStrongestDesignation(t *testing.T) {
	key, supporting := "KEY", "SUPPORTING"
	src := fakeMappings{m: &decoderring.Mappings{Functions: map[string][]decoderring.Control{
		"identity.authentication-users": {{ControlNumber: "IA-02", Designation: &supporting}},
		"identity.access-management":    {{ControlNumber: "IA-02", Designation: &key, IfApplicable: true}},
	}}}
	_, got := controlsFor(src, "", []string{"identity.authentication-users", "identity.access-management"})
	if c := got.Controls[0]; c.Designation == nil || *c.Designation != "KEY" || !c.IfApplicable {
		t.Errorf("IA-02 = %+v, want KEY, if applicable", c)
	}
}

func TestUsesArs(t *testing.T) {
	ars := []string{"CMS", " ihs "}
	for code, want := range map[string]bool{"CMS": true, "cms": true, "IHS": true, "CDC": false, "": false} {
		if got := usesArs(code, ars); got != want {
			t.Errorf("usesArs(%q) = %v, want %v", code, got, want)
		}
	}
}

func TestBuildCatalogs(t *testing.T) {
	dr := config.DecoderRing{ArsURL: "https://dr.test", ArsPublicURL: "https://dr.example"}
	ars, nist := buildCatalogs(dr, nil, false)
	if ars.source == nil || ars.publicURL != "https://dr.example" || nist.source != nil {
		t.Errorf("NIST off: ars=%+v nist=%+v", ars, nist)
	}
	dr.NistEnabled = true
	ars, nist = buildCatalogs(dr, nil, false)
	if ars.source == nil || nist.source == nil || nist.source == ars.source || nist.publicURL != "" {
		t.Errorf("NIST on: want two clients, NIST's with no links; ars=%+v nist=%+v", ars, nist)
	}
	dr.ArsURL = ""
	if ars, nist = buildCatalogs(dr, nil, false); ars.source != nil || nist.source != nil {
		t.Errorf("no URL: want both off; ars=%+v nist=%+v", ars, nist)
	}
}

func TestCanOpenArsLinks(t *testing.T) {
	for idp, want := range map[string]bool{"okta": true, "entra": false, "": false} {
		if got := canOpenArsLinks(&model.User{IdentityProvider: idp}); got != want {
			t.Errorf("canOpenArsLinks(%q) = %v, want %v", idp, got, want)
		}
	}
	if canOpenArsLinks(nil) {
		t.Error("canOpenArsLinks(nil) = true, want false")
	}
}

func TestFunctionControlsIfApplicableAndCoverage(t *testing.T) {
	src := fakeMappings{m: &decoderring.Mappings{Functions: map[string][]decoderring.Control{
		"identity.authentication-users": {{ControlNumber: "IA-02", IfApplicable: true}, {ControlNumber: "IA-05", IfApplicable: true}},
		"identity.access-management":    {{ControlNumber: "IA-02", IfApplicable: false}},
	}}}
	_, got := controlsFor(src, "", []string{"identity.authentication-users", "identity.access-management"})
	byNumber := map[string]bool{}
	for _, c := range got.Controls {
		byNumber[c.ControlNumber] = c.IfApplicable
	}
	if byNumber["IA-02"] || !byNumber["IA-05"] {
		t.Errorf("ifApplicable = %v, want IA-02 false (not under every function) and IA-05 true", byNumber)
	}
	if got.NotInCatalog {
		t.Error("covered functions reported as not in the catalog")
	}

	_, got = controlsFor(src, "", []string{"cross-cutting.governance-and-enforcement"})
	if !got.NotInCatalog || len(got.Controls) != 0 {
		t.Errorf("notInCatalog = %v with %d controls, want true and none", got.NotInCatalog, len(got.Controls))
	}
	if _, got = controlsFor(src, "", nil); got.NotInCatalog {
		t.Error("an unlinked function is not a catalog gap")
	}
}
