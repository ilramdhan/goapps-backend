// Gated by INTEGRATION_TEST=true; requires a reachable, migrated ppc_db (see
// openPPCDB). Verifies PL005 end to end on the real database: R1 links an MLR
// entry to the plan item of its SO demand, a PINNED link survives a matcher
// pass, an entry leaving status 5 is cleared unless pinned, and unpin lets the
// matcher take over again.
package postgres_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mlrmatchapp "github.com/mutugading/goapps-backend/services/ppc/internal/application/mlrmatch"
	demanddomain "github.com/mutugading/goapps-backend/services/ppc/internal/domain/demand"
	mlrdomain "github.com/mutugading/goapps-backend/services/ppc/internal/domain/mlrmatch"
	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/postgres"
)

// fixedResolver resolves every pair to one product (the finance call is not
// under test here).
type fixedResolver struct{ product int64 }

func (f fixedResolver) ResolveByErpCode(_ context.Context, pairs []demanddomain.StagingPair) ([]demanddomain.ProductResolution, error) {
	out := make([]demanddomain.ProductResolution, 0, len(pairs))
	for _, p := range pairs {
		id := f.product
		out = append(out, demanddomain.ProductResolution{Pair: p, MatchCount: 1, CpmProductSysID: &id})
	}
	return out, nil
}

type mlrMatchFixture struct {
	sysID, contSysID string
	demandID, planID int64
	altPlanID        int64
}

func seedMlrMatchFixture(ctx context.Context, t *testing.T, db *postgres.DB, product int64) mlrMatchFixture {
	t.Helper()
	tag := time.Now().UnixNano() % 1_000_000_000
	fx := mlrMatchFixture{sysID: fmt.Sprintf("ITM%d", tag), contSysID: fmt.Sprintf("ITC%d", tag)}
	so := fmt.Sprintf("ITEST-SO-%d", tag)
	date := time.Now().UTC().Truncate(24 * time.Hour)
	month := date.Format("2006-01")

	require.NoError(t, db.QueryRowContext(ctx, `
		INSERT INTO production_demand (pd_type, pd_source, pd_cpm_product_sys_id, pd_qty_original, pd_qty_remaining,
			pd_deadline, pd_contract_no, pd_status, pd_month, pd_created_by)
		VALUES ('CONTRACT', 'MANUAL', $1, 1000, 1000, $2::DATE + 20, $3, 'CONFIRMED', $4, 1) RETURNING pd_id`,
		product, date, so, month).Scan(&fx.demandID))
	insertPlan := `
		INSERT INTO production_plan_item (ppi_cpm_product_sys_id, ppi_type, ppi_demand_id, ppi_qty_target, ppi_deadline,
			ppi_status, ppi_machine_group_id, ppi_month, ppi_created_by, ppi_planned_start_date, ppi_planned_duration_days)
		VALUES ($1, 'FG_DELIVERY', $2, 1000, $3::DATE + 20, 'CONFIRMED', 1, $4, 1, $3::DATE - 1, 5) RETURNING ppi_id`
	require.NoError(t, db.QueryRowContext(ctx, insertPlan, product, fx.demandID, date, month).Scan(&fx.planID))

	insertMlr := `
		INSERT INTO mlr_entry_staging (mes_sys_id, mes_trans_no, mes_area, mes_date, mes_machine_no, mes_so_no,
			mes_item_code, mes_shade_code, mes_status, mes_sys_id_ref, mes_source_updated_at)
		VALUES ($1, 'MLR-ITEST', 'TXT', $2, 'ITEST-MC', $3, 'ITEST-ITEM', 'NL', '5', $4, NOW())`
	_, err := db.ExecContext(ctx, insertMlr, fx.sysID, date, so, nil)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, insertMlr, fx.contSysID, date, so, fx.sysID)
	require.NoError(t, err)

	t.Cleanup(func() {
		bg := context.Background()
		_, _ = db.ExecContext(bg, `DELETE FROM mlr_entry_staging WHERE mes_sys_id IN ($1, $2)`, fx.sysID, fx.contSysID)
		_, _ = db.ExecContext(bg, `DELETE FROM production_plan_item WHERE ppi_demand_id = $1`, fx.demandID)
		_, _ = db.ExecContext(bg, `DELETE FROM production_demand WHERE pd_id = $1`, fx.demandID)
	})
	return fx
}

type mlrRow struct {
	status, rule string
	plan         *int64
}

