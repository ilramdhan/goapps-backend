package etl

import (
	"context"
	"testing"
	"time"

	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/oracle"
	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/postgres"
)

// stubSpgSource serves fixture SPG rows.
type stubSpgSource struct {
	rows []oracle.SpgProductionRow
}

func (s *stubSpgSource) ListSpgProduction(_ context.Context, _ time.Time) ([]oracle.SpgProductionRow, error) {
	return s.rows, nil
}

// stubSpgRepo records SPG upserts and simulates WO matching / lot weights.
type stubSpgRepo struct {
	matchOK   bool
	lotFull   float64
	lotUnfull float64
	lotOK     bool
	upserts   []postgres.SpgProductionActualUpsert
	positions map[int]string
	mlr       []postgres.MlrSpgActualUpsert
}

func (r *stubSpgRepo) GetWatermark(_ context.Context, _ string) (time.Time, error) {
	return time.Unix(0, 0), nil
}
func (r *stubSpgRepo) AdvanceWatermark(_ context.Context, _ string, _ time.Time) error { return nil }
func (r *stubSpgRepo) MatchWO(_ context.Context, _, _ string) (int64, string, bool, error) {
	if !r.matchOK {
		return 0, "", false, nil
	}
	return 7, "SPG", true, nil
}
func (r *stubSpgRepo) LotStdWeights(_ context.Context, _ string) (float64, float64, bool, error) {
	return r.lotFull, r.lotUnfull, r.lotOK, nil
}
func (r *stubSpgRepo) SpgPositionMlrLines(_ context.Context) (map[int]string, error) {
	return r.positions, nil
}
func (r *stubSpgRepo) UpsertMlrSpgActual(_ context.Context, in postgres.MlrSpgActualUpsert) error {
	r.mlr = append(r.mlr, in)
	return nil
}
func (r *stubSpgRepo) UpsertSpgProductionActual(_ context.Context, in postgres.SpgProductionActualUpsert) error {
	r.upserts = append(r.upserts, in)
	return nil
}

func TestSpgProductionETL_NilSource_NoOp(t *testing.T) {
	etl := NewSpgProductionETL(nil, &stubSpgRepo{}, 5)
	res, err := etl.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.OracleUp || res.Pulled != 0 {
		t.Errorf("nil source should be a no-op, got %+v", res)
	}
}

func TestSpgProductionETL_DualQty_MeasuredWeight(t *testing.T) {
	// DOFF_OPTION=1 (Full). Two doffs of the same lot+line+date roll up.
	// Doff A: GROSS=10, TRANSFERRED=8, weight 5.0kg -> doffed 50, transferred 40.
	// Doff B: GROSS=6,  TRANSFERRED=6, weight 4.0kg -> doffed 24, transferred 24.
	src := &stubSpgSource{rows: []oracle.SpgProductionRow{
		{
			LotNo: "L1", MachineLine: "A1", DoffDate: date(t, "2026-07-01"),
			PositionNo: 1, DoffNo: 1, DoffOption: 1,
			GrossBobbins: 10, TransferredBob: 8, CutBobbins: 1, NotTransfer: 1,
			NormalBobs: 7, DowngradeBobs: 1, NotCheckedBobs: 0, WeightPerBob: 5.0,
			LastUpdated: time.Unix(100, 0),
		},
		{
			LotNo: "L1", MachineLine: "A1", DoffDate: date(t, "2026-07-01"),
			PositionNo: 2, DoffNo: 2, DoffOption: 1,
			GrossBobbins: 6, TransferredBob: 6, CutBobbins: 0, NotTransfer: 0,
			NormalBobs: 6, DowngradeBobs: 0, NotCheckedBobs: 0, WeightPerBob: 4.0,
			LastUpdated: time.Unix(200, 0),
		},
	}}
	repo := &stubSpgRepo{matchOK: true}
	etl := NewSpgProductionETL(src, repo, 0)

	res, err := etl.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.Upserted != 1 {
		t.Fatalf("Upserted = %d, want 1 (rolled up)", res.Upserted)
	}
	up := repo.upserts[0]
	if up.GrossBobbins != 16 || up.TransferredBobs != 14 {
		t.Errorf("bobbins gross=%d transferred=%d, want 16/14", up.GrossBobbins, up.TransferredBobs)
	}
	// Doffed (efficiency basis) = 10*5 + 6*4 = 74.
	if up.QtyDoffedKg != 74.0 {
		t.Errorf("QtyDoffedKg = %g, want 74", up.QtyDoffedKg)
	}
	// Transferred (fulfillment basis) = 8*5 + 6*4 = 64.
	if up.QtyTransferredKg != 64.0 {
		t.Errorf("QtyTransferredKg = %g, want 64", up.QtyTransferredKg)
	}
	// Shift-average weight per bob = (10*5 + 6*4) / 16 = 4.625.
	if up.WeightPerBob < 4.62 || up.WeightPerBob > 4.63 {
		t.Errorf("WeightPerBob = %g, want ~4.625", up.WeightPerBob)
	}
}

