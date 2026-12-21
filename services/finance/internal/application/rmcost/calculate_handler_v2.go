// Package rmcost — V2 calculation handler. Runs the V2 per-detail engine,
// snapshots intermediates to cst_rm_cost_detail, and persists V2 columns on
// cst_rm_cost. V2 is the sole production RM cost calculation path.
package rmcost

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	appgroup "github.com/mutugading/goapps-backend/services/finance/internal/application/rmgroup"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/rmcost"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/rmgroup"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

// SourceDataReader loads the per-stage consumption/stock/PO records that feed the
// landed-cost engine. Implementations read from `cst_item_cons_stk_po` filtered
// to (period, item_codes) and return the per-stage qty/val pointers needed by
// rmcost.AggregateRates.
type SourceDataReader interface {
	FetchRateInputs(ctx context.Context, period string, itemCodes []string) ([]rmcost.RateInputs, int, error)
	// FetchItemUOMs returns a map of item_code -> uom for the given period, for
	// items whose uom column is non-empty in the sync feed. Used as a fallback
	// when the rm_group detail rows were created without a UOM.
	FetchItemUOMs(ctx context.Context, period string, itemCodes []string) (map[string]string, error)
}

// pickGroupUOM returns the UOM code from the first non-dummy detail whose
// UOMCode is non-empty. Returns "" when no candidate exists.
func pickGroupUOM(details []*rmgroup.Detail) string {
	for _, d := range details {
		if d.IsDummy() {
			continue
		}
		if u := d.UOMCode(); u != "" {
			return u
		}
	}
	return ""
}

// V2SourceReader fetches per-(item, grade) source qty/val for the V2 engine.
// Implemented by postgres.SyncDataRepository.
type V2SourceReader interface {
	FetchSourceQtyByItemGrade(ctx context.Context, period string, keys []postgres.ItemGradeKey) (map[postgres.ItemGradeKey]postgres.V2SourceQty, error)
}

// CalculateHandlerV2 runs the V2 engine for one group head + period.
type CalculateHandlerV2 struct {
	groupRepo      rmgroup.Repository
	costRepo       rmcost.Repository
	costDetailRepo rmcost.CostDetailRepository
	source         V2SourceReader
	uomSource      SourceDataReader // reused for FetchItemUOMs fallback
}

// NewCalculateHandlerV2 constructs the V2 handler.
func NewCalculateHandlerV2(
	groupRepo rmgroup.Repository,
	costRepo rmcost.Repository,
	costDetailRepo rmcost.CostDetailRepository,
	source V2SourceReader,
	uomSource SourceDataReader,
) *CalculateHandlerV2 {
	return &CalculateHandlerV2{
		groupRepo:      groupRepo,
		costRepo:       costRepo,
		costDetailRepo: costDetailRepo,
		source:         source,
		uomSource:      uomSource,
	}
}

