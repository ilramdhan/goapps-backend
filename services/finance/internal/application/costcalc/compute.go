package costcalc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/mutugading/goapps-backend/pkg/costcalc/metrics"
	"github.com/mutugading/goapps-backend/services/finance/internal/application/costcalc/evaluator"
	costcalcdom "github.com/mutugading/goapps-backend/services/finance/internal/domain/costcalc"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costroute"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/rmcost"
)

// tracerName is the instrumentation scope for cost-calc compute spans.
const tracerName = "finance-service"

// Span names for the compute-level trace hierarchy.
const (
	spanCostCalcProduct     = "cost_calc.product"
	spanCostCalcFormulaEval = "cost_calc.formula_eval"
)

// Reserved scope keys produced by ComputeProduct before formula evaluation.
const (
	// ScopeKeyCostRMTotal carries the aggregated RM cost (sum of unit x ratio)
	// into the formula evaluator. Formulas usually reference this as the
	// starting point for cost calculations.
	ScopeKeyCostRMTotal = "COST_RM_TOTAL"
	// ScopeKeyFinalCost is the param code that the last formula in the topo
	// chain MUST assign into. ComputeProduct returns scope[ScopeKeyFinalCost]
	// as the product's cost-per-unit.
	ScopeKeyFinalCost = "COST_STAGE_OUT"
	// ScopeKeyConversion is read out at the end as the total conversion cost
	// (labor, overhead). Optional, defaults to 0 if missing.
	ScopeKeyConversion = "COST_CONVERSION"
)

// Result params of the oil formulas (F_YARN_OIL_COST, F_YARN_OIL_GAIN,
// F_YARN_OIL_GAIN_POY_DEFAULT; migrations 000408 / 000524).
const (
	ParamOilCost           = "OIL_COST"
	ParamOilGain           = "OIL_GAIN"
	ParamOilGainPOYDefault = "OIL_GAIN_POY_DEFAULT"
)

// Reserved scope keys carrying the POY spin fixed-cost pool (migration 000474)
// into the pool arm of F_YARN_{POWER,MANPOWER,OVERHEAD,SPARES}_KG (000476).
//
// These are period-global, not per-product, so they are deliberately NOT
// mst_parameter rows: a param row would put them on every product's CAPP form.
// They follow the ScopeKeyCostRMTotal precedent — injected by the engine and
// removed from the zero-filled set so the trace records the real value.
const (
	// ScopeKeySpinCommonPOYDenier is the reference denier the shared pool is
	// normalized to before being re-scaled by each product's ACT_DENIER.
	ScopeKeySpinCommonPOYDenier = "SPIN_COMMON_POY_DENIER"
	// ScopeKeySpinPOYProduction is total monthly POY production (kg) — the
	// divisor that turns each monthly pool into a per-kg rate.
	ScopeKeySpinPOYProduction = "SPIN_POY_PRODUCTION"
	// ScopeKeySpinPowerMonth is the shared monthly spin power cost.
	ScopeKeySpinPowerMonth = "SPIN_POWER_MONTH"
	// ScopeKeySpinManpowerMonth is the shared monthly spin manpower cost.
	ScopeKeySpinManpowerMonth = "SPIN_MANPOWER_MONTH"
	// ScopeKeySpinOverheadsMonth is the shared monthly spin overhead cost.
	ScopeKeySpinOverheadsMonth = "SPIN_OVERHEADS_MONTH"
	// ScopeKeySpinConsSprsMonth is the shared monthly spin consumables and
	// spares cost.
	ScopeKeySpinConsSprsMonth = "SPIN_CONSSPRS_MONTH"
	// ScopeKeyTotalFixedCostPerKg is the fixed cost per kg floored by
	// applyFixCostFloor (000615).
	ScopeKeyTotalFixedCostPerKg = "TOTAL_FIXEDCOST_PER_KG"
	// ScopeKeyFixedCostShortfall is the engine-injected gap between the fixed
	// cost floor and the computed TOTAL_FIXEDCOST_PER_KG (000615).
	ScopeKeyFixedCostShortfall = "FIXEDCOST_SHORTFALL"
	// fixCostFloorTraceCode names the synthetic trace entry of the floor step.
	fixCostFloorTraceCode = "ENGINE_FIXCOST_FLOOR"
)

// ComputeInput aggregates everything ComputeProduct needs for one product.
// All fields are pre-loaded by the chunk processor (S8b.7) via the bulk
// loader (S8b.5); ComputeProduct itself performs no I/O.
type ComputeInput struct {
	ProductSysID  int64
	Period        string
	CalcType      costcalcdom.CalculationType
	Route         *costroute.Graph
	CAPP          map[string]float64
	Formulas      []Formula
	RMCosts       map[string]RMCostRates // key matches loader.LoadRMCosts: "<rmCode>|<itemCode>"
	UpstreamCosts map[int64]float64
	EvalCache     *evaluator.Cache
	// SellingSnapshot holds param values from the SELLING session for this product+period.
	// Used to implement marketing_result() built-in. Empty map when no SELLING result exists.
	SellingSnapshot map[string]float64
	// MBCosts holds this product's pre-resolved cst_mb_cost values, keyed by cost_type
	// (ACTUAL/SELLING/FORECAST), for MB_COST_LOOKUP formulas. Resolving which mbh_id a
	// product refers to is the caller's responsibility (not yet wired into bulkLoad —
	// see Task 21b/PRD §13 Phase 5); nil is valid for products with no such formulas.
	MBCosts map[string]float64
	// SpinFixedCost holds the period's POY spin pool keyed by ScopeKeySpin*.
	// Empty/nil for periods with no mst_spin_fixed_cost row; the pool arm's
	// SPIN_POY_PRODUCTION > 0 guard then yields 0 rather than dividing by zero.
	SpinFixedCost map[string]float64
	// CalculatedParams is the set of this product's applicable param codes whose
	// mst_parameter.param_category is 'CALCULATED', i.e. params the engine is meant
	// to produce rather than read. Used by rejectCalculatedParamsWithoutFormula to
	// fail loudly when one is consumed but no ACTIVE formula produces it (D-02).
	// Nil/empty disables that guard, preserving pre-guard behavior for callers that
	// do not supply it.
	CalculatedParams map[string]bool
	// RMRateOrder is the GROUP-RM cascade fallback order (first non-zero of
	// CR/SR/PR wins), loaded once per chunk from F_YARN_RM_RATE's expression
	// column (migration 000518) via loader.LoadRMRateOrder. Nil/empty falls
	// back to rmcost's historical CR->SR->PR order in resolveRMUnitCost,
	// preserving pre-Task-C behavior for callers that do not supply it.
	RMRateOrder []string
	// GroupRMUseCostVal: true = GROUP RMs cost from rates.CostVal (cost_val /
	// cost_mark / cost_sim per calc type, spec 000452 F_MB_RM_COST). Set only by
	// mbbatch. false = the RMRateOrder cascade (yarn).
	GroupRMUseCostVal bool
	// RMLandedOrder is the calc-type-keyed GROUP-RM landed-cost cascade
	// config (first non-zero of CL/SL/FL/PP for ACTUAL, SP/PP/FP for
	// FORECAST/SELLING), loaded once per chunk from F_YARN_RM_LANDED's
	// expression column (migrations 000519, 000599) via
	// loader.LoadRMLandedOrder.
	// A calc_type missing from this map (including nil/empty) falls back to
	// that calc_type's hardcoded default in resolveRMLandedCost, preserving
	// behavior for callers that do not supply it.
	RMLandedOrder map[string][]string
	// Oil is the per-product oil context (product type oil class, stored
	// OIL_NAME, type default and allowed oil RM groups), loaded once per chunk
	// via loader.LoadOilContext. Nil means the product type has no oil class:
	// IS_PTY/IS_POY/IS_SUPERBA are injected as 0 and OIL_RATE keeps its CAPP
	// value, preserving pre-oil behavior for callers that do not supply it
	// (e.g. mbbatch).
	Oil *OilInput
	// Superba is the product's resolved Superba Cost SP row (SUPERBA-class
	// only, loaded via loader.LoadSuperbaCost). Nil for non-SUPERBA products
	// and for callers that do not supply it (e.g. mbbatch): nothing is looked
	// up or blocked for them.
	Superba *SuperbaCost
	// TxWeight holds the live mst_yarn_tx_weight rules of this product type's
	// TX Weight group (mst_yarn_tx_weight_group, 000536), keyed by grade
	// (AE/A9/A/B/C), loaded once per chunk via TxWeightLoader. Nil makes
	// tx_weight() return its fallback (the ratio formula), preserving
	// pre-TX-Weight behavior for callers that do not supply it (e.g. mbbatch).
	TxWeight map[string]TxWeightRule
	// VBLoss is the POY-only VB loss context (product type code, upstream type
	// codes and upstream param snapshots), loaded once per chunk by bulkLoad.
	// Nil disables the rule: VOLUME_BUCKET_n_LOSS is computed by the product's
	// own F_YARN_VBn_LOSS formulas, preserving pre-rule behavior for callers
	// that do not supply it (e.g. mbbatch). See applyInheritedVBLoss.
	VBLoss *VBLossInheritance
	// MachineDefaults is paramCode -> machine default for this product's
	// MC_NAME machine (mst_machine_param_default, 000614), loaded once per
	// chunk via loader.LoadMachineParamDefaults. Each listed param skips its
	// formula and takes the product's stored CAPP value, else the default.
	// Nil leaves behavior unchanged (formulas evaluated, e.g. mbbatch).
	MachineDefaults map[string]float64
	// FixCostMinThreshold is the fixed cost floor per kg (000615): product
	// cpm_fixcost_min_threshold, else its MC_NAME machine's threshold, loaded
	// once per chunk via loader.LoadFixCostMinThresholds. Nil leaves behavior
	// unchanged (no floor, no FIXEDCOST_SHORTFALL key; e.g. mbbatch, tests).
	// See applyFixCostFloor.
	FixCostMinThreshold *float64
	// RMRatioMode is the product type's cpt_rm_ratio_mode (000570). "" or
	// "INPUT" keeps every route RM ratio as entered (legacy behavior, e.g.
	// mbbatch); "DENIER" derives the ratio of PRODUCT lines and denier GROUP
	// lines from their denier share (see planRMRatios).
	RMRatioMode string
	// RMGroupDenier maps RM group_code -> cst_rm_group_head.denier for groups
	// with a non-NULL denier. Only read in DENIER mode.
	RMGroupDenier map[string]float64
	// RMGroupUseDraft maps RM group_code -> cst_rm_group_head.denier_use_draft
	// (000571): true divides the group denier by SPANDEX_DRAFT (spandex),
	// false/absent uses it as-is. Only read in DENIER mode.
	RMGroupUseDraft map[string]bool
	// UpstreamDenier maps upstream product sys id -> its product-master
	// DENIER param (cost_product_parameter). Only read in DENIER mode; an
	// absent or non-positive value makes that line's denier 0 (+ note).
	UpstreamDenier map[int64]float64
	// RMDenierOverride is this product's own RM denier overrides (000578):
	// the final line denier of a PRODUCT/GROUP RM line, used instead of the
	// master denier. Only read in DENIER mode; empty = master deniers only.
	RMDenierOverride costroute.DenierOverrides
	// UpstreamSnapshots maps upstream product sys id -> its committed
	// cpc_param_snapshot (the same map VBLoss carries). It is NOT read by the
	// DENIER mode any more -- the upstream DENIER comes from the master via
	// UpstreamDenier, with no snapshot fallback.
	UpstreamSnapshots map[int64]map[string]float64
}

