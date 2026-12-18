package planitem

import "testing"

func TestProgressStatusAndRemaining(t *testing.T) {
	cases := []struct {
		name          string
		target, act   float64
		wantStatus    string
		wantRemaining float64
	}{
		{"none", 1000, 0, ProgressNotStarted, 1000},
		{"partial", 1000, 400, ProgressPartial, 600},
		{"exact", 1000, 1000, ProgressFulfilled, 0},
		{"overrun", 1000, 1200, ProgressFulfilled, 0},
	}
	for _, tc := range cases {
		p := Progress{QtyTarget: tc.target, QtyActual: tc.act}
		if got := p.Status(); got != tc.wantStatus {
			t.Errorf("%s: status %s, want %s", tc.name, got, tc.wantStatus)
		}
		if got := p.QtyRemaining(); got != tc.wantRemaining {
			t.Errorf("%s: remaining %g, want %g", tc.name, got, tc.wantRemaining)
		}
	}
}

func TestQtyUncoveredDebitsMlrActual(t *testing.T) {
	item := &PlanItem{qtyTarget: 1000}
	c := CarryCandidate{Item: item, Coverage: Coverage{QtyCovered: 200, QtyProducedMlr: 300, QtyCarriedAway: 100}}
	if got := c.QtyUncovered(); got != 400 {
		t.Errorf("uncovered %g, want 400", got)
	}
	c.Coverage.QtyProducedMlr = 900
	if got := c.QtyUncovered(); got != 0 {
		t.Errorf("uncovered %g, want 0 (clamped)", got)
	}
}