// HandleOneGroup runs the V2 engine for a single group head and period.
// Returns the upserted Cost row. Detail snapshots are persisted via UpsertAll.
// jobID and reason are attached to the history record; pass nil/TriggerManualUI
// for direct (non-worker) invocations.
func (h *CalculateHandlerV2) HandleOneGroup(
	ctx context.Context,
	headID uuid.UUID,
	period, calculatedBy string,
	jobID *uuid.UUID,
	reason rmcost.HistoryTriggerReason,
) (*rmcost.Cost, error) {
	if err := h.validateInputs(period, calculatedBy); err != nil {
		return nil, err
	}
	head, details, freeze, err := h.loadHeadAndDetails(ctx, headID, period)
	if err != nil {
		return nil, err
	}
	outs, itemCodes, err := h.computeDetailOutputs(ctx, period, details)
	if err != nil {
		return nil, err
	}
	totals := AggregateGroupTotals(outs)

	existing, err := h.fetchExistingCost(ctx, period, head.Code().String())
	if err != nil {
		return nil, err
	}
	simRate := simRateFromExisting(existing)
	mdv := mdvFromExisting(existing)

	hv2 := headerInputsV2FromHead(head, simRate, mdv)
	proj := ComputeMarketingProjections(totals, hv2)
	costSim := ComputeSimulation(simRate, hv2)
	costVal, valUsed := SelectValuationWithFlag(totals, hv2.ValuationFlag)
	costMkt, mktUsed := SelectMarketingWithFlag(proj, hv2.MarketingFlag)
	costVal, valUsed = applyInitFlag(head.FlagValuation(), head.InitValValuation(), costVal, valUsed)
	costMkt, mktUsed = applyInitFlag(head.FlagMarketing(), head.InitValMarketing(), costMkt, mktUsed)
	costSim, _ = applyInitFlag(head.FlagSimulation(), head.InitValSimulation(), costSim, "")

	uomCode := h.resolveGroupUOM(ctx, period, details, itemCodes)

	calcTime := time.Now()
	cost, err := h.buildOrApplyCost(existing, head, period, uomCode, totals, proj, hv2, costVal, costMkt, costSim, valUsed, mktUsed, calculatedBy)
	if err != nil {
		return nil, err
	}
	hist := buildHistoryV2(cost, head, totals, len(outs), jobID, reason, calculatedBy, calcTime)
	if err := h.costRepo.Upsert(ctx, cost, hist); err != nil {
		return nil, fmt.Errorf("upsert cost: %w", err)
	}
	costDetails, err := rebuildCostDetailsWithCostID(details, outs, head.ID(), cost.ID(), period, calculatedBy)
	if err != nil {
		return nil, err
	}
	if err := h.costDetailRepo.UpsertAll(ctx, cost.ID(), costDetails); err != nil {
		return nil, fmt.Errorf("upsert cost details: %w", err)
	}
	if err := h.freezeInheritedSnapshots(ctx, freeze, calculatedBy); err != nil {
		return nil, err
	}
	return cost, nil
}

func (h *CalculateHandlerV2) validateInputs(period, calculatedBy string) error {
	if err := rmcost.ValidatePeriod(period); err != nil {
		return err
	}
	if calculatedBy == "" {
		return rmcost.ErrEmptyCalculatedBy
	}
	return nil
}

// periodFreeze carries the resolved-but-inherited snapshots of one
// calculation: the snapshots the period read fell back to because period P
// had no exact row yet. Freeze-on-calc persists them as P's exact rows once
// the calculation has been stored.
type periodFreeze struct {
	head             *rmgroup.HeadPeriodSnapshot
	headInherited    string
	details          []*rmgroup.DetailPeriodSnapshot
	detailsInherited []string
}

// loadHeadAndDetails loads the group config used to calculate one period.
// It is a period-aware read through the shared carry-forward chain
// (appgroup.ResolveHeadSnapshot / ResolveDetailSnapshots): the exact period
// snapshot when present, otherwise the latest earlier period's snapshot,
// otherwise the anchor row. For the latest period with an exact row this is
// byte-identical to reading the anchor row directly, because the
// write-through rule (update_handler.go / update_item_handler.go) keeps the
// anchor row and the latest-period snapshot in sync on every edit. The
// returned periodFreeze lists every inherited snapshot for freeze-on-calc.
func (h *CalculateHandlerV2) loadHeadAndDetails(
	ctx context.Context, headID uuid.UUID, period string,
) (*rmgroup.Head, []*rmgroup.Detail, *periodFreeze, error) {
	anchor, err := h.groupRepo.GetHeadByID(ctx, headID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load head: %w", err)
	}
	headSnap, headInherited, err := appgroup.ResolveHeadSnapshot(ctx, h.groupRepo, anchor, period)
	if err != nil {
		return nil, nil, nil, err
	}
	head, err := appgroup.OverlayHeadFromSnapshot(anchor, headSnap)
	if err != nil {
		return nil, nil, nil, err
	}
	freeze := &periodFreeze{}
	if headInherited != "" {
		freeze.head, freeze.headInherited = headSnap, headInherited
	}

	anchorDetails, err := h.groupRepo.ListActiveDetailsByHeadID(ctx, headID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("list details: %w", err)
	}
	resolved, err := appgroup.ResolveDetailSnapshots(ctx, h.groupRepo, headID, anchorDetails, period)
	if err != nil {
		return nil, nil, nil, err
	}
	details := make([]*rmgroup.Detail, len(anchorDetails))
	for i, d := range anchorDetails {
		merged, err := appgroup.OverlayDetailFromSnapshot(d, resolved[i].Snapshot)
		if err != nil {
			return nil, nil, nil, err
		}
		details[i] = merged
		if resolved[i].InheritedFrom != "" {
			freeze.details = append(freeze.details, resolved[i].Snapshot)
			freeze.detailsInherited = append(freeze.detailsInherited, resolved[i].InheritedFrom)
		}
	}
	return head, details, freeze, nil
}