// RMCostDetail records one RM line's contribution to the total RM cost.
type RMCostDetail struct {
	RouteLevel   int32   `json:"route_level"`
	RMType       string  `json:"rm_type"`
	RefCode      string  `json:"ref_code"`
	ShadeCode    string  `json:"shade_code,omitempty"`
	UnitCost     float64 `json:"unit_cost"`
	Ratio        float64 `json:"ratio"`
	Contribution float64 `json:"contribution"`
	// Denier is the line's denier in DENIER ratio mode (upstream DENIER, or
	// group denier / SPANDEX_DRAFT). Omitted for INPUT-mode products.
	Denier float64 `json:"denier,omitempty"`
	// RatioSource is "DENIER" for a denier-derived ratio and "INPUT" for a
	// route-ratio line of a DENIER-mode product. Empty (omitted) for
	// INPUT-mode products so their JSON is unchanged.
	RatioSource string `json:"ratio_source,omitempty"`
	// DenierSource is "MASTER" for a denier line using the master denier and
	// "OVERRIDE" for one using the product's RM denier override (000578).
	// Empty (omitted) for non-denier lines and INPUT-mode products.
	DenierSource string `json:"denier_source,omitempty"`
}

// FormulaEvalTrace records one formula's evaluation step for diagnostics.
type FormulaEvalTrace struct {
	FormulaCode     string             `json:"formula_code"`
	Expression      string             `json:"expression"`
	Inputs          map[string]float64 `json:"inputs"`
	ResultParamCode string             `json:"result_param_code"`
	Output          float64            `json:"output"`
	// NonFinite is "" for a normally computed Output, or "nan" / "pos_inf" /
	// "neg_inf" when the raw evaluation produced a non-finite number that the
	// evaluator converted to a fabricated 0 (see evaluator.RunWithDiag). It is
	// omitempty so existing readers of cpc_formula_trace see byte-identical
	// JSON for every finite evaluation.
	//
	// CAVEAT — rows written BEFORE this field existed carry no marker at all.
	// Absence of "non_finite" on an old cpc_formula_trace row means "unknown",
	// NOT "was finite". There is no way to backfill it: the raw pre-conversion
	// result was never persisted. Only rows computed after this change can be
	// trusted to be marked.
	NonFinite evaluator.NonFiniteKind `json:"non_finite,omitempty"`
}

// LevelContribution rolls up contributions per route level.
// ProductSysID is 0 for the FG (current product) and non-zero for upstream products.
type LevelContribution struct {
	ProductSysID int64   `json:"product_sys_id,omitempty"`
	Level        int32   `json:"level"`
	RMCost       float64 `json:"rm_cost"`
	Conversion   float64 `json:"conversion"`
}

// ComputeOutput is the result of one product compute pass.
type ComputeOutput struct {
	CostPerUnit     float64
	TotalRMCost     float64
	TotalConversion float64
	TotalCost       float64
	RMCostDetail    []RMCostDetail
	ParamSnapshot   map[string]float64
	FormulaTrace    []FormulaEvalTrace
	CostByLevel     []LevelContribution
	InputHash       string
	// Notes are human-readable, non-blocking calculation notes (e.g. a DENIER
	// ratio input that was missing and treated as 0). Nil when there are none.
	Notes []string
}

