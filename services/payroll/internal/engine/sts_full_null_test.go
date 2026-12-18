package engine

import "testing"

// D-107 (b), T026c1b: STS F is V_OUTPUT := P_AMOUNT, so a component whose pec_amount IS NULL
// gives a NULL line (legacy), not 0. A set amount (also 0) keeps its value.
func TestStsFullAmountNull(t *testing.T) {
	att := AttRekap{"pay_tot": d("26"), "day_work": d("22"), "dirumahkan": d("2"), "sakit_75": d("1")}
	keys := []CompKey{
		{CompT, 2},   // FIXED_OR_PRORATE
		{CompT, 6},   // OT_INWORK
		{CompT, 8},   // OT_FIXED
		{CompT, 21},  // OT_HOURS
		{CompT, 34},  // SHIFT
		{CompT, 35},  // SHIFT
		{CompT, 36},  // OT_INWORK_ADJ
		{CompT, 134}, // SHIFT_ADD
		{CompT, 135}, // SHIFT_ADD
		{CompT, 136}, // OT_OPR_ADD
		{CompT, 40},  // PREMI_HADIR
		{CompT, 74},  // BERAS
		{CompT, 101}, // DIRUMAHKAN (A × pct)
		{CompT, 155}, // DIRUMAHKAN T55 member
		{CompT, 201}, // NW (A / 2)
		{CompT, 301}, // NWS (A / 2)
		{CompT, 401}, // SAKIT 75
		{CompT, 411}, // SAKIT 50
		{CompP, 4},   // ABSEN
		{CompP, 24},  // FIXED_OR_PRORATE
	}
	for _, k := range keys {
		t.Run(k.String()+" NULL", func(t *testing.T) {
			in := tInput(att, EmpComponent{Key: k, Sts: stsFull, AmountNull: true})
			checkAmt(t, k.String(), lineOf(t, in, k), "")
		})
		t.Run(k.String()+" zero", func(t *testing.T) {
			in := tInput(att, EmpComponent{Key: k, Sts: stsFull})
			checkAmt(t, k.String(), lineOf(t, in, k), "0")
		})
	}
	t.Run("T002 set", func(t *testing.T) {
		in := tInput(att, tc(2, "150000", stsFull))
		checkAmt(t, "T002", tLine(t, in, 2), "150000")
	})
	t.Run("P004 set", func(t *testing.T) {
		in := tInput(att, EmpComponent{Key: CompKey{CompP, 4}, Amount: d("25000"), Sts: stsFull})
		checkAmt(t, "P004", lineOf(t, in, CompKey{CompP, 4}), "25000")
	})
	// DoD: the NULL line changes only the stored row; every total sums AmountOrZero.
	t.Run("totals equal NULL vs 0", func(t *testing.T) {
		var homes []string
		for _, null := range []bool{true, false} {
			comps := make([]EmpComponent, 0, len(keys))
			for _, k := range keys {
				comps = append(comps, EmpComponent{Key: k, Sts: stsFull, AmountNull: null})
			}
			in := tInput(att, comps...)
			in.Rules = tRules{rules{}}
			res, err := Calculate(in)
			if err != nil {
				t.Fatal(err)
			}
			if res.Header == nil {
				t.Fatal("no header")
			}
			homes = append(homes, res.Header.TakeHome.String())
		}
		if homes[0] != homes[1] {
			t.Errorf("take_home NULL %s != zero %s", homes[0], homes[1])
		}
	})
}
