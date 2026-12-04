// Integration test for the set-based cost-result bulk verify / approve.
// LOCAL PostgreSQL only, via internal/testutil/pgcontainer.
//
// Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costcalc"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/periodlock"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

func TestCostResultBulkTransitionIntegration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	raw := srv.CreateDatabase(t, "cost_result_bulk_it", "")
	mig, err := pgcontainer.NewMigrator(ctx, raw, "../../../migrations/postgres")
	require.NoError(t, err)
	require.NoError(t, mig.Up(ctx))
	repo := postgres.NewCostResultRepository(postgres.NewDBFromSQL(raw))

	// 3000 non-MB products (above the old 2000 cap) + 1 MB product; BLK-1 is
	// already VERIFIED. Rows exist for 202608 ACTUAL/FORECAST and 202609 ACTUAL.
	const n = 3000
	_, err = raw.ExecContext(ctx, `
		INSERT INTO cost_product_master (cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_created_by, cpm_updated_by)
		SELECT 'BLK-' || g, (SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code <> 'MB' ORDER BY cpt_type_id LIMIT 1),
		       'bulk ' || g, 't', 't'
		  FROM generate_series(1, $1) g
		UNION ALL
		SELECT 'BLK-MB', (SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code = 'MB'), 'bulk mb', 't', 't'`, n)
	require.NoError(t, err)
	_, err = raw.ExecContext(ctx, `
		INSERT INTO cost_route_head (crh_product_sys_id, crh_routing_status, crh_version, crh_created_by, crh_updated_by)
		SELECT cpm_product_sys_id, 'DRAFT', 1, 't', 't' FROM cost_product_master WHERE cpm_product_code LIKE 'BLK-%'`)
	require.NoError(t, err)
	insert := func(period, calcType string) {
		_, err := raw.ExecContext(ctx, `
			INSERT INTO cst_product_cost (cpc_product_sys_id, cpc_period, cpc_calculation_type, cpc_route_head_id,
			       cpc_cost_per_unit, cpc_status, cpc_calculated_by)
			SELECT pm.cpm_product_sys_id, $1, $2, rh.crh_head_id, 10, CASE WHEN pm.cpm_product_code = 'BLK-1' THEN 'VERIFIED' ELSE 'CALCULATED' END, 't'
			  FROM cost_product_master pm JOIN cost_route_head rh ON rh.crh_product_sys_id = pm.cpm_product_sys_id
			 WHERE pm.cpm_product_code LIKE 'BLK-%'`, period, calcType)
		require.NoError(t, err)
	}
	insert("202608", "ACTUAL")
	insert("202608", "FORECAST")
	insert("202609", "ACTUAL")

	count := func(q string, args ...any) int {
		var c int
		require.NoError(t, raw.QueryRowContext(ctx, q, args...).Scan(&c))
		return c
	}
	actual202608 := costcalc.ResultListFilter{Period: "202608", CalcType: costcalc.CalcTypeActual}

	// Verify all matching: 3000 CALCULATED ACTUAL rows - BLK-1 (already VERIFIED);
	// the MB row is skipped (counted, not a failure) and stays CALCULATED.
	out, err := repo.BulkTransitionByFilter(ctx, actual202608, "CALCULATED", "VERIFIED", "alice", 5)
	require.NoError(t, err)
	assert.Equal(t, n-1, out.OK)
	assert.Zero(t, out.Failed)
	assert.Empty(t, out.Failures)
	assert.Equal(t, 1, out.SkippedMB)
	assert.Equal(t, 1, count(`SELECT count(*) FROM cst_product_cost cpc JOIN cost_product_master pm ON pm.cpm_product_sys_id = cpc.cpc_product_sys_id
		 WHERE pm.cpm_product_code='BLK-MB' AND cpc.cpc_period='202608' AND cpc.cpc_calculation_type='ACTUAL' AND cpc.cpc_status='CALCULATED'`))
	assert.Equal(t, n, count(`SELECT count(*) FROM cst_product_cost WHERE cpc_period='202608' AND cpc_calculation_type='ACTUAL' AND cpc_status='VERIFIED'`))
	assert.Equal(t, n-1, count(`SELECT count(*) FROM cst_product_cost WHERE cpc_period='202608' AND cpc_calculation_type='ACTUAL' AND cpc_verified_by='alice'`))
	assert.Zero(t, count(`SELECT count(*) FROM cst_product_cost WHERE cpc_calculation_type='FORECAST' AND cpc_verified_by IS NOT NULL`), "FORECAST untouched")
	assert.Equal(t, n-1, count(`SELECT count(*) FROM cost_audit_log WHERE cal_entity_type='COST_RESULT' AND cal_user_id='alice' AND cal_after_data->>'event_type'='COST_RESULT_VERIFIED'`))

	// Approve all matching: every VERIFIED ACTUAL row (incl. BLK-1), stamps the approval trail.
	out, err = repo.BulkTransitionByFilter(ctx, actual202608, "VERIFIED", "APPROVED", "bob", 5)
	require.NoError(t, err)
	assert.Equal(t, n, out.OK)
	assert.Zero(t, out.Failed)
	assert.Equal(t, n, count(`SELECT count(*) FROM cst_product_cost WHERE cpc_period='202608' AND cpc_calculation_type='ACTUAL' AND cpc_status='APPROVED' AND cpc_approved_by='bob' AND cpc_approved_at IS NOT NULL`))
	assert.Equal(t, n, count(`SELECT count(*) FROM cost_audit_log WHERE cal_user_id='bob' AND cal_after_data->>'event_type'='COST_RESULT_APPROVED'`))

	// Search narrows the selection with ListResults' semantics.
	out, err = repo.BulkTransitionByFilter(ctx, costcalc.ResultListFilter{Period: "202609", CalcType: costcalc.CalcTypeActual, Search: "BLK-12"}, "CALCULATED", "VERIFIED", "carol", 5)
	require.NoError(t, err)
	assert.Equal(t, 111, out.OK, "ILIKE: BLK-12, BLK-120..129, BLK-1200..1299")

	// Locked ACTUAL period: nothing changes, every row reported, failures capped.
	l, err := periodlock.NewPeriodLock("202609", periodlock.CalcTypeActual, "alice", "close", time.Now())
	require.NoError(t, err)
	require.NoError(t, postgres.NewPeriodLockRepository(postgres.NewDBFromSQL(raw)).Lock(ctx, l))
	before := count(`SELECT count(*) FROM cst_product_cost WHERE cpc_period='202609' AND cpc_status='CALCULATED'`)
	out, err = repo.BulkTransitionByFilter(ctx, costcalc.ResultListFilter{Period: "202609", CalcType: costcalc.CalcTypeActual}, "CALCULATED", "VERIFIED", "carol", 5)
	require.NoError(t, err)
	assert.Zero(t, out.OK)
	assert.Equal(t, before-1, out.Failed, "locked non-MB rows")
	assert.Equal(t, 1, out.SkippedMB, "MB stays a skip even when locked")
	assert.Len(t, out.Failures, 5)
	assert.Equal(t, before, count(`SELECT count(*) FROM cst_product_cost WHERE cpc_period='202609' AND cpc_status='CALCULATED'`))
}