// ComputeProduct executes the cost calculation for one product. Pure function;
// safe to invoke concurrently across products provided each call gets its own
// ComputeInput. The evaluator cache is internally synchronized.
func ComputeProduct(ctx context.Context, in ComputeInput) (*ComputeOutput, error) {
	start := time.Now()
	defer func() {
		metrics.ProductComputeSeconds.Observe(time.Since(start).Seconds())
	}()

	// Start the per-product span. When tracing is disabled this is the no-op
	// tracer and adds no allocation beyond the cheap Start/End calls.
	ctx, span := otel.Tracer(tracerName).Start(ctx, spanCostCalcProduct, trace.WithSpanKind(trace.SpanKindInternal))
	defer span.End()
	span.SetAttributes(attribute.Int64("product_sys_id", in.ProductSysID))
	if in.Route != nil && in.Route.Head != nil {
		span.SetAttributes(attribute.Int64("route_head_id", in.Route.Head.HeadID))
	}

	if in.Route == nil {
		err := fmt.Errorf("compute product %d: route is nil", in.ProductSysID)
		recordProductSpanError(span, err)
		return nil, err
	}
	if in.EvalCache == nil {
		err := fmt.Errorf("compute product %d: eval cache is nil", in.ProductSysID)
		recordProductSpanError(span, err)
		return nil, err
	}

	// 1. Initialize scope from CAPP values and pre-fill missing params with 0.
	// zeroFilled tracks which scope keys hold a synthetic placeholder rather
	// than a real value — see buildInitialScope. It is narrowed as the compute
	// pass assigns genuine values, and whatever remains at the end marks
	// params that must be omitted from ParamSnapshot (see scopeSnapshot).
	scope, zeroFilled := buildInitialScope(in)

	// 1-. Non-POY yarn stages inherit VOLUME_BUCKET_1..5_LOSS from their direct
	// upstream PRODUCT RMs instead of recomputing them (VB loss is a POY-only
	// concept). inherited names the params whose producing formulas the chain
	// below must skip; nil means "compute as before".
	inherited := applyInheritedVBLoss(in, scope, zeroFilled)

	// 1-''. Machine-fixed params (000614): a product whose MC_NAME machine has a
	// mst_machine_param_default row uses its stored value or the machine
	// default instead of the param's formula. Nil MachineDefaults: no-op.
	inherited = applyMachineDefaults(in, scope, zeroFilled, inherited)

	// DENIER-mode products derive their RM line ratios from denier share;
	// nil for INPUT-mode products, which keeps the legacy aggregation intact.
	// Pure on in, so it is built here and shared by the upstream conversion
	// injection below and the RM aggregation (step 2).
	ratioPlan := planRMRatios(in)

	// 1-'. Route total conversion: inject UPSTREAM_TOTAL_CAP_CONV (Σ effective
	// ratio × upstream TOTAL_CAP_CONV) for products whose formulas consume it.
	applyUpstreamTotalCapConv(in, ratioPlan, scope, zeroFilled)

	// 1a. Oil-class products resolve OIL_RATE from their oil RM group's
	// cst_rm_cost row for the period, overwriting any imported CAPP value.
	// A missing/unusable oil rate blocks the product (MISSING_RM_COST) —
	// unless OPU <= 0 (finance rule: OPU is the oil switch), in which case
	// resolution is skipped, OIL_RATE is 0 and oilNote records why.
	oilNote, err := applyOilRate(in, scope, zeroFilled)
	if err != nil {
		recordProductSpanError(span, err)
		return nil, err
	}

	// 1a'. SUPERBA products take MB cost marketing from the Superba Cost SP
	// master (SUPERBA_MB_COST); a missing master row yields 0 + a snapshot
	// flag (non-blocking). Non-SUPERBA products are untouched.
	applySuperbaMBCost(in, scope, zeroFilled)

	// 1b. A CALCULATED param that the formula chain consumes but no ACTIVE formula
	// produces is still sitting in scope as the synthetic 0 that buildInitialScope
	// wrote. Refuse rather than compute a plausible wrong number (D-02).
	if err := rejectCalculatedParamsWithoutFormula(in.ProductSysID, in.CalculatedParams, in.Formulas, zeroFilled); err != nil {
		recordProductSpanError(span, err)
		return nil, err
	}

	// 2. Aggregate RM cost across every sequence in the route (ratioPlan
	// built above).
	totalRM, rmDetail, levelMap, err := aggregateRMCost(in, ratioPlan, resolveRMUnitCost)
	if err != nil {
		recordProductSpanError(span, err)
		return nil, err
	}
	scope[ScopeKeyCostRMTotal] = totalRM
	delete(zeroFilled, ScopeKeyCostRMTotal)

	// 2b. Aggregate RM_LANDED_COST across every sequence in the route -- a
	// separate cascade from totalRM/RM_RATE for GROUP-type RMs (see
	// resolveRMLandedCost). Computed unconditionally alongside totalRM,
	// mirroring totalRM's own "always computed once, consumed only if a
	// formula wants it" shape, so evalSingleFormulaStep's F_YARN_RM_LANDED
	// branch below reuses landedRM instead of recomputing the aggregation.
	// Its per-line detail/level breakdown is discarded: nothing downstream
	// persists a separate landed-cost detail/level report today.
	landedRM, _, _, err := aggregateRMCost(in, ratioPlan, resolveRMLandedCost)
	if err != nil {
		recordProductSpanError(span, err)
		return nil, err
	}

	// 3. Evaluate formulas in topo order (loader pre-sorted).
	formulaTrace, err := evalFormulaChain(ctx, in.EvalCache, scope, totalRM, landedRM, in.Formulas, in.ProductSysID, in.MBCosts, in.CalcType, zeroFilled, inherited, in.FixCostMinThreshold)
	if err != nil {
		recordProductSpanError(span, err)
		return nil, err
	}

	// 4. Extract final cost + optional conversion.
	//
	// Resolution order:
	//   a) scope["COST_STAGE_OUT"] — explicit terminal sink (yarn / multi-formula products)
	//   b) sole terminal formula — formula whose output is not consumed by any
	//      other formula in this product's set (simple / test products); a sink
	//      that is an oil param fails with ErrMissingFinalCostFormula (FAILED)
	//   c) COST_RM_TOTAL — product has no formulas at all (pure RM cost)
	finalCost, ok := scopeFloat(scope, ScopeKeyFinalCost)
	if !ok {
		fc, fcErr := resolveFinalCost(in, scope, totalRM)
		if fcErr != nil {
			recordProductSpanError(span, fcErr)
			return nil, fcErr
		}
		finalCost = fc
	}
	conv, _ := scopeFloat(scope, ScopeKeyConversion)
	// If no formula explicitly writes COST_CONVERSION, derive it from final - RM.
	// This gives accurate conversion reporting even when the formula chain does not
	// produce an explicit COST_CONVERSION output.
	if conv == 0 && finalCost > totalRM {
		conv = finalCost - totalRM
	}

	span.SetAttributes(attribute.String("status", "success"))
	return &ComputeOutput{
		CostPerUnit:     finalCost,
		TotalRMCost:     totalRM,
		TotalConversion: conv,
		TotalCost:       finalCost,
		RMCostDetail:    rmDetail,
		ParamSnapshot:   scopeSnapshot(scope, zeroFilled),
		FormulaTrace:    formulaTrace,
		CostByLevel:     buildCostByLevel(levelMap, conv, in.Route, in.ProductSysID, in.UpstreamCosts),
		InputHash:       inputHash(in, totalRM),
		Notes:           appendNote(ratioPlan.notesOrNil(), oilNote),
	}, nil
}

// buildInitialScope creates and populates the formula evaluation scope.
// It copies CAPP values, pre-fills missing formula input params with 0, and
// injects the marketing_result() built-in function.
//
// It also returns zeroFilled, the set of scope keys that received the
// synthetic 0 placeholder rather than a real CAPP value. The placeholder
// exists only so expr-lang never evaluates against nil (see the pre-fill loop
// below); it is not a genuine computed or imported value, and per Decision #8
// (product cost sheet export) it must not be reported to the export layer as
// if it were. Callers narrow zeroFilled as real values get assigned into
// scope (e.g. COST_RM_TOTAL, formula outputs) and pass what remains to
// scopeSnapshot so those keys are omitted from ParamSnapshot entirely —
// consistent with how GetRouteCostSheetHandler already treats any key absent
// from the snapshot as "print '-', never a fabricated zero".
func buildInitialScope(in ComputeInput) (map[string]any, map[string]bool) {
	scope := make(map[string]any, len(in.CAPP)+len(in.Formulas)+8)
	for k, v := range in.CAPP {
		scope[k] = v
	}

	// Pre-fill missing formula input params with 0 so expr-lang never sees nil.
	// AllowUndefinedVariables() returns nil for absent vars, causing arithmetic
	// panics like "<nil> > int". Defaulting to 0 is safe for computation:
	// conditional formulas (e.g. VB_QTY > 0 ? X/VB_QTY : 0) will take the zero
	// branch, and additive formulas produce 0 contributions rather than
	// crashing. zeroFilled records which keys got this treatment so the
	// snapshot written to cpc_param_snapshot can omit them instead of
	// persisting a fabricated zero (Decision #8).
	// Also pre-fill the formula's own ResultParamCode: some formulas (e.g.
	// F_YARN_SPECIAL_COST_FLAG_PASS with expression "SPECIAL_COST_FLAG") read
	// their own result param but declare no explicit InputParamCodes entries.
	zeroFilled := make(map[string]bool, len(in.Formulas)*2)
	for _, f := range in.Formulas {
		if f.FormulaType == FormulaTypeRMLookup {
			continue // RM_LOOKUP handled separately in evalFormulaChain
		}
		for _, code := range f.InputParamCodes {
			if _, exists := scope[code]; !exists {
				scope[code] = float64(0)
				zeroFilled[code] = true
			}
		}
		// Ensure the result param itself is 0-defaulted for pass-through formulas.
		if _, exists := scope[f.ResultParamCode]; !exists {
			scope[f.ResultParamCode] = float64(0)
			zeroFilled[f.ResultParamCode] = true
		}
	}

	injectSpinFixedCost(scope, zeroFilled, in.SpinFixedCost)
	injectProductClassFlags(scope, zeroFilled, in.Oil)
	injectCalcTypeFlags(scope, zeroFilled, in.CalcType)
	injectMarketingResult(scope, in.SellingSnapshot)
	injectTxWeight(scope, in.TxWeight)
	return scope, zeroFilled
}

// applyOilRate runs resolveOilRate and, for an oil-class product, writes the
// resolved OIL_RATE into scope and clears it from zeroFilled so the snapshot
// records the rate the oil formulas actually used. Non-oil products are a
// no-op.
//
// OPU is the oil switch (finance rule): an oil-class product whose CAPP OPU is
// absent or <= 0 has no oil, so the oil rate is neither resolved nor validated
// (it can never block the product). OIL_RATE is written as 0 — making OIL_COST
// 0 via the unchanged formulas — and the returned note explains the skip. The
// IS_* class flags are untouched (injectProductClassFlags), so the POY
// OIL_GAIN_POY_DEFAULT arm still applies. The note is "" otherwise.
func applyOilRate(in ComputeInput, scope map[string]any, zeroFilled map[string]bool) (string, error) {
	if in.Oil != nil && !hasPositiveOPU(in.CAPP) {
		scope[ScopeKeyOilRate] = float64(0)
		delete(zeroFilled, ScopeKeyOilRate)
		log.Debug().
			Int64("product_sys_id", in.ProductSysID).
			Str("period", in.Period).
			Str("oil_class", in.Oil.Class).
			Msg("oil rate skipped: OPU <= 0")
		return fmt.Sprintf("OIL: OPU is 0 or missing; oil rate not resolved (type %s), OIL_RATE treated as 0",
			in.Oil.TypeCode), nil
	}
	rate, label, applied, err := resolveOilRate(in)
	if err != nil {
		return "", fmt.Errorf("compute product %d: %w", in.ProductSysID, err)
	}
	if !applied {
		return "", nil
	}
	scope[ScopeKeyOilRate] = rate
	delete(zeroFilled, ScopeKeyOilRate)
	log.Debug().
		Int64("product_sys_id", in.ProductSysID).
		Str("period", in.Period).
		Float64("oil_rate", rate).
		Str("oil_rate_source", label).
		Msg("oil rate resolved from RM group")
	return "", nil
}

