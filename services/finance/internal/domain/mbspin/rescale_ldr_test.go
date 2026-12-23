package mbspin_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

func TestRescaleLDR(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	i := func(v int) *int { return &v }
	const calculated, notCalculated, actual = mbspin.LDRTypeCalculated, mbspin.LDRTypeNotCalculated, mbspin.LDRTypeActual
	cases := []struct {
		name             string
		denier           *float64
		filament         *int
		run, calc        *float64
		locked           bool
		in               mbspin.UpdateInput
		wantRun, wantCal *float64
		wantType         string
	}{
		{"golden 380/108 to 500/96", f(380), i(108), nil, f(0.9), false,
			mbspin.UpdateInput{Denier: f(500), Filament: i(96)}, nil, f(0.7397), calculated},
		{"IKARA 267/6 to 270/36, run and calculated", f(267), i(6), f(2), f(2), false,
			mbspin.UpdateInput{Denier: f(270), Filament: i(36)}, f(4.8717), f(4.8717), calculated},
		{"unchanged run resent is scaled", f(267), i(6), f(2), nil, false,
			mbspin.UpdateInput{Denier: f(270), Filament: i(36), MBSRunLdrPct: f(2)}, f(4.8717), nil, notCalculated},
		{"request run wins", f(267), i(6), f(2), f(2), false,
			mbspin.UpdateInput{Filament: i(36), MBSRunLdrPct: f(3)}, f(3), f(3), calculated},
		{"locked untouched", f(267), i(6), f(2), f(2), true,
			mbspin.UpdateInput{Filament: i(36), MBSRunLdrPct: f(2)}, f(2), f(2), actual},
		{"locked confirmed", f(267), i(6), f(2), f(1), true,
			mbspin.UpdateInput{Filament: i(36), MBSRunLdrPct: f(4.9)}, f(4.9), f(4.9), actual},
		{"nil old filament", f(267), nil, f(2), f(2), false,
			mbspin.UpdateInput{Filament: i(36)}, f(2), f(2), notCalculated},
		{"zero new denier", f(267), i(6), f(2), f(2), false,
			mbspin.UpdateInput{Denier: f(0)}, f(2), f(2), notCalculated},
		{"denier/filament unchanged", f(267), i(6), f(2), f(1), false,
			mbspin.UpdateInput{Denier: f(267), Filament: i(6), MBSRunLdrPct: f(3)}, f(3), f(1), notCalculated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, err := mbspin.New(uuid.New(), "s", nil, nil, tc.denier, tc.filament, nil, nil, nil, nil, nil, nil, tc.run, nil, nil, nil, "u")
			require.NoError(t, err)
			e.HydrateShadeAndLDR(mbspin.ShadeAndLDR{LDRType: notCalculated, LDRCalculatedPct: tc.calc})
			if tc.locked {
				e.LockLDRActual()
			}
			old := e.LDRState()
			require.NoError(t, e.Update(tc.in, "u"))
			e.RescaleLDR(old, tc.in.MBSRunLdrPct)
			assert.Equal(t, tc.wantRun, e.MBSRunLdrPct(), "run")
			assert.Equal(t, tc.wantCal, e.LDRCalculatedPct(), "calculated")
			assert.Equal(t, tc.wantType, e.LDRType())
		})
	}
}
