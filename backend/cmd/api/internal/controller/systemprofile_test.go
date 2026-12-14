package controller

import (
	"encoding/json"
	"testing"
)

func TestInsightsProfile(t *testing.T) {
	yes := true
	tests := []struct {
		name, payload, wantLevel, wantSource string
	}{
		{"level", `{"fips_impact_level":"Moderate","fips_ceiling":3}`, "Moderate", "insights"},
		{"null level", `{"fips_impact_level":null}`, "", ""},
		{"no level", `{"other":1}`, "", ""},
		{"unknown level", `{"fips_impact_level":"moderate"}`, "", ""},
		{"not a string", `{"fips_impact_level":3}`, "", ""},
		{"not an object", `[]`, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, source := insightsProfile(json.RawMessage(tt.payload), &yes)
			if source != tt.wantSource {
				t.Fatalf("source = %q, want %q", source, tt.wantSource)
			}
			if tt.wantLevel == "" {
				if p != nil {
					t.Fatalf("profile = %+v, want nil", p)
				}
				return
			}
			if p == nil || p.level != tt.wantLevel || p.hva != &yes {
				t.Fatalf("profile = %+v, want level %s with the record's HVA", p, tt.wantLevel)
			}
		})
	}
}

func TestSystemProfileJSON(t *testing.T) {
	if systemProfileJSON(nil, "") != nil {
		t.Fatal("no profile should be null")
	}
	got := systemProfileJSON(&controlProfile{level: "Low"}, "system")
	if got.Level != "Low" || got.HVA != nil || got.Source != "system" {
		t.Fatalf("got %+v", got)
	}
}
