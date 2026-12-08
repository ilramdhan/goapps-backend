// Migration round-trip test for 000630 (legacy RM group on the route of zero-RM products).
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

func TestRouteRmLegacyGroup630Migration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	const ver uint64 = 630
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "route_rm_legacy_group_630_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), ver)
	require.NoError(t, m.UpTo(ctx, ver-1))

	// 28154 FDY target (group 202506870). 8809 target but its group is inactive (deactivated duplicate)
	// -> blocked. 9030 wrong Left No (guard). 9034 already has an RM (untouched).
	mustExec(ctx, t, db, `INSERT INTO cst_rm_group_head (group_code, group_name, created_by) VALUES
		('202506870', 'FDY 150/36/RND/SD', 't630'), ('202209640', 'POY 250/48 SD', 't630'),
		('202210646', '500/96 SD', 't630'), ('T630OTHER', 'OTHER', 't630')
		ON CONFLICT DO NOTHING`)
	mustExec(ctx, t, db, `INSERT INTO cst_rm_group_detail (group_head_id, item_code, grade_code, created_by)
		SELECT g.group_head_id, v.item, 'NL', 't630' FROM (VALUES
		  ('202506870', 'FDY0000020'), ('202209640', 'RMP0000027')
		) v(grp, item) JOIN cst_rm_group_head g ON g.group_code = v.grp`)
	mustExec(ctx, t, db, `UPDATE cst_rm_group_head SET is_active = FALSE WHERE group_code = '202209640'`)
	mustExec(ctx, t, db, `INSERT INTO cost_product_master
		(cpm_product_sys_id, cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_erp_item_code, cpm_shade_code, cpm_flex_02, cpm_is_active, cpm_created_by, cpm_updated_by)
		SELECT v.sid, 'T630-' || v.sid, (SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code = 'PTY'), 't630', v.code, v.shade, v.flex, TRUE, 't630', 't630'
		FROM (VALUES
		  (28154, 'TRIAL-30062501', 'NL', '10752'), (8809, 'PTY0000134', 'NL RMP', '11682'),
		  (9030, 'PTY0000263', 'NL RMP', '99999'), (9034, 'PTY0000266', 'NL RMP', '12119')
		) v(sid, code, shade, flex)`)
	mustExec(ctx, t, db, `INSERT INTO cost_route_head (crh_product_sys_id, crh_created_by)
		SELECT sid, 't630' FROM unnest(ARRAY[28154, 8809, 9030, 9034]) sid`)
	mustExec(ctx, t, db, `INSERT INTO cost_route_seq (crs_head_id, crs_product_sys_id, crs_route_level, crs_route_seq, crs_created_by)
		SELECT h.crh_head_id, h.crh_product_sys_id, 1, 1, 't630' FROM cost_route_head h
		WHERE h.crh_product_sys_id IN (28154, 8809, 9030, 9034)`)
	mustExec(ctx, t, db, `INSERT INTO cost_route_rm (crm_seq_id, crm_parent_product_sys_id, crm_rm_type, crm_rm_group_code, crm_route_rm_ratio, crm_created_by)
		SELECT s.crs_seq_id, 9034, 'GROUP', 'T630OTHER', 1, 't630' FROM cost_route_seq s WHERE s.crs_product_sys_id = 9034`)

	rm := func(pid int) int {
		return count(ctx, t, db, fmt.Sprintf(`SELECT count(*) FROM cost_route_rm WHERE crm_parent_product_sys_id = %d`, pid))
	}
	assertAfterUp := func() {
		var g string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT crm_rm_group_code FROM cost_route_rm WHERE crm_parent_product_sys_id = 28154`).Scan(&g))
		assert.Equal(t, "202506870", g)
		assert.Equal(t, 1, rm(28154))
		assert.Equal(t, 0, rm(8809), "inactive group")
		assert.Equal(t, 0, rm(9030), "Left No guard")
		assert.Equal(t, 1, rm(9034), "existing RM untouched")
	}

	require.NoError(t, m.UpTo(ctx, ver))
	assertAfterUp()

	sqlUp, err := os.ReadFile(migDir + "/000630_route_rm_legacy_group_rm0.up.sql")
	require.NoError(t, err)
	mustExec(ctx, t, db, string(sqlUp))
	assertAfterUp()

	require.NoError(t, m.DownTo(ctx, ver-1))
	assert.Equal(t, 0, rm(28154))
	assert.Equal(t, 1, rm(9034))
}
