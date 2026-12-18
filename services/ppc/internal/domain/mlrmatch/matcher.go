package mlrmatch

import (
	"sort"
	"strings"
	"time"
)

// Input is everything one matcher pass needs. Entries are the status-5,
// non-pinned entries to (re)evaluate; Priors holds the stored match of entries
// referenced by a continuation but not in Entries.
type Input struct {
	Entries []Entry
	Plans   []PlanCandidate
	Demands []Demand
	Priors  map[string]Prior
}

// Match applies PLD-03 to every entry: R1 (SO + product), then R2 (continuation
// of an already matched entry), then R3 (machine + product). It stops at the
// first rule yielding exactly one plan item and never guesses: several
// candidates left after narrowing make the entry AMBIGUOUS. Entries are
// evaluated in date order so a continuation sees its predecessor's fresh result.
// Deterministic: the same input always gives the same results.
func Match(in Input) []Result {
	m := newMatcher(in)
	entries := append([]Entry(nil), in.Entries...)
	sort.SliceStable(entries, func(i, j int) bool {
		if !entries[i].Date.Equal(entries[j].Date) {
			return entries[i].Date.Before(entries[j].Date)
		}
		return entries[i].SysID < entries[j].SysID
	})
	out := make([]Result, 0, len(entries))
	for i := range entries {
		res := m.matchOne(&entries[i])
		m.fresh[entries[i].SysID] = freshResult{entry: entries[i], result: res}
		out = append(out, res)
	}
	return out
}

type freshResult struct {
	entry  Entry
	result Result
}

type matcher struct {
	plans     []PlanCandidate
	planByID  map[int64]*PlanCandidate
	demandsSO map[string][]Demand
	priors    map[string]Prior
	fresh     map[string]freshResult
}

func newMatcher(in Input) *matcher {
	m := &matcher{
		plans:     make([]PlanCandidate, 0, len(in.Plans)),
		planByID:  make(map[int64]*PlanCandidate, len(in.Plans)),
		demandsSO: make(map[string][]Demand),
		priors:    in.Priors,
		fresh:     make(map[string]freshResult, len(in.Entries)),
	}
	for _, p := range in.Plans {
		if p.Status == planStatusClosed {
			continue
		}
		m.plans = append(m.plans, p)
	}
	for i := range m.plans {
		m.planByID[m.plans[i].ID] = &m.plans[i]
	}
	for _, d := range in.Demands {
		key := normalize(d.ContractNo)
		if key == "" {
			continue
		}
		m.demandsSO[key] = append(m.demandsSO[key], d)
	}
	return m
}

func (m *matcher) matchOne(e *Entry) Result {
	base := Result{SysID: e.SysID, ProductID: e.ProductID}
	if e.ProductID == nil {
		return unmatched(base, ReasonNoProduct)
	}

	soDemands := m.demandsForEntry(e)
	var r1 []*PlanCandidate
	if len(soDemands) > 0 {
		r1 = narrow(e, m.r1Candidates(e, soDemands))
		if len(r1) == 1 {
			return matched(base, r1[0].ID, RuleSOProduct)
		}
	}
	if id, ok := m.r2(e); ok {
		return matched(base, id, RuleContinuation)
	}
	if len(soDemands) > 0 {
		// The SO is planned through a demand: R3 must not pull the entry onto
		// another order's plan item.
		if len(r1) > 1 {
			return ambiguous(base)
		}
		return unmatched(base, ReasonDemandNoPlan)
	}

	r3 := narrow(e, m.r3Candidates(e))
	switch {
	case len(r3) == 1:
		return matched(base, r3[0].ID, RuleMachine)
	case len(r3) > 1:
		return ambiguous(base)
	case e.Area == AreaTXT && strings.TrimSpace(e.SoNo) != "":
		return unmatched(base, ReasonNoDemand)
	default:
		return unmatched(base, ReasonNoPlan)
	}
}

// demandsForEntry returns the demands R1 applies to: TXT only, same contract
// number and same product.
func (m *matcher) demandsForEntry(e *Entry) []Demand {
	if e.Area != AreaTXT {
		return nil
	}
	var out []Demand
	for _, d := range m.demandsSO[normalize(e.SoNo)] {
		if d.ProductID == *e.ProductID {
			out = append(out, d)
		}
	}
	return out
}

func (m *matcher) r1Candidates(e *Entry, demands []Demand) []*PlanCandidate {
	ids := make(map[int64]bool, len(demands))
	for _, d := range demands {
		ids[d.ID] = true
	}
	var out []*PlanCandidate
	for i := range m.plans {
		p := &m.plans[i]
		if p.Type != planTypeFGDelivery || p.DemandID == nil || !ids[*p.DemandID] {
			continue
		}
		if inWindow(p, e.Date) {
			out = append(out, p)
		}
	}
	return out
}