// hasPositiveOPU reports whether the product's CAPP carries an OPU value > 0.
func hasPositiveOPU(capp map[string]float64) bool {
	opu, ok := capp[ScopeKeyOPU]
	return ok && opu > 0
}

// appendNote returns notes with note appended, or notes unchanged when note is
// empty. It never mutates notes' backing array (a fresh slice is built), so a
// caller-owned slice such as rmRatioPlan.notes is left intact.
func appendNote(notes []string, note string) []string {
	if note == "" {
		return notes
	}
	out := make([]string, 0, len(notes)+1)
	out = append(out, notes...)
	return append(out, note)
}

// applySuperbaMBCost injects the reserved SUPERBA_MB_COST key consumed by
// F_YARN_MB_COST (migration 000567).
//
//   - SUPERBA-class product (in.Oil.Class == SUPERBA, the same check that sets
//     IS_SUPERBA=1): the resolved master old_value is written and cleared from
//     zeroFilled so cpc_param_snapshot records it. With no resolved row (shade
//     has no active master row, or empty shade) the product is NOT blocked:
//     SUPERBA_MB_COST = 0 is recorded explicitly, SUPERBA_MB_COST_MISSING = 1 is
//     added to the snapshot, and a structured warning is logged (there is no
//     per-product warnings channel in ComputeOutput).
//   - Everyone else (PTY/POY/no oil class, and mbbatch where Oil is nil): the
//     key is set to 0 so the expression never sees nil, but it stays in
//     zeroFilled so it is kept OUT of the snapshot. No lookup, no flag.
func applySuperbaMBCost(in ComputeInput, scope map[string]any, zeroFilled map[string]bool) {
	if in.Oil == nil || in.Oil.Class != OilClassSuperba {
		scope[ScopeKeySuperbaMBCost] = float64(0)
		zeroFilled[ScopeKeySuperbaMBCost] = true
		return
	}
	if in.Superba == nil || !in.Superba.Found {
		shade := ""
		if in.Superba != nil {
			shade = in.Superba.ShadeCode
		}
		scope[ScopeKeySuperbaMBCost] = float64(0)
		delete(zeroFilled, ScopeKeySuperbaMBCost)
		scope[ScopeKeySuperbaMBCostMissing] = float64(1)
		log.Warn().
			Int64("product_sys_id", in.ProductSysID).
			Str("period", in.Period).
			Str("shade_code", shade).
			Msg(fmt.Sprintf("superba cost not found for shade %q; MB_COST_MKT = 0", shade))
		return
	}
	scope[ScopeKeySuperbaMBCost] = in.Superba.OldValue
	delete(zeroFilled, ScopeKeySuperbaMBCost)
}

// injectSpinFixedCost writes the period's POY spin pool into scope, after the
// zero-fill pass so a real value always wins over the fabricated 0, and clears
// each key from zeroFilled so cpc_param_snapshot records what the pool arm
// actually divided by. Mirrors the ScopeKeyCostRMTotal handling in ComputeProduct.
//
// A period with no pool row leaves the keys at their zero-filled 0; the
// SPIN_POY_PRODUCTION > 0 guard in the formula then returns 0 for that product.
func injectSpinFixedCost(scope map[string]any, zeroFilled map[string]bool, pool map[string]float64) {
	for k, v := range pool {
		scope[k] = v
		delete(zeroFilled, k)
	}
}

// manualInputOnlyParams lists param codes that are a manual product-parameter
// input for EVERY calc type (ACTUAL, FORECAST, SELLING, MB batch) and must never
// be sourced from a SELLING session snapshot, even if a FROM_MARKETING formula for
// them is (re)activated in Master Formula.
//
// AX_WT (user-confirmed business rule 2026-09-30): the AX bobbin weight is typed
// in cost_product_parameter and the grade weights AE..C are derived from it via
// tx_weight(). The old F_YARN_AX_WT_FROM_MKT formula (000408) let a stale SELLING
// snapshot override the manual value; migration 000534 deactivates it, and this
// set keeps the engine correct even on a database where that guard did not fire.
var manualInputOnlyParams = map[string]bool{
	"AX_WT": true,
}

// injectMarketingResult adds the marketing_result() built-in function to scope.
// Priority: (1) SELLING session snapshot, (2) existing CAPP scope value, (3) 0.
// Falling back to CAPP preserves the imported param value when no SELLING session
// has run yet — prevents FROM_MARKETING formulas from zeroing out user-supplied data.
// Params in manualInputOnlyParams skip (1): they always resolve to the CAPP value.
// Signature matches expr-lang's Function type alias: func(...any) (any, error).
func injectMarketingResult(scope map[string]any, sellingSnap map[string]float64) {
	scope["marketing_result"] = func(args ...any) (any, error) {
		// args: product (any), paramCode (string), period (any) — matches expr call signature.
		if len(args) < 2 {
			return float64(0), nil
		}
		paramCode, ok := args[1].(string)
		if !ok {
			return float64(0), nil
		}
		if v, found := sellingSnap[paramCode]; found && !manualInputOnlyParams[paramCode] {
			return v, nil
		}
		// Fallback to CAPP scope value — preserves imported param when no SELLING session exists.
		if existing, found := scope[paramCode]; found {
			if fv, ok2 := existing.(float64); ok2 {
				return fv, nil
			}
		}
		return float64(0), nil
	}
}

// evalFormulaChain evaluates all formulas in topological order and updates scope in place.
// RM_LOOKUP formulas use a custom Oracle DSL; they are approximated as totalRM aliases.
// SNAPSHOT formulas capture a param value at evaluation time.
// MB_COST_LOOKUP formulas resolve from mbCosts (pre-fetched cst_mb_cost values), keyed
// by calcType — see Task 21 (design addendum §10.3): mbh_id resolution into a chunk's
// products is not yet wired, so mbCosts is nil for any product without one resolved.
// CALCULATION formulas are evaluated by the expr-lang evaluator.
// Formulas whose ResultParamCode is in inherited are NOT evaluated: their value
// was injected by applyInheritedVBLoss / applyMachineDefaults and must survive,
// so only a trace entry (expression = inherited[code]) is recorded for them.
func evalFormulaChain(
	ctx context.Context,
	cache *evaluator.Cache,
	scope map[string]any,
	totalRM float64,
	landedRM float64,
	formulas []Formula,
	productSysID int64,
	mbCosts map[string]float64,
	calcType costcalcdom.CalculationType,
	zeroFilled map[string]bool,
	inherited map[string]string,
	fixCostMin *float64,
) ([]FormulaEvalTrace, error) {
	trace := make([]FormulaEvalTrace, 0, len(formulas))
	for _, f := range formulas {
		if expr, ok := inherited[f.ResultParamCode]; ok {
			trace = append(trace, inheritedFormulaTrace(f, scope, expr))
			continue
		}
		t, err := evalSingleFormulaStep(ctx, cache, scope, totalRM, landedRM, f, productSysID, mbCosts, calcType)
		if err != nil {
			return nil, err
		}
		trace = append(trace, t)
		scope[f.ResultParamCode] = t.Output
		// The result param now holds a real, formula-computed value — it is no
		// longer a synthetic placeholder even if it started as one.
		//
		// NOTE: when t.NonFinite != "" the "real value" is a fabricated 0 from
		// the NaN/Inf conversion, so this delete does promote a fake zero into
		// cpc_param_snapshot. That promotion is left exactly as it was — this
		// change must not move a single costing number. The non-finite marker
		// lives on the trace entry (t.NonFinite), which is appended above and
		// is NOT touched by this delete, so the evidence survives into
		// cpc_formula_trace even though the snapshot cannot express it.
		delete(zeroFilled, f.ResultParamCode)
		if f.ResultParamCode == ScopeKeyTotalFixedCostPerKg {
			trace = applyFixCostFloor(scope, zeroFilled, fixCostMin, trace)
		}
	}
	return trace, nil
}

