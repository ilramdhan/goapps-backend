// Gated by INTEGRATION_TEST=true; requires a reachable, migrated ppc_db (see
// openPPCDB). Verifies PL010 end to end: an SPG aggregate of a lot without a PPC
// work order is recorded in mlr_spg_actual per MLR sub-line (doffing position ->
// spg_position_mlr_line), reaches the plan item of its MLR entry with the
// transferred kg (PLD-05), and feeds progress / carry-forward / the unallocated
// summary; an unmapped position stays visible as NO_POSITION_MAP.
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
	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/oracle"
	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/postgres"
)

// stubSpgProductionSource serves fixed Oracle rows to the real SPG ETL.
type stubSpgProductionSource struct{ rows []oracle.SpgProductionRow }

func (s stubSpgProductionSource) ListSpgProduction(_ context.Context, _ time.Time) ([]oracle.SpgProductionRow, error) {
	return s.rows, nil
}

func TestMlrSpgActual_PositionToPlanItem_Integration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	db := openPPCDB(t)
	ctx := context.Background()
	const product = int64(990_000_010)
	fx := seedMlrMatchFixture(ctx, t, db, product)

	tag := time.Now().UnixNano() % 1_000_000_000
	lot := fmt.Sprintf("ITS%d", tag)
	date := time.Now().UTC().Truncate(24 * time.Hour)

	// Match first (R1 on the TXT fixture links the entry to the plan item); the matcher
	// is not under test here. Then the entry becomes an SPG MLR on sub-line A1.1
	// (positions 101-106) running the lot; the allocation keeps the match.
	svc := mlrmatchapp.NewService(postgres.NewMlrMatchRepository(db), fixedResolver{product: product})
	_, err := svc.Run(ctx)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		UPDATE mlr_entry_staging SET mes_lot_no = $2, mes_machine_no = 'A1.1', mes_area = 'SPG'
		WHERE mes_sys_id = $1`, fx.sysID, lot)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM mlr_spg_actual WHERE msa_lot_no = $1`, lot)
	})

	// Keep the shared watermark as it was: the ETL under test advances it.
	var prevWM *time.Time
	_ = db.QueryRowContext(ctx, `SELECT ewm_last_run FROM etl_watermark WHERE ewm_table_name = 'PPC_SPG_PRODUCTION'`).Scan(&prevWM)
	t.Cleanup(func() {
		bg := context.Background()
		if prevWM == nil {
			_, _ = db.ExecContext(bg, `DELETE FROM etl_watermark WHERE ewm_table_name = 'PPC_SPG_PRODUCTION'`)
			return
		}
		_, _ = db.ExecContext(bg, `UPDATE etl_watermark SET ewm_last_run = $1 WHERE ewm_table_name = 'PPC_SPG_PRODUCTION'`, *prevWM)
	})

	// Positions 101 + 102 -> A1.1 (matched MLR); 107 -> A1.2 (no MLR for the lot);
	// 199 has no map. A1.1 also has CHANGEOVER/WASTE_RM doffs (pos 103: 4 bob, pos 104: 5 bob)
	// that must not move progress (PLD-06): NORMAL kg = 8*5 + 6*5 = 70, transferred (all
	// categories) = 70 + 4*5 + 5*5 = 115, doffed = 10*5 + 6*5 + 20 + 25 = 125.
	row := func(pos, gross, transferred int) oracle.SpgProductionRow {
		return oracle.SpgProductionRow{LotNo: lot, MachineLine: "A1", DoffDate: date, PositionNo: pos, DoffNo: 1,
			DoffOption: 1, GrossBobbins: gross, TransferredBob: transferred, CutBobbins: gross - transferred,
			NormalBobs: transferred, WeightPerBob: 5, DoffCategory: "NORMAL", LastUpdated: time.Now()}
	}
	nonNormal := func(pos, bobs int, category string) oracle.SpgProductionRow {
		r := row(pos, bobs, bobs)
		r.DoffCategory = category
		return r
	}
	src := stubSpgProductionSource{rows: []oracle.SpgProductionRow{
		row(101, 10, 8), row(102, 6, 6), nonNormal(103, 4, "CHANGEOVER"), nonNormal(104, 5, "WASTE_RM"),
		row(107, 4, 4), row(199, 2, 2),
	}}
	res, err := etlapp.NewSpgProductionETL(src, postgres.NewETLRepository(db), 0).Run(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, res.MlrRecorded)
	assert.Equal(t, 0, res.Upserted)

	type alloc struct {
		machine, status string
		reason          *string
		plan            *int64
		qty, doffed     *float64
	}
	rows, err := db.QueryContext(ctx, `
		SELECT mpa_machine_no, alloc_status, alloc_reason, plan_item_id, mpa_qty_bobbin, qty_doffed_kg
		FROM v_mlr_actual_allocation WHERE mpa_lot_no = $1 AND actual_source = 'SPG'`, lot)
	require.NoError(t, err)
	got := map[string]alloc{}
	for rows.Next() {
		var a alloc
		require.NoError(t, rows.Scan(&a.machine, &a.status, &a.reason, &a.plan, &a.qty, &a.doffed))
		got[a.machine] = a
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	require.Len(t, got, 3)

	a11 := got["A1.1"]
	assert.Equal(t, "MATCHED", a11.status)
	require.NotNil(t, a11.plan)
	assert.Equal(t, fx.planID, *a11.plan)
	assert.InDelta(t, 70, *a11.qty, 0.001)
	assert.InDelta(t, 125, *a11.doffed, 0.001)
	var storedTransferred float64
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT msa_qty_transferred_kg FROM mlr_spg_actual
		WHERE msa_lot_no = $1 AND msa_mlr_machine_no = 'A1.1'`, lot).Scan(&storedTransferred))
	assert.InDelta(t, 115, storedTransferred, 0.001, "transferred kg of every category stays stored")
	require.NotNil(t, got["A1.2"].reason)
	assert.Equal(t, "NO_MLR", *got["A1.2"].reason)
	require.NotNil(t, got["A1"].reason, "unmapped position is shown under the parent line")
	assert.Equal(t, "NO_POSITION_MAP", *got["A1"].reason)

	progress := postgres.NewPlanProgressRepository(db)
	items, err := progress.ListPlanItemProgress(ctx, []int64{fx.planID})
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.InDelta(t, 70, items[0].QtyActual, 0.001)
	demands, err := progress.ListDemandProgress(ctx, []int64{fx.demandID})
	require.NoError(t, err)
	require.Len(t, demands, 1)
	assert.InDelta(t, 70, demands[0].QtyActual, 0.001)

	unalloc, err := progress.SummarizeUnallocated(ctx, date.Format("2006-01-02"), date.Format("2006-01-02"))
	require.NoError(t, err)
	reasons := map[string]bool{}
	for _, u := range unalloc {
		reasons[u.Reason] = true
	}
	assert.True(t, reasons["NO_POSITION_MAP"], "NO_POSITION_MAP must be visible in the unallocated summary")

	cov, err := postgres.NewPlanItemRepository(db).CarryCoverage(ctx, fx.planID, "2099-01")
	require.NoError(t, err)
	assert.InDelta(t, 70, cov.QtyProducedMlr, 0.001)

	// Idempotent: re-running the ETL upserts the same rows.
	_, err = etlapp.NewSpgProductionETL(src, postgres.NewETLRepository(db), 0).Run(ctx)
	require.NoError(t, err)
	var n int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mlr_spg_actual WHERE msa_lot_no = $1`, lot).Scan(&n))
	assert.Equal(t, 3, n)
	items, err = progress.ListPlanItemProgress(ctx, []int64{fx.planID})
	require.NoError(t, err)
	assert.InDelta(t, 70, items[0].QtyActual, 0.001)
}
