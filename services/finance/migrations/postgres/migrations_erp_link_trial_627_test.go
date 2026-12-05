// Migration round-trip test for 000627 (link 4 TRIAL yarn products to ERP item codes).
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

func TestErpLinkTrial627Migration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	const ver uint64 = 627
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "erp_link_trial_627_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), ver)
	require.NoError(t, m.UpTo(ctx, ver-1))

	// TRIAL products (33910, 27748, 35018, 35218), negative TRIAL with a different code (35999),
	// placeholders 44376..44379 (44379 has a route head -> must stay active).
	mustExec(ctx, t, db, `INSERT INTO cost_product_master
		(cpm_product_sys_id, cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_erp_item_code, cpm_shade_code, cpm_flex_02, cpm_is_active, cpm_created_by, cpm_updated_by)
		SELECT v.sid, 'T627-' || v.sid, (SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code = 'POY'), 't627', v.code, v.shade, v.flex, TRUE, 't627', 't627'
		FROM (VALUES
		  (33910, 'TRIAL-13042601', '7868-01', '13200'),
		  (27748, 'TRIAL-20042601', 'MELANGE', '13278'),
		  (35018, 'TRIAL-12072506', 'NL', '10930'),
		  (35218, 'TRIAL-13042602', '7868-01', '13201'),
		  (35999, 'TRIAL-OTHER', 'NL', '99999'),
		  (44376, 'PTY0002365', '7868-01', NULL),
		  (44377, 'PTY0002414', 'M661', NULL),
		  (44378, 'TCY0000117', 'NL', NULL),
		  (44379, 'TTY0000317', 'OTHER', NULL)
		) v(sid, code, shade, flex)`)
	mustExec(ctx, t, db, `INSERT INTO cost_route_head (crh_product_sys_id, crh_created_by) VALUES (44379, 't627')`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_text, cpp_filled_by, cpp_created_by)
		SELECT 33910, id, 'TRIAL-13042601', 't627', 't627' FROM mst_parameter WHERE param_code = 'ORION_ITEM' AND deleted_at IS NULL`)
	require.Equal(t, 1, count(ctx, t, db, `SELECT count(*) FROM cost_product_parameter WHERE cpp_product_sys_id = 33910`), "ORION_ITEM param must exist")

	type row struct {
		code, shade, name, by *string
		active                bool
	}
	get := func(sid int) (r row) {
		require.NoError(t, db.QueryRowContext(ctx, `SELECT cpm_erp_item_code, cpm_shade_code, cpm_shade_name, cpm_erp_linked_by, cpm_is_active FROM cost_product_master WHERE cpm_product_sys_id=$1`, sid).
			Scan(&r.code, &r.shade, &r.name, &r.by, &r.active))
		return r
	}
	str := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}
	param := func() (s string) {
		require.NoError(t, db.QueryRowContext(ctx, `SELECT cpp_value_text FROM cost_product_parameter WHERE cpp_product_sys_id=33910`).Scan(&s))
		return s
	}
	assertAfterUp := func() {
		for sid, want := range map[int]string{33910: "PTY0002365", 27748: "PTY0002414", 35018: "TCY0000117", 35218: "TTY0000317"} {
			r := get(sid)
			assert.Equal(t, want, str(r.code), "product %d", sid)
			assert.Equal(t, "migration:000627", str(r.by))
			assert.True(t, r.active)
		}
		r := get(27748)
		assert.Equal(t, "M661", str(r.shade))
		assert.Equal(t, "MELANGE 661", str(r.name))
		assert.Equal(t, "TRIAL-OTHER", str(get(35999).code))
		for _, sid := range []int{44376, 44377, 44378} {
			assert.False(t, get(sid).active, "placeholder %d", sid)
		}
		assert.True(t, get(44379).active, "placeholder with route head stays active")
		assert.Equal(t, "PTY0002365", param())
	}
	bak := func() int {
		return count(ctx, t, db, `SELECT count(*) FROM information_schema.tables WHERE table_name LIKE 'bak_000627%'`)
	}

	require.NoError(t, m.UpTo(ctx, ver))
	assertAfterUp()
	assert.Equal(t, 2, bak())

	// Idempotent: re-running the up script changes nothing.
	sqlUp, err := os.ReadFile(migDir + "/000627_erp_link_trial_yarn_202608.up.sql")
	require.NoError(t, err)
	mustExec(ctx, t, db, string(sqlUp))
	assertAfterUp()

	require.NoError(t, m.DownTo(ctx, ver-1))
	for sid, want := range map[int]string{33910: "TRIAL-13042601", 27748: "TRIAL-20042601", 35018: "TRIAL-12072506", 35218: "TRIAL-13042602"} {
		r := get(sid)
		assert.Equal(t, want, str(r.code), "product %d", sid)
		assert.Nil(t, r.by)
	}
	r := get(27748)
	assert.Equal(t, "MELANGE", str(r.shade))
	assert.Nil(t, r.name)
	for _, sid := range []int{44376, 44377, 44378, 44379} {
		assert.True(t, get(sid).active)
	}
	assert.Equal(t, "TRIAL-13042601", param())
	assert.Equal(t, 0, bak())
}