func TestSpgProductionETL_StdWeightFallback_FullDoff(t *testing.T) {
	// No measured weight -> back-fill from lot std weights. DOFF_OPTION 1 = Full
	// (opposite of TXT). GROSS=10 * stdFull 6.0 = 60 doffed; TRANSFERRED=9 * 6 = 54.
	src := &stubSpgSource{rows: []oracle.SpgProductionRow{{
		LotNo: "L2", MachineLine: "B2", DoffDate: date(t, "2026-07-02"),
		DoffNo: 1, DoffOption: 1,
		GrossBobbins: 10, TransferredBob: 9, CutBobbins: 1, NotTransfer: 0,
		NormalBobs: 9, WeightPerBob: 0, LastUpdated: time.Unix(300, 0),
	}}}
	repo := &stubSpgRepo{matchOK: true, lotOK: true, lotFull: 6.0, lotUnfull: 3.0}
	etl := NewSpgProductionETL(src, repo, 0)

	if _, err := etl.Run(context.Background()); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	up := repo.upserts[0]
	if up.QtyDoffedKg != 60.0 {
		t.Errorf("QtyDoffedKg = %g, want 60 (10 * stdFull 6.0)", up.QtyDoffedKg)
	}
	if up.QtyTransferredKg != 54.0 {
		t.Errorf("QtyTransferredKg = %g, want 54 (9 * stdFull 6.0)", up.QtyTransferredKg)
	}
}

func TestSpgProductionETL_NoWO_RecordedPerMlrLine(t *testing.T) {
	// No WO -> mlr_spg_actual split by the position's MLR sub-line (PLD-05).
	// Positions 101 and 102 both map to A1.1, 107 to A1.2, 999 is unmapped.
	src := &stubSpgSource{rows: []oracle.SpgProductionRow{
		{LotNo: "X", MachineLine: "A1", DoffDate: date(t, "2026-07-03"), PositionNo: 101, DoffOption: 1,
			GrossBobbins: 10, TransferredBob: 8, CutBobbins: 2, WeightPerBob: 4.0, LastUpdated: time.Unix(400, 0)},
		{LotNo: "X", MachineLine: "A1", DoffDate: date(t, "2026-07-03"), PositionNo: 102, DoffOption: 1,
			GrossBobbins: 5, TransferredBob: 5, WeightPerBob: 4.0, LastUpdated: time.Unix(401, 0)},
		{LotNo: "X", MachineLine: "A1", DoffDate: date(t, "2026-07-03"), PositionNo: 107, DoffOption: 1,
			GrossBobbins: 6, TransferredBob: 6, WeightPerBob: 5.0, LastUpdated: time.Unix(402, 0)},
		{LotNo: "X", MachineLine: "A1", DoffDate: date(t, "2026-07-03"), PositionNo: 999, DoffOption: 1,
			GrossBobbins: 3, TransferredBob: 3, WeightPerBob: 2.0, LastUpdated: time.Unix(403, 0)},
	}}
	repo := &stubSpgRepo{matchOK: false, positions: map[int]string{101: "A1.1", 102: "A1.1", 107: "A1.2"}}
	etl := NewSpgProductionETL(src, repo, 0)

	res, err := etl.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if res.Unmatched != 1 || res.Upserted != 0 || res.MlrRecorded != 3 {
		t.Fatalf("unmatched=%d upserted=%d mlr=%d, want 1/0/3", res.Unmatched, res.Upserted, res.MlrRecorded)
	}
	got := map[string]postgres.MlrSpgActualUpsert{}
	for _, in := range repo.mlr {
		got[in.MlrMachineNo] = in
	}
	a11 := got["A1.1"]
	if a11.MachineLine != "A1" || a11.GrossBobbins != 15 || a11.TransferredBobs != 13 {
		t.Errorf("A1.1 = %+v, want line A1, gross 15, transferred 13", a11)
	}
	// Doffed 15*4 = 60 kept for reporting; transferred 13*4 = 52 drives progress.
	if a11.QtyDoffedKg == nil || *a11.QtyDoffedKg != 60 || a11.QtyTransferredKg == nil || *a11.QtyTransferredKg != 52 {
		t.Errorf("A1.1 kg doffed=%v transferred=%v, want 60/52", a11.QtyDoffedKg, a11.QtyTransferredKg)
	}
	if a12 := got["A1.2"]; a12.QtyTransferredKg == nil || *a12.QtyTransferredKg != 30 {
		t.Errorf("A1.2 transferred = %v, want 30", a12.QtyTransferredKg)
	}
	// Rows without a category (not NORMAL) never feed progress.
	if a11.QtyNormalKg == nil || *a11.QtyNormalKg != 0 {
		t.Errorf("A1.1 normal kg = %v, want 0 (no NORMAL doff)", a11.QtyNormalKg)
	}
	if unmapped, ok := got[""]; !ok || unmapped.TransferredBobs != 3 {
		t.Errorf("unmapped position must be kept (NO_POSITION_MAP), got %+v ok=%v", unmapped, ok)
	}
}

