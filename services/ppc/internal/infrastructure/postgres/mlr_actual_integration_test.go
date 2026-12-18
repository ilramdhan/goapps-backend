// Gated by INTEGRATION_TEST=true; requires a reachable, migrated ppc_db (see
// openPPCDB). Verifies PL006 end to end: a TXT production aggregate of a lot
// without a PPC work order is recorded in mlr_production_actual, reaches the plan
// item of its MLR entry (PLD-04 allocation), feeds plan-item / demand progress and
// the carry-forward debit, while a lot without MLR stays UNMATCHED and visible.
package postgres_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	etlapp "github.com/mutugading/goapps-backend/services/ppc/internal/application/etl"
	mlrmatchapp "github.com/mutugading/goapps-backend/services/ppc/internal/application/mlrmatch"
	"github.com/mutugading/goapps-backend/services/ppc/internal/domain/planitem"
	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/oracle"
	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/postgres"
)

// stubTxtProductionSource serves fixed Oracle rows to the real TXT ETL.
type stubTxtProductionSource struct{ rows []oracle.TxtProductionRow }

func (s stubTxtProductionSource) ListTxtProduction(_ context.Context, _ time.Time) ([]oracle.TxtProductionRow, error) {
	return s.rows, nil
}

type allocRow struct {
	status, reason string
	plan           *int64
	qty            *float64
}

