// Migration round-trip test for 20261214040003 (deactivate unreferenced live spins of inactive MB recipes).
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

func TestOrphanLiveSpinsMigration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	const ver uint64 = 20261214040003
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "orphan_live_spins_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), ver)
	prev := uint64(0)
	for _, mg := range m.Migrations() {
		if mg.Version < ver && mg.Version > prev {
			prev = mg.Version
		}
	}
	require.NoError(t, m.UpTo(ctx, prev))

	// Heads: TOR-OFF inactive, TOR-ON active. Spins (by mgt name):
	//   free    = live spin of inactive head, unreferenced          -> deactivated
	//   ptr     = live, referenced by pointer                        -> kept
	//   txt     = live, referenced by ORION text                     -> kept
	//   noorion = live, no ORION code, referenced by its id text     -> kept
	//   sup     = superseded (already inactive identity), inactive head -> untouched
	//   on      = live spin of ACTIVE head, unreferenced             -> untouched
	mustExec(ctx, t, db, `INSERT INTO mst_mb_head (mbh_mb_costing, mbh_is_active, mbh_entry_status, created_by)
		VALUES ('TOR-OFF', FALSE, 'VALIDATED', 'tor'), ('TOR-ON', TRUE, 'VALIDATED', 'tor')`)
	mustExec(ctx, t, db, `INSERT INTO mst_mb_spin (mbs_mbh_id, mbs_mgt_name, mbs_orion_item_code, mbs_is_active, created_by, updated_by)
		SELECT h.mbh_id, v.name, v.orion, TRUE, 'tor', 'orig'
		FROM (VALUES ('TOR-OFF','free','TORX1'), ('TOR-OFF','ptr','TORX2'), ('TOR-OFF','txt','TORX3'),
		             ('TOR-OFF','noorion',CAST(NULL AS VARCHAR)), ('TOR-OFF','sup','TORX5'), ('TOR-ON','on','TORX6')) v(costing, name, orion)
		JOIN mst_mb_head h ON h.mbh_mb_costing = v.costing`)
	mustExec(ctx, t, db, `UPDATE mst_mb_spin SET mbs_superseded_by_spin_id = (SELECT mbs_id FROM mst_mb_spin WHERE mbs_mgt_name = 'on')
		WHERE mbs_mgt_name = 'sup'`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_master (cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_created_by, cpm_updated_by)
		SELECT v.code, (SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code = 'POY'), 'tor', 'tor', 'tor'
		FROM (VALUES ('TOR-P1'), ('TOR-P2'), ('TOR-P3')) v(code)`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_text, cpp_value_mb_spin_id, cpp_filled_by, cpp_created_by)
		SELECT (SELECT cpm_product_sys_id FROM cost_product_master WHERE cpm_product_code = v.code),
		       (SELECT id FROM mst_parameter WHERE param_code = 'MB_SP_CODE' AND deleted_at IS NULL), v.txt, v.ptr, 'MANUAL', 'tor'
		FROM (VALUES
		  ('TOR-P1', 'anything', (SELECT mbs_id FROM mst_mb_spin WHERE mbs_mgt_name = 'ptr')),
		  ('TOR-P2', ' torx3 ', CAST(NULL AS UUID)),
		  ('TOR-P3', (SELECT CAST(mbs_id AS TEXT) FROM mst_mb_spin WHERE mbs_mgt_name = 'noorion'), CAST(NULL AS UUID))
		) v(code, txt, ptr)`)

	active := func(name string) (a bool) {
		require.NoError(t, db.QueryRowContext(ctx, `SELECT mbs_is_active FROM mst_mb_spin WHERE mbs_mgt_name = $1`, name).Scan(&a))
		return a
	}
	assertAfterUp := func() {
		assert.False(t, active("free"), "unreferenced orphan deactivated")
		for _, n := range []string{"ptr", "txt", "noorion", "sup", "on"} {
			assert.True(t, active(n), "spin %s untouched", n)
		}
		// Seeded MB data may hold its own orphans; only the fixtures are asserted.
		assert.Equal(t, 1, count(ctx, t, db, `SELECT count(*) FROM bak_20261214040003_mst_mb_spin b
			JOIN mst_mb_spin s ON s.mbs_id = b.mbs_id WHERE s.created_by = 'tor'`))
		assert.Equal(t, 1, count(ctx, t, db, `SELECT count(*) FROM mst_mb_head WHERE mbh_mb_costing = 'TOR-ON' AND mbh_is_active`), "heads untouched")
	}

	require.NoError(t, m.UpTo(ctx, ver))
	assertAfterUp()

	// Idempotent.
	sqlUp, err := os.ReadFile(migDir + "/20261214040003_deactivate_orphan_live_mb_spins.up.sql")
	require.NoError(t, err)
	mustExec(ctx, t, db, string(sqlUp))
	assertAfterUp()

	require.NoError(t, m.DownTo(ctx, prev))
	assert.True(t, active("free"), "down restores")
	var by string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT updated_by FROM mst_mb_spin WHERE mbs_mgt_name = 'free'`).Scan(&by))
	assert.Equal(t, "orig", by)
	assert.Equal(t, 0, count(ctx, t, db, `SELECT count(*) FROM information_schema.tables WHERE table_name = 'bak_20261214040003_mst_mb_spin'`))
}
