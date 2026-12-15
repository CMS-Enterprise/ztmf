package migrations

import (
	"context"
	"testing"

	"github.com/CMS-Enterprise/ztmf/backend/internal/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFunctionZtmmLinksIntegration pins migration 0073: up links every edition
// of a known function name to its ZTMM function and leaves unknown names
// unlinked, a deleted root takes its links, and down drops the table. It runs down, inserts its own functions,
// and runs up again inside a transaction that is always rolled back.
//
// Requires DB_* env vars pointing at a migrated ZTMF database. Skipped under
// `go test -short`.
func TestFunctionZtmmLinksIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping database integration test")
	}

	up, down := migrationSQL(t, "link function lineages to the ZTMM functions decoder ring maps controls to")

	ctx := context.Background()
	conn, err := db.Conn(ctx)
	require.NoError(t, err, "DB connection required for integration test; ensure DB_* env vars are set")
	defer conn.Release()

	tx, err := conn.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx, down)
	require.NoError(t, err)
	var tables int
	require.NoError(t, tx.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE tablename = 'function_ztmm_links'`).Scan(&tables))
	assert.Equal(t, 0, tables, "down must drop the table")

	var questionID, pillarID int32
	require.NoError(t, tx.QueryRow(ctx, `SELECT questionid, pillarid FROM questions LIMIT 1`).Scan(&questionID, &pillarID))
	insert := func(name, env string) int32 {
		var root int32
		require.NoError(t, tx.QueryRow(ctx, `
			INSERT INTO functions (function, description, datacenterenvironment, questionid, pillarid)
			VALUES ($1, '', $2, $3, $4)
			RETURNING root_functionid
		`, name, env, questionID, pillarID).Scan(&root))
		return root
	}
	onPrem := insert("NetworkSegmentation", "OnPrem")
	cloud := insert("NetworkSegmentation", "Cloud")
	unmatched := insert("Imperial Device Management", "OnPrem")
	phishing := insert("PhishingResistantMFA", "OnPrem")

	_, err = tx.Exec(ctx, up)
	require.NoError(t, err)

	links := func(root int32) []string {
		rows, err := tx.Query(ctx, `SELECT ztmm_function_id FROM function_ztmm_links WHERE root_functionid = $1`, root)
		require.NoError(t, err)
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var id string
			require.NoError(t, rows.Scan(&id))
			ids = append(ids, id)
		}
		require.NoError(t, rows.Err())
		return ids
	}
	assert.Equal(t, []string{"networks.network-segmentation"}, links(onPrem))
	assert.Equal(t, []string{"networks.network-segmentation"}, links(cloud), "every edition is linked")
	assert.Empty(t, links(unmatched), "a name with no ZTMM function stays unlinked")
	assert.Equal(t, []string{"identity.authentication-users"}, links(phishing), "phishing-resistant MFA is authentication of users")

	_, err = tx.Exec(ctx, up)
	require.NoError(t, err, "up must be re-runnable")

	_, err = tx.Exec(ctx, `DELETE FROM functions WHERE functionid = $1`, onPrem)
	require.NoError(t, err)
	assert.Empty(t, links(onPrem), "deleting a lineage's root takes its links")
}
