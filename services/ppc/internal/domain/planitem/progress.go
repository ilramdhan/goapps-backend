package planitem

// Production progress of plan items and demands while work orders still live in
// the legacy MLR (PL006, PLD-04). Actual kg reaches a plan item through
// mlr_production_actual (TXT/TWT) or mlr_spg_actual (SPG NORMAL-doff transferred kg, PL010/PL012,
// PLD-05/06) -> last status-5 MLR on the same lot+machine -> the MLR's
// matched/pinned plan item (v_mlr_actual_allocation).

// Progress status values, derived at read time. They mirror the demand lifecycle
// words (PRD §3) but are NOT written to pd_status: moving the stored status is
// left to PL002 (PLD-04 item 4).
const (
	ProgressNotStarted = "NOT_STARTED"
	ProgressPartial    = "PARTIAL"
	ProgressFulfilled  = "FULFILLED"
)

// Progress is the actual-vs-target position of one plan item or demand.
type Progress struct {
	QtyTarget float64
	QtyActual float64
}

// QtyRemaining is the target not yet produced, clamped at zero (overrun is not
// negative remaining).
func (p Progress) QtyRemaining() float64 {
	if r := p.QtyTarget - p.QtyActual; r > 0 {
		return r
	}
	return 0
}

// Status classifies the progress: nothing produced, some, or the whole target.
// A non-positive target with any actual counts as fulfilled.
func (p Progress) Status() string {
	switch {
	case p.QtyActual <= 0:
		return ProgressNotStarted
	case p.QtyActual >= p.QtyTarget:
		return ProgressFulfilled
	default:
		return ProgressPartial
	}
}

// PlanItemProgress is the progress of one plan item plus the MLR entry currently
// feeding it (empty when no MLR is running for it).
type PlanItemProgress struct { //nolint:revive // Progress is the embedded value type; this one adds the plan-item context
	PlanItemID int64
	Progress
	RunningMachineNo string
	RunningLotNo     string
}

// DemandProgress is the progress of one demand, summed over its FG_DELIVERY plan
// items (INTERMEDIATE output is consumed upstream and does not fulfill a demand).
type DemandProgress struct {
	DemandID int64
	Progress
}

// UnallocatedActual counts MLR actuals that reached no plan item, by reason
// (NO_MLR, MLR_UNMATCHED, MLR_AMBIGUOUS, MLR_PENDING; SPG also NO_POSITION_MAP),
// for the PL008 screen.
type UnallocatedActual struct {
	Reason    string
	Rows      int64
	QtyBobbin float64
}
