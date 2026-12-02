// Tests for 000623 (register mbs_ldr_final + repoint MB_SP_DOZING mbs_run_ldr_pct ->
// mbs_ldr_final, mb-doz-cross). Text test needs no DB; the integration test needs
// INTEGRATION_TEST=true (testcontainers PostgreSQL).
package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

const (
	preMBSPDozingLdrFinal623 uint64 = 622
	mbSPDozingLdrFinal623Ver uint64 = 623
)

func TestMBSPDozingLdrFinal623MigrationText(t *testing.T) {
	up := readMig(t, "000623_mb_sp_dozing_ldr_final.up.sql")
	down := readMig(t, "000623_mb_sp_dozing_ldr_final.down.sql")

	for name, sql := range map[string]string{"up": up, "down": down} {
		assert.Contains(t, sql, "BEGIN;", name)
		assert.Contains(t, sql, "COMMIT;", name)
		assert.NotContains(t, sql, "::", name)
		assert.Contains(t, sql, "UPDATE mst_parameter", name)
		assert.Contains(t, sql, "param_code = 'MB_SP_DOZING'", name)
		assert.NotContains(t, sql, "DROP", name)
	}
	assert.Contains(t, up, "'MB_SPIN', 'mbs_ldr_final'")
	assert.Contains(t, up, "ON CONFLICT (lmc_master_code, lmc_column_name) DO NOTHING")
	assert.Contains(t, up, "SET lookup_source_column = 'mbs_ldr_final'")
	assert.Contains(t, up, "AND lookup_source_column = 'mbs_run_ldr_pct'", "up must be guarded")
	assert.Contains(t, down, "SET lookup_source_column = 'mbs_run_ldr_pct'")
	assert.Contains(t, down, "AND lookup_source_column = 'mbs_ldr_final'", "down must be guarded")
	assert.Contains(t, down, "lmc_column_name = 'mbs_ldr_final'")
}

func TestMBSPDozingLdrFinal623Migration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "mb_sp_dozing_ldr_final_623_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), mbSPDozingLdrFinal623Ver)
	require.NoError(t, m.UpTo(ctx, preMBSPDozingLdrFinal623))

	colQ := func(col string) int {
		return count(ctx, t, db, `SELECT count(*) FROM mst_parameter
			WHERE param_code = 'MB_SP_DOZING' AND deleted_at IS NULL AND lookup_source_column = '`+col+`'`)
	}
	regQ := func() int {
		return count(ctx, t, db, `SELECT count(*) FROM mst_lookup_master_column
			WHERE lmc_master_code = 'MB_SPIN' AND lmc_column_name = 'mbs_ldr_final'`)
	}
	require.Equal(t, 1, colQ("mbs_run_ldr_pct"))
	require.Equal(t, 0, regQ())

	require.NoError(t, m.UpTo(ctx, mbSPDozingLdrFinal623Ver))
	assert.Equal(t, 1, colQ("mbs_ldr_final"))
	assert.Equal(t, 0, colQ("mbs_run_ldr_pct"))
	assert.Equal(t, 1, regQ())

	sqlUp, err := os.ReadFile("000623_mb_sp_dozing_ldr_final.up.sql")
	require.NoError(t, err)
	mustExec(ctx, t, db, string(sqlUp))
	assert.Equal(t, 1, colQ("mbs_ldr_final"))
	assert.Equal(t, 1, regQ())

	require.NoError(t, m.DownTo(ctx, preMBSPDozingLdrFinal623))
	assert.Equal(t, 1, colQ("mbs_run_ldr_pct"))
	assert.Equal(t, 0, colQ("mbs_ldr_final"))
	assert.Equal(t, 0, regQ())

	require.NoError(t, m.UpTo(ctx, mbSPDozingLdrFinal623Ver))
	assert.Equal(t, 1, colQ("mbs_ldr_final"))
}
