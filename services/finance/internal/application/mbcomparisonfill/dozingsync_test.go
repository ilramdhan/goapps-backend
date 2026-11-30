package mbcomparisonfill

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// live: an active, unlocked product pointing at a live spin whose reader returns tgt.
func live(old string, tgt *float64) DozingRow {
	return DozingRow{ProductID: 1, SpinID: "s1", ProductActive: true, SpinFound: true, SpinActive: true, Old: old, OldExisted: old != "", Target: tgt}
}

func TestPlanDozing(t *testing.T) {
	with := func(r DozingRow, fn func(*DozingRow)) DozingRow { fn(&r); return r }
	tests := []struct {
		name     string
		r        DozingRow
		want     Decision
		why, new string
	}{
		{"change", live("1.6", f64(1.45)), DozingChange, "", "1.45"},
		{"empty old skipped (never fill, user 2026-11-30)", live("", f64(2)), DozingSkip, DozingOldNull, ""},
		// adj≠0: the store hands the reader output in Target; RunLDR/Calc/Adj are only reported.
		{"adj nonzero uses reader target", with(live("1.6", f64(1.45)), func(r *DozingRow) { r.RunLDR, r.Calc, r.Adj = f64(1.6), f64(1.6), f64(-0.15) }), DozingChange, "", "1.45"},
		{"already equal", live("1.450000", f64(1.45)), DozingAlready, "", "1.45"},
		{"already at 6dp", live("1.234568", f64(1.2345678)), DozingAlready, "", "1.234568"},
		{"7th decimal differs", live("1.234567", f64(1.2345678)), DozingChange, "", "1.234568"},
		{"product inactive", with(live("1", f64(2)), func(r *DozingRow) { r.ProductActive = false }), DozingSkip, DozingProductInactive, ""},
		{"product locked", with(live("1", f64(2)), func(r *DozingRow) { r.Locked = true }), DozingSkip, DozingProductLocked, ""},
		{"no pointer", with(live("1", nil), func(r *DozingRow) { r.SpinID, r.SpinFound = "", false }), DozingSkip, DozingNoPointer, ""},
		{"spin not found", with(live("1", nil), func(r *DozingRow) { r.SpinFound = false }), DozingSkip, DozingSpinNotFound, ""},
		{"spin inactive", with(live("1", f64(2)), func(r *DozingRow) { r.SpinActive = false }), DozingSkip, DozingSpinInactive, ""},
		{"target null", live("1", nil), DozingSkip, DozingTargetNullOrLE0, ""},
		{"target zero", live("1", f64(0)), DozingSkip, DozingTargetNullOrLE0, ""},
		{"target negative", live("1", f64(-0.2)), DozingSkip, DozingTargetNullOrLE0, ""},
		{"target rounds to zero", live("1", f64(0.0000001)), DozingSkip, DozingTargetNullOrLE0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := PlanDozing([]DozingRow{tc.r})[0]
			assert.Equal(t, tc.want, got.Decision)
			assert.Equal(t, tc.why, got.Reason)
			assert.Equal(t, tc.new, got.New)
		})
	}
}

type fakeDozing struct {
	batches [][]DozingRow
	reverts []int64
}

func (f *fakeDozing) Candidates(context.Context, DozingFilter) ([]DozingRow, error) { return nil, nil }
func (f *fakeDozing) ApplyBatch(_ context.Context, _ string, rows []DozingRow, commit bool) ([]DozingResult, error) {
	f.batches = append(f.batches, rows)
	res := ResultWouldApply
	if commit {
		res = ResultApplied
	}
	out := make([]DozingResult, len(rows))
	for i, r := range rows {
		out[i] = DozingResult{DozingRow: r, Result: res}
	}
	return out, nil
}
func (f *fakeDozing) Revert(_ context.Context, _ string, r DozingResult) (DozingResult, error) {
	f.reverts = append(f.reverts, r.ProductID)
	r.Result = ResultReverted
	return r, nil
}