// freezeInheritedSnapshots persists every inherited snapshot used by this
// calculation as the exact row for its period (is_backfilled = true,
// carried_from_period = source period, NULL when inherited from the anchor),
// so later edits to earlier periods or to the anchor no longer change an
// already-calculated period. Runs after the cost rows are stored, and uses
// insert-if-absent so it is idempotent across recalculations and never
// overwrites an exact row written concurrently by a real edit.
func (h *CalculateHandlerV2) freezeInheritedSnapshots(ctx context.Context, f *periodFreeze, frozenBy string) error {
	if f == nil {
		return nil
	}
	if frozen := appgroup.FrozenHeadCopy(f.head, f.headInherited, frozenBy); frozen != nil {
		if _, err := h.groupRepo.InsertHeadPeriodIfAbsent(ctx, frozen); err != nil {
			return fmt.Errorf("freeze head period snapshot: %w", err)
		}
	}
	for i, snap := range f.details {
		frozen := appgroup.FrozenDetailCopy(snap, f.detailsInherited[i], frozenBy)
		if frozen == nil {
			continue
		}
		if _, err := h.groupRepo.InsertDetailPeriodIfAbsent(ctx, frozen); err != nil {
			return fmt.Errorf("freeze detail period snapshot: %w", err)
		}
	}
	return nil
}

// computeDetailOutputs builds the per-(item, grade) source-key list, fetches
// V2 source quantities, and returns per-detail engine outputs plus the
// flattened item-code list (used for UOM fallback).
func (h *CalculateHandlerV2) computeDetailOutputs(
	ctx context.Context, period string, details []*rmgroup.Detail,
) ([]DetailOutput, []string, error) {
	keys := make([]postgres.ItemGradeKey, 0, len(details))
	itemCodes := make([]string, 0, len(details))
	for _, d := range details {
		if d.IsDummy() {
			continue
		}
		keys = append(keys, postgres.ItemGradeKey{
			ItemCode:  d.ItemCode().String(),
			GradeCode: d.GradeCode(),
		})
		itemCodes = append(itemCodes, d.ItemCode().String())
	}
	srcMap, err := h.source.FetchSourceQtyByItemGrade(ctx, period, keys)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch v2 source: %w", err)
	}
	outs := make([]DetailOutput, 0, len(details))
	for _, d := range details {
		if d.IsDummy() {
			continue
		}
		key := postgres.ItemGradeKey{ItemCode: d.ItemCode().String(), GradeCode: d.GradeCode()}
		src := srcMap[key]
		in := detailInputsFromGroupDetail(d)
		outs = append(outs, ComputeDetail(in, V2SourceFromPG(src)))
	}
	return outs, itemCodes, nil
}

func (h *CalculateHandlerV2) fetchExistingCost(ctx context.Context, period, code string) (*rmcost.Cost, error) {
	existing, err := h.costRepo.GetByPeriodAndCode(ctx, period, code)
	if err != nil && !errors.Is(err, rmcost.ErrNotFound) {
		return nil, fmt.Errorf("lookup existing cost: %w", err)
	}
	return existing, nil
}

// simRateFromExisting preserves the user-edited simulation rate across recalcs.
func simRateFromExisting(existing *rmcost.Cost) float64 {
	if existing == nil || existing.V2Inputs() == nil || existing.V2Inputs().SimulationRate == nil {
		return 0
	}
	return *existing.V2Inputs().SimulationRate
}

// mdvFromExisting preserves the user-edited marketing_default_value across
// full recalcs. The "Edit Inputs" drawer writes this as a period snapshot on
// cst_rm_cost, and a full recalc must not silently overwrite it with the
// master group head's default — see headerInputsV2FromHead. Returns 0 (no
// override) when the existing cost row has none set, mirroring
// simRateFromExisting.
func mdvFromExisting(existing *rmcost.Cost) float64 {
	if existing == nil || existing.V2Inputs() == nil || existing.V2Inputs().MarketingDefaultValue == nil {
		return 0
	}
	return *existing.V2Inputs().MarketingDefaultValue
}

