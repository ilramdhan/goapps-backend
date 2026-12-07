// Migration round-trip test for 000629 (route RM for RMP PTY fed by POY 250/48 SD/BSD).
// Local PostgreSQL only, via internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

func TestRouteRmRmp629Migration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	const ver uint64 = 629
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "route_rm_rmp_629_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), ver)
	require.NoError(t, m.UpTo(ctx, ver-1))

	// 8807: target (SD). 28776: target (BSD). 8792: already has an RM (must stay 1 row).
	// 8794: shade differs (guard). 8798: two route levels (guard).
	mustExec(ctx, t, db, `INSERT INTO cst_rm_group_head (group_code, group_name, created_by) VALUES
		('202209640', 'POY 250/48 SD', 't629'), ('202209639', 'POY 250/48 BSD', 't629'), ('T629OTHER', 'OTHER', 't629')
		ON CONFLICT DO NOTHING`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_master
		(cpm_product_sys_id, cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_erp_item_code, cpm_shade_code, cpm_is_active, cpm_created_by, cpm_updated_by)
		SELECT v.sid, 'T629-' || v.sid, (SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code = 'PTY'), 't629', v.code, v.shade, TRUE, 't629', 't629'
		FROM (VALUES
		  (8807, 'PTY0000133', 'NL RMP'), (28776, 'PTY0000083', 'Z114RMP'), (8792, 'PTY0000120', 'NL RMP'),
		  (8794, 'PTY0000121', 'NL'), (8798, 'PTY0000125', 'NL RMP')
		) v(sid, code, shade)`)
	mustExec(ctx, t, db, `INSERT INTO cost_route_head (crh_product_sys_id, crh_created_by)
		SELECT sid, 't629' FROM unnest(ARRAY[8807, 28776, 8792, 8794, 8798]) sid`)
	mustExec(ctx, t, db, `INSERT INTO cost_route_seq (crs_head_id, crs_product_sys_id, crs_route_level, crs_route_seq, crs_created_by)
		SELECT h.crh_head_id, h.crh_product_sys_id, 1, 1, 't629' FROM cost_route_head h
		WHERE h.crh_product_sys_id IN (8807, 28776, 8792, 8794, 8798)`)
	mustExec(ctx, t, db, `INSERT INTO cost_route_seq (crs_head_id, crs_product_sys_id, crs_route_level, crs_route_seq, crs_created_by)
		SELECT h.crh_head_id, 8807, 2, 1, 't629' FROM cost_route_head h WHERE h.crh_product_sys_id = 8798`)
	mustExec(ctx, t, db, `INSERT INTO cost_route_rm (crm_seq_id, crm_parent_product_sys_id, crm_rm_type, crm_rm_group_code, crm_route_rm_ratio, crm_created_by)
		SELECT s.crs_seq_id, 8792, 'GROUP', 'T629OTHER', 1, 't629' FROM cost_route_seq s WHERE s.crs_product_sys_id = 8792`)

	rm := func(pid int) int {
		return count(ctx, t, db, fmt.Sprintf(`SELECT count(*) FROM cost_route_rm WHERE crm_parent_product_sys_id = %d`, pid))
	}
	grp := func(pid int) (g string) {
		require.NoError(t, db.QueryRowContext(ctx, `SELECT crm_rm_group_code FROM cost_route_rm WHERE crm_parent_product_sys_id = $1`, pid).Scan(&g))
		return g
	}
	assertAfterUp := func() {
		assert.Equal(t, "202209640", grp(8807))
		assert.Equal(t, "202209639", grp(28776))
		assert.Equal(t, "T629OTHER", grp(8792), "existing RM untouched")
		assert.Equal(t, 1, rm(8792))
		assert.Equal(t, 0, rm(8794), "shade guard")
		assert.Equal(t, 0, rm(8798), "multi-level guard")
	}

	require.NoError(t, m.UpTo(ctx, ver))
	assertAfterUp()

	sqlUp, err := os.ReadFile(migDir + "/000629_route_rm_rmp_poy25048.up.sql")
	require.NoError(t, err)
	mustExec(ctx, t, db, string(sqlUp))
	assertAfterUp()

	require.NoError(t, m.DownTo(ctx, ver-1))
	assert.Equal(t, 0, rm(8807))
	assert.Equal(t, 0, rm(28776))
	assert.Equal(t, 1, rm(8792))
}
