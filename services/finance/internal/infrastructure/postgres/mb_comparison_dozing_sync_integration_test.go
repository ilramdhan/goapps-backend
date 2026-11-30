package postgres_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	fill "github.com/mutugading/goapps-backend/services/finance/internal/application/mbcomparisonfill"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

func (f *mbasFixture) dozingProduct(code string, spin *uuid.UUID, old string) int64 {
	f.t.Helper()
	pid := f.poy(code, "Y1")
	f.exec(`INSERT INTO cost_product_applicable_param (capp_product_sys_id, capp_param_id, capp_is_required, capp_created_by)
		SELECT $1, id, FALSE, 'seed' FROM mst_parameter WHERE param_code = 'MB_SP_DOZING'`, pid)
	f.seedCPP(pid, "MB_SP_CODE", "CODE-"+code, spin)
	if old != "" {
		f.exec(`INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_numeric, cpp_filled_by, cpp_created_by)
			SELECT $1, id, CAST($2 AS numeric), 'seed', 'seed' FROM mst_parameter WHERE param_code = 'MB_SP_DOZING'`, pid, old)
	}
	return pid
}

// TestMBComparisonDozingSync_Integration: plan (filters, every DB-side SKIP, adj≠0 = reader output) -> dry-run -> guard fail -> commit -> revert.
func TestMBComparisonDozingSync_Integration(t *testing.T) {
	f := newMBASFixture(t, "mbcmp_dozing")
	pg := postgres.NewMBComparisonDozingSync(postgres.NewDBFromSQL(f.raw))
	h := f.head(true, "Y1")
	raw := f.spin(h, "Y1", 1.6, true, nil)
	adj := f.spin(h, "Y1", 1.6, true, nil)
	f.exec(`UPDATE mst_mb_spin SET mbs_ldr_calculated_pct = 1.6, mbs_ldr_adjustment_pct = -0.15 WHERE mbs_id = $1`, adj)
	off := f.spin(h, "Y1", 2, false, nil)
	zero := f.spin(h, "Y1", 0, true, nil)
	gone := uuid.New()

	pChange := f.dozingProduct("DZ-CHG", &raw, "1.2")
	pEmpty := f.dozingProduct("DZ-EMPTY", &adj, "")
	pSame := f.dozingProduct("DZ-SAME", &raw, "1.6")
	pGuard := f.dozingProduct("DZ-GUARD", &raw, "1.1")
	pNoPtr := f.dozingProduct("DZ-NOPTR", nil, "1")
	pOff := f.dozingProduct("DZ-OFF", &off, "1")
	pZero := f.dozingProduct("DZ-ZERO", &zero, "1")
	pLocked := f.dozingProduct("DZ-LOCK", &raw, "1")
	f.exec(`UPDATE cost_product_master SET cpm_is_locked = TRUE WHERE cpm_product_sys_id = $1`, pLocked)
	pInact := f.dozingProduct("DZ-INACT", &raw, "1")
	f.exec(`UPDATE cost_product_master SET cpm_is_active = FALSE WHERE cpm_product_sys_id = $1`, pInact)
	pGone := f.dozingProduct("DZ-GONE", nil, "1")
	f.exec(`ALTER TABLE cost_product_parameter DISABLE TRIGGER ALL`) // dangling pointer needs the FK off
	f.exec(`UPDATE cost_product_parameter SET cpp_value_mb_spin_id = $2 WHERE cpp_product_sys_id = $1 AND cpp_value_text LIKE 'CODE-%'`, pGone, gone)
	f.exec(`ALTER TABLE cost_product_parameter ENABLE TRIGGER ALL`)
	pOther := f.poy("DZ-NOCAPP", "Y1") // no MB_SP_DOZING CAPP/CPP: out of scope
	f.seedCPP(pOther, "MB_SP_CODE", "X", &raw)

	all := []int64{pChange, pEmpty, pSame, pGuard, pNoPtr, pOff, pZero, pLocked, pInact, pGone, pOther}
	cand, err := pg.Candidates(f.ctx, fill.DozingFilter{ProductIDs: all})
	require.NoError(t, err)
	plan := fill.PlanDozing(cand)
	by := map[int64]fill.DozingRow{}
	for _, r := range plan {
		by[r.ProductID] = r
	}
	require.Len(t, by, 10, "product without MB_SP_DOZING CAPP/CPP is out of scope")
	check := func(pid int64, d fill.Decision, why, newV string) {
		t.Helper()
		assert.Equal(t, d, by[pid].Decision, "pid %d", pid)
		assert.Equal(t, why, by[pid].Reason, "pid %d", pid)
		assert.Equal(t, newV, by[pid].New, "pid %d", pid)
	}
	check(pChange, fill.DozingChange, "", "1.6")
	// adj≠0: the reader on main is raw run_ldr (effective-LDR reader reverted in 2eb784b8, user decision 2026-11-26).
	check(pEmpty, fill.DozingSkip, fill.DozingOldNull, "") // never fills an empty value (user 2026-11-30)
	check(pSame, fill.DozingAlready, "", "1.6")
	check(pGuard, fill.DozingChange, "", "1.6")
	check(pNoPtr, fill.DozingSkip, fill.DozingNoPointer, "")
	check(pOff, fill.DozingSkip, fill.DozingSpinInactive, "")
	check(pZero, fill.DozingSkip, fill.DozingTargetNullOrLE0, "")
	check(pLocked, fill.DozingSkip, fill.DozingProductLocked, "")
	check(pInact, fill.DozingSkip, fill.DozingProductInactive, "")
	check(pGone, fill.DozingSkip, fill.DozingSpinNotFound, "")
	assert.False(t, by[pEmpty].OldExisted)
	assert.InDelta(t, -0.15, *by[pEmpty].Adj, 1e-9)

	// filters
	only, err := pg.Candidates(f.ctx, fill.DozingFilter{ProductIDs: all, SpinIDs: []string{adj.String()}})
	require.NoError(t, err)
	require.Len(t, only, 1)
	assert.Equal(t, pEmpty, only[0].ProductID)

	before := f.cppDump()
	res, err := fill.ApplyDozing(f.ctx, pg, "mbcmp-test", plan, 0, 10, false)
	require.NoError(t, err)
	require.Len(t, res, 2, "CHANGE rows only")
	for _, r := range res {
		assert.Equal(t, fill.ResultWouldApply, r.Result, r.Detail)
	}
	require.Equal(t, before, f.cppDump(), "dry-run writes nothing")

	// guard: live value changed after the plan -> FAILED, other rows of the batch still written
	f.exec(`UPDATE cost_product_parameter SET cpp_value_numeric = 1.3 WHERE cpp_product_sys_id = $1
		AND cpp_param_id = (SELECT id FROM mst_parameter WHERE param_code = 'MB_SP_DOZING')`, pGuard)
	res, err = fill.ApplyDozing(f.ctx, pg, "mbcmp-test", plan, 0, 10, true)
	require.NoError(t, err)
	rb := map[int64]fill.DozingResult{}
	for _, r := range res {
		rb[r.ProductID] = r
	}
	assert.Equal(t, fill.ResultFailed, rb[pGuard].Result)
	assert.Equal(t, "changed_since_plan:MB_SP_DOZING", rb[pGuard].Detail)
	assert.Equal(t, fill.ResultApplied, rb[pChange].Result, rb[pChange].Detail)
	v, _, _ := f.cpp(pChange, "MB_SP_DOZING")
	assert.Equal(t, "1.600000", v)
	_, _, ok := f.cpp(pEmpty, "MB_SP_DOZING")
	assert.False(t, ok, "skipped empty row is not created")
	v, _, _ = f.cpp(pGuard, "MB_SP_DOZING")
	assert.Equal(t, "1.300000", v, "guarded row untouched")
	code, ptr, _ := f.cpp(pChange, "MB_SP_CODE")
	assert.Equal(t, "CODE-DZ-CHG", code, "MB_SP_CODE untouched")
	assert.Equal(t, raw.String(), ptr)

	// spin target moved after plan -> changed_since_plan:spin_ldr
	stale := by[pGuard]
	stale.Old, stale.OldExisted = "1.3", true
	f.exec(`UPDATE mst_mb_spin SET mbs_run_ldr_pct = 1.7 WHERE mbs_id = $1`, raw)
	sr, err := fill.ApplyDozing(f.ctx, pg, "mbcmp-test", []fill.DozingRow{stale}, 0, 10, true)
	require.NoError(t, err)
	assert.Equal(t, "changed_since_plan:spin_ldr", sr[0].Detail)

	// revert: pChange restored to its before value; a second revert is a no-op;
	// a value changed after apply is kept.
	rev, err := fill.RevertDozing(f.ctx, pg, "mbcmp-test", res)
	require.NoError(t, err)
	rv := map[int64]fill.DozingResult{}
	for _, r := range rev {
		rv[r.ProductID] = r
	}
	assert.Equal(t, fill.ResultReverted, rv[pChange].Result, rv[pChange].Detail)
	v, _, _ = f.cpp(pChange, "MB_SP_DOZING")
	assert.Equal(t, "1.200000", v)
	again, err := fill.RevertDozing(f.ctx, pg, "mbcmp-test", res)
	require.NoError(t, err)
	for _, r := range again {
		if r.ProductID == pChange {
			assert.Equal(t, fill.ResultAlready, r.Result)
		}
	}
	f.exec(`UPDATE cost_product_parameter SET cpp_value_numeric = 9 WHERE cpp_product_sys_id = $1
		AND cpp_param_id = (SELECT id FROM mst_parameter WHERE param_code = 'MB_SP_DOZING')`, pChange)
	rev, err = fill.RevertDozing(f.ctx, pg, "mbcmp-test", res)
	require.NoError(t, err)
	for _, r := range rev {
		if r.ProductID == pChange {
			assert.Equal(t, fill.ResultChanged, r.Result)
		}
	}
	v, _, _ = f.cpp(pChange, "MB_SP_DOZING")
	assert.Equal(t, "9.000000", v)
}
