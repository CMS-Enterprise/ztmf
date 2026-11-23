package model

import (
	"context"
	"testing"

	"github.com/CMS-Enterprise/ztmf/backend/internal/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFindSystemOpDivIntegration reads a seeded system's OpDiv and code in one
// query, and reports an unknown system as ErrNoData.
func TestFindSystemOpDivIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping database integration test")
	}
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer conn.Release()

	var id int32
	var code string
	require.NoError(t, conn.QueryRow(ctx, `
		SELECT s.fismasystemid, o.code FROM fismasystems s JOIN opdivs o USING (opdiv_id) LIMIT 1`).Scan(&id, &code))
	got, err := FindSystemOpDiv(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, got.Code)
	assert.Equal(t, code, *got.Code)
	assert.NotNil(t, got.OpDivID)

	_, err = FindSystemOpDiv(ctx, 999999)
	assert.ErrorIs(t, err, ErrNoData)
}

// TestFindZtmmFunctionIDsByFunctionsIntegration reads several functions at once:
// linked ones list their ids, unlinked ones an empty list, unknown ones are left out.
func TestFindZtmmFunctionIDsByFunctionsIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping database integration test")
	}
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer conn.Release()

	var unlinked int32
	require.NoError(t, conn.QueryRow(ctx, `
		SELECT f.functionid FROM functions f
		WHERE NOT EXISTS (SELECT 1 FROM function_ztmm_links l WHERE l.root_functionid = f.root_functionid)
		LIMIT 1`).Scan(&unlinked))

	got, err := FindZtmmFunctionIDsByFunctions(ctx, []int32{7001, unlinked, 999999})
	require.NoError(t, err)
	assert.Equal(t, []string{"devices.asset-and-supply-chain-risk-management", "devices.policy-enforcement"}, got[7001])
	assert.Equal(t, []string{}, got[unlinked])
	assert.NotContains(t, got, int32(999999))
}
