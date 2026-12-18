package engine

import (
	"testing"

	"github.com/shopspring/decimal"
)

// D-107 (b), T026c1c: a component whose pec_amount IS NULL stores a NULL line in every branch that
// multiplies or divides P_AMOUNT (legacy NULL arithmetic), not only STS F (T026c1b). Totals use
// AmountOrZero, so take_home must equal the 0 variant.
func TestAmountNullBranches(t *testing.T) {
	att := AttRekap{"pay_tot": d("26"), "day_work": d("22"), "dirumahkan": d("2"), "sakit_75": d("1"),
		"shift": d("3"), "alpa": d("1")}
	setup := func(in *Input) {
		in.Workdays = intp(26)
		in.AttAdd = AttRekapAdd{"shift_add": d("3"), "pay_tot_add": d("5")}
		in.Sch = map[string]decimal.Decimal{"NW": d("2"), "NWS": d("2")}
		in.Additions = map[CompKey][]Addition{{CompT, 38}: {{Amount: d("200000")}}}
	}
	// D-branch ids whose legacy formula uses P_AMOUNT: NULL amount gives a NULL line.
	ids := []int{2, 40, 74, 101, 155, 201, 301, 401, 34, 134, 136, 8, 11, 12, 13, 15, 17}
	for _, id := range ids {
		for _, sts := range []string{"D", "F"} {
			k := CompKey{CompT, id}
			t.Run(k.String()+" "+sts+" NULL", func(t *testing.T) {
				in := tInput(att, EmpComponent{Key: k, Sts: sts, AmountNull: true})
				setup(&in)
				in.Rules = tRules{rules{legacy: true}}
				checkAmt(t, k.String(), lineOf(t, in, k), "")
			})
		}
	}
	t.Run("T074 D NULL vs zero keep 0 line", func(t *testing.T) {
		in := tInput(att, EmpComponent{Key: CompKey{CompT, 74}, Sts: "D"})
		setup(&in)
		checkAmt(t, "T074", lineOf(t, in, CompKey{CompT, 74}), "0")
	})
	t.Run("T002 D set", func(t *testing.T) {
		in := tInput(att, tc(2, "300000", "D"))
		setup(&in)
		checkAmt(t, "T002", tLine(t, in, 2), "260000")
	})

	// T10 sums ADD(38) with the T74 term; a NULL T74 amount drops that union branch (SUM skips NULL).
	t.Run("T10 T74 NULL uses ADD only", func(t *testing.T) {
		in := tInput(att, tc(10, "0", "F"), EmpComponent{Key: CompKey{CompT, 74}, Sts: "D", AmountNull: true})
		setup(&in)
		checkAmt(t, "T010", tLine(t, in, 10), "10526") // 200000 / 0.95 × 5/100 = 10526.3
	})
	t.Run("T10 T74 NULL without ADD is NULL", func(t *testing.T) {
		in := tInput(att, tc(10, "0", "F"), EmpComponent{Key: CompKey{CompT, 74}, Sts: "D", AmountNull: true})
		setup(&in)
		in.Additions = nil
		checkAmt(t, "T010", tLine(t, in, 10), "")
	})

	// Header BasicPay etc. keep NULL.
	t.Run("header NULL amounts", func(t *testing.T) {
		in := tInput(att)
		in.Components = []EmpComponent{
			{Key: CompKey{CompT, 1}, Sts: "F", AmountNull: true},
			{Key: CompKey{CompT, 2}, Sts: "F", AmountNull: true},
			tc(3, "150000", "F"),
		}
		res, err := Calculate(in)
		if err != nil {
			t.Fatal(err)
		}
		h := res.Header
		if h == nil {
			t.Fatal("no header")
		}
		if h.BasicPay != nil || h.TunjJabatan != nil {
			t.Errorf("BasicPay %v TunjJabatan %v, want NULL", h.BasicPay, h.TunjJabatan)
		}
		if h.TunjRumah == nil || !h.TunjRumah.Equal(d("150000")) {
			t.Errorf("TunjRumah %v, want 150000", h.TunjRumah)
		}
		if h.TunjTransport != nil {
			t.Errorf("TunjTransport %v, want NULL (absent)", h.TunjTransport)
		}
	})

	// DoD: NULL vs 0 changes only the stored row; take_home is identical.
	t.Run("take_home equal NULL vs 0", func(t *testing.T) {
		var homes []string
		for _, null := range []bool{true, false} {
			comps := []EmpComponent{{Key: CompKey{CompT, 1}, Amount: d("3000000"), Sts: "F"}}
			for _, id := range ids {
				for _, sts := range []string{"D"} {
					comps = append(comps, EmpComponent{Key: CompKey{CompT, id}, Sts: sts, AmountNull: null})
				}
			}
			in := baseInput("SOLO", "staff", "F", comps...)
			in.Att = att
			setup(&in)
			in.Rules = tRules{rules{legacy: true}}
			res, err := Calculate(in)
			if err != nil {
				t.Fatal(err)
			}
			homes = append(homes, res.Header.TakeHome.String())
		}
		if homes[0] != homes[1] {
			t.Errorf("take_home NULL %s != zero %s", homes[0], homes[1])
		}
	})
}