// applyFixCostFloor floors TOTAL_FIXEDCOST_PER_KG at threshold (000615) right
// after its formula ran, so downstream formulas read the floored value, and
// records the gap in FIXEDCOST_SHORTFALL (+ a trace entry when it applies).
// Nil threshold: no-op, the shortfall key stays absent (legacy snapshot).
// ponytail: only after a real evaluation; an inherited / machine-default
// TOTAL_FIXEDCOST_PER_KG is not floored. Move the call if that case appears.
func applyFixCostFloor(scope map[string]any, zeroFilled map[string]bool, threshold *float64, trace []FormulaEvalTrace) []FormulaEvalTrace {
	if threshold == nil {
		return trace
	}
	t := *threshold
	fixed, _ := scopeFloat(scope, ScopeKeyTotalFixedCostPerKg)
	delete(zeroFilled, ScopeKeyFixedCostShortfall)
	if t <= 0 || fixed >= t {
		scope[ScopeKeyFixedCostShortfall] = float64(0)
		return trace
	}
	scope[ScopeKeyFixedCostShortfall] = t - fixed
	scope[ScopeKeyTotalFixedCostPerKg] = t
	delete(zeroFilled, ScopeKeyTotalFixedCostPerKg)
	return append(trace, FormulaEvalTrace{
		FormulaCode:     fixCostFloorTraceCode,
		Expression:      "max(TOTAL_FIXEDCOST_PER_KG, threshold)",
		Inputs:          map[string]float64{ScopeKeyTotalFixedCostPerKg: fixed, "threshold": t},
		ResultParamCode: ScopeKeyTotalFixedCostPerKg,
		Output:          t,
	})
}

// evalSingleFormulaStep dispatches one formula by type and returns its trace entry.
func evalSingleFormulaStep(
	ctx context.Context,
	cache *evaluator.Cache,
	scope map[string]any,
	totalRM float64,
	landedRM float64,
	f Formula,
	productSysID int64,
	mbCosts map[string]float64,
	calcType costcalcdom.CalculationType,
) (FormulaEvalTrace, error) {
	switch f.FormulaType {
	case "SNAPSHOT":
		return evalSnapshotFormula(f, scope), nil
	case FormulaTypeRMLookup:
		// Phase-1: RM_LOOKUP -> alias totalRM into result param, for the
		// three totalRM-aliased RM_LOOKUP formulas (F_YARN_RM_RATE,
		// F_YARN_CAP_CONVERSION, F_YARN_DEL_CONVERSION -- migration 000408).
		// Each has a distinct Oracle DSL expression (see loader.go
		// LoadUpstreamCosts doc), but this switch does not evaluate the DSL
		// at all: it ignores f.Expression entirely and returns the same
		// totalRM for every one of them, regardless of which RM_LOOKUP
		// formula is being resolved.
		//
		// F_YARN_RM_LANDED (RM_LANDED_COST) is the one exception, handled
		// below: since migration 000519 it runs its own calc-type-dependent
		// GROUP-RM cascade (resolveRMLandedCost), pre-aggregated once into
		// landedRM by ComputeProduct alongside totalRM -- it is NOT aliased
		// to totalRM like the other three.
		//
		// aggregateRMCost/resolveRMUnitCost (below) already implement two
		// real pieces of the DSL correctly: pricing-type selection (ACTUAL /
		// FORECAST / SELLING -> cost_val / cost_mark / cost_sim, see
		// loader.go LoadRMCosts) for GROUP- and ITEM-type RMs, and the
		// upstream_product(...).COST_CAP_FINAL hand-off for PRODUCT-type RMs
		// via LoadUpstreamCosts. What is NOT implemented is the distinction
		// the DSL itself draws between COST_CAP_FINAL (captive) and
		// COST_DEL_FINAL (delivery) for PRODUCT-type upstream references:
		// F_YARN_CAP_CONVERSION's expression wants COST_CAP_FINAL and
		// F_YARN_DEL_CONVERSION's wants COST_DEL_FINAL, but
		// in.UpstreamCosts (populated solely by LoadUpstreamCosts) only ever
		// carries CAPTIVE_COST_QLTY_LOSS. Aliasing all three RM_LOOKUP
		// results to the same totalRM means DELIVERY_CONVERSION effectively
		// receives the captive number, not the delivery number, whenever a
		// route has a PRODUCT-type RM. That per-DSL-target split (not
		// "per-pricing-type", which already works) is the real Phase-2 gap
		// -- confirm scope with costing before implementing (C10/C11).
		if f.FormulaCode == rmLandedOrderFormulaCode {
			return FormulaEvalTrace{
				FormulaCode:     f.FormulaCode,
				Expression:      f.Expression,
				ResultParamCode: f.ResultParamCode,
				Output:          landedRM,
				Inputs:          map[string]float64{"COST_RM_LANDED_TOTAL": landedRM},
			}, nil
		}
		return FormulaEvalTrace{
			FormulaCode:     f.FormulaCode,
			Expression:      f.Expression,
			ResultParamCode: f.ResultParamCode,
			Output:          totalRM,
			Inputs:          map[string]float64{"COST_RM_TOTAL": totalRM},
		}, nil
	case FormulaTypeMBCostLookup:
		val, ok := mbCosts[string(calcType)]
		if !ok {
			return FormulaEvalTrace{}, fmt.Errorf("%w: %s for product %d (calc_type=%s)",
				costcalcdom.ErrMissingMBCost, f.FormulaCode, productSysID, calcType)
		}
		return FormulaEvalTrace{
			FormulaCode:     f.FormulaCode,
			Expression:      f.Expression,
			ResultParamCode: f.ResultParamCode,
			Output:          val,
		}, nil
	default:
		// Fail-fast guard (K-22): a formula_type that needs dedicated Go code but has
		// no implementation here must NOT reach expr-lang, which would silently
		// produce 0 for it (AllowUndefinedVariables + NaN/Inf->0). See
		// formulaTypesNeedingGoImpl in formula.go for the full rationale.
		if reason, unimplemented := formulaTypesNeedingGoImpl[f.FormulaType]; unimplemented {
			return FormulaEvalTrace{}, fmt.Errorf("%w: formula_code=%s formula_type=%s product=%d: %s",
				ErrFormulaTypeNotImplemented, f.FormulaCode, f.FormulaType, productSysID, reason)
		}
		result, evalErr := evalOneFormula(ctx, cache, f, scope)
		if evalErr != nil {
			return FormulaEvalTrace{}, fmt.Errorf("%w: %s for product %d: %w",
				costcalcdom.ErrFormulaEval, f.FormulaCode, productSysID, evalErr)
		}
		return result, nil
	}
}

// evalSnapshotFormula handles a SNAPSHOT formula.
// SNAPSHOT formulas capture a value at a point in time — they read the referenced
// param from scope (already computed) and echo it as a pass-through.
func evalSnapshotFormula(f Formula, scope map[string]any) FormulaEvalTrace {
	val := snapshotValue(f, scope)
	return FormulaEvalTrace{
		FormulaCode:     f.FormulaCode,
		Expression:      f.Expression,
		ResultParamCode: f.ResultParamCode,
		Output:          val,
	}
}

// snapshotValue resolves the float64 value for a SNAPSHOT formula from scope.
// It tries the first input param first, then falls back to the result param itself.
func snapshotValue(f Formula, scope map[string]any) float64 {
	if len(f.InputParamCodes) > 0 {
		if v, ok := scope[f.InputParamCodes[0]]; ok {
			if fv, ok2 := v.(float64); ok2 {
				return fv
			}
		}
		return float64(0)
	}
	if v, ok := scope[f.ResultParamCode]; ok {
		if fv, ok2 := v.(float64); ok2 {
			return fv
		}
	}
	return float64(0)
}

// rmUnitResolver resolves the per-unit cost for one RM line. aggregateRMCost
// is calc-agnostic about which cascade it is summing -- resolveRMUnitCost
// (RM_RATE / COST_RM_TOTAL) and resolveRMLandedCost (RM_LANDED_COST) are its
// two implementations, called from separate aggregateRMCost invocations in
// ComputeProduct so each result param gets its own independently-summed
// total instead of one aliasing the other.
type rmUnitResolver func(in ComputeInput, rm *costroute.Rm) (float64, error)

// aggregateRMCost iterates every sequence in the route and sums the RM
// contributions using resolve for each line's per-unit cost. Note: per the
// costroute design the level-1 seq produces the FG; we treat every seq as
// contributing because intermediate seqs feed the FG via their RMs (the
// formula chain rolls them up — see S8b.7 chunk processor).
//
// plan carries the DENIER-mode ratio overrides (nil = INPUT mode: route ratio
// and resolve for every line, the legacy behavior).
func aggregateRMCost(in ComputeInput, plan *rmRatioPlan, resolve rmUnitResolver) (float64, []RMCostDetail, map[int32]float64, error) {
	var totalRM float64
	detail := []RMCostDetail{}
	byLevel := map[int32]float64{}

	for _, seq := range in.Route.Seqs {
		if seq == nil {
			continue
		}
		// Only sequences producing the target product contribute to its
		// per-unit cost. Upstream sequences feed in via UpstreamCosts when
		// their FG product is referenced as a PRODUCT-type RM.
		if seq.ProductSysID != in.ProductSysID {
			continue
		}
		level := seq.RouteLevel
		for _, rm := range seq.Rms {
			if rm == nil {
				continue
			}
			unit, ratio, denier, source, denierSource, err := plan.lineUnitAndRatio(in, rm, resolve)
			if err != nil {
				return 0, nil, nil, fmt.Errorf("product %d level %d: %w", in.ProductSysID, level, err)
			}
			contribution := unit * ratio
			totalRM += contribution
			byLevel[level] += contribution
			detail = append(detail, RMCostDetail{
				RouteLevel:   level,
				RMType:       rm.RmType,
				RefCode:      rmRefCode(rm),
				ShadeCode:    rm.RouteRmShadeCode,
				UnitCost:     unit,
				Ratio:        ratio,
				Contribution: contribution,
				Denier:       denier,
				RatioSource:  source,
				DenierSource: denierSource,
			})
		}
	}
	return totalRM, detail, byLevel, nil
}

