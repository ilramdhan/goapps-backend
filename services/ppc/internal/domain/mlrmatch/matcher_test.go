package mlrmatch

import (
	"testing"
	"time"
)

func i64(v int64) *int64 { return &v }

func day(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func dptr(s string) *time.Time { t := day(s); return &t }

const (
	prodA = int64(100)
	prodB = int64(200)
	mc15  = int64(15)
	mc16  = int64(16)
	grp4  = int64(4)
)

func txtEntry(id, so string) Entry {
	return Entry{
		SysID: id, Area: AreaTXT, Date: day("2026-12-10"), SoNo: so, ItemCode: "PTY1", ShadeCode: "NL",
		ProductID: i64(prodA), MachineID: i64(mc15), MachineGroupID: i64(grp4),
	}
}

func fgPlan(id, demand int64) PlanCandidate {
	return PlanCandidate{
		ID: id, Type: planTypeFGDelivery, Status: "CONFIRMED", DemandID: i64(demand), ProductID: prodA,
		MachineGroupID: i64(grp4), Month: "2026-12", PlannedStart: dptr("2026-12-05"), DurationDays: 10,
	}
}

func TestMatch_Rules(t *testing.T) {
	demandSO1 := Demand{ID: 1, ContractNo: "LSC-1", ProductID: prodA}
	tests := []struct {
		name       string
		entry      Entry
		plans      []PlanCandidate
		demands    []Demand
		wantStatus string
		wantPlan   int64
		wantRule   string
		wantReason string
	}{
		{
			name: "R1 SO + product inside planned window", entry: txtEntry("E1", "lsc-1 "),
			plans: []PlanCandidate{fgPlan(10, 1)}, demands: []Demand{demandSO1},
			wantStatus: StatusMatched, wantPlan: 10, wantRule: RuleSOProduct,
		},
		{
			name: "R1 month window when plan has no start", entry: txtEntry("E1", "LSC-1"),
			plans: []PlanCandidate{{ID: 11, Type: planTypeFGDelivery, Status: "DRAFT", DemandID: i64(1),
				ProductID: prodA, Month: "2026-12"}},
			demands:    []Demand{demandSO1},
			wantStatus: StatusMatched, wantPlan: 11, wantRule: RuleSOProduct,
		},
		{
			name: "R1 ignores CLOSED plan -> DEMAND_NO_PLAN", entry: txtEntry("E1", "LSC-1"),
			plans:      []PlanCandidate{func() PlanCandidate { p := fgPlan(10, 1); p.Status = planStatusClosed; return p }()},
			demands:    []Demand{demandSO1},
			wantStatus: StatusUnmatched, wantReason: ReasonDemandNoPlan,
		},
		{
			name: "R1 outside window -> DEMAND_NO_PLAN, no fallback to R3", entry: func() Entry {
				e := txtEntry("E1", "LSC-1")
				e.Date = day("2026-12-25")
				return e
			}(),
			plans: []PlanCandidate{fgPlan(10, 1), {ID: 30, Type: planTypeMTS, Status: "DRAFT", ProductID: prodA,
				PreferredMachineID: i64(mc15), Month: "2026-12"}},
			demands:    []Demand{demandSO1},
			wantStatus: StatusUnmatched, wantReason: ReasonDemandNoPlan,
		},
		{
			name: "R1 narrows on preferred machine", entry: txtEntry("E1", "LSC-1"),
			plans: []PlanCandidate{fgPlan(10, 1), func() PlanCandidate {
				p := fgPlan(12, 1)
				p.PreferredMachineID = i64(mc15)
				return p
			}()},
			demands:    []Demand{demandSO1},
			wantStatus: StatusMatched, wantPlan: 12, wantRule: RuleSOProduct,
		},
		{
			name: "R1 narrows on dated window over month-only", entry: txtEntry("E1", "LSC-1"),
			plans: []PlanCandidate{fgPlan(10, 1), {ID: 13, Type: planTypeFGDelivery, Status: "DRAFT",
				DemandID: i64(1), ProductID: prodA, Month: "2026-12"}},
			demands:    []Demand{demandSO1},
			wantStatus: StatusMatched, wantPlan: 10, wantRule: RuleSOProduct,
		},
		{
			name: "R1 two equal plans -> AMBIGUOUS", entry: txtEntry("E1", "LSC-1"),
			plans:      []PlanCandidate{fgPlan(10, 1), fgPlan(14, 1)},
			demands:    []Demand{demandSO1},
			wantStatus: StatusAmbiguous,
		},
		{
			name: "SO demand for another product is not R1", entry: txtEntry("E1", "LSC-1"),
			plans:      []PlanCandidate{func() PlanCandidate { p := fgPlan(10, 1); p.ProductID = prodB; return p }()},
			demands:    []Demand{{ID: 1, ContractNo: "LSC-1", ProductID: prodB}},
			wantStatus: StatusUnmatched, wantReason: ReasonNoDemand,
		},
		{
			name: "no product -> NO_PRODUCT", entry: func() Entry { e := txtEntry("E1", "LSC-1"); e.ProductID = nil; return e }(),
			plans: []PlanCandidate{fgPlan(10, 1)}, demands: []Demand{demandSO1},
			wantStatus: StatusUnmatched, wantReason: ReasonNoProduct,
		},
		{
			name: "R3 MLR without SO, preferred machine", entry: txtEntry("E1", ""),
			plans: []PlanCandidate{{ID: 20, Type: planTypeMTS, Status: "DRAFT", ProductID: prodA,
				PreferredMachineID: i64(mc15), Month: "2026-12"}},
			wantStatus: StatusMatched, wantPlan: 20, wantRule: RuleMachine,
		},
		{
			name: "R3 machine group when no preferred machine", entry: txtEntry("E1", "LSC-9"),
			plans: []PlanCandidate{{ID: 21, Type: planTypeFGDelivery, Status: "DRAFT", ProductID: prodA,
				MachineGroupID: i64(grp4), Month: "2026-12"}},
			wantStatus: StatusMatched, wantPlan: 21, wantRule: RuleMachine,
		},
		{
			name: "R3 other preferred machine does not fit", entry: txtEntry("E1", ""),
			plans: []PlanCandidate{{ID: 22, Type: planTypeMTS, Status: "DRAFT", ProductID: prodA,
				PreferredMachineID: i64(mc16), MachineGroupID: i64(grp4), Month: "2026-12"}},
			wantStatus: StatusUnmatched, wantReason: ReasonNoPlan,
		},
		{
			name: "R3 SO not in demand and no plan -> NO_DEMAND", entry: txtEntry("E1", "LSC-9"),
			wantStatus: StatusUnmatched, wantReason: ReasonNoDemand,
		},
		{
			name: "R3 two group plans -> AMBIGUOUS", entry: txtEntry("E1", ""),
			plans: []PlanCandidate{
				{ID: 23, Type: planTypeMTS, Status: "DRAFT", ProductID: prodA, MachineGroupID: i64(grp4), Month: "2026-12"},
				{ID: 24, Type: planTypeMTS, Status: "DRAFT", ProductID: prodA, MachineGroupID: i64(grp4), Month: "2026-12"},
			},
			wantStatus: StatusAmbiguous,
		},
		{
			name: "SPG R3 skips FG_DELIVERY", entry: func() Entry { e := txtEntry("E1", "LSC-1"); e.Area = AreaSPG; return e }(),
			plans: []PlanCandidate{
				{ID: 25, Type: planTypeFGDelivery, Status: "DRAFT", ProductID: prodA, PreferredMachineID: i64(mc15), Month: "2026-12"},
				{ID: 26, Type: planTypeIntermediate, Status: "DRAFT", ProductID: prodA, PreferredMachineID: i64(mc15), Month: "2026-12"},
			},
			demands:    []Demand{demandSO1},
			wantStatus: StatusMatched, wantPlan: 26, wantRule: RuleMachine,
		},
		{
			name: "unknown machine -> NO_PLAN", entry: func() Entry { e := txtEntry("E1", ""); e.MachineID = nil; return e }(),
			plans: []PlanCandidate{{ID: 20, Type: planTypeMTS, Status: "DRAFT", ProductID: prodA,
				PreferredMachineID: i64(mc15), Month: "2026-12"}},
			wantStatus: StatusUnmatched, wantReason: ReasonNoPlan,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Match(Input{Entries: []Entry{tt.entry}, Plans: tt.plans, Demands: tt.demands})
			if len(got) != 1 {
				t.Fatalf("want 1 result, got %d", len(got))
			}
			assertResult(t, got[0], tt.wantStatus, tt.wantPlan, tt.wantRule, tt.wantReason)
		})
	}
}