// resolveGroupUOM picks the group UOM from details, falling back to the sync
// feed when no detail carries one.
func (h *CalculateHandlerV2) resolveGroupUOM(
	ctx context.Context, period string, details []*rmgroup.Detail, itemCodes []string,
) string {
	uomCode := pickGroupUOM(details)
	if uomCode != "" || len(itemCodes) == 0 {
		return uomCode
	}
	uoms, err := h.uomSource.FetchItemUOMs(ctx, period, itemCodes)
	if err != nil {
		return ""
	}
	for _, c := range itemCodes {
		if u := uoms[c]; u != "" {
			return u
		}
	}
	return ""
}

// buildOrApplyCost loads existing or creates a new Cost, then attaches V2 inputs/rates.
func (h *CalculateHandlerV2) buildOrApplyCost(
	existing *rmcost.Cost,
	head *rmgroup.Head,
	period, uomCode string,
	totals GroupTotals,
	proj MarketingProjections,
	hv2 HeaderInputsV2,
	costVal, costMkt, costSim float64,
	valUsed, mktUsed string,
	calculatedBy string,
) (*rmcost.Cost, error) {
	// Build a V1-Computed shim with the V2 cost values so existing schema fields
	// (cost_val/cost_mark/cost_sim, flag_*_used) stay populated for back-compat.
	// FlagValuationUsed now carries the V2 engine's resolved cascade flag
	// (CL/SL/FL/AUTO→resolved), not the V1 enum (CONS/STORES/…) that was
	// written before ENG-RM-01/P3. Both flag_valuation_used and
	// valuation_flag_v2 are independently correct — they serve different
	// consumers (V1 back-compat vs V2 detail).
	v1Computed := rmcost.Computed{
		Rates:          rmcost.StageRates{}, // V1 stages unused in V2 path
		CostValuation:  costVal,
		CostMarketing:  costMkt,
		CostSimulation: costSim,
		FlagValuation:  rmcost.Stage(head.FlagValuation()),
		FlagMarketing:  rmcost.Stage(head.FlagMarketing()),
		FlagSimulation: rmcost.Stage(head.FlagSimulation()),
		// flag_valuation_used column — the flag the V2 cascade actually applied.
		FlagValuationUsed:  rmcost.Stage(valUsed),
		FlagMarketingUsed:  rmcost.Stage(mktUsed),
		FlagSimulationUsed: rmcost.Stage(head.FlagSimulation()),
	}

	v2In := rmcost.V2Inputs{
		MarketingFreightRate:    nilIfZero(hv2.MarketingFreightRate),
		MarketingAntiDumpingPct: nilIfZero(hv2.MarketingAntiDumpingPct),
		MarketingDutyPct:        nilIfZero(hv2.MarketingDutyPct),
		MarketingTransportRate:  nilIfZero(hv2.MarketingTransportRate),
		MarketingDefaultValue:   nilIfZero(hv2.MarketingDefaultValue),
		SimulationRate:          nilIfZero(hv2.SimulationRate),
		ValuationFlag:           hv2.ValuationFlag,
		MarketingFlag:           hv2.MarketingFlag,
	}
	v2Rates := rmcost.V2Rates{
		CR: nilIfZero(totals.CR), SR: nilIfZero(totals.SR), PR: nilIfZero(totals.PR),
		CL: nilIfZero(totals.CL), SL: nilIfZero(totals.SL), FL: nilIfZero(totals.FL),
		SP: nilIfZero(proj.SP), PP: nilIfZero(proj.PP), FP: nilIfZero(proj.FP),
	}

	if existing != nil {
		if err := existing.ApplyComputed(v1Computed, calculatedBy); err != nil {
			return nil, fmt.Errorf("apply computed: %w", err)
		}
		if uomCode != "" {
			existing.SetUOMCode(uomCode)
		}
		existing.AttachV2(v2In, v2Rates)
		return existing, nil
	}
	cost, err := rmcost.NewGroupCost(period, head.Code().String(), head.ID(), head.Name(), uomCode, v1Computed, calculatedBy)
	if err != nil {
		return nil, fmt.Errorf("new cost: %w", err)
	}
	cost.AttachV2(v2In, v2Rates)
	return cost, nil
}

// =============================================================================
// Helper conversions
// =============================================================================