// resolveUpstreamProductCost resolves the per-unit cost of a PRODUCT-type RM
// from already-computed upstream product costs. Shared by resolveRMUnitCost
// (RM_RATE) and resolveRMLandedCost (RM_LANDED_COST): PRODUCT-type RMs have
// no distinct "landed" cost concept in the DSL or anywhere else in the
// codebase, so both read the exact same in.UpstreamCosts[rm.RmProductSysID]
// value -- RM_LANDED_COST and RM_RATE are identical for PRODUCT-type lines
// by design, not by coincidence.
func resolveUpstreamProductCost(in ComputeInput, rm *costroute.Rm) (float64, error) {
	cost, ok := in.UpstreamCosts[rm.RmProductSysID]
	if !ok {
		return 0, fmt.Errorf("%w: upstream product %d", costcalcdom.ErrMissingUpstreamCost, rm.RmProductSysID)
	}
	return cost, nil
}

// resolveItemCostVal resolves the per-unit cost of an ITEM-type RM from the
// calc-type-selected cost_val snapshot. Shared by resolveRMUnitCost
// (RM_RATE) and resolveRMLandedCost (RM_LANDED_COST): no distinct ITEM-type
// "landed" cost mechanism has been defined, so RM_LANDED_COST and RM_RATE
// stay equal for ITEM-type RM lines by design, matching PRODUCT-type above.
func resolveItemCostVal(in ComputeInput, rm *costroute.Rm) (float64, error) {
	key := rm.RmItemCode + "|"
	rates, ok := in.RMCosts[key]
	if !ok {
		return 0, fmt.Errorf("%w: item %s", costcalcdom.ErrMissingRMCost, rm.RmItemCode)
	}
	return rates.CostVal, nil
}

// resolveRMUnitCost picks the per-unit RM_RATE cost for a single RM line
// based on its discriminator. Returns a wrapped sentinel error so the chunk
// processor can classify the product as BLOCKED.
func resolveRMUnitCost(in ComputeInput, rm *costroute.Rm) (float64, error) {
	switch rm.RmType {
	case costroute.RmTypeProduct:
		return resolveUpstreamProductCost(in, rm)
	case costroute.RmTypeItem:
		return resolveItemCostVal(in, rm)
	case costroute.RmTypeGroup:
		key := rm.RmGroupCode + "|"
		rates, ok := in.RMCosts[key]
		if !ok {
			return 0, fmt.Errorf("%w: group %s", costcalcdom.ErrMissingRMCost, rm.RmGroupCode)
		}
		if in.GroupRMUseCostVal {
			return groupCostVal(in.CalcType, in.RMRateOrder, rates), nil
		}
		// GROUP-type RMs use the first non-zero of cr_rate, sr_rate, pr_rate,
		// in the order F_YARN_RM_RATE configures (migration 000518;
		// in.RMRateOrder, see loader.LoadRMRateOrder). When all are zero, fall
		// back to yarnCostVal, which is calc-type selected (cost_val /
		// cost_mark / cost_sim): this is how manually priced groups
		// (marketing_default_value -> FP, landed FL) reach MB/yarn. Zero is a
		// valid "no rate yet" state, not an error -- only a missing row (!ok
		// above) is.
		cost, _ := rmcost.FirstNonZeroWithLabel(rmRateCandidates(in.RMRateOrder, rates))
		if cost == 0 {
			cost = yarnCostVal(in.CalcType, rates)
		}
		return cost, nil
	default:
		return 0, fmt.Errorf("unknown RM type %q", rm.RmType)
	}
}

// yarnCostVal is the calc-type-selected price of a GROUP RM for yarn costing:
// rates.CostVal, except that SELLING with no Selling price (cost_sim = 0) takes
// the group's Forecast price (cost_mark). MB costing uses groupCostVal instead.
func yarnCostVal(calcType costcalcdom.CalculationType, rates RMCostRates) float64 {
	if rates.CostVal == 0 && calcType == costcalcdom.CalcTypeSelling {
		return rates.CostMark
	}
	return rates.CostVal
}

// groupCostVal resolves a GROUP RM for MB costing (spec 000452): CostVal is
// already the valuation cascade result. ACTUAL keeps 0 (no fallback to CR, which
// lacks freight/duty, and 0 must stay visible to Finance for the ERP push).
// FORECAST/SELLING fall back to the CR->SR->PR cascade, since cost_mark/cost_sim
// are often unset and that is today's behavior.
func groupCostVal(calcType costcalcdom.CalculationType, order []string, rates RMCostRates) float64 {
	if rates.CostVal != 0 || calcType == costcalcdom.CalcTypeActual {
		return rates.CostVal
	}
	cost, _ := rmcost.FirstNonZeroWithLabel(rmRateCandidates(order, rates))
	return cost
}

// resolveRMLandedCost picks the per-unit RM_LANDED_COST for a single RM
// line. PRODUCT- and ITEM-type RMs share resolveRMUnitCost's exact
// mechanism via resolveUpstreamProductCost/resolveItemCostVal -- no distinct
// "landed" definition exists for either type, so RM_LANDED_COST and RM_RATE
// are identical for those two RM types by design. Only GROUP-type RMs
// diverge: RM_LANDED_COST runs its own calc-type-DEPENDENT cascade (unlike
// RM_RATE's calc-type-agnostic CR/SR/PR cascade), configured by
// F_YARN_RM_LANDED's expression column (migrations 000519, 000599):
//   - ACTUAL:             first non-zero of CL -> SL -> FL -> PP. PP (the
//     PO-based landed projection) is the last-resort fallback, mirroring PR
//     at the tail of RM_RATE's CR -> SR -> PR cascade; without it, groups
//     with only PO data silently resolved a landed cost of 0 (000599).
//   - FORECAST:           first non-zero of SP -> PP -> FP
//   - SELLING:            DELIBERATE PLACEHOLDER, no SELLING-specific
//     landed-cost definition exists anywhere in the codebase today (see
//     migration 000519's comment for the full rationale) -- treated
//     identically to FORECAST (SP->PP->FP) until a real definition is
//     decided. Revisit this branch alongside that decision, not silently.
//   - unrecognized/other: also falls back to the FORECAST list, for the
//     same "never hard-fail a cost computation over bad config" reason
//     RMRateOrder falls back to DefaultRMRateOrder.
func resolveRMLandedCost(in ComputeInput, rm *costroute.Rm) (float64, error) {
	switch rm.RmType {
	case costroute.RmTypeProduct:
		return resolveUpstreamProductCost(in, rm)
	case costroute.RmTypeItem:
		return resolveItemCostVal(in, rm)
	case costroute.RmTypeGroup:
		key := rm.RmGroupCode + "|"
		rates, ok := in.RMCosts[key]
		if !ok {
			return 0, fmt.Errorf("%w: group %s", costcalcdom.ErrMissingRMCost, rm.RmGroupCode)
		}
		order := rmLandedOrderForCalcType(in.RMLandedOrder, string(in.CalcType))
		cost, _ := rmcost.FirstNonZeroWithLabel(rmLandedCandidates(order, rates))
		return cost, nil
	default:
		return 0, fmt.Errorf("unknown RM type %q", rm.RmType)
	}
}

// rmRateCandidates maps a GROUP-RM cascade order (tokens CR/SR/PR) onto
// rates' matching fields, in that order, for rmcost.FirstNonZeroWithLabel. An
// empty/nil order falls back to DefaultRMRateOrder (loader.go), preserving
// the pre-Task-C hardcoded CR->SR->PR behavior for callers -- including
// existing tests -- that construct a ComputeInput without RMRateOrder.
func rmRateCandidates(order []string, rates RMCostRates) []rmcost.LabeledRate {
	if len(order) == 0 {
		order = DefaultRMRateOrder
	}
	candidates := make([]rmcost.LabeledRate, 0, len(order))
	for _, tok := range order {
		switch tok {
		case "CR":
			candidates = append(candidates, rmcost.LabeledRate{Value: rates.CrRate, Label: "CR"})
		case "SR":
			candidates = append(candidates, rmcost.LabeledRate{Value: rates.SrRate, Label: "SR"})
		case "PR":
			candidates = append(candidates, rmcost.LabeledRate{Value: rates.PrRate, Label: "PR"})
		}
	}
	return candidates
}