// r2 follows mes_sys_id_ref: when the referenced entry is MATCHED or PINNED and
// has the same SO and item (code + shade), the continuation joins its plan item.
func (m *matcher) r2(e *Entry) (int64, bool) {
	ref := strings.TrimSpace(e.SysIDRef)
	if ref == "" {
		return 0, false
	}
	var prior Prior
	if f, ok := m.fresh[ref]; ok {
		prior = Prior{
			SysID: ref, SoNo: f.entry.SoNo, ItemCode: f.entry.ItemCode, ShadeCode: f.entry.ShadeCode,
			Status: f.result.Status, PlanItemID: f.result.PlanItemID,
		}
	} else if p, ok := m.priors[ref]; ok {
		prior = p
	} else {
		return 0, false
	}
	if prior.Status != StatusMatched && prior.Status != StatusPinned {
		return 0, false
	}
	if prior.PlanItemID == nil || m.planByID[*prior.PlanItemID] == nil {
		return 0, false
	}
	if normalize(prior.SoNo) != normalize(e.SoNo) ||
		normalize(prior.ItemCode) != normalize(e.ItemCode) ||
		normalize(prior.ShadeCode) != normalize(e.ShadeCode) {
		return 0, false
	}
	return *prior.PlanItemID, true
}

func (m *matcher) r3Candidates(e *Entry) []*PlanCandidate {
	if e.MachineID == nil {
		return nil
	}
	var out []*PlanCandidate
	for i := range m.plans {
		p := &m.plans[i]
		if p.ProductID != *e.ProductID || !typeAllowedR3(e.Area, p.Type) {
			continue
		}
		if !machineFits(p, e) || !inWindow(p, e.Date) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// typeAllowedR3: TXT may match any plan type; SPG only INTERMEDIATE / MTS.
func typeAllowedR3(area, planType string) bool {
	switch area {
	case AreaTXT:
		return true
	case AreaSPG:
		return planType == planTypeIntermediate || planType == planTypeMTS
	default:
		return false
	}
}

// machineFits: the plan's preferred machine is the MLR machine, or the plan has
// no preferred machine and the MLR machine belongs to the plan's machine group.
func machineFits(p *PlanCandidate, e *Entry) bool {
	if p.PreferredMachineID != nil {
		return *p.PreferredMachineID == *e.MachineID
	}
	return p.MachineGroupID != nil && e.MachineGroupID != nil && *p.MachineGroupID == *e.MachineGroupID
}

// narrow keeps the most specific candidates: first those whose preferred machine
// is the MLR machine, then those with a dated window (not just a month). It never
// picks among equals; the caller treats more than one survivor as ambiguous.
func narrow(e *Entry, cands []*PlanCandidate) []*PlanCandidate {
	if len(cands) <= 1 {
		return cands
	}
	if e.MachineID != nil {
		cands = keepIfAny(cands, func(p *PlanCandidate) bool {
			return p.PreferredMachineID != nil && *p.PreferredMachineID == *e.MachineID
		})
	}
	return keepIfAny(cands, func(p *PlanCandidate) bool { return p.PlannedStart != nil })
}

func keepIfAny(cands []*PlanCandidate, keep func(*PlanCandidate) bool) []*PlanCandidate {
	var kept []*PlanCandidate
	for _, c := range cands {
		if keep(c) {
			kept = append(kept, c)
		}
	}
	if len(kept) == 0 {
		return cands
	}
	return kept
}

// inWindow: with a planned start, start <= date <= start + duration days;
// without one, the plan month equals the entry month.
func inWindow(p *PlanCandidate, date time.Time) bool {
	d := dayOf(date)
	if p.PlannedStart != nil {
		start := dayOf(*p.PlannedStart)
		days := p.DurationDays
		if days < 1 {
			days = 1
		}
		end := start.AddDate(0, 0, days)
		return !d.Before(start) && !d.After(end)
	}
	return p.Month == d.Format("2006-01")
}

func dayOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func normalize(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

func matched(r Result, planItemID int64, rule string) Result {
	r.Status = StatusMatched
	r.PlanItemID = &planItemID
	r.Rule = rule
	return r
}

func unmatched(r Result, reason string) Result {
	r.Status = StatusUnmatched
	r.Reason = reason
	return r
}

func ambiguous(r Result) Result {
	r.Status = StatusAmbiguous
	return r
}