func assertResult(t *testing.T, r Result, status string, plan int64, rule, reason string) {
	t.Helper()
	if r.Status != status || r.Rule != rule || r.Reason != reason {
		t.Fatalf("got status=%s rule=%s reason=%s, want %s/%s/%s", r.Status, r.Rule, r.Reason, status, rule, reason)
	}
	switch {
	case plan == 0 && r.PlanItemID != nil:
		t.Fatalf("want no plan item, got %d", *r.PlanItemID)
	case plan != 0 && (r.PlanItemID == nil || *r.PlanItemID != plan):
		t.Fatalf("want plan item %d, got %v", plan, r.PlanItemID)
	}
}

// R2: two plans make R1 ambiguous for the continuation, but its predecessor is
// already linked (here: pinned), so the continuation follows it.
func TestMatch_R2_ContinuationFollowsPrior(t *testing.T) {
	cont := txtEntry("E2", "LSC-1")
	cont.SysIDRef = "E1"
	in := Input{
		Entries: []Entry{cont},
		Plans:   []PlanCandidate{fgPlan(10, 1), fgPlan(14, 1)},
		Demands: []Demand{{ID: 1, ContractNo: "LSC-1", ProductID: prodA}},
		Priors: map[string]Prior{"E1": {SysID: "E1", SoNo: "LSC-1", ItemCode: "pty1", ShadeCode: "nl",
			Status: StatusPinned, PlanItemID: i64(14)}},
	}
	assertResult(t, Match(in)[0], StatusMatched, 14, RuleContinuation, "")

	// Same predecessor but another item: no R2, stays ambiguous.
	in.Priors["E1"] = Prior{SysID: "E1", SoNo: "LSC-1", ItemCode: "PTY2", ShadeCode: "NL",
		Status: StatusMatched, PlanItemID: i64(14)}
	assertResult(t, Match(in)[0], StatusAmbiguous, 0, "", "")

	// Predecessor only AMBIGUOUS: no R2.
	in.Priors["E1"] = Prior{SysID: "E1", SoNo: "LSC-1", ItemCode: "PTY1", ShadeCode: "NL", Status: StatusAmbiguous}
	assertResult(t, Match(in)[0], StatusAmbiguous, 0, "", "")
}

