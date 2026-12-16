// Migration round-trip test for retire_mb_actual_dozing_params (CONV_FACTOR_ACTUAL / RP_DOZING_ACTUAL retired).
// Local PostgreSQL only, via internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

func TestRetireMBActualDozingParamsMigration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	const ver uint64 = 20261216050336
	const prev uint64 = 20261214040003
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "retire_mb_actual_dozing_params_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), ver)
	require.NoError(t, m.UpTo(ctx, prev))

	expr := func(code string) string {
		var s string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT expression FROM mst_formula WHERE formula_code=$1 AND deleted_at IS NULL`, code).Scan(&s))
		return s
	}
	edges := func() int {
		return count(ctx, t, db, `SELECT count(*) FROM formula_param fp JOIN mst_parameter p ON p.id=fp.param_id
			WHERE p.param_code IN ('CONV_FACTOR_ACTUAL','RP_DOZING_ACTUAL')`)
	}
	active := func() int {
		return count(ctx, t, db, `SELECT count(*) FROM mst_parameter WHERE param_code IN ('CONV_FACTOR_ACTUAL','RP_DOZING_ACTUAL') AND is_active`)
	}
	// Pin the exact expected post-000618 texts (fresh DBs do not carry the prod-edited ones).
	const (
		convOld = `CONV_FACTOR_ACTUAL > 0 ? CONV_FACTOR_ACTUAL : 1`
		rpOld   = `RP_DOZING_ACTUAL > 0 ? RP_DOZING_ACTUAL : (MB_LDR_OVERRIDE > 0 ? MB_LDR_OVERRIDE : (MB_SP_DOZING > 0 ? MB_SP_DOZING : 0))`
		costOld = `IS_SUPERBA == 1 ? SUPERBA_MB_COST : (RP_DOZING_ACTUAL > 0 ? (MB_RATE_MKT * RP_DOZING_ACTUAL / 100.0) : (((1 + WASTE_PERC) * (MB_LDR_OVERRIDE > 0 ? MB_LDR_OVERRIDE : MB_SP_DOZING)) * MB_RATE_MKT / 100.0))`
		convNew = `1`
		rpNew   = `MB_LDR_OVERRIDE > 0 ? MB_LDR_OVERRIDE : (MB_SP_DOZING > 0 ? MB_SP_DOZING : 0)`
		costNew = `IS_SUPERBA == 1 ? SUPERBA_MB_COST : (((1 + WASTE_PERC) * (MB_LDR_OVERRIDE > 0 ? MB_LDR_OVERRIDE : MB_SP_DOZING)) * MB_RATE_MKT / 100.0)`
	)
	pin := func(code, e string) {
		mustExec(ctx, t, db, `UPDATE mst_formula SET expression='`+e+`' WHERE formula_code='`+code+`'`)
	}
	pin("F_YARN_CONV_FACTOR", convOld)
	pin("F_YARN_RP_DOZING", rpOld)
	pin("F_YARN_MB_COST", costOld)
	startEdges := edges()
	require.Greater(t, startEdges, 0)

	mustExec(ctx, t, db, `INSERT INTO cost_product_master (cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_created_by, cpm_updated_by)
		SELECT 'TRET1', (SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code = 'POY'), 'tret', 'tret', 'tret'`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_numeric, cpp_filled_by, cpp_created_by)
		SELECT pm.cpm_product_sys_id, p.id, v.n, 'tret', 'tret'
		FROM cost_product_master pm
		JOIN (VALUES ('CONV_FACTOR_ACTUAL', 1.6743), ('RP_DOZING_ACTUAL', 0)) v(c, n) ON TRUE
		JOIN mst_parameter p ON p.param_code = v.c
		WHERE pm.cpm_product_code = 'TRET1'`)
	val := func(code string) string {
		var s string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT cpp_value_numeric::text FROM cost_product_parameter c
			JOIN mst_parameter p ON p.id=c.cpp_param_id WHERE p.param_code=$1`, code).Scan(&s))
		return s
	}

	// Partial drift: 2 of 3 match -> abort, nothing changes.
	pin("F_YARN_MB_COST", costOld+` /* drifted */`)
	require.Error(t, m.UpTo(ctx, ver))
	assert.Equal(t, convOld, expr("F_YARN_CONV_FACTOR"))
	assert.Equal(t, startEdges, edges())
	pin("F_YARN_MB_COST", costOld)

	require.NoError(t, m.UpTo(ctx, ver))
	assert.Equal(t, convNew, expr("F_YARN_CONV_FACTOR"))
	assert.Equal(t, rpNew, expr("F_YARN_RP_DOZING"))
	assert.Equal(t, costNew, expr("F_YARN_MB_COST"))
	assert.Equal(t, "0.000000", val("CONV_FACTOR_ACTUAL"))
	assert.Equal(t, 0, edges())
	assert.Equal(t, 0, active())
	assert.Equal(t, 0, count(ctx, t, db, `SELECT count(*) FROM mst_formula WHERE deleted_at IS NULL AND (expression LIKE '%CONV_FACTOR_ACTUAL%' OR expression LIKE '%RP_DOZING_ACTUAL%')`))

	// Down restores formulas, value, edges, active flags and drops the backups.
	require.NoError(t, m.DownTo(ctx, prev))
	assert.Equal(t, convOld, expr("F_YARN_CONV_FACTOR"))
	assert.Equal(t, rpOld, expr("F_YARN_RP_DOZING"))
	assert.Equal(t, costOld, expr("F_YARN_MB_COST"))
	assert.Equal(t, "1.674300", val("CONV_FACTOR_ACTUAL"))
	assert.Equal(t, startEdges, edges())
	assert.Equal(t, 2, active())
	assert.Equal(t, 0, count(ctx, t, db, `SELECT count(*) FROM information_schema.tables WHERE table_name LIKE 'bak_20261216_%'`))
}
