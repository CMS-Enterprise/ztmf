package controller

import (
	"context"
	"testing"

	"github.com/CMS-Enterprise/ztmf/backend/internal/db"
	"github.com/CMS-Enterprise/ztmf/backend/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The record's level wins, Insights fills in only when the record has none, and
// only for an OpDiv with Insights on (the empire seed: EMPIRE on, REBELLION off).
func TestSystemProfileIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping database integration test")
	}
	ctx := context.Background()

	resolve := func(id int32) (*controlProfile, string) {
		sys, err := model.FindFismaSystem(ctx, model.FindFismaSystemsInput{FismaSystemID: &id})
		require.NoError(t, err)
		return systemProfile(ctx, sys)
	}

	t.Run("RecordWins", func(t *testing.T) {
		p, source := resolve(insertProfileFixture(t, ctx, "ztmf601-record", "EMPIRE", "Low", "High"))
		require.NotNil(t, p)
		assert.Equal(t, "Low", p.level)
		assert.Equal(t, "system", source)
	})

	t.Run("InsightsFillsAnEmptyRecord", func(t *testing.T) {
		p, source := resolve(insertProfileFixture(t, ctx, "ztmf601-insights", "EMPIRE", "", "High"))
		require.NotNil(t, p)
		assert.Equal(t, "High", p.level)
		assert.Equal(t, "insights", source)
	})

	t.Run("NoInsightsForAnOpDivWithoutIt", func(t *testing.T) {
		p, _ := resolve(insertProfileFixture(t, ctx, "ztmf601-gated", "REBELLION", "", "High"))
		assert.Nil(t, p)
	})

	t.Run("NeitherIsNil", func(t *testing.T) {
		p, _ := resolve(insertProfileFixture(t, ctx, "ztmf601-none", "EMPIRE", "", ""))
		assert.Nil(t, p)
	})
}

// insertProfileFixture adds a system with an optional record level and an
// optional Insights level, removed when the test ends.
func insertProfileFixture(t *testing.T, ctx context.Context, uid, opdiv, recordFips, insightsFips string) int32 {
	t.Helper()
	conn, err := db.Conn(ctx)
	require.NoError(t, err, "DB connection required for integration test; ensure DB_* env vars are set")
	defer conn.Release()

	var fips *string
	if recordFips != "" {
		fips = &recordFips
	}
	var id int32
	err = conn.QueryRow(ctx, `
		INSERT INTO fismasystems (fismauid, fismaacronym, fismaname, fips, opdiv_id)
		VALUES ($1, $1, $1, $2, (SELECT opdiv_id FROM opdivs WHERE code = $3))
		RETURNING fismasystemid
	`, uid, fips, opdiv).Scan(&id)
	require.NoError(t, err)
	if insightsFips != "" {
		_, err = conn.Exec(ctx, `INSERT INTO system_enrichment (fisma_uuid, payload) VALUES ($1, jsonb_build_object('fips_impact_level', $2::text))`, uid, insightsFips)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		c, err := db.Conn(context.Background())
		if err != nil {
			return
		}
		defer c.Release()
		_, _ = c.Exec(context.Background(), `DELETE FROM system_enrichment WHERE fisma_uuid = $1`, uid)
		_, _ = c.Exec(context.Background(), `DELETE FROM fismasystems WHERE fismasystemid = $1`, id)
	})
	return id
}