// R2 inside one batch: the predecessor (earlier date) is matched first and the
// continuation reads that fresh result, even though it is listed first.
func TestMatch_R2_SameBatchOrderedByDate(t *testing.T) {
	first := txtEntry("E1", "LSC-1")
	first.Date = day("2026-12-06")
	cont := txtEntry("E2", "LSC-1")
	cont.SysIDRef = "E1"
	cont.Date = day("2026-12-20") // outside plan 10's window, so R1 finds nothing
	in := Input{
		Entries: []Entry{cont, first},
		Plans:   []PlanCandidate{fgPlan(10, 1)},
		Demands: []Demand{{ID: 1, ContractNo: "LSC-1", ProductID: prodA}},
	}
	got := Match(in)
	byID := map[string]Result{got[0].SysID: got[0], got[1].SysID: got[1]}
	assertResult(t, byID["E1"], StatusMatched, 10, RuleSOProduct, "")
	assertResult(t, byID["E2"], StatusMatched, 10, RuleContinuation, "")
}

func TestMatch_WindowEdges(t *testing.T) {
	p := fgPlan(10, 1) // 2026-12-05 + 10 days
	cases := map[string]bool{"2026-12-04": false, "2026-12-05": true, "2026-12-15": true, "2026-12-16": false}
	for d, want := range cases {
		if got := inWindow(&p, day(d)); got != want {
			t.Errorf("inWindow(%s) = %v, want %v", d, got, want)
		}
	}
}

func TestMatch_Deterministic(t *testing.T) {
	in := Input{
		Entries: []Entry{txtEntry("E3", "LSC-1"), txtEntry("E1", "LSC-1"), txtEntry("E2", "")},
		Plans:   []PlanCandidate{fgPlan(10, 1)},
		Demands: []Demand{{ID: 1, ContractNo: "LSC-1", ProductID: prodA}},
	}
	a, b := Match(in), Match(in)
	for i := range a {
		if a[i].SysID != b[i].SysID || a[i].Status != b[i].Status {
			t.Fatalf("non-deterministic at %d: %+v vs %+v", i, a[i], b[i])
		}
	}
	if a[0].SysID != "E1" || a[1].SysID != "E2" || a[2].SysID != "E3" {
		t.Fatalf("want results ordered by date then id, got %s %s %s", a[0].SysID, a[1].SysID, a[2].SysID)
	}
}
