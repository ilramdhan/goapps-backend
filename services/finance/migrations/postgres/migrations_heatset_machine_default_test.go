// Migration round-trip test for the HEATSET_COST_PER_KG machine defaults.
// Local PostgreSQL only, via internal/testutil/pgcontainer. Skipped unless
// INTEGRATION_TEST=true.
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
	preHeatsetMachineDefault uint64 = 20261222030000
	heatsetMachineDefaultVer uint64 = 20261222035023
)

func TestHeatsetMachineDefaultMigration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "heatset_machine_default_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.NoError(t, m.UpTo(ctx, preHeatsetMachineDefault))

	mustExec(ctx, t, db, `INSERT INTO mst_machine (mc_code, mc_name, created_by)
		SELECT v.c, v.c, 'thmd' FROM (VALUES ('SP Dyeing'), ('Hanking (Cone to Hank)'), ('Conning (Hank to cone)')) v(c)
		WHERE NOT EXISTS (SELECT 1 FROM mst_machine m WHERE m.mc_code = v.c AND m.deleted_at IS NULL)`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_type (cpt_type_code, cpt_type_name)
		VALUES ('ACY', 'ACY') ON CONFLICT (cpt_type_code) DO NOTHING`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_master (cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_created_by, cpm_updated_by)
		SELECT v.c, (SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code = 'ACY'), 'thmd', 'thmd', 'thmd'
		FROM (VALUES ('THMDA'), ('THMDB'), ('THMDC')) v(c)`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_text, cpp_filled_by, cpp_created_by)
		SELECT pm.cpm_product_sys_id, p.id, v.mc, 'thmd', 'thmd'
		FROM (VALUES ('THMDA', ' hanking (cone to hank) '), ('THMDB', 'SP Dyeing'), ('THMDC', 'Conning (Hank to cone)')) v(code, mc)
		JOIN cost_product_master pm ON pm.cpm_product_code = v.code
		JOIN mst_parameter p ON p.param_code = 'MC_NAME' AND p.deleted_at IS NULL`)
	// THMDB already stores 0.09.
	mustExec(ctx, t, db, `INSERT INTO cost_product_applicable_param (capp_product_sys_id, capp_param_id, capp_created_by)
		SELECT pm.cpm_product_sys_id, p.id, 'thmd' FROM cost_product_master pm
		JOIN mst_parameter p ON p.param_code = 'HEATSET_COST_PER_KG' AND p.deleted_at IS NULL WHERE pm.cpm_product_code = 'THMDB'`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_numeric, cpp_filled_by, cpp_created_by)
		SELECT pm.cpm_product_sys_id, p.id, 0.09, 'thmd', 'thmd' FROM cost_product_master pm
		JOIN mst_parameter p ON p.param_code = 'HEATSET_COST_PER_KG' AND p.deleted_at IS NULL WHERE pm.cpm_product_code = 'THMDB'`)

	const defaults = `SELECT count(*) FROM mst_machine_param_default d
		JOIN mst_parameter p ON p.id = d.mmpd_param_id AND p.param_code = 'HEATSET_COST_PER_KG'
		JOIN mst_machine mc ON mc.mc_id = d.mmpd_machine_id
		WHERE d.deleted_at IS NULL`
	attached := func(code string) int {
		return count(ctx, t, db, `SELECT count(*) FROM cost_product_applicable_param c
			JOIN cost_product_master pm ON pm.cpm_product_sys_id = c.capp_product_sys_id
			JOIN mst_parameter p ON p.id = c.capp_param_id AND p.param_code = 'HEATSET_COST_PER_KG'
			WHERE pm.cpm_product_code = '`+code+`'`)
	}
	values := func(where string) int {
		return count(ctx, t, db, `SELECT count(*) FROM cost_product_parameter cpp
			JOIN cost_product_master pm ON pm.cpm_product_sys_id = cpp.cpp_product_sys_id
			JOIN mst_parameter p ON p.id = cpp.cpp_param_id AND p.param_code = 'HEATSET_COST_PER_KG'
			WHERE `+where)
	}
	assertUp := func(t *testing.T) {
		t.Helper()
		assert.Equal(t, 2, count(ctx, t, db, defaults))
		assert.Equal(t, 1, count(ctx, t, db, defaults+` AND mc.mc_code = 'Hanking (Cone to Hank)' AND d.mmpd_default_value = 0.02`))
		assert.Equal(t, 1, count(ctx, t, db, defaults+` AND mc.mc_code = 'SP Dyeing' AND d.mmpd_default_value = 0.04`))
		assert.Equal(t, 1, attached("THMDA"))
		assert.Equal(t, 1, attached("THMDB"))
		assert.Equal(t, 0, attached("THMDC"), "machine without default untouched")
		assert.Equal(t, 1, values(`pm.cpm_product_code = 'THMDB' AND cpp.cpp_value_numeric = 0.09`), "stored value is kept")
		assert.Equal(t, 0, values(`pm.cpm_product_code = 'THMDA'`), "no value stored")
	}

	require.NoError(t, m.UpTo(ctx, heatsetMachineDefaultVer))
	assertUp(t)

	// Idempotent re-run of the up SQL.
	sqlUp, err := os.ReadFile("20261222035023_seed_heatset_machine_default.up.sql")
	require.NoError(t, err)
	mustExec(ctx, t, db, string(sqlUp))
	assertUp(t)

	require.NoError(t, m.DownTo(ctx, preHeatsetMachineDefault))
	assert.Equal(t, 0, count(ctx, t, db, defaults))
	assert.Equal(t, 0, attached("THMDA"))
	assert.Equal(t, 1, attached("THMDB"), "pre-existing CAPP survives down")
	assert.Equal(t, 1, values(`pm.cpm_product_code = 'THMDB' AND cpp.cpp_value_numeric = 0.09`))

	require.NoError(t, m.UpTo(ctx, heatsetMachineDefaultVer))
	assertUp(t)
}