func readAlloc(ctx context.Context, t *testing.T, db *postgres.DB, lotNo string) allocRow {
	t.Helper()
	var r allocRow
	var reason *string
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT alloc_status, alloc_reason, plan_item_id, mpa_qty_bobbin
		FROM v_mlr_actual_allocation WHERE mpa_lot_no = $1`, lotNo).Scan(&r.status, &reason, &r.plan, &r.qty))
	if reason != nil {
		r.reason = *reason
	}
	return r
}

func TestMlrActual_LotToPlanItem_Integration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	db := openPPCDB(t)
	ctx := context.Background()
	const product = int64(990_000_006)
	fx := seedMlrMatchFixture(ctx, t, db, product)

	tag := time.Now().UnixNano() % 1_000_000_000
	lotMlr := fmt.Sprintf("ITL%d", tag)
	lotOrphan := fmt.Sprintf("ITO%d", tag)
	date := time.Now().UTC().Truncate(24 * time.Hour)

	// The fixture's head MLR entry runs lot lotMlr on ITEST-MC; std weights 4 / 2 kg.
	_, err := db.ExecContext(ctx, `UPDATE mlr_entry_staging SET mes_lot_no = $2 WHERE mes_sys_id = $1`, fx.sysID, lotMlr)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO lot_master (lm_lot_no, lm_item_code, lm_shade_code, lm_std_weight_full, lm_std_weight_unfull, lm_created_by)
		VALUES ($1, 'ITEST-ITEM', 'NL', 4, 2, 'itest')`, lotMlr)
	require.NoError(t, err)
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = db.ExecContext(bg, `DELETE FROM mlr_production_actual WHERE mpa_lot_no IN ($1, $2)`, lotMlr, lotOrphan)
		_, _ = db.ExecContext(bg, `DELETE FROM lot_master WHERE lm_lot_no = $1`, lotMlr)
	})

	// Keep the shared watermark as it was: the ETL under test advances it.
	var prevWM *time.Time
	_ = db.QueryRowContext(ctx, `SELECT ewm_last_run FROM etl_watermark WHERE ewm_table_name = 'PPC_TXT_PRODUCTION'`).Scan(&prevWM)
	t.Cleanup(func() {
		bg := context.Background()
		if prevWM == nil {
			_, _ = db.ExecContext(bg, `DELETE FROM etl_watermark WHERE ewm_table_name = 'PPC_TXT_PRODUCTION'`)
			return
		}
		_, _ = db.ExecContext(bg, `UPDATE etl_watermark SET ewm_last_run = $1 WHERE ewm_table_name = 'PPC_TXT_PRODUCTION'`, *prevWM)
	})

	// Match first so the MLR entry is linked to the plan item (R1).
	svc := mlrmatchapp.NewService(postgres.NewMlrMatchRepository(db), fixedResolver{product: product})
	_, err = svc.Run(ctx)
	require.NoError(t, err)

	src := stubTxtProductionSource{rows: []oracle.TxtProductionRow{
		{LotNo: lotMlr, MachineNo: "ITEST-MC", Area: "TXT", TrnDate: date, TrnShift: "1", DoffNo: 1,
			TotalBobbins: 60, FullBobbins: 50, UnfullBobbins: 10, LastUpdated: time.Now()},
		{LotNo: lotMlr, MachineNo: "ITEST-MC", Area: "TXT", TrnDate: date, TrnShift: "2", DoffNo: 1,
			TotalBobbins: 25, FullBobbins: 25, LastUpdated: time.Now()},
		{LotNo: lotOrphan, MachineNo: "ITEST-MC", Area: "TXT", TrnDate: date, TrnShift: "1", DoffNo: 1,
			TotalBobbins: 5, FullBobbins: 5, LastUpdated: time.Now()},
	}}
	res, err := etlapp.NewTxtProductionETL(src, postgres.NewETLRepository(db), 0).Run(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, res.MlrRecorded)
	assert.Equal(t, 0, res.Upserted)

	// Lot with MLR -> plan item; shift 1 = 50*4 + 10*2 = 220 kg, shift 2 = 100 kg.
	var n int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM v_mlr_actual_allocation WHERE mpa_lot_no = $1 AND plan_item_id = $2`, lotMlr, fx.planID).Scan(&n))
	assert.Equal(t, 2, n)

	// Lot without MLR stays UNMATCHED (NO_MLR) and without kg (unknown lot).
	orphan := readAlloc(ctx, t, db, lotOrphan)
	assert.Equal(t, "UNMATCHED", orphan.status)
	assert.Equal(t, "NO_MLR", orphan.reason)
	assert.Nil(t, orphan.plan)
	assert.Nil(t, orphan.qty)

	progress := postgres.NewPlanProgressRepository(db)
	items, err := progress.ListPlanItemProgress(ctx, []int64{fx.planID})
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.InDelta(t, 320, items[0].QtyActual, 0.001)
	assert.InDelta(t, 680, items[0].QtyRemaining(), 0.001)
	assert.Equal(t, planitem.ProgressPartial, items[0].Status())
	assert.Equal(t, "ITEST-MC", items[0].RunningMachineNo)
	assert.Equal(t, lotMlr, items[0].RunningLotNo)

	demands, err := progress.ListDemandProgress(ctx, []int64{fx.demandID})
	require.NoError(t, err)
	require.Len(t, demands, 1)
	assert.InDelta(t, 320, demands[0].QtyActual, 0.001)
	assert.Equal(t, planitem.ProgressPartial, demands[0].Status())

	unalloc, err := progress.SummarizeUnallocated(ctx, date.Format("2006-01-02"), date.Format("2006-01-02"))
	require.NoError(t, err)
	var sawNoMlr bool
	for _, u := range unalloc {
		if u.Reason == "NO_MLR" && u.Rows >= 1 {
			sawNoMlr = true
		}
	}
	assert.True(t, sawNoMlr, "NO_MLR actual must be visible in the unallocated summary")

	// Carry-forward debits the MLR actual: 1000 - 320 left to carry.
	cov, err := postgres.NewPlanItemRepository(db).CarryCoverage(ctx, fx.planID, "2099-01")
	require.NoError(t, err)
	assert.InDelta(t, 320, cov.QtyProducedMlr, 0.001)

	// Re-running the ETL with the same rows is idempotent (upsert, no double count).
	_, err = etlapp.NewTxtProductionETL(src, postgres.NewETLRepository(db), 0).Run(ctx)
	require.NoError(t, err)
	items, err = progress.ListPlanItemProgress(ctx, []int64{fx.planID})
	require.NoError(t, err)
	assert.InDelta(t, 320, items[0].QtyActual, 0.001)

	// The actual follows the MLR link: once the entry leaves status 5 it is NO_MLR.
	_, err = db.ExecContext(ctx, `UPDATE mlr_entry_staging SET mes_status = '6' WHERE mes_sys_id = $1`, fx.sysID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM v_mlr_actual_allocation
		WHERE mpa_lot_no = $1 AND alloc_status = 'UNMATCHED' AND alloc_reason = 'NO_MLR'`, lotMlr).Scan(&n))
	assert.Equal(t, 2, n)
}
