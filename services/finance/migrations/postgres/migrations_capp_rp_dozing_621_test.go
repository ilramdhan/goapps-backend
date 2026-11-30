// Migration round-trip test for 000621 (RP_DOZING CAPP backfill for POY/MEL MB products).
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

func TestCAPPRPDozing621Migration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	const ver uint64 = 621
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "capp_rp_dozing_621_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), ver)
	require.NoError(t, m.UpTo(ctx, ver-1))

	// T621A POY+MB (gets row), T621B POY+MB already has RP_DOZING (kept), T621C MEL+MB (gets row),
	// T621D POY without MB_SP_CODE (skipped), T621E ACY+MB (skipped: type), T621F POY with empty MB_SP_CODE (skipped).
	mustExec(ctx, t, db, `INSERT INTO cost_product_master (cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_created_by, cpm_updated_by)
		SELECT v.c, (SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code = v.ty), 't621', 't621', 't621'
		FROM (VALUES ('T621A','POY'), ('T621B','POY'), ('T621C','MEL'), ('T621D','POY'), ('T621E','ACY'), ('T621F','POY')) v(c, ty)`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_text, cpp_filled_by, cpp_created_by)
		SELECT pm.cpm_product_sys_id, (SELECT id FROM mst_parameter WHERE param_code = 'MB_SP_CODE' AND deleted_at IS NULL), 'CMB0000001', 't621', 't621'
		FROM cost_product_master pm WHERE pm.cpm_product_code IN ('T621A','T621B','T621C','T621E')`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_text, cpp_filled_by, cpp_created_by)
		SELECT pm.cpm_product_sys_id, (SELECT id FROM mst_parameter WHERE param_code = 'MB_SP_CODE' AND deleted_at IS NULL), '', 't621', 't621'
		FROM cost_product_master pm WHERE pm.cpm_product_code = 'T621F'`) // empty MB_SP_CODE value: out of scope
	mustExec(ctx, t, db, `INSERT INTO cost_product_applicable_param (capp_product_sys_id, capp_param_id, capp_created_by)
		SELECT pm.cpm_product_sys_id, (SELECT id FROM mst_parameter WHERE param_code = 'RP_DOZING' AND deleted_at IS NULL), 'admin'
		FROM cost_product_master pm WHERE pm.cpm_product_code = 'T621B'`)

	rp := func(code string) string {
		var by string
		err := db.QueryRowContext(ctx, `SELECT a.capp_created_by FROM cost_product_applicable_param a
			JOIN cost_product_master pm ON pm.cpm_product_sys_id = a.capp_product_sys_id
			JOIN mst_parameter p ON p.id = a.capp_param_id
			WHERE pm.cpm_product_code = $1 AND p.param_code = 'RP_DOZING'`, code).Scan(&by)
		if err != nil {
			return ""
		}
		return by
	}
	const marker = "seed_rp_dozing_capp_000621"

	require.NoError(t, m.UpTo(ctx, ver))
	assert.Equal(t, marker, rp("T621A"))
	assert.Equal(t, "admin", rp("T621B"), "existing row untouched")
	assert.Equal(t, marker, rp("T621C"))
	assert.Equal(t, "", rp("T621D"))
	assert.Equal(t, "", rp("T621E"))
	assert.Equal(t, "", rp("T621F"), "empty MB_SP_CODE value is out of scope")

	// Idempotent re-run.
	up, err := os.ReadFile("000621_capp_rp_dozing_poy_mel.up.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(up))
	require.NoError(t, err)
	q := `SELECT count(*) FROM cost_product_applicable_param a JOIN cost_product_master pm ON pm.cpm_product_sys_id = a.capp_product_sys_id
		WHERE pm.cpm_product_code LIKE 'T621%' AND a.capp_created_by = '` + marker + `'`
	assert.Equal(t, 2, count(ctx, t, db, q))

	// Down removes only marker rows.
	require.NoError(t, m.DownTo(ctx, ver-1))
	assert.Equal(t, 0, count(ctx, t, db, q))
	assert.Equal(t, "admin", rp("T621B"))
}
