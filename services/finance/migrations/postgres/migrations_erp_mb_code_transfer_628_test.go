// Migration round-trip test for 000628 (move CMB ERP code to MB head product, reactivate demanded heads).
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

func TestErpMbCodeTransfer628Migration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	const ver uint64 = 628
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "erp_mb_code_transfer_628_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), ver)
	require.NoError(t, m.UpTo(ctx, ver-1))

	// Pairs (head product / holder): 1: 9281/9282 valid; 2: 9283/9284 holder has cost; 3: 9285/9286 holder has a head;
	// 4: 9287/(9288,9289) two holders; 5: 9290(has code)/9291; 9: 9296/9297 holder has a spin of a different head.
	// Holder 9282 has old-period APPROVED cost + a spin of the same head (moved, stays active); 9284 has a 202608 cost. Part B: 9292 (case 6), 9293 (7, other active head 9294), 9295 (8).
	mustExec(ctx, t, db, `INSERT INTO cost_product_master (cpm_product_sys_id, cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_erp_item_code, cpm_erp_linked_at, cpm_erp_linked_by, cpm_is_active, cpm_created_by, cpm_updated_by)
		SELECT v.sid, 'T628-' || v.sid, (SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code = 'POY'), 't628', v.code,
		       CASE WHEN v.code IS NULL THEN NULL ELSE TIMESTAMPTZ '2026-01-01 00:00:00+00' END,
		       CASE WHEN v.code IS NULL THEN NULL ELSE 'orig' END, TRUE, 't628', 't628'
		FROM (VALUES
		  (9281, CAST(NULL AS VARCHAR)), (9282, 'CMB0000901'),
		  (9283, NULL), (9284, 'CMB0000902'),
		  (9285, NULL), (9286, 'CMB0000903'),
		  (9287, NULL), (9288, 'CMB0000904'), (9289, 'CMB0000904'),
		  (9290, 'X5'), (9291, 'CMB0000905'),
		  (9292, 'CMB0000735'), (9293, 'CMB0000738'), (9294, NULL), (9295, 'CMB0000999'),
		  (9296, NULL), (9297, 'CMB0000906')
		) v(sid, code)`)
	mustExec(ctx, t, db, `INSERT INTO cost_route_head (crh_product_sys_id, crh_created_by) VALUES (9282, 't628'), (9284, 't628')`)
	mustExec(ctx, t, db, `INSERT INTO cst_product_cost (cpc_product_sys_id, cpc_period, cpc_calculation_type, cpc_route_head_id, cpc_cost_per_unit, cpc_status, cpc_calculated_by)
		SELECT v.sid, v.period, 'ACTUAL', h.crh_head_id, 1, 'APPROVED', 't628'
		FROM (VALUES (9282, '202607'), (9284, '202608')) v(sid, period)
		JOIN cost_route_head h ON h.crh_product_sys_id = v.sid`)
	mustExec(ctx, t, db, `INSERT INTO mst_mb_head (mbh_mb_costing, mbh_orion_item_code, mbh_is_active, mbh_cost_product_id, mbh_entry_status, created_by)
		VALUES ('T628-1', 'CMB0000901', TRUE, 9281, 'VALIDATED', 't628'),
		       ('T628-2', 'CMB0000902', TRUE, 9283, 'VALIDATED', 't628'),
		       ('T628-3', 'CMB0000903', TRUE, 9285, 'VALIDATED', 't628'),
		       ('T628-3o', 'OTHER0003', FALSE, 9286, 'DRAFT', 't628'),
		       ('T628-4', 'CMB0000904', TRUE, 9287, 'VALIDATED', 't628'),
		       ('T628-5', 'CMB0000905', TRUE, 9290, 'VALIDATED', 't628'),
		       ('T628-6', 'CMB0000735', FALSE, 9292, 'VALIDATED', 't628'),
		       ('T628-7', 'CMB0000738', FALSE, 9293, 'VALIDATED', 't628'),
		       ('T628-7a', 'CMB0000738', TRUE, 9294, 'VALIDATED', 't628'),
		       ('T628-8', 'CMB0000999', FALSE, 9295, 'VALIDATED', 't628'),
		       ('T628-9', 'CMB0000906', TRUE, 9296, 'VALIDATED', 't628')`)
	mustExec(ctx, t, db, `INSERT INTO mst_mb_spin (mbs_mbh_id, mbs_mgt_name, mbs_cost_product_id, created_by)
		SELECT h.mbh_id, 'T628-spin', v.pid, 't628'
		FROM (VALUES ('T628-1', 9282), ('T628-5', 9297)) v(costing, pid)
		JOIN mst_mb_head h ON h.mbh_mb_costing = v.costing`)

	type row struct {
		code, by *string
		active   bool
	}
	get := func(sid int) (r row) {
		require.NoError(t, db.QueryRowContext(ctx, `SELECT cpm_erp_item_code, cpm_erp_linked_by, cpm_is_active FROM cost_product_master WHERE cpm_product_sys_id=$1`, sid).
			Scan(&r.code, &r.by, &r.active))
		return r
	}
	str := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}
	headActive := func(costing string) (a bool) {
		require.NoError(t, db.QueryRowContext(ctx, `SELECT mbh_is_active FROM mst_mb_head WHERE mbh_mb_costing=$1`, costing).Scan(&a))
		return a
	}
	bakCount := func() int {
		return count(ctx, t, db, `SELECT count(*) FROM information_schema.tables WHERE table_name IN ('bak_000628_cost_product_master','bak_000628_mst_mb_head')`)
	}
	assertAfterUp := func() {
		// (1) moved
		assert.Equal(t, "CMB0000901", str(get(9281).code))
		assert.True(t, get(9281).active)
		h := get(9282)
		assert.Nil(t, h.code)
		assert.Nil(t, h.by)
		assert.True(t, h.active, "holder keeps its history and stays active")
		// (9) holder spin belongs to another head -> untouched
		assert.Equal(t, "<nil>", str(get(9296).code))
		assert.Equal(t, "CMB0000906", str(get(9297).code))
		// (2)-(5) untouched
		assert.Equal(t, "<nil>", str(get(9283).code))
		assert.Equal(t, "CMB0000902", str(get(9284).code))
		assert.Equal(t, "<nil>", str(get(9285).code))
		assert.Equal(t, "CMB0000903", str(get(9286).code))
		assert.Equal(t, "<nil>", str(get(9287).code))
		assert.Equal(t, "CMB0000904", str(get(9288).code))
		assert.Equal(t, "CMB0000904", str(get(9289).code))
		assert.Equal(t, "X5", str(get(9290).code))
		assert.Equal(t, "CMB0000905", str(get(9291).code))
		for _, sid := range []int{9284, 9286, 9288, 9289, 9291, 9297} {
			assert.True(t, get(sid).active, "product %d", sid)
		}
		// part B
		assert.True(t, headActive("T628-6"))
		assert.False(t, headActive("T628-7"))
		assert.False(t, headActive("T628-8"))
	}

	require.NoError(t, m.UpTo(ctx, ver))
	assertAfterUp()
	assert.Equal(t, 2, count(ctx, t, db, `SELECT count(*) FROM bak_000628_cost_product_master`))
	assert.Equal(t, 1, count(ctx, t, db, `SELECT count(*) FROM bak_000628_mst_mb_head`))

	// Idempotent: re-running the up script changes nothing.
	sqlUp, err := os.ReadFile(migDir + "/000628_erp_mb_code_transfer_reactivate.up.sql")
	require.NoError(t, err)
	mustExec(ctx, t, db, string(sqlUp))
	assertAfterUp()
	assert.Equal(t, 2, count(ctx, t, db, `SELECT count(*) FROM bak_000628_cost_product_master`))
	assert.Equal(t, 1, count(ctx, t, db, `SELECT count(*) FROM bak_000628_mst_mb_head`))

	require.NoError(t, m.DownTo(ctx, ver-1))
	assert.Nil(t, get(9281).code)
	assert.Nil(t, get(9281).by)
	h := get(9282)
	assert.Equal(t, "CMB0000901", str(h.code))
	assert.Equal(t, "orig", str(h.by))
	assert.True(t, h.active)
	assert.False(t, headActive("T628-6"))
	assert.Equal(t, 0, bakCount())
}