func TestSpgProductionETL_NoWO_ProgressOnlyFromNormalDoff(t *testing.T) {
	// PLD-06: one lot+line+position with NORMAL + CHANGEOVER/STARTUP_BREAK/WASTE_RM doffs.
	// Totals keep every category; only NORMAL transferred kg is the progress quantity.
	row := func(cat string, gross, transferred int, ts int64) oracle.SpgProductionRow {
		return oracle.SpgProductionRow{LotNo: "Z", MachineLine: "A1", DoffDate: date(t, "2026-07-05"), PositionNo: 101,
			DoffOption: 1, GrossBobbins: gross, TransferredBob: transferred, WeightPerBob: 5.0,
			DoffCategory: cat, LastUpdated: time.Unix(ts, 0)}
	}
	src := &stubSpgSource{rows: []oracle.SpgProductionRow{
		row("NORMAL", 10, 8, 600), row("NORMAL", 6, 6, 601),
		row("CHANGEOVER", 4, 4, 602), row("STARTUP_BREAK", 3, 2, 603), row("WASTE_RM", 5, 1, 604),
	}}
	repo := &stubSpgRepo{matchOK: false, positions: map[int]string{101: "A1.1"}}
	if _, err := NewSpgProductionETL(src, repo, 0).Run(context.Background()); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(repo.mlr) != 1 {
		t.Fatalf("want one MLR row, got %d", len(repo.mlr))
	}
	in := repo.mlr[0]
	// Doffed all = (10+6+4+3+5)*5 = 140; transferred all = (8+6+4+2+1)*5 = 105; NORMAL = (8+6)*5 = 70.
	if in.QtyDoffedKg == nil || *in.QtyDoffedKg != 140 {
		t.Errorf("doffed = %v, want 140 (all categories)", in.QtyDoffedKg)
	}
	if in.QtyTransferredKg == nil || *in.QtyTransferredKg != 105 {
		t.Errorf("transferred = %v, want 105 (all categories)", in.QtyTransferredKg)
	}
	if in.QtyNormalKg == nil || *in.QtyNormalKg != 70 {
		t.Errorf("normal = %v, want 70 (NORMAL doffs only)", in.QtyNormalKg)
	}
}

func TestSpgProductionETL_NoWO_UnknownWeight_NoKg(t *testing.T) {
	src := &stubSpgSource{rows: []oracle.SpgProductionRow{{
		LotNo: "Y", MachineLine: "B1", DoffDate: date(t, "2026-07-04"), PositionNo: 201, DoffOption: 1,
		GrossBobbins: 4, TransferredBob: 4, LastUpdated: time.Unix(500, 0),
	}}}
	repo := &stubSpgRepo{matchOK: false, positions: map[int]string{201: "B1"}}
	if _, err := NewSpgProductionETL(src, repo, 0).Run(context.Background()); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(repo.mlr) != 1 || repo.mlr[0].QtyTransferredKg != nil || repo.mlr[0].QtyDoffedKg != nil || repo.mlr[0].QtyNormalKg != nil {
		t.Errorf("want one MLR row without kg, got %+v", repo.mlr)
	}
}

// date parses an ISO date for fixtures.
func date(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		t.Fatalf("bad fixture date %q: %v", s, err)
	}
	return d
}
