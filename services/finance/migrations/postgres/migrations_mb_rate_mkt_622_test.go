// Migration round-trip test for 000622 (MB_RATE_MKT for spin MBC0000286, 21 listed sids).
// Local PostgreSQL only, via internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

func TestMBRateMkt622Migration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	const ver uint64 = 622
	const spin = "cd6d1913-e77d-4faa-bae1-5e8c474da77c"
	const other = "00000000-0000-0000-0000-000000000622"
	const marker = "seed_mb_rate_mkt_000622"
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "mb_rate_mkt_622_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), ver)
	require.NoError(t, m.UpTo(ctx, ver-1))

	// No spin yet: up is a no-op.
	up, err := os.ReadFile("000622_mb_rate_mkt_mbc0000286.up.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(up))
	require.NoError(t, err)

	mustExec(ctx, t, db, `INSERT INTO mst_mb_head (mbh_id, mbh_mb_costing, created_by) VALUES ('`+other+`', 'T622 HEAD', 't622')`)
	mustExec(ctx, t, db, `INSERT INTO mst_mb_spin (mbs_id, mbs_mbh_id, mbs_mgt_name, mbs_orion_item_code, created_by) VALUES
		('`+spin+`', '`+other+`', 'T622', 'MBC0000286', 't622'),
		('`+other+`', '`+other+`', 'T622B', 'MBC9999999', 't622')`)
	// 3335 eligible (no row; pointer by text only, spin id NULL), 3336 eligible (empty-text row), 3343 already has a value (skipped),
	// 3344 locked (skip), 3367 points at another spin (skip), 3408 inactive (skip),
	// 42479 existing 25.5355 + CAPP (untouched), 99622 not listed (skip).
	mustExec(ctx, t, db, `INSERT INTO cost_product_master (cpm_product_sys_id, cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_is_locked, cpm_is_active, cpm_created_by, cpm_updated_by)
		SELECT v.sid, 'T622-' || v.sid, (SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code = 'POY'), 't622', v.locked, v.active, 't622', 't622'
		FROM (VALUES (3335, FALSE, TRUE), (3336, FALSE, TRUE), (3343, FALSE, TRUE), (3344, TRUE, TRUE),
		             (3367, FALSE, TRUE), (3408, FALSE, FALSE), (42479, FALSE, TRUE), (99622, FALSE, TRUE)) v(sid, locked, active)`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_text, cpp_value_mb_spin_id, cpp_filled_by, cpp_created_by)
		SELECT v.sid, (SELECT id FROM mst_parameter WHERE param_code = 'MB_SP_CODE' AND deleted_at IS NULL), v.code, CAST(v.sp AS uuid), 't622', 't622'
		FROM (VALUES (3335, 'MBC0000286', NULL), (3336, 'MBC0000286', '`+spin+`'), (3343, 'MBC0000286', '`+spin+`'),
		             (3344, 'MBC0000286', '`+spin+`'), (3367, 'MBC9999999', '`+other+`'), (3408, 'MBC0000286', '`+spin+`'),
		             (42479, 'MBC0000286', '`+spin+`'), (99622, 'MBC0000286', '`+spin+`')) v(sid, code, sp)`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_numeric, cpp_value_text, cpp_filled_by, cpp_created_by)
		SELECT v.sid, (SELECT id FROM mst_parameter WHERE param_code = 'MB_RATE_MKT' AND deleted_at IS NULL), v.num, v.txt, b.who, b.who
		FROM (VALUES (3336, CAST(NULL AS numeric), ''), (3343, 9.9, NULL), (42479, 25.5355, NULL)) v(sid, num, txt)
		CROSS JOIN (VALUES ('migration')) b(who)`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_applicable_param (capp_product_sys_id, capp_param_id, capp_is_required, capp_created_by)
		SELECT 42479, id, TRUE, 'migration' FROM mst_parameter WHERE param_code = 'MB_RATE_MKT' AND deleted_at IS NULL`)

	type row struct {
		val  sql.NullFloat64
		by   sql.NullString
		capp sql.NullString
	}
	get := func(sid int64) row {
		var r row
		require.NoError(t, db.QueryRowContext(ctx, `SELECT c.cpp_value_numeric, c.cpp_filled_by, a.capp_created_by
			FROM (SELECT id FROM mst_parameter WHERE param_code = 'MB_RATE_MKT' AND deleted_at IS NULL) p
			LEFT JOIN cost_product_parameter c ON c.cpp_param_id = p.id AND c.cpp_product_sys_id = $1
			LEFT JOIN cost_product_applicable_param a ON a.capp_param_id = p.id AND a.capp_product_sys_id = $1`, sid).
			Scan(&r.val, &r.by, &r.capp))
		return r
	}
	spinRate := func() (sql.NullFloat64, string) {
		var v sql.NullFloat64
		var by sql.NullString
		require.NoError(t, db.QueryRowContext(ctx, `SELECT mbs_cost_rate_mkt, updated_by FROM mst_mb_spin WHERE mbs_id = '`+spin+`'`).Scan(&v, &by))
		return v, by.String
	}
	assertFilled := func(sid int64) {
		r := get(sid)
		assert.InDelta(t, 25.5355, r.val.Float64, 1e-9, "sid %d", sid)
		assert.Equal(t, marker, r.by.String, "sid %d", sid)
		assert.Equal(t, marker, r.capp.String, "sid %d", sid)
	}
	assertUntouched := func(sid int64) {
		r := get(sid)
		assert.False(t, r.val.Valid, "sid %d value", sid)
		assert.False(t, r.capp.Valid, "sid %d capp", sid)
	}
	check := func() {
		v, by := spinRate()
		assert.InDelta(t, 25.5355, v.Float64, 1e-9)
		assert.Equal(t, marker, by)
		assertFilled(3335)
		assertFilled(3336)
		r := get(3343)
		assert.InDelta(t, 9.9, r.val.Float64, 1e-9, "existing value kept")
		assert.Equal(t, "migration", r.by.String)
		assert.False(t, r.capp.Valid, "product with a value is skipped entirely")
		assertUntouched(3344)
		assertUntouched(3367)
		assertUntouched(3408)
		assertUntouched(99622)
		r = get(42479)
		assert.Equal(t, "migration", r.by.String)
		assert.Equal(t, "migration", r.capp.String)
	}

	// Seed data (000418) also carries orion MBC0000286: the text-only pointer of 3335 is ambiguous -> skipped.
	require.NoError(t, m.UpTo(ctx, ver))
	assertUntouched(3335)
	require.NoError(t, m.DownTo(ctx, ver-1))
	mustExec(ctx, t, db, `UPDATE mst_mb_spin SET deleted_at = NOW() WHERE mbs_orion_item_code = 'MBC0000286' AND mbs_id <> '`+spin+`'`)

	require.NoError(t, m.UpTo(ctx, ver))
	check()

	// Idempotent re-run.
	_, err = db.ExecContext(ctx, string(up))
	require.NoError(t, err)
	check()
	q := `SELECT count(*) FROM cost_product_applicable_param WHERE capp_created_by = '` + marker + `'`
	assert.Equal(t, 2, count(ctx, t, db, q))

	// Down removes only marker rows.
	require.NoError(t, m.DownTo(ctx, ver-1))
	assert.Equal(t, 0, count(ctx, t, db, q))
	v, _ := spinRate()
	assert.False(t, v.Valid, "spin rate reset")
	assertUntouched(3335)
	r := get(3336)
	assert.False(t, r.val.Valid, "3336 back to empty")
	assert.InDelta(t, 9.9, get(3343).val.Float64, 1e-9)
	r = get(42479)
	assert.InDelta(t, 25.5355, r.val.Float64, 1e-9)
	assert.Equal(t, "migration", r.capp.String)
}
