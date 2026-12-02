package mbspin_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

func f(v float64) *float64 { return &v }

// mb-comparison-p2: a confirmed Actual LDR drops the stale manual adjustment, so the
// effective LDR equals run_ldr, which MB_SP_DOZING reads raw.
func TestSetActualLDR_ClearsAdjustment_ReaderReturnsActual(t *testing.T) {
	e := mbspin.Reconstruct(uuid.New(), nil, nil, uuid.New(), "x", nil, nil, nil, nil, nil, nil, nil, nil, f(1.60), nil, nil, nil, true, time.Now(), "t", nil, nil, nil, nil)
	e.HydrateShadeAndLDR(mbspin.ShadeAndLDR{LDRType: mbspin.LDRTypeCalculated, LDRCalculatedPct: f(1.60), LDRAdjustmentPct: f(-0.15)})
	assert.NoError(t, e.SetActualLDR(1.45, "sync"))
	assert.Nil(t, e.LDRAdjustmentPct())
	assert.InDelta(t, 1.45, *e.LDRCalculatedPct(), 1e-9)
	got, ok := mbspin.NumericFillReaders["mbs_run_ldr_pct"](e)
	assert.True(t, ok)
	assert.InDelta(t, 1.45, got, 1e-9)
}

// mb-doz-cross: mbs_ldr_final = calculated + adjustment (nil adj = 0); not ok without calculated.
func TestLdrFinalReader(t *testing.T) {
	mk := func(c, a *float64) *mbspin.Entity {
		e := mbspin.Reconstruct(uuid.New(), nil, nil, uuid.New(), "x", nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, true, time.Now(), "t", nil, nil, nil, nil)
		e.HydrateShadeAndLDR(mbspin.ShadeAndLDR{LDRType: mbspin.LDRTypeCalculated, LDRCalculatedPct: c, LDRAdjustmentPct: a})
		return e
	}
	r := mbspin.NumericFillReaders["mbs_ldr_final"]
	v, ok := r(mk(f(1.60), f(-0.15)))
	assert.True(t, ok)
	assert.InDelta(t, 1.45, v, 1e-9)
	v, ok = r(mk(f(1.60), nil))
	assert.True(t, ok)
	assert.InDelta(t, 1.60, v, 1e-9)
	_, ok = r(mk(nil, f(0.1)))
	assert.False(t, ok)

	// Old data: run_ldr (actual) wins over calc+adj, so pre-000623 values are unchanged.
	withRun := mbspin.Reconstruct(uuid.New(), nil, nil, uuid.New(), "x", nil, nil, nil, nil, nil, nil, nil, nil, f(1.76), nil, nil, nil, true, time.Now(), "t", nil, nil, nil, nil)
	withRun.HydrateShadeAndLDR(mbspin.ShadeAndLDR{LDRType: mbspin.LDRTypeCalculated, LDRCalculatedPct: f(1.5), LDRAdjustmentPct: f(0.1)})
	v, ok = r(withRun)
	assert.True(t, ok)
	assert.InDelta(t, 1.76, v, 1e-9)
}
