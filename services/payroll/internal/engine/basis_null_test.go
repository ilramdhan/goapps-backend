package engine

import "testing"

// tcNull is a T row whose pec_amount IS NULL (loader: Amount 0, AmountNull).
func tcNull(id int, sts string) EmpComponent {
	return EmpComponent{Key: CompKey{CompT, id}, Sts: sts, AmountNull: true}
}

// D-107 (b): legacy C_GPTUNJTETAP is SUM(MPCE_AMOUNT); when every TETAP row has a NULL amount the
// basis is NULL and BPJS T/P 11–18 are NULL instead of the min-clamped value. One non-NULL amount
// keeps the current behavior (NULL rows count as nothing in the SUM).
func TestBPJSTetapAllNull(t *testing.T) {
	bpjsKeys := []CompKey{{CompT, 11}, {CompT, 12}, {CompT, 13}, {CompT, 15}, {CompT, 17}}
	for id := 11; id <= 18; id++ {
		bpjsKeys = append(bpjsKeys, CompKey{CompP, id})
	}
	bpjsRows := func(sts string) []EmpComponent {
		out := make([]EmpComponent, 0, len(bpjsKeys))
		for _, k := range bpjsKeys {
			out = append(out, EmpComponent{Key: k, Amount: d("0.01"), Sts: sts})
		}
		return out
	}
	allNull := []EmpComponent{tcNull(1, "F"), tcNull(2, "F"), tcNull(7, "F"), tcNull(55, "F")}
	allNullJan := append(append([]EmpComponent{}, allNull...), tcNull(901, "F"))
	oneSet := []EmpComponent{tcNull(1, "F"), tc(2, "300000", "F"), tcNull(7, "F")}
	oneSetJan := append(append([]EmpComponent{}, oneSet...), tc(901, "300000", "F"))
	att := AttRekap{"pay_tot": d("26"), "dirumahkan": d("0")}
	cases := []struct {
		name  string
		yymm  int
		tetap []EmpComponent
		sts   string
		want  string // "" = NULL
	}{
		{"all NULL F", 202612, allNull, "F", ""},
		{"all NULL D", 202612, allNull, "D", ""},
		{"all NULL F January (T901 row NULL)", 202601, allNullJan, "F", ""},
		// January KES basis = JAN_BASE 300000 < min → 25922, same as the other rows
		{"one set F January → min clamp", 202601, oneSetJan, "F", "25922"},
		// Σ = 300000 < min 2592154 → min × 1% = 25921.54 → 25922
		{"one set F → min clamp", 202612, oneSet, "F", "25922"},
		// TETAP_D = 300000/30×26 = 260000 < min → 25922
		{"one set D → min clamp", 202612, oneSet, "D", "25922"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			comps := append(append([]EmpComponent{}, c.tetap...), bpjsRows(c.sts)...)
			in := baseInput("SOLO", "staff", "F", comps...)
			in.Period.YYMM = c.yymm
			in.Att = att
			in.Rules = tRules{rules{legacy: true}}
			for _, k := range bpjsKeys {
				checkAmt(t, k.String(), lineOf(t, in, k), c.want)
			}
		})
	}
}