func detailInputsFromGroupDetail(d *rmgroup.Detail) DetailInputs {
	in := d.ValuationInputs()
	return DetailInputs{
		FreightRate:           derefOrZero(in.FreightRate),
		AntiDumpingPct:        derefOrZero(in.AntiDumpingPct),
		DutyPct:               derefOrZero(in.DutyPct),
		TransportRate:         derefOrZero(in.TransportRate),
		ValuationDefaultValue: derefOrZero(in.DefaultValue),
	}
}

func headerInputsV2FromHead(h *rmgroup.Head, simRate, mdvOverride float64) HeaderInputsV2 {
	mi := h.MarketingInputs()
	out := HeaderInputsV2{
		MarketingFreightRate:    derefOrZero(mi.FreightRate),
		MarketingAntiDumpingPct: derefOrZero(mi.AntiDumpingPct),
		MarketingDutyPct:        h.CostPercentage(),
		MarketingTransportRate:  h.CostPerKg(),
		MarketingDefaultValue:   derefOrZero(mi.DefaultValue),
		SimulationRate:          simRate,
		ValuationFlag:           string(mi.ValuationFlag),
		MarketingFlag:           string(mi.MarketingFlag),
	}
	// A user-edited marketing_default_value on the existing cost row (see
	// mdvFromExisting) takes precedence over the master group head's default;
	// mdvOverride == 0 means "no existing override", not "user set it to 0"
	// (nilIfZero cannot distinguish the two — see mdvFromExisting caller).
	if mdvOverride != 0 {
		out.MarketingDefaultValue = mdvOverride
	}
	if out.ValuationFlag == "" {
		out.ValuationFlag = flagAuto
	}
	if out.MarketingFlag == "" {
		out.MarketingFlag = flagAuto
	}
	return out
}

// V2SourceFromPG converts a postgres-layer V2SourceQty to the engine's SourceQty.
func V2SourceFromPG(src postgres.V2SourceQty) SourceQty {
	return SourceQty{
		ConsVal: src.ConsVal, ConsQty: src.ConsQty,
		StockVal: src.StockVal, StockQty: src.StockQty,
		POVal: src.POVal, POQty: src.POQty,
	}
}

func rebuildCostDetailsWithCostID(
	details []*rmgroup.Detail,
	outs []DetailOutput,
	headID, costID uuid.UUID,
	period, createdBy string,
) ([]*rmcost.CostDetail, error) {
	result := make([]*rmcost.CostDetail, 0, len(outs))
	idx := 0
	for _, d := range details {
		if d.IsDummy() {
			continue
		}
		out := outs[idx]
		idx++
		cd, err := rmcost.NewCostDetail(costID, headID, period, d.ItemCode().String(), d.ItemName(), d.GradeCode(), createdBy)
		if err != nil {
			return nil, fmt.Errorf("new cost detail: %w", err)
		}
		gid := d.ID()
		cd.SetGroupDetailID(&gid)
		cd.AttachSnapshot(detailOutputToSnapshot(out))
		result = append(result, cd)
	}
	return result, nil
}