func TestDozingCSVRoundTripTamperAndApply(t *testing.T) {
	a, b, c := live("1.6", f64(1.45)), live("1.9", f64(2)), live("3", f64(3))
	b.ProductID, c.ProductID = 2, 3
	skip := DozingRow{ProductID: 4, ProductActive: true}
	plan := PlanDozing([]DozingRow{a, b, c, skip})
	plan[0].Item, plan[0].Shade, plan[0].SpinOrion, plan[0].RunLDR, plan[0].Adj = "POY1", "Y1", "CMB1", f64(1.6), f64(-0.15)

	dir := t.TempDir()
	pf := filepath.Join(dir, "p.csv")
	fh, err := os.Create(pf)
	require.NoError(t, err)
	require.NoError(t, WriteDozingPlanCSV(fh, plan))
	require.NoError(t, fh.Close())
	back, err := ReadDozingCSV(pf)
	require.NoError(t, err)
	require.Len(t, back, 4)
	assert.Equal(t, plan[0].Item, back[0].Item)
	assert.Equal(t, "1.6", back[0].Old)
	assert.True(t, back[0].OldExisted)
	assert.Equal(t, "1.45", back[0].New)
	assert.InDelta(t, -0.15, *back[0].Adj, 1e-12)
	assert.Equal(t, DozingAlready, back[2].Decision)
	assert.Equal(t, DozingSkip, back[3].Decision)

	_, err = ReadAdjCSV(pf)
	require.Error(t, err, "a dozing plan is not an adj plan")

	back[1].New = "0" // tamper: a CHANGE row may never write <= 0 (never clears)
	f := &fakeDozing{}
	_, err = ApplyDozing(context.Background(), f, "bob", back, 0, 0, false)
	require.Error(t, err, "actor prefix")
	res, err := ApplyDozing(context.Background(), f, "mbcmp-test", back, 0, 1, true)
	require.NoError(t, err)
	require.Len(t, res, 2)
	assert.Equal(t, ResultFailed, res[0].Result)
	assert.Equal(t, "plan_tampered", res[0].Detail)
	assert.Equal(t, ResultApplied, res[1].Result)
	assert.Len(t, f.batches, 1, "only the untampered CHANGE row reaches the store")

	// tamper: an empty-old row forced to CHANGE is rejected (dozing-sync never fills empties)
	forced := back[0]
	forced.Old, forced.OldExisted = "", false
	res2, err := ApplyDozing(context.Background(), &fakeDozing{}, "mbcmp-test", []DozingRow{forced}, 0, 0, true)
	require.NoError(t, err)
	require.Len(t, res2, 1)
	assert.Equal(t, "plan_tampered", res2[0].Detail)

	rf := filepath.Join(dir, "r.csv")
	fh, err = os.Create(rf)
	require.NoError(t, err)
	require.NoError(t, WriteDozingResultCSV(fh, res))
	require.NoError(t, fh.Close())
	items, err := ReadDozingResultCSVs([]string{rf})
	require.NoError(t, err)
	_, err = ReadDozingCSV(rf)
	require.Error(t, err, "result csv is not a plan csv")
	rev, err := RevertDozing(context.Background(), f, "mbcmp-test", items)
	require.NoError(t, err)
	require.Len(t, rev, 1, "only APPLIED rows are reverted")
	assert.Equal(t, []int64{1}, f.reverts)
}

func TestApplyDozing_LimitAndBatch(t *testing.T) {
	var rows []DozingRow
	for i := int64(1); i <= 5; i++ {
		r := live("1", f64(2))
		r.ProductID = i
		rows = append(rows, r)
	}
	f := &fakeDozing{}
	res, err := ApplyDozing(context.Background(), f, "mbcmp-test", PlanDozing(rows), 3, 2, false)
	require.NoError(t, err)
	assert.Len(t, res, 3)
	assert.Len(t, f.batches, 2)
}

func TestRevertDozingRejectsTamperedResults(t *testing.T) {
	ok := DozingResult{DozingRow: DozingRow{ProductID: 1, Old: "1.2", OldExisted: true, New: "1.6"}, Result: ResultApplied}
	noRow, empty, text := ok, ok, ok
	noRow.ProductID, noRow.OldExisted = 2, false
	empty.ProductID, empty.Old = 3, ""
	text.ProductID, text.Old = 4, "abc"
	f := &fakeDozing{}
	res, err := RevertDozing(context.Background(), f, "mbcmp-test", []DozingResult{ok, noRow, empty, text})
	require.NoError(t, err)
	require.Len(t, res, 4)
	got := map[int64]string{}
	for _, r := range res {
		got[r.ProductID] = r.Detail
	}
	assert.Equal(t, map[int64]string{1: "", 2: "result_tampered", 3: "result_tampered", 4: "result_tampered"}, got)
	assert.Equal(t, []int64{1}, f.reverts, "only the untampered row reaches the store")
}