// D-107 (b): the same SUM pattern for JAN_BASE (T901) and the overtime rates (C_RATEOT*, C_GAPOK).
func TestBasisNullAmounts(t *testing.T) {
	t.Run("JAN_BASE NULL → T15 January NULL", func(t *testing.T) {
		in := tInput(AttRekap{"pay_tot": d("30")}, tcNull(901, "F"), tc(15, "0.04", "F"))
		in.Period.YYMM = 202601
		checkAmt(t, "T015", tLine(t, in, 15), "")
	})
	t.Run("JAN_BASE set → T15 January clamped", func(t *testing.T) {
		in := tInput(AttRekap{"pay_tot": d("30")}, tc(901, "13000000", "F"), tc(15, "0.04", "F"))
		in.Period.YYMM = 202601
		checkAmt(t, "T015", tLine(t, in, 15), "480000")
	})
	t.Run("basis flags", func(t *testing.T) {
		in := baseInput("SOLO", "staff", "F", tcNull(1, "F"), tcNull(7, "F"), tcNull(55, "F"), tc(2, "100", "F"))
		b, err := computeBasis(in)
		if err != nil {
			t.Fatal(err)
		}
		if b.hasGapok || b.hasOTOpr || b.hasRateOT || !b.hasTetap || b.rateJam != nil {
			t.Errorf("gapok=%v otopr=%v rateot=%v tetap=%v rateJam=%v, want false false false true nil",
				b.hasGapok, b.hasOTOpr, b.hasRateOT, b.hasTetap, b.rateJam)
		}
		// GAPOK_STS and the recap join look at the T1 row, not its amount (C_ATT_REKAP).
		if b.GapokSts != "F" {
			t.Errorf("GapokSts = %q, want F", b.GapokSts)
		}
	})
}

// D-107 (b) outputs: C_GAPOK NULL → P4 D NULL (SOLO and JAKARTA); C_RATEOT* NULL → OT lines NULL.
func TestNullAmountOutputs(t *testing.T) {
	att := AttRekap{"pay_tot": d("26"), "alpa": d("1"), "ijin": d("1"), "otiw_decr": d("0"), "lembur_1": d("4"), "lembur_2": d("4")}
	nullOT := func(in *Input) { // T1/T7/T55 rows present, amounts NULL
		in.Components = append([]EmpComponent{tcNull(1, "F"), tcNull(7, "F"), tcNull(55, "F")}, in.Components[3:]...)
	}
	cases := []struct {
		name string
		key  CompKey
		mod  func(*Input)
		comp EmpComponent
		want string
	}{
		{"P4 SOLO T1 NULL → NULL", CompKey{CompP, 4}, nil, pc(4, "0", "D"), ""},
		{"P4 JAKARTA T1 NULL → NULL", CompKey{CompP, 4}, func(in *Input) { in.Division = divJakarta; in.Workdays = intp(22) }, pc(4, "0", "D"), ""},
		{"P4 JAKARTA T1 NULL no rekap → NULL", CompKey{CompP, 4}, func(in *Input) {
			in.Division = divJakarta
			in.Workdays = intp(22)
			in.Att = nil
		}, pc(4, "0", "D"), ""},
		{"T21 opr all NULL → NULL", CompKey{CompT, 21}, nullOT, tc(21, "0", "D"), ""},
		// only T7 set: 300000/173×4×1.5 = 10404.62
		{"T21 opr one set", CompKey{CompT, 21}, func(in *Input) { nullOT(in); in.Components[1] = tc(7, "300000", "F") }, tc(21, "0", "D"), "10405"},
		{"T22 JAKARTA T1 NULL → NULL", CompKey{CompT, 22}, func(in *Input) { nullOT(in); in.Division = divJakarta; in.Components[1] = tc(7, "300000", "F") }, tc(22, "0", "D"), ""},
		{"T20 exec T1..T4 NULL → NULL", CompKey{CompT, 20}, func(in *Input) {
			nullOT(in)
			in.Emp.Level = "Executive"
			in.Components[1] = tc(7, "300000", "F")
			in.Additions = map[CompKey][]Addition{{CompT, 20}: {{Amount: d("10")}}}
		}, tc(20, "0", "D"), ""},
		{"T6 RATEOTOPR all NULL → NULL", CompKey{CompT, 6}, nullOT, tc(6, "0.0877", "D"), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var in Input
			if c.key.Type == CompP {
				in = tInput(cloneRekap(att), c.comp)
				in.Components[0] = tcNull(1, "F")
			} else {
				in = otInput(cloneRekap(att), c.comp)
			}
			if c.mod != nil {
				c.mod(&in)
			}
			checkAmt(t, c.name, lineOf(t, in, c.key), c.want)
		})
	}
}
