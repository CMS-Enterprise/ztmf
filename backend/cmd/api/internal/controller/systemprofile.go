package controller

import (
	"context"
	"encoding/json"
	"errors"
	"log"

	"github.com/CMS-Enterprise/ztmf/backend/internal/model"
)

// SystemProfile is the FIPS level and HVA flag a system's controls are marked against.
type SystemProfile struct {
	Level string `json:"level"`
	HVA   *bool  `json:"hva"`
	// system: the system record's level. insights: the record has none, so the Insights pipeline's.
	Source string `json:"source"`
}

// systemProfile is the one place a system's level is resolved: its record's,
// else the Insights payload's for an OpDiv with Insights on. Nil with neither.
func systemProfile(ctx context.Context, sys *model.FismaSystem) (*controlProfile, string) {
	if p := profileFor(sys.FIPS, sys.HVA); p != nil {
		return p, "system"
	}
	e, err := model.FindSystemEnrichment(ctx, sys.FismaUID)
	if err != nil {
		if !errors.Is(err, model.ErrNoData) {
			log.Printf("systemProfile: reading enrichment (fismasystemid=%d): %v", sys.FismaSystemID, err)
		}
		return nil, ""
	}
	return insightsProfile(e.Payload, sys.HVA)
}

// insightsProfile reads the level from an Insights payload, which ZTMF doesn't otherwise interpret.
func insightsProfile(payload json.RawMessage, hva *bool) (*controlProfile, string) {
	var p struct {
		Level *string `json:"fips_impact_level"`
	}
	if json.Unmarshal(payload, &p) != nil {
		return nil, ""
	}
	if profile := profileFor(p.Level, hva); profile != nil {
		return profile, "insights"
	}
	return nil, ""
}

func systemProfileJSON(p *controlProfile, source string) *SystemProfile {
	if p == nil {
		return nil
	}
	return &SystemProfile{Level: p.level, HVA: p.hva, Source: source}
}