// rmLandedCandidates maps a GROUP-RM landed-cost cascade order (tokens
// CL/SL/FL/PP for ACTUAL, SP/PP/FP for FORECAST/SELLING) onto rates' matching
// fields, in that order, for rmcost.FirstNonZeroWithLabel. Callers resolve
// the order itself via rmLandedOrderForCalcType before calling this, so an
// empty order here (e.g. a caller-constructed empty slice) simply yields no
// candidates rather than silently defaulting -- keeping the defaulting
// decision in exactly one place.
func rmLandedCandidates(order []string, rates RMCostRates) []rmcost.LabeledRate {
	candidates := make([]rmcost.LabeledRate, 0, len(order))
	for _, tok := range order {
		switch tok {
		case "CL":
			candidates = append(candidates, rmcost.LabeledRate{Value: rates.ClRate, Label: "CL"})
		case "SL":
			candidates = append(candidates, rmcost.LabeledRate{Value: rates.SlRate, Label: "SL"})
		case "FL":
			candidates = append(candidates, rmcost.LabeledRate{Value: rates.FlRate, Label: "FL"})
		case "SP":
			candidates = append(candidates, rmcost.LabeledRate{Value: rates.SpRate, Label: "SP"})
		case "PP":
			candidates = append(candidates, rmcost.LabeledRate{Value: rates.PpRate, Label: "PP"})
		case "FP":
			candidates = append(candidates, rmcost.LabeledRate{Value: rates.FpRate, Label: "FP"})
		}
	}
	return candidates
}

func rmRefCode(rm *costroute.Rm) string {
	switch rm.RmType {
	case costroute.RmTypeProduct:
		return fmt.Sprintf("product:%d", rm.RmProductSysID)
	case costroute.RmTypeItem:
		return rm.RmItemCode
	case costroute.RmTypeGroup:
		return rm.RmGroupCode
	default:
		return ""
	}
}

// recordProductSpanError marks the product span failed and tags it with the
// error status. The blocked-vs-failed nuance is classified by the caller
// (recordComputeError); here we only distinguish success from non-success.
func recordProductSpanError(span trace.Span, err error) {
	span.RecordError(err)
	span.SetAttributes(attribute.String("status", "error"))
}

func evalOneFormula(ctx context.Context, cache *evaluator.Cache, f Formula, scope map[string]any) (FormulaEvalTrace, error) {
	start := time.Now()
	defer func() {
		metrics.FormulaEvalSeconds.WithLabelValues(f.FormulaCode).Observe(time.Since(start).Seconds())
	}()

	// Formula evaluation is a hot path (thousands/sec). Only allocate a span
	// when the parent is actually recording (i.e. the trace is sampled),
	// otherwise skip span creation entirely for zero overhead.
	if trace.SpanFromContext(ctx).IsRecording() {
		_, span := otel.Tracer(tracerName).Start(ctx, spanCostCalcFormulaEval,
			trace.WithAttributes(attribute.String("formula_code", f.FormulaCode)))
		defer span.End()
	}

	prevSize := cache.Size()
	ev, err := cache.GetOrCompile(f.FormulaCode, f.Expression)
	if err != nil {
		return FormulaEvalTrace{}, err
	}
	if cache.Size() > prevSize {
		metrics.RecordEvalCacheMiss()
		metrics.EvalCacheEntries.Set(float64(cache.Size()))
	} else {
		metrics.RecordEvalCacheHit()
	}
	out, nonFinite, err := ev.RunWithDiag(scope)
	if err != nil {
		return FormulaEvalTrace{}, err
	}
	inputs := pickFormulaInputs(f, scope)
	if nonFinite != evaluator.NonFiniteNone {
		observeNonFinite(f, nonFinite, inputs)
	}
	return FormulaEvalTrace{
		FormulaCode:     f.FormulaCode,
		Expression:      f.Expression,
		Inputs:          inputs,
		ResultParamCode: f.ResultParamCode,
		Output:          out,
		NonFinite:       nonFinite,
	}, nil
}

// nonFiniteLogged throttles the WARN log emitted by observeNonFinite.
//
// Throttling scheme: ONE log line per (formula_code, kind) pair per process
// lifetime, enforced by a sync.Map of *sync.Once. Formula evaluation runs at
// thousands/sec, so an unthrottled per-occurrence log would drown the log
// pipeline the moment a single bad divisor appears in a batch — the first
// occurrence carries all the diagnostic value, and the Prometheus counter
// (which IS per-occurrence) carries the volume. The key includes the kind so a
// formula that produces both a NaN and a -Inf reports both, since those are
// different defects. Nothing resets the map: a repeat in a later batch is
// intentionally silent in the log and visible only in the counter.
var nonFiniteLogged sync.Map // map[string]*sync.Once

// observeNonFinite records a swallowed non-finite evaluation: an
// always-incremented Prometheus counter plus a throttled WARN log carrying the
// context a counter cannot (expression text and the actual input values).
//
// The evaluator has already turned the result into 0 by the time this runs.
// This function is pure observability — it must never influence the returned
// number.
func observeNonFinite(f Formula, kind evaluator.NonFiniteKind, inputs map[string]float64) {
	metrics.RecordFormulaNonFinite(f.FormulaCode, kind.String())

	key := f.FormulaCode + "|" + kind.String()
	actual, _ := nonFiniteLogged.LoadOrStore(key, &sync.Once{})
	once, ok := actual.(*sync.Once)
	if !ok {
		return
	}
	once.Do(func() {
		log.Warn().
			Str("formula_code", f.FormulaCode).
			Str("expression", f.Expression).
			Str("non_finite_kind", kind.String()).
			Str("result_param_code", f.ResultParamCode).
			Interface("inputs", inputs).
			Msg("formula produced a non-finite result (NaN/Inf); it was converted to a fabricated 0 — " +
				"this cost number is not a computed value. Logged once per formula_code+kind per process; " +
				"see finance_cost_formula_non_finite_total for the true rate.")
	})
}

func pickFormulaInputs(f Formula, scope map[string]any) map[string]float64 {
	out := make(map[string]float64, len(f.InputParamCodes))
	for _, code := range f.InputParamCodes {
		if v, ok := scopeFloat(scope, code); ok {
			out[code] = v
		}
	}
	return out
}

