// Package mlrmatch matches legacy MLR entries to plan items (PL005, PLD-03).
// While work orders still live in the MLR app, an MLR entry that runs on a
// machine (status 5) is the link between a plan item and its bobbin actuals.
package mlrmatch

import "time"

// Match status values (mes_match_status).
const (
	StatusMatched   = "MATCHED"
	StatusUnmatched = "UNMATCHED"
	StatusAmbiguous = "AMBIGUOUS"
	StatusPinned    = "PINNED"
)

// Rule values (mes_match_rule), set only when MATCHED.
const (
	RuleSOProduct    = "R1"
	RuleContinuation = "R2"
	RuleMachine      = "R3"
)

// Reason values (mes_match_reason), set only when UNMATCHED.
const (
	ReasonNoProduct    = "NO_PRODUCT"
	ReasonNoDemand     = "NO_DEMAND"
	ReasonDemandNoPlan = "DEMAND_NO_PLAN"
	ReasonNoPlan       = "NO_PLAN"
)

// Areas and MLR status relevant to matching.
const (
	AreaTXT       = "TXT"
	AreaSPG       = "SPG"
	StatusRunning = "5"
)

// Plan item fields the matcher reads. Kept as plain strings so this package
// stays independent of the planitem aggregate.
const (
	planTypeFGDelivery   = "FG_DELIVERY"
	planTypeIntermediate = "INTERMEDIATE"
	planTypeMTS          = "MTS"
	planStatusClosed     = "CLOSED"
)

// Entry is one MLR entry to evaluate. ProductID is the finance product resolved
// from (ItemCode, ShadeCode); MachineID / MachineGroupID come from the PPC
// machine master by (machine no, area) and are nil when the machine is unknown.
type Entry struct {
	SysID          string
	Area           string
	Date           time.Time
	SoNo           string
	ItemCode       string
	ShadeCode      string
	SysIDRef       string
	ProductID      *int64
	MachineID      *int64
	MachineGroupID *int64
}

// Prior is the stored match of an entry outside the evaluated batch, used by R2
// when a continuation refers to it.
type Prior struct {
	SysID      string
	SoNo       string
	ItemCode   string
	ShadeCode  string
	Status     string
	PlanItemID *int64
}

// PlanCandidate is a plan item the matcher may link to.
type PlanCandidate struct {
	ID                 int64
	Type               string
	Status             string
	DemandID           *int64
	ProductID          int64
	PreferredMachineID *int64
	MachineGroupID     *int64
	Month              string // YYYY-MM
	PlannedStart       *time.Time
	DurationDays       int
}

// Demand is the slice of a demand R1 needs.
type Demand struct {
	ID         int64
	ContractNo string
	ProductID  int64
}

// Result is the outcome for one entry. PlanItemID and Rule are set only for
// MATCHED; Reason only for UNMATCHED.
type Result struct {
	SysID      string
	Status     string
	PlanItemID *int64
	Rule       string
	Reason     string
	ProductID  *int64
}

// EntryView is one MLR entry with its stored match result and the linked plan
// item, as shown on the MLR match screen (PL008).
type EntryView struct {
	SysID          string
	TransNo        string
	Area           string
	Date           time.Time
	MachineNo      string
	LotNo          string
	SoNo           string
	ItemCode       string
	ShadeCode      string
	ItemDesc       string
	Qty            string // decimal text, as stored
	MlrStatus      string
	SysIDRef       string
	MatchStatus    string
	MatchRule      string
	MatchReason    string
	PlanItemID     *int64
	PlanItemType   string
	PlanItemStatus string
	PlanItemMonth  string
	MatchedAt      *time.Time
	PinnedAt       *time.Time
	PinnedBy       int64
}

// ListFilter selects the entries of the MLR match screen. Empty fields do not
// filter. Entries in scope are the status-5 TXT/SPG ones plus PINNED ones.
type ListFilter struct {
	Page        int32
	PageSize    int32
	MatchStatus string
	MatchReason string
	Area        string
	Month       string // YYYY-MM of mes_date
	Search      string
	PlanItemID  *int64
}

// Offset is the SQL offset of the requested page.
func (f *ListFilter) Offset() int32 { return (f.Page - 1) * f.PageSize }

// StatusCounts counts entries by match status for the same filter, ignoring
// the MatchStatus filter itself so tab counts stay stable.
type StatusCounts struct {
	Matched      int64
	Unmatched    int64
	Ambiguous    int64
	Pinned       int64
	NotEvaluated int64
}

// ListResult is one page of entries plus paging and status counts.
type ListResult struct {
	Items       []EntryView
	TotalItems  int64
	TotalPages  int32
	CurrentPage int32
	PageSize    int32
	Counts      StatusCounts
}