func detailOutputToSnapshot(o DetailOutput) rmcost.CostDetailSnapshot {
	return rmcost.CostDetailSnapshot{
		FreightRate:           nilIfZero(o.Inputs.FreightRate),
		AntiDumpingPct:        nilIfZero(o.Inputs.AntiDumpingPct),
		DutyPct:               nilIfZero(o.Inputs.DutyPct),
		TransportRate:         nilIfZero(o.Inputs.TransportRate),
		ValuationDefaultValue: nilIfZero(o.Inputs.ValuationDefaultValue),
		ConsVal:               nilIfZero(o.Source.ConsVal),
		ConsQty:               nilIfZero(o.Source.ConsQty),
		ConsRate:              nilIfZero(o.ConsRate),
		ConsFreightVal:        nilIfZero(o.ConsFreightVal),
		ConsValBased:          nilIfZero(o.ConsValBased),
		ConsRateBased:         nilIfZero(o.ConsRateBased),
		ConsAntiDumpingVal:    nilIfZero(o.ConsAntiDumpingVal),
		ConsAntiDumpingRate:   nilIfZero(o.ConsAntiDumpingRate),
		ConsDutyVal:           nilIfZero(o.ConsDutyVal),
		ConsDutyRate:          nilIfZero(o.ConsDutyRate),
		ConsTransportVal:      nilIfZero(o.ConsTransportVal),
		ConsTransportRate:     nilIfZero(o.ConsTransportRate),
		ConsLandedCost:        nilIfZero(o.ConsLandedCost),
		StockVal:              nilIfZero(o.Source.StockVal),
		StockQty:              nilIfZero(o.Source.StockQty),
		StockRate:             nilIfZero(o.StockRate),
		StockFreightVal:       nilIfZero(o.StockFreightVal),
		StockValBased:         nilIfZero(o.StockValBased),
		StockRateBased:        nilIfZero(o.StockRateBased),
		StockAntiDumpingVal:   nilIfZero(o.StockAntiDumpingVal),
		StockAntiDumpingRate:  nilIfZero(o.StockAntiDumpingRate),
		StockDutyVal:          nilIfZero(o.StockDutyVal),
		StockDutyRate:         nilIfZero(o.StockDutyRate),
		StockTransportVal:     nilIfZero(o.StockTransportVal),
		StockTransportRate:    nilIfZero(o.StockTransportRate),
		StockLandedCost:       nilIfZero(o.StockLandedCost),
		POVal:                 nilIfZero(o.Source.POVal),
		POQty:                 nilIfZero(o.Source.POQty),
		PORate:                nilIfZero(o.PORate),
		FixRate:               nilIfZero(o.FixRate),
		FixFreightRate:        nilIfZero(o.FixFreightRate),
		FixRateBased:          nilIfZero(o.FixRateBased),
		FixAntiDumpingRate:    nilIfZero(o.FixAntiDumpingRate),
		FixDutyRate:           nilIfZero(o.FixDutyRate),
		FixTransportRate:      nilIfZero(o.FixTransportRate),
		FixLandedCost:         nilIfZero(o.FixLandedCost),
	}
}

func buildHistoryV2(
	cost *rmcost.Cost,
	head *rmgroup.Head,
	_ GroupTotals, // reserved for future per-stage history columns
	sourceCount int,
	jobID *uuid.UUID,
	reason rmcost.HistoryTriggerReason,
	calculatedBy string,
	calculatedAt time.Time,
) rmcost.History {
	costID := cost.ID()
	headID := head.ID()
	return rmcost.History{
		ID:                 uuid.New(),
		RMCostID:           &costID,
		JobID:              jobID,
		Period:             cost.Period(),
		RMCode:             cost.RMCode(),
		RMType:             cost.RMType(),
		GroupHeadID:        &headID,
		Rates:              cost.Rates(),
		CostPercentage:     head.CostPercentage(),
		CostPerKg:          head.CostPerKg(),
		FlagValuation:      cost.FlagValuation(),
		FlagMarketing:      cost.FlagMarketing(),
		FlagSimulation:     cost.FlagSimulation(),
		InitValValuation:   head.InitValValuation(),
		InitValMarketing:   head.InitValMarketing(),
		InitValSimulation:  head.InitValSimulation(),
		CostValuation:      cost.CostValuation(),
		CostMarketing:      cost.CostMarketing(),
		CostSimulation:     cost.CostSimulation(),
		FlagValuationUsed:  cost.FlagValuationUsed(),
		FlagMarketingUsed:  cost.FlagMarketingUsed(),
		FlagSimulationUsed: cost.FlagSimulationUsed(),
		SourceItemCount:    sourceCount,
		TriggerReason:      reason,
		CalculatedAt:       calculatedAt,
		CalculatedBy:       calculatedBy,
	}
}

func nilIfZero(v float64) *float64 {
	if v == 0 {
		return nil
	}
	x := v
	return &x
}

func derefOrZero(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// applyInitFlag mirrors V1 SelectRate: a V1 flag of INIT with a non-nil init
// value wins over the V2 cascade result, so a group priced by hand (no
// receipts) does not cost 0. The init value is used as-is (no LandedCost
// wrap), matching legacy CMCI_RM_VAL. A nil init value (data the domain
// invariant should prevent) keeps the V2 result rather than failing the run.
func applyInitFlag(flag rmgroup.Flag, initVal *float64, v float64, used string) (float64, string) {
	if flag != rmgroup.FlagInit || initVal == nil {
		return v, used
	}
	return *initVal, string(rmgroup.FlagInit)
}

// keepInitValue returns the stored value when the row was priced by INIT
// (used flag INIT and a stored value), else the freshly computed one.
func keepInitValue(used rmcost.Stage, stored *float64, computed float64) float64 {
	if used.IsInit() && stored != nil {
		return *stored
	}
	return computed
}