func scopeFloat(scope map[string]any, key string) (float64, bool) {
	v, ok := scope[key]
	if !ok {
		return 0, false
	}
	return toFloat(v)
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

// scopeSnapshot narrows the working evaluation scope into the map persisted
// as cpc_param_snapshot. Keys still marked in zeroFilled at this point never
// received a real value during the compute pass — they are the synthetic
// placeholder buildInitialScope injected purely so expr-lang would not panic
// on a nil variable — so they are omitted entirely rather than persisted as a
// fabricated 0. An absent key is exactly the signal
// GetRouteCostSheetHandler/the Excel export already use to print "-"
// (Decision #8), so no new absent/present mechanism is introduced here.
//
// Non-finite (NaN/Inf) fabricated zeros are deliberately NOT marked here. The
// snapshot is a flat map[string]float64 whose keys are param codes; marking a
// param would mean either widening the value type (a breaking change for every
// reader of cpc_param_snapshot — GetRouteCostSheetHandler, the Excel export,
// extractCaptiveDeliveryCosts) or injecting synthetic sentinel keys into the
// param namespace that those same key-iterating readers would render as if
// they were real params. Both are worse than the gap. The marker lives in
// cpc_formula_trace instead, which is already per-formula and carries a
// struct that can grow a field safely.
func scopeSnapshot(scope map[string]any, zeroFilled map[string]bool) map[string]float64 {
	out := make(map[string]float64, len(scope))
	for k, v := range scope {
		if zeroFilled[k] {
			continue
		}
		if f, ok := toFloat(v); ok {
			out[k] = f
		}
	}
	return out
}

// buildCostByLevel constructs the full multi-level cost breakdown.
// It combines:
//   - The FG's own RM contributions (from aggregateRMCost byLevel map)
//   - All upstream products' costs keyed by their route level
//
// This gives the user visibility into all levels of the DAG, not just
// the FG's direct RM input.
func buildCostByLevel(
	byLevel map[int32]float64,
	totalConv float64,
	route *costroute.Graph,
	fgProductID int64,
	upstreamCosts map[int64]float64,
) []LevelContribution {
	seen := make(map[int32]bool)
	routeLen := 0
	if route != nil {
		routeLen = len(route.Seqs)
	}
	out := make([]LevelContribution, 0, len(byLevel)+routeLen)

	// Level 1: FG itself — use aggregated RM cost from byLevel
	for l, rmCost := range byLevel {
		out = append(out, LevelContribution{
			ProductSysID: fgProductID,
			Level:        l,
			RMCost:       rmCost,
			Conversion:   totalConv, // assign all conversion to FG level for now
		})
		seen[l] = true
	}

	// Upstream levels: each route seq that is NOT the FG
	if route != nil {
		for _, seq := range route.Seqs {
			if seq == nil || seq.ProductSysID == fgProductID {
				continue
			}
			level := seq.RouteLevel
			if seen[level] {
				continue // don't overwrite FG level
			}
			cost := upstreamCosts[seq.ProductSysID]
			out = append(out, LevelContribution{
				ProductSysID: seq.ProductSysID,
				Level:        level,
				RMCost:       cost,
			})
			seen[level] = true
		}
	}

	slices.SortFunc(out, func(a, b LevelContribution) int {
		if a.Level != b.Level {
			if a.Level < b.Level {
				return -1
			}
			return 1
		}
		return 0
	})
	return out
}

// findTerminalFormula returns the single formula whose result param is not
// consumed as an input by any other formula in the set — i.e. the DAG sink.
// Used when a product's formula chain does not explicitly produce COST_STAGE_OUT.
//
// When multiple sinks exist (e.g. CAP_FINAL + VB1_DEL…VB5_DEL), the function
// picks the terminal with the deepest computation chain (most formula ancestors).
// This is robust to product type changes and param renames: the "primary" cost
// formula naturally has more intermediate steps feeding it than variant/helper
// terminals like OIL_GAIN or VOLUME_BUCKET_X_DEL_COST.
func findTerminalFormula(formulas []Formula) (*Formula, error) { //nolint:gocognit,gocyclo // depth-first memoised DAG traversal is cohesive and cannot be split further
	// Build set of all params consumed as inputs (to identify terminals).
	allInputs := make(map[string]bool, len(formulas)*2)
	for _, f := range formulas {
		for _, inp := range f.InputParamCodes {
			allInputs[inp] = true
		}
	}

	// Map resultParamCode → formula for depth traversal.
	byResult := make(map[string]*Formula, len(formulas))
	for i := range formulas {
		byResult[formulas[i].ResultParamCode] = &formulas[i]
	}

	// computeDepth returns the length of the longest formula ancestor chain.
	// Memoised via depthCache to avoid re-traversal.
	depthCache := make(map[string]int, len(formulas))
	var computeDepth func(code string) int
	computeDepth = func(resultCode string) int {
		if v, ok := depthCache[resultCode]; ok {
			return v
		}
		f, ok := byResult[resultCode]
		if !ok {
			depthCache[resultCode] = 0
			return 0
		}
		maxParent := 0
		for _, inp := range f.InputParamCodes {
			if d := computeDepth(inp); d > maxParent {
				maxParent = d
			}
		}
		depth := maxParent + 1
		depthCache[resultCode] = depth
		return depth
	}

	var terminals []Formula
	for _, f := range formulas {
		if !allInputs[f.ResultParamCode] {
			terminals = append(terminals, f)
		}
	}

	switch len(terminals) {
	case 1:
		return &terminals[0], nil
	case 0:
		return nil, fmt.Errorf("formula DAG has no terminal node (cycle or empty set)")
	default:
		// Multiple terminals: pick the one with the deepest computation chain.
		// Ties broken by FormulaCode for determinism.
		best := &terminals[0]
		bestDepth := computeDepth(best.ResultParamCode)
		for i := 1; i < len(terminals); i++ {
			d := computeDepth(terminals[i].ResultParamCode)
			if d > bestDepth || (d == bestDepth && terminals[i].FormulaCode < best.FormulaCode) {
				best = &terminals[i]
				bestDepth = d
			}
		}
		return best, nil
	}
}

// resolveFinalCost determines the final cost when COST_STAGE_OUT is absent from scope.
// Pure-RM products (no formulas) return totalRM; formula products infer the DAG sink.
// A sink that is an auxiliary (oil) param fails with ErrMissingFinalCostFormula.
func resolveFinalCost(in ComputeInput, scope map[string]any, totalRM float64) (float64, error) {
	if len(in.Formulas) == 0 {
		return totalRM, nil
	}
	candidates := excludeInformationalFormulas(in.Formulas)
	if len(candidates) == 0 {
		return 0, fmt.Errorf("%w: product %d: only %d informational conversion formulas loaded (%s), no cost sink to infer; complete CAPP",
			costcalcdom.ErrMissingFinalCostFormula, in.ProductSysID, len(in.Formulas),
			strings.Join(formulaCodes(in.Formulas), ", "))
	}
	terminal, termErr := findTerminalFormula(candidates)
	if termErr != nil {
		return 0, fmt.Errorf("%w: product %d: %w", costcalcdom.ErrFormulaEval, in.ProductSysID, termErr)
	}
	if auxiliaryResultParams[terminal.ResultParamCode] {
		return 0, fmt.Errorf("%w: product %d: only %d auxiliary formulas loaded (%s), inferred terminal %s -> %s is not a cost sink; complete CAPP",
			costcalcdom.ErrMissingFinalCostFormula, in.ProductSysID, len(in.Formulas),
			strings.Join(formulaCodes(in.Formulas), ", "), terminal.FormulaCode, terminal.ResultParamCode)
	}
	fc, _ := scopeFloat(scope, terminal.ResultParamCode)
	return fc, nil
}

// auxiliaryResultParams are formula result params that are cost components,
// never a product's final cost. When findTerminalFormula infers one of them as
// the DAG sink, the product's CAPP is missing its real cost chain (e.g. only
// the oil params backfilled by migration 000525) and reading the sink would
// silently report the oil value — typically 0 — as the cost per unit.
var auxiliaryResultParams = map[string]bool{
	ParamOilCost:           true,
	ParamOilGain:           true,
	ParamOilGainPOYDefault: true,
}

// informationalResultParams are route-conversion breakdown params (migration
// 000605). They are display-only and must be INVISIBLE to terminal inference,
// both as candidates and as consumers: F_YARN_CAP/DEL_CONV_STAGE read
// CAPTIVE/DELIVERY_COST_QLTY_LOSS, so leaving them in would stop those real
// cost sinks from being terminals, while leaving them as candidates would let
// the deepest-terminal heuristic pick TOTAL_*_CONV as the final cost.
var informationalResultParams = map[string]bool{
	"CAP_CONV_STAGE":  true,
	"DEL_CONV_STAGE":  true,
	paramTotalCapConv: true,
	"TOTAL_DEL_CONV":  true,
}

// excludeInformationalFormulas drops formulas producing informational params.
func excludeInformationalFormulas(formulas []Formula) []Formula {
	out := make([]Formula, 0, len(formulas))
	for _, f := range formulas {
		if !informationalResultParams[f.ResultParamCode] {
			out = append(out, f)
		}
	}
	return out
}

// formulaCodes returns the formula codes of the set, in load order.
func formulaCodes(formulas []Formula) []string {
	out := make([]string, 0, len(formulas))
	for _, f := range formulas {
		out = append(out, f.FormulaCode)
	}
	return out
}

func inputHash(in ComputeInput, totalRM float64) string {
	h := sha256.New()
	if _, e := fmt.Fprintf(h, "p:%d|period:%s|type:%s|rm:%.6f|cappN:%d|fN:%d",
		in.ProductSysID, in.Period, in.CalcType, totalRM, len(in.CAPP), len(in.Formulas)); e != nil {
		_ = e
	}
	// Sort CAPP keys for deterministic hash.
	cappKeys := make([]string, 0, len(in.CAPP))
	for k := range in.CAPP {
		cappKeys = append(cappKeys, k)
	}
	slices.Sort(cappKeys)
	for _, k := range cappKeys {
		if _, e := fmt.Fprintf(h, "|capp:%s=%.6f", k, in.CAPP[k]); e != nil {
			_ = e
		}
	}
	for _, f := range in.Formulas {
		if _, e := fmt.Fprintf(h, "|f:%s=%s", f.FormulaCode, f.Expression); e != nil {
			_ = e
		}
	}
	writeOverrideHash(h, in.RMDenierOverride)
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// writeOverrideHash appends the sorted RM denier overrides to h. Nothing is
// written when there are none, so the hash of a product without overrides is
// unchanged.
func writeOverrideHash(h io.Writer, ovr costroute.DenierOverrides) {
	productIDs := make([]int64, 0, len(ovr.Product))
	for id := range ovr.Product {
		productIDs = append(productIDs, id)
	}
	slices.Sort(productIDs)
	for _, id := range productIDs {
		if _, e := fmt.Fprintf(h, "|ovr:P:%d=%.6f", id, ovr.Product[id]); e != nil {
			_ = e
		}
	}
	groupCodes := make([]string, 0, len(ovr.Group))
	for code := range ovr.Group {
		groupCodes = append(groupCodes, code)
	}
	slices.Sort(groupCodes)
	for _, code := range groupCodes {
		if _, e := fmt.Fprintf(h, "|ovr:G:%s=%.6f", code, ovr.Group[code]); e != nil {
			_ = e
		}
	}
}