func readMlrMatch(ctx context.Context, t *testing.T, db *postgres.DB, sysID string) mlrRow {
	t.Helper()
	var r mlrRow
	var status, rule *string
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT mes_match_status, mes_match_rule, mes_plan_item_id FROM mlr_entry_staging WHERE mes_sys_id = $1`,
		sysID).Scan(&status, &rule, &r.plan))
	if status != nil {
		r.status = *status
	}
	if rule != nil {
		r.rule = *rule
	}
	return r
}

func TestMlrMatch_EndToEnd_Integration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	db := openPPCDB(t)
	ctx := context.Background()
	const product = int64(990_000_001)
	fx := seedMlrMatchFixture(ctx, t, db, product)

	repo := postgres.NewMlrMatchRepository(db)
	svc := mlrmatchapp.NewService(repo, fixedResolver{product: product})

	// R1 on the head entry; the continuation also hits R1 (same SO + product).
	_, err := svc.Run(ctx)
	require.NoError(t, err)
	head := readMlrMatch(ctx, t, db, fx.sysID)
	assert.Equal(t, "MATCHED", head.status)
	assert.Equal(t, "R1", head.rule)
	require.NotNil(t, head.plan)
	assert.Equal(t, fx.planID, *head.plan)

	// A second plan for the same demand makes R1 ambiguous...
	require.NoError(t, db.QueryRowContext(ctx, `
		INSERT INTO production_plan_item (ppi_cpm_product_sys_id, ppi_type, ppi_demand_id, ppi_qty_target, ppi_deadline,
			ppi_status, ppi_machine_group_id, ppi_month, ppi_created_by, ppi_planned_start_date, ppi_planned_duration_days)
		SELECT ppi_cpm_product_sys_id, ppi_type, ppi_demand_id, ppi_qty_target, ppi_deadline, ppi_status,
		       ppi_machine_group_id, ppi_month, ppi_created_by, ppi_planned_start_date, ppi_planned_duration_days
		FROM production_plan_item WHERE ppi_id = $1 RETURNING ppi_id`, fx.planID).Scan(&fx.altPlanID))

	// ...but a PINNED head keeps its link, and the continuation follows it (R2).
	require.NoError(t, svc.Pin(ctx, fx.sysID, fx.altPlanID, 7))
	_, err = svc.Run(ctx)
	require.NoError(t, err)
	head = readMlrMatch(ctx, t, db, fx.sysID)
	assert.Equal(t, "PINNED", head.status)
	assert.Equal(t, fx.altPlanID, *head.plan)
	cont := readMlrMatch(ctx, t, db, fx.contSysID)
	assert.Equal(t, "MATCHED", cont.status)
	assert.Equal(t, "R2", cont.rule)
	assert.Equal(t, fx.altPlanID, *cont.plan)

	// Status 5 -> 6: the continuation is cleared, the pinned head is kept.
	_, err = db.ExecContext(ctx, `UPDATE mlr_entry_staging SET mes_status = '6' WHERE mes_sys_id IN ($1, $2)`,
		fx.sysID, fx.contSysID)
	require.NoError(t, err)
	_, err = svc.Run(ctx)
	require.NoError(t, err)
	assert.Equal(t, "PINNED", readMlrMatch(ctx, t, db, fx.sysID).status)
	cleared := readMlrMatch(ctx, t, db, fx.contSysID)
	assert.Empty(t, cleared.status)
	assert.Nil(t, cleared.plan)

	// Back to 5 and unpin: the matcher decides again, now AMBIGUOUS (two plans).
	_, err = db.ExecContext(ctx, `UPDATE mlr_entry_staging SET mes_status = '5' WHERE mes_sys_id = $1`, fx.sysID)
	require.NoError(t, err)
	require.NoError(t, svc.Unpin(ctx, fx.sysID))
	head = readMlrMatch(ctx, t, db, fx.sysID)
	assert.Equal(t, "AMBIGUOUS", head.status)
	assert.Nil(t, head.plan)

	// PL008 list: filters, status counts and the joined plan item.
	pinID := fx.sysID
	require.NoError(t, svc.Pin(ctx, pinID, fx.planID, 7))
	list, err := svc.List(ctx, mlrdomain.ListFilter{Page: 1, PageSize: 20, Search: "ITEST-ITEM", MatchStatus: "PINNED"})
	require.NoError(t, err)
	require.Equal(t, int64(1), list.TotalItems)
	assert.Equal(t, pinID, list.Items[0].SysID)
	assert.Equal(t, "FG_DELIVERY", list.Items[0].PlanItemType)
	assert.Equal(t, int64(7), list.Items[0].PinnedBy)
	assert.GreaterOrEqual(t, list.Counts.Pinned, int64(1))
	all, err := svc.List(ctx, mlrdomain.ListFilter{Page: 1, PageSize: 20, Search: "ITEST-ITEM", PlanItemID: &fx.planID})
	require.NoError(t, err)
	assert.Equal(t, int64(1), all.TotalItems)
	got, err := svc.Get(ctx, fx.contSysID)
	require.NoError(t, err)
	assert.Equal(t, fx.contSysID, got.SysID)
	_, err = svc.Get(ctx, "NO-SUCH-ENTRY")
	assert.ErrorIs(t, err, postgres.ErrMlrEntryNotFound)
	require.NoError(t, svc.Unpin(ctx, pinID))

	assert.ErrorIs(t, svc.Pin(ctx, fx.sysID, 999_999_999, 7), postgres.ErrMlrPlanItemNotFound)
	assert.ErrorIs(t, svc.Pin(ctx, "NO-SUCH-ENTRY", fx.planID, 7), postgres.ErrMlrEntryNotFound)
}
