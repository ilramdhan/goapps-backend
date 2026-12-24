package costcalc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/rs/zerolog/log"

	"github.com/mutugading/goapps-backend/pkg/costcalc/metrics"
	calcdomain "github.com/mutugading/goapps-backend/services/finance/internal/domain/costcalc"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costroute"
)

// loaderKind* constants identify a bulk loader stage for metrics labels.
const (
	loaderKindProducts        = "products"
	loaderKindRoutes          = "routes"
	loaderKindCAPP            = "capp"
	loaderKindFormulas        = "formulas"
	loaderKindRMCosts         = "rmcosts"
	loaderKindUpstream        = "upstream"
	loaderKindSellingSnapshot = "selling_snapshot"
	loaderKindMBCosts         = "mb_costs"
	loaderKindSpinFixedCost   = "spin_fixed_cost"
	loaderKindRMRateOrder     = "rm_rate_order"
	loaderKindRMLandedOrder   = "rm_landed_order"
	loaderKindOilContext      = "oil_context"
	loaderKindSuperbaCost     = "superba_cost"
	loaderKindUpstreamSnap    = "upstream_param_snapshot"
	loaderKindProductType     = "product_type_code"
	loaderKindRMRatioMode     = "rm_ratio_mode"
	loaderKindRMGroupDenier   = "rm_group_denier"
	loaderKindUpstreamDenier  = "upstream_denier"
	loaderKindRMDenierOvr     = "rm_denier_override"
	loaderKindMachineDefault  = "machine_param_default"
	loaderKindFixCostMin      = "fixcost_min_threshold"
)

// rmRateOrderFormulaCode is the mst_formula row whose expression column, since
// migration 000518, carries the GROUP-RM cascade order instead of the legacy
// Oracle-DSL text it held before (see 000518's comment for the full history).
// This formula's type is RM_LOOKUP, which the expr-lang evaluator never runs
// (see compute.go's FormulaType switch), so its expression was already
// display-only text -- repurposing it as a small config value changes no
// evaluator behavior.
const rmRateOrderFormulaCode = "F_YARN_RM_RATE"

// DefaultRMRateOrder is the historical GROUP-RM cascade fallback order --
// first non-zero of CR->SR->PR wins. Used whenever F_YARN_RM_RATE's
// expression is missing, empty, or fails to parse, so a config typo can never
// hard-fail a cost computation.
var DefaultRMRateOrder = []string{"CR", "SR", "PR"}

// validRMRateTokens is the closed set of tokens ParseRMRateOrder accepts.
var validRMRateTokens = map[string]bool{"CR": true, "SR": true, "PR": true}

// ParseRMRateOrder parses a comma-separated GROUP-RM cascade order (e.g.
// "CR,SR,PR") from F_YARN_RM_RATE's expression column. Tokens are trimmed and
// upper-cased before matching. Returns the parsed order and true on success;
// returns (nil, false) when the expression is empty/blank, any token is not
// one of CR/SR/PR, or a token repeats -- callers should fall back to
// DefaultRMRateOrder in every false case rather than propagate an error.
func ParseRMRateOrder(expr string) ([]string, bool) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, false
	}

	parts := strings.Split(expr, ",")
	order := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, p := range parts {
		tok := strings.ToUpper(strings.TrimSpace(p))
		if !validRMRateTokens[tok] || seen[tok] {
			return nil, false
		}
		seen[tok] = true
		order = append(order, tok)
	}
	return order, true
}

// RMRateOrderLoader resolves the GROUP-RM cascade fallback order from
// F_YARN_RM_RATE's expression column. It is deliberately a small standalone
// interface rather than a new ProductLoader method: ProductLoader already has
// several fake implementations in this package and in application/mbbatch's
// tests, and none of them need to know about this narrow, optional config
// value. A nil RMRateOrderLoader (the zero value of Service.rmRateOrderLoader)
// disables it, falling back to DefaultRMRateOrder -- mirroring the
// MBProductSetChecker/mbProductGuard pattern in service.go.
type RMRateOrderLoader interface {
	// LoadRMRateOrder returns the current GROUP-RM cascade order. It never
	// returns an error: any DB failure or invalid/unparseable expression is
	// logged as a warning and resolved to DefaultRMRateOrder internally, per
	// the "never hard-fail a cost computation over a config typo" contract.
	LoadRMRateOrder(ctx context.Context) []string
}

// rmLandedOrderFormulaCode is the mst_formula row whose expression column,
// since migration 000519, carries the calc-type-keyed GROUP-RM landed-cost
// cascade order instead of the pass-through "RM_RATE" text it held before
// (see 000519's comment for the full history). Like F_YARN_RM_RATE, this
// formula's type is RM_LOOKUP, so its expression is display-only/config
// text — the expr-lang evaluator never reads it.
const rmLandedOrderFormulaCode = "F_YARN_RM_LANDED"

// calcTypeActual, calcTypeForecast, calcTypeSelling are the section keys
// ParseRMLandedOrder recognizes in F_YARN_RM_LANDED's expression column.
const (
	calcTypeActual   = "ACTUAL"
	calcTypeForecast = "FORECAST"
	calcTypeSelling  = "SELLING"
)

// DefaultRMLandedOrderActual is the hardcoded fallback GROUP-RM landed-cost
// cascade for calc_type ACTUAL — first non-zero of CL->SL->FL->PP wins. Used
// whenever F_YARN_RM_LANDED's expression is missing, empty, or its ACTUAL
// section fails to parse, so a config typo can never hard-fail a cost
// computation.
//
// PP (the PO-based landed projection) sits at the tail of the ACTUAL cascade
// on purpose, mirroring how PR (the PO-based rate) closes RM_RATE's ACTUAL
// cascade CR->SR->PR. Before migration 000599 the ACTUAL cascade stopped at
// FL, so RM groups that only had PO data (CL/SL/FL all zero) silently got an
// RM_LANDED_COST of 0 even though RM_RATE resolved a non-zero PR — e.g. prod
// period 202608 had 188 of 378 RM groups in that state.
var DefaultRMLandedOrderActual = []string{"CL", "SL", "FL", "PP"}

// DefaultRMLandedOrderForecast is the hardcoded fallback GROUP-RM
// landed-cost cascade for calc_type FORECAST — first non-zero of
// SP->PP->FP wins. Also used for SELLING: no SELLING-specific landed-cost
// definition exists anywhere in the codebase today (see 000519's migration
// comment), so SELLING is a deliberate placeholder that mirrors FORECAST
// until a real definition is decided. Revisit alongside that decision.
var DefaultRMLandedOrderForecast = []string{"SP", "PP", "FP"}

// validRMLandedTokensByCalcType is the closed set of tokens
// ParseRMLandedOrder accepts per calc_type section. ACTUAL accepts PP (PO
// projection) as its last-resort fallback — see DefaultRMLandedOrderActual —
// but never SP/FP, which are forecast-only (spot/future projections).
var validRMLandedTokensByCalcType = map[string]map[string]bool{
	calcTypeActual:   {"CL": true, "SL": true, "FL": true, "PP": true},
	calcTypeForecast: {"SP": true, "PP": true, "FP": true},
	calcTypeSelling:  {"SP": true, "PP": true, "FP": true},
}

// ParseRMLandedOrder parses the calc-type-keyed GROUP-RM landed-cost cascade
// format from F_YARN_RM_LANDED's expression column, e.g.
// "ACTUAL:CL,SL,FL,PP;FORECAST:SP,PP,FP;SELLING:SP,PP,FP".
//
// Each semicolon-separated section is "CALC_TYPE:CSV-of-tokens". Sections are
// parsed independently: a missing, unparseable, or invalid section for one
// calc_type does not affect the others — callers resolve each calc_type's
// entry in the returned map by falling back to that calc_type's hardcoded
// default whenever it is absent, exactly like ParseRMRateOrder's
// all-or-nothing contract but scoped per section instead of per whole
// expression.
func ParseRMLandedOrder(expr string) map[string][]string {
	result := make(map[string][]string, len(validRMLandedTokensByCalcType))
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return result
	}

	for _, section := range strings.Split(expr, ";") {
		calcType, order, ok := parseRMLandedSection(section)
		if !ok {
			continue
		}
		result[calcType] = order
	}
	return result
}

// parseRMLandedSection parses a single "CALC_TYPE:CSV-of-tokens" section of
// the landed-cascade expression. Returns ok=false if the section is
// malformed, the calc_type key is unrecognized, or any token is invalid for
// that calc_type or repeats.
func parseRMLandedSection(section string) (calcType string, order []string, ok bool) {
	section = strings.TrimSpace(section)
	if section == "" {
		return "", nil, false
	}

	parts := strings.SplitN(section, ":", 2)
	if len(parts) != 2 {
		return "", nil, false
	}
	calcType = strings.ToUpper(strings.TrimSpace(parts[0]))
	validTokens, known := validRMLandedTokensByCalcType[calcType]
	if !known {
		return "", nil, false
	}

	tokens := strings.Split(parts[1], ",")
	seen := make(map[string]bool, len(tokens))
	order = make([]string, 0, len(tokens))
	for _, t := range tokens {
		tok := strings.ToUpper(strings.TrimSpace(t))
		if !validTokens[tok] || seen[tok] {
			return "", nil, false
		}
		seen[tok] = true
		order = append(order, tok)
	}
	if len(order) == 0 {
		return "", nil, false
	}
	return calcType, order, true
}

// rmLandedOrderForCalcType resolves the effective GROUP-RM landed-cost
// cascade order for a given calc_type from a parsed config map, falling back
// to the hardcoded default for that calc_type when absent. SELLING and any
// unrecognized calc_type fall back to the FORECAST default — see
// DefaultRMLandedOrderForecast's doc comment for why.
func rmLandedOrderForCalcType(cfg map[string][]string, calcType string) []string {
	if order, ok := cfg[calcType]; ok {
		return order
	}
	if calcType == calcTypeActual {
		return DefaultRMLandedOrderActual
	}
	return DefaultRMLandedOrderForecast
}

// RMLandedOrderLoader resolves the calc-type-keyed GROUP-RM landed-cost
// cascade order from F_YARN_RM_LANDED's expression column. Mirrors
// RMRateOrderLoader's design: a small standalone interface rather than a new
// ProductLoader method, so existing ProductLoader fakes are unaffected. A nil
// RMLandedOrderLoader disables it, falling back to the hardcoded defaults for
// every calc_type.
type RMLandedOrderLoader interface {
	// LoadRMLandedOrder returns the current calc-type-keyed GROUP-RM
	// landed-cost cascade config. It never returns an error: any DB failure
	// or invalid/unparseable section is logged as a warning and that
	// section falls back to its hardcoded default internally.
	LoadRMLandedOrder(ctx context.Context) map[string][]string
}

// observeLoad observes bulk loader latency under the given kind label.
func observeLoad(kind string, start time.Time) {
	metrics.BulkLoadSeconds.WithLabelValues(kind).Observe(time.Since(start).Seconds())
}

// ProductLoader bulk-loads everything computeProduct needs for a chunk of products.
// All methods MUST be safe to call concurrently across chunks; the default
// implementation only reads from the connection pool.
type ProductLoader interface {
	LoadProducts(ctx context.Context, ids []int64) (map[int64]*costproductmaster.CostProductMaster, error)
	LoadRoutesByProducts(ctx context.Context, productSysIDs []int64) (map[int64]*costroute.Graph, error)
	LoadCAPP(ctx context.Context, productSysIDs []int64) (map[int64]map[string]float64, error)
	// LoadCAPPText returns the per-product map of paramCode → text value for
	// params stored in cpp_value_text. The calc engine never sees these — the
	// evaluator scope is float-only, so text params are dropped by scopeSnapshot
	// and can never reach cpc_param_snapshot. The cost sheet export reads them
	// here instead, straight from current master data.
	LoadCAPPText(ctx context.Context, productSysIDs []int64) (map[int64]map[string]string, error)
	LoadFormulas(ctx context.Context, productSysIDs []int64) (map[int64][]Formula, error)
	LoadRMCosts(ctx context.Context, itemCodes []string, period string, calcType string) (map[string]RMCostRates, error)
	LoadUpstreamCosts(ctx context.Context, productSysIDs []int64, period, calcType string) (map[int64]float64, error)
	// LoadSellingSnapshots returns the param_snapshot from the most recent SELLING
	// calc result for each product+period. Returns empty inner map if no SELLING
	// result exists for a product. Never returns an error for missing data.
	LoadSellingSnapshots(ctx context.Context, productSysIDs []int64, period string) (map[int64]map[string]float64, error)
	// LoadMBCosts bulk-loads the latest active cst_mb_cost value per (mbh_id, cost_type)
	// for MB_COST_LOOKUP formulas. Keyed by mbh_id (lowercase UUID string), then by
	// cost_type (ACTUAL/SELLING/FORECAST). Missing (mbh_id, cost_type) pairs are simply
	// absent from the inner map — callers must check presence, not assume zero-value.
	LoadMBCosts(ctx context.Context, mbhIDs []string) (map[string]map[string]float64, error)
	// LoadSpinFixedCost returns the POY spin fixed-cost pool for a period, keyed by
	// the scope code the formulas reference (SPIN_POWER_MONTH, ...), together with
	// the period of the master row it resolved to. An empty SpinPool.Period means no
	// active row sits at or before the requested period; the caller treats that as
	// fatal, because an absent pool would zero POY fixed cost instead of failing.
	LoadSpinFixedCost(ctx context.Context, period string) (SpinPool, error)
	// LoadCalculatedParams returns, per product, the set of applicable param codes whose
	// mst_parameter.param_category is 'CALCULATED' — params the engine must produce, not
	// read. Feeds ComputeInput.CalculatedParams so the compute pass can refuse a
	// CALCULATED param that no ACTIVE formula produces instead of using the synthetic 0
	// buildInitialScope leaves in scope (D-02).
	LoadCalculatedParams(ctx context.Context, productSysIDs []int64) (map[int64]map[string]bool, error)
	// LoadOilContext returns, per product whose type has an oil class
	// (cost_product_type.cpt_oil_class), the oil context the engine needs to
	// resolve OIL_RATE: class, type code, stored OIL_NAME, the type's default
	// oil RM group and its allowed set. Products whose type has no oil class
	// are absent from the map (nil *OilInput => no oil resolution).
	LoadOilContext(ctx context.Context, productSysIDs []int64) (map[int64]*OilInput, error)
	// LoadSuperbaCost returns, per SUPERBA-class product only, the resolved
	// Superba Cost SP row (SuperbaCost.Found=false when the shade has no active
	// row). Other products are absent.
	LoadSuperbaCost(ctx context.Context, productSysIDs []int64) (map[int64]*SuperbaCost, error)
	// LoadUpstreamParamSnapshots returns, per upstream product, the committed
	// cpc_param_snapshot for the period + calc type (same row filter as
	// LoadUpstreamCosts). Products with no committed row are absent. Feeds the
	// POY-only VB loss inheritance (see applyInheritedVBLoss).
	LoadUpstreamParamSnapshots(ctx context.Context, productSysIDs []int64, period, calcType string) (map[int64]map[string]float64, error)
	// LoadProductTypeCodes returns cost_product_type.cpt_type_code per product
	// for every product type, unlike LoadOilContext which only covers types with
	// an oil class. Products not found are absent.
	LoadProductTypeCodes(ctx context.Context, productSysIDs []int64) (map[int64]string, error)
	// LoadProductRMRatioModes returns the effective RM ratio mode per product:
	// cpm_rm_ratio_mode (000579) when set, else cpt_rm_ratio_mode
	// (INPUT | DENIER, upper-cased). Products not found are absent
	// and treated as INPUT. Feeds ComputeInput.RMRatioMode.
	LoadProductRMRatioModes(ctx context.Context, productSysIDs []int64) (map[int64]string, error)
	// LoadRMGroupDeniers returns cst_rm_group_head.denier keyed by group_code
	// for active groups with a non-NULL denier. Groups without a denier are
	// absent. The second map is denier_use_draft for the same groups. Feeds
	// ComputeInput.RMGroupDenier / RMGroupUseDraft.
	LoadRMGroupDeniers(ctx context.Context, groupCodes []string) (map[string]float64, map[string]bool, error)
	// LoadUpstreamDeniers returns the product-master DENIER param of every
	// given (upstream) product. Products without a value are absent. Feeds
	// ComputeInput.UpstreamDenier.
	LoadUpstreamDeniers(ctx context.Context, productSysIDs []int64) (map[int64]float64, error)
	// LoadRMDenierOverrides returns each given (owner) product's own RM denier
	// overrides (cost_product_rm_denier_override, 000578). Products without
	// an override are absent. Feeds ComputeInput.RMDenierOverride.
	LoadRMDenierOverrides(ctx context.Context, productSysIDs []int64) (map[int64]costroute.DenierOverrides, error)
	// LoadMachineParamDefaults returns, per product, paramCode -> default of
	// the product's MC_NAME machine (mst_machine_param_default, 000614).
	// Products whose machine has no default are absent. Feeds
	// ComputeInput.MachineDefaults.
	LoadMachineParamDefaults(ctx context.Context, productSysIDs []int64) (map[int64]map[string]float64, error)
	// LoadFixCostMinThresholds returns, per product, the fixed cost floor per
	// kg (000615): product cpm_fixcost_min_threshold, else its MC_NAME
	// machine's mc_fixcost_min_threshold. Products with neither are absent.
	// Feeds ComputeInput.FixCostMinThreshold.
	LoadFixCostMinThresholds(ctx context.Context, productSysIDs []int64) (map[int64]float64, error)
}

// SpinPool is the POY spin fixed-cost pool resolved for a period, together with
// the period of the master row it actually came from. Period is empty when no
// row at or before the requested period exists.
type SpinPool struct {
	Period string
	Values map[string]float64
}

type productLoader struct {
	db *sql.DB
	// superba overrides the SUPERBA MB cost source; nil uses the master table.
	superba SuperbaCostSource
}

// NewProductLoader constructs the default bulk loader implementation.
func NewProductLoader(db *sql.DB) ProductLoader {
	return &productLoader{db: db}
}

// =============================================================================
// LoadProducts
// =============================================================================

// LoadProducts hydrates cost_product_master rows for the given sys IDs. ItemCode
// carries the ORION_ITEM param only (no header fallback).
func (l *productLoader) LoadProducts(ctx context.Context, ids []int64) (map[int64]*costproductmaster.CostProductMaster, error) {
	defer observeLoad(loaderKindProducts, time.Now())
	out := map[int64]*costproductmaster.CostProductMaster{}
	if len(ids) == 0 {
		return out, nil
	}
	const q = `
		SELECT cpm_product_sys_id, cpm_product_code, cpm_product_type_id, cpm_product_name,
		       COALESCE(cpm_shade_code, ''), COALESCE(cpm_grade_code, ''), COALESCE(cpm_description, ''),
		       COALESCE(cpm_erp_item_code, ''), COALESCE(cpm_erp_grade_code_1, ''), COALESCE(cpm_erp_grade_code_2, ''),
		       cpm_erp_linked_at, COALESCE(cpm_erp_linked_by, ''),
		       cpm_is_active,
		       cpm_created_at, cpm_created_by, cpm_updated_at, COALESCE(cpm_updated_by, ''),
		       COALESCE(cpm_shade_name,''), COALESCE(cpm_flex_01,''), COALESCE(cpm_flex_02,''), COALESCE(cpm_flex_03,''),
		       COALESCE(cpm_source,''), cpm_is_locked,
		       COALESCE((SELECT BTRIM(cpp.cpp_value_text)
		                   FROM cost_product_parameter cpp
		                   JOIN mst_parameter mp ON mp.id = cpp.cpp_param_id
		                  WHERE cpp.cpp_product_sys_id = cost_product_master.cpm_product_sys_id
		                    AND mp.param_code = 'ORION_ITEM' AND mp.deleted_at IS NULL), '')
		FROM cost_product_master
		WHERE cpm_product_sys_id = ANY($1)`
	rows, err := l.db.QueryContext(ctx, q, pq.Array(ids))
	if err != nil {
		return nil, fmt.Errorf("load products: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	for rows.Next() {
		var (
			sysID        int64
			code         string
			typeID       int32
			name         string
			shade, grade string
			desc         string
			erpItem      string
			erpG1, erpG2 string
			erpAt        sql.NullTime
			erpBy        string
			active       bool
			createdAt    time.Time
			createdBy    string
			updatedAt    time.Time
			updatedBy    string
			shadeName    string
			flex01       string
			flex02       string
			flex03       string
			source       string
			locked       bool
			itemCode     string
		)
		if scanErr := rows.Scan(
			&sysID, &code, &typeID, &name, &shade, &grade, &desc,
			&erpItem, &erpG1, &erpG2, &erpAt, &erpBy,
			&active, &createdAt, &createdBy, &updatedAt, &updatedBy,
			&shadeName, &flex01, &flex02, &flex03,
			&source, &locked, &itemCode,
		); scanErr != nil {
			return nil, fmt.Errorf("scan product row: %w", scanErr)
		}
		var erpAtPtr *time.Time
		if erpAt.Valid {
			t := erpAt.Time
			erpAtPtr = &t
		}
		out[sysID] = costproductmaster.Reconstruct(
			sysID, code, typeID, name, shade, grade, desc,
			erpItem, erpG1, erpG2, erpAtPtr, erpBy,
			active, createdAt, createdBy, updatedAt, updatedBy,
			shadeName, flex01, flex02, flex03,
			source, locked,
		)
		out[sysID].RestoreItemCode(itemCode)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate product rows: %w", err)
	}
	return out, nil
}

// =============================================================================
// LoadRoutesByProducts
// =============================================================================

// LoadRoutesByProducts returns the active route Graph keyed by the REQUESTED
// product sys id. Two cases (self-contained DAG model, migration 000244):
//
//  1. Requested product is the head of its own route_head (FG-level products).
//  2. Requested product is an intermediate that exists only as a seq inside
//     another FG's route_head — return the SAME owning Graph keyed by the
//     intermediate's product_sys_id (so the engine's `routes[productID]`
//     lookup works for intermediates too).
//
// Same product_sys_id may appear in multiple FGs' routes; we pick any one
// (DISTINCT ON arbitrary tiebreak) — engine only reads the seq matching this
// product, so all sibling intermediates are present + correct in either graph.
func (l *productLoader) LoadRoutesByProducts(ctx context.Context, productSysIDs []int64) (map[int64]*costroute.Graph, error) { //nolint:gocognit,gocyclo // single-pass bulk row assembly
	defer observeLoad(loaderKindRoutes, time.Now())
	out := map[int64]*costroute.Graph{}
	if len(productSysIDs) == 0 {
		return out, nil
	}

	// 1. Resolve each requested product to its owning head_id (via crh OR crs).
	const resolveQ = `
		SELECT DISTINCT ON (product_sys_id) product_sys_id, head_id
		FROM (
		  SELECT crh.crh_product_sys_id AS product_sys_id, crh.crh_head_id AS head_id, 0 AS rank
		  FROM cost_route_head crh
		  WHERE crh.crh_routing_status IN ('COMPLETE','LOCKED')
		    AND crh.crh_deleted_at IS NULL
		    AND crh.crh_product_sys_id = ANY($1)
		  UNION ALL
		  SELECT crs.crs_product_sys_id AS product_sys_id, crs.crs_head_id AS head_id, 1 AS rank
		  FROM cost_route_seq crs
		  JOIN cost_route_head crh ON crh.crh_head_id = crs.crs_head_id
		  WHERE crh.crh_routing_status IN ('COMPLETE','LOCKED')
		    AND crh.crh_deleted_at IS NULL
		    AND crs.crs_deleted_at IS NULL
		    AND crs.crs_product_sys_id = ANY($1)
		) t
		ORDER BY product_sys_id, rank ASC, head_id DESC`
	rRows, err := l.db.QueryContext(ctx, resolveQ, pq.Array(productSysIDs))
	if err != nil {
		return nil, fmt.Errorf("resolve product to head: %w", err)
	}
	productToHead := map[int64]int64{}
	headIDSet := map[int64]struct{}{}
	for rRows.Next() {
		var pid, hid int64
		if scanErr := rRows.Scan(&pid, &hid); scanErr != nil {
			if e := rRows.Close(); e != nil {
				_ = e
			}
			return nil, fmt.Errorf("scan product→head: %w", scanErr)
		}
		productToHead[pid] = hid
		headIDSet[hid] = struct{}{}
	}
	if rErr := rRows.Err(); rErr != nil {
		if e := rRows.Close(); e != nil {
			_ = e
		}
		return nil, fmt.Errorf("iterate product→head: %w", rErr)
	}
	if e := rRows.Close(); e != nil {
		_ = e
	}
	if len(headIDSet) == 0 {
		return out, nil
	}
	headIDs := make([]int64, 0, len(headIDSet))
	for hid := range headIDSet {
		headIDs = append(headIDs, hid)
	}

	// 2. Load full Head rows for those heads.
	const headQ = `
		SELECT crh_head_id, crh_product_sys_id, crh_routing_status, crh_version,
		       COALESCE(crh_promoted_from_draft_id, 0), COALESCE(crh_cyl_type_id, 0),
		       COALESCE(crh_notes, ''),
		       crh_created_at, crh_created_by, crh_updated_at, COALESCE(crh_updated_by, '')
		FROM cost_route_head
		WHERE crh_head_id = ANY($1)
		  AND crh_deleted_at IS NULL`
	headRows, err := l.db.QueryContext(ctx, headQ, pq.Array(headIDs))
	if err != nil {
		return nil, fmt.Errorf("load route heads: %w", err)
	}
	headsByID := map[int64]*costroute.Head{}
	productByHeadID := map[int64]int64{} // FG product for the route — not used in output keying anymore
	scanHeadIDs := make([]int64, 0)
	if err := scanRouteHeads(headRows, headsByID, productByHeadID, &scanHeadIDs); err != nil {
		return nil, err
	}

	// 3. Seqs for those heads.
	seqs, seqsByHeadID, err := l.loadSeqsForHeads(ctx, headIDs)
	if err != nil {
		return nil, err
	}

	// 4. Rms for those heads.
	if err := l.loadRmsForHeads(ctx, headIDs, seqs); err != nil {
		return nil, err
	}

	// 5. Assemble Graphs keyed by REQUESTED product_sys_id (intermediates +
	//    FG point at the same Graph instance for shared head).
	for pid, hid := range productToHead {
		h, ok := headsByID[hid]
		if !ok {
			continue
		}
		out[pid] = &costroute.Graph{
			Head: h,
			Seqs: seqsByHeadID[hid],
		}
	}
	return out, nil
}

func scanRouteHeads(rows *sql.Rows, headsByID map[int64]*costroute.Head, productByHeadID map[int64]int64, headIDs *[]int64) error {
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	for rows.Next() {
		h := &costroute.Head{}
		if err := rows.Scan(
			&h.HeadID, &h.ProductSysID, &h.RoutingStatus, &h.Version,
			&h.PromotedFromDraftID, &h.CylTypeID, &h.Notes,
			&h.CreatedAt, &h.CreatedBy, &h.UpdatedAt, &h.UpdatedBy,
		); err != nil {
			return fmt.Errorf("scan route head: %w", err)
		}
		headsByID[h.HeadID] = h
		productByHeadID[h.HeadID] = h.ProductSysID
		*headIDs = append(*headIDs, h.HeadID)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate route heads: %w", err)
	}
	return nil
}

func (l *productLoader) loadSeqsForHeads(ctx context.Context, headIDs []int64) (map[int64]*costroute.Seq, map[int64][]*costroute.Seq, error) {
	const seqQ = `
		SELECT crs_seq_id, crs_head_id, crs_product_sys_id,
		       crs_route_level, crs_route_seq,
		       COALESCE(crs_route_name, ''), COALESCE(crs_route_item_code, ''),
		       COALESCE(crs_route_shade_code, ''), COALESCE(crs_route_shade_name, ''),
		       crs_position_x, crs_position_y
		FROM cost_route_seq
		WHERE crs_head_id = ANY($1)
		  AND crs_deleted_at IS NULL
		ORDER BY crs_head_id, crs_route_level, crs_route_seq`
	rows, err := l.db.QueryContext(ctx, seqQ, pq.Array(headIDs))
	if err != nil {
		return nil, nil, fmt.Errorf("load route seqs: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	seqByID := map[int64]*costroute.Seq{}
	seqsByHeadID := map[int64][]*costroute.Seq{}
	for rows.Next() {
		s := &costroute.Seq{}
		if err := rows.Scan(
			&s.SeqID, &s.HeadID, &s.ProductSysID,
			&s.RouteLevel, &s.RouteSeq,
			&s.RouteName, &s.RouteItemCode, &s.RouteShadeCode, &s.RouteShadeName,
			&s.PositionX, &s.PositionY,
		); err != nil {
			return nil, nil, fmt.Errorf("scan route seq: %w", err)
		}
		seqByID[s.SeqID] = s
		seqsByHeadID[s.HeadID] = append(seqsByHeadID[s.HeadID], s)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate route seqs: %w", err)
	}
	return seqByID, seqsByHeadID, nil
}

func (l *productLoader) loadRmsForHeads(ctx context.Context, headIDs []int64, seqsByID map[int64]*costroute.Seq) error {
	const rmQ = `
		SELECT rm.crm_rm_id, rm.crm_seq_id, rm.crm_parent_product_sys_id, rm.crm_rm_type,
		       COALESCE(rm.crm_rm_product_sys_id, 0), COALESCE(rm.crm_rm_item_code, ''), COALESCE(rm.crm_rm_group_code, ''),
		       COALESCE(rm.crm_route_rm_name, ''), COALESCE(rm.crm_route_rm_item_code, ''),
		       COALESCE(rm.crm_route_rm_shade_code, ''), COALESCE(rm.crm_route_rm_shade_name, ''),
		       rm.crm_route_rm_ratio,
		       COALESCE(rm.crm_uom_id, 0), COALESCE(rm.crm_sub_type, ''), COALESCE(rm.crm_notes, '')
		FROM cost_route_rm rm
		JOIN cost_route_seq s ON s.crs_seq_id = rm.crm_seq_id
		WHERE s.crs_head_id = ANY($1)
		ORDER BY rm.crm_seq_id, rm.crm_rm_id`
	rows, err := l.db.QueryContext(ctx, rmQ, pq.Array(headIDs))
	if err != nil {
		return fmt.Errorf("load route rms: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	for rows.Next() {
		rm := &costroute.Rm{}
		if err := rows.Scan(
			&rm.RmID, &rm.SeqID, &rm.ParentProductSysID, &rm.RmType,
			&rm.RmProductSysID, &rm.RmItemCode, &rm.RmGroupCode,
			&rm.RouteRmName, &rm.RouteRmItemCode, &rm.RouteRmShadeCode, &rm.RouteRmShadeName,
			&rm.RouteRmRatio,
			&rm.UomID, &rm.SubType, &rm.Notes,
		); err != nil {
			return fmt.Errorf("scan route rm: %w", err)
		}
		if seq, ok := seqsByID[rm.SeqID]; ok {
			seq.Rms = append(seq.Rms, rm)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate route rms: %w", err)
	}
	return nil
}

// =============================================================================
// LoadCAPP
// =============================================================================

// LoadCAPP returns the per-product map of paramCode → numeric value for every
// applicable parameter that has a persisted value in cost_product_parameter.
// NUMBER-typed params read cpp_value_numeric directly; BOOLEAN-typed params
// (e.g. IS_BOUGHTOUT, frozen via cpp_value_flag not cpp_value_numeric — see
// mb_autogen_repository.go's mbBuildParamValues) are coalesced to 1.0/0.0 so
// expr-lang's ternary operator sees a real truthy/falsy value instead of the
// zero-fill buildInitialScope applies to variables absent from the scope
// entirely. Missing params simply don't appear in the inner map; computeProduct
// surfaces ErrMissingCAPPValue if a formula references one.
func (l *productLoader) LoadCAPP(ctx context.Context, productSysIDs []int64) (map[int64]map[string]float64, error) {
	defer observeLoad(loaderKindCAPP, time.Now())
	out := map[int64]map[string]float64{}
	if len(productSysIDs) == 0 {
		return out, nil
	}
	const q = `
		SELECT capp.capp_product_sys_id, mp.param_code,
		       COALESCE(cpp.cpp_value_numeric,
		                 CASE WHEN cpp.cpp_value_flag THEN 1.0 ELSE 0.0 END)
		FROM cost_product_applicable_param capp
		JOIN mst_parameter mp ON mp.id = capp.capp_param_id
		JOIN cost_product_parameter cpp
		     ON cpp.cpp_product_sys_id = capp.capp_product_sys_id
		    AND cpp.cpp_param_id = capp.capp_param_id
		WHERE capp.capp_product_sys_id = ANY($1)
		  AND (cpp.cpp_value_numeric IS NOT NULL OR cpp.cpp_value_flag IS NOT NULL)
		  AND mp.deleted_at IS NULL`
	rows, err := l.db.QueryContext(ctx, q, pq.Array(productSysIDs))
	if err != nil {
		return nil, fmt.Errorf("load CAPP values: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	for rows.Next() {
		var (
			productSysID int64
			paramCode    string
			val          float64
		)
		if err := rows.Scan(&productSysID, &paramCode, &val); err != nil {
			return nil, fmt.Errorf("scan CAPP row: %w", err)
		}
		inner, ok := out[productSysID]
		if !ok {
			inner = map[string]float64{}
			out[productSysID] = inner
		}
		inner[paramCode] = val
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate CAPP rows: %w", err)
	}
	return out, nil
}

// =============================================================================
// LoadCAPPText
// =============================================================================

// LoadCAPPText returns the per-product map of paramCode → text value for every
// applicable parameter whose value lives in cpp_value_text (machine names, pack
// codes, loss types, flags like "NA").
//
// These deliberately bypass the calc engine rather than riding cpc_param_snapshot:
// the evaluator scope is map[string]any narrowed to float64 by scopeSnapshot, so
// a text value is dropped before it is ever persisted. Reading master data
// directly also means the cost sheet picks up text corrections without a recalc.
// The tradeoff is that these columns show *current* names rather than the names
// as of calculation time — acceptable for labels, and it is the only option
// short of a new snapshot column plus a full re-run.
//
// PRODUCT_GRADE lookups (NS_LOSS_TYPE / BC_LOSS_TYPE) store the grade CODE
// (pg_code, the combobox value since 000546) but the sheet prints the grade
// NAME, so they are resolved to pg_name here. A value that is not a known code
// (a legacy row still holding the name, or an unmatched text) passes through
// unchanged, so both shapes render the same label.
func (l *productLoader) LoadCAPPText(ctx context.Context, productSysIDs []int64) (map[int64]map[string]string, error) {
	defer observeLoad(loaderKindCAPP, time.Now())
	out := map[int64]map[string]string{}
	if len(productSysIDs) == 0 {
		return out, nil
	}
	const q = `
		SELECT capp.capp_product_sys_id, mp.param_code,
		       COALESCE(g.pg_name, cpp.cpp_value_text)
		FROM cost_product_applicable_param capp
		JOIN mst_parameter mp ON mp.id = capp.capp_param_id
		JOIN cost_product_parameter cpp
		     ON cpp.cpp_product_sys_id = capp.capp_product_sys_id
		    AND cpp.cpp_param_id = capp.capp_param_id
		LEFT JOIN mst_product_grade g
		     ON mp.lookup_master_code = 'PRODUCT_GRADE'
		    AND g.pg_code = TRIM(cpp.cpp_value_text)
		    AND g.deleted_at IS NULL
		WHERE capp.capp_product_sys_id = ANY($1)
		  AND cpp.cpp_value_text IS NOT NULL
		  AND cpp.cpp_value_text <> ''
		  AND mp.deleted_at IS NULL`
	rows, err := l.db.QueryContext(ctx, q, pq.Array(productSysIDs))
	if err != nil {
		return nil, fmt.Errorf("load CAPP text values: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	for rows.Next() {
		var (
			productSysID int64
			paramCode    string
			val          string
		)
		if err := rows.Scan(&productSysID, &paramCode, &val); err != nil {
			return nil, fmt.Errorf("scan CAPP text row: %w", err)
		}
		inner, ok := out[productSysID]
		if !ok {
			inner = map[string]string{}
			out[productSysID] = inner
		}
		inner[paramCode] = val
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate CAPP text rows: %w", err)
	}
	return out, nil
}

// =============================================================================
// LoadFormulas
// =============================================================================

// LoadFormulas returns active formulas in topologically-sorted order, keyed per
// product. Only formulas whose result_param is assigned to the product via
// cost_product_applicable_param are included — unrelated global formulas that
// reference params the product does not own are excluded, preventing nil-input
// evaluation errors.
func (l *productLoader) LoadFormulas(ctx context.Context, productSysIDs []int64) (map[int64][]Formula, error) {
	defer observeLoad(loaderKindFormulas, time.Now())
	out := map[int64][]Formula{}
	if len(productSysIDs) == 0 {
		return out, nil
	}

	byProduct, err := l.loadPerProductFormulas(ctx, productSysIDs)
	if err != nil {
		return nil, err
	}

	for id, formulas := range byProduct {
		sorted, sortErr := topoSortFormulas(formulas)
		if sortErr != nil {
			return nil, fmt.Errorf("topo sort formulas for product %d: %w", id, sortErr)
		}
		out[id] = sorted
	}
	return out, nil
}

// loadPerProductFormulas fetches, per product, only formulas whose result param
// is present in cost_product_applicable_param for that product. Two queries:
// one for the formula heads (joined to CAPP), one for formula inputs filtered
// to the relevant formula IDs.
func (l *productLoader) loadPerProductFormulas(ctx context.Context, productSysIDs []int64) (map[int64][]Formula, error) { //nolint:gocognit // single-pass two-query assembly, cohesive
	const headQ = `
		SELECT
		    capp.capp_product_sys_id,
		    f.id            AS formula_id,
		    f.formula_code,
		    f.formula_name,
		    f.formula_type,
		    f.expression,
		    rp.param_code   AS result_param_code
		FROM cost_product_applicable_param capp
		JOIN mst_parameter rp ON rp.id = capp.capp_param_id
		                      AND rp.deleted_at IS NULL
		JOIN mst_formula f    ON f.result_param_id = capp.capp_param_id
		WHERE capp.capp_product_sys_id = ANY($1)
		  AND f.deleted_at IS NULL
		  AND f.is_active = TRUE`

	rows, err := l.db.QueryContext(ctx, headQ, pq.Array(productSysIDs))
	if err != nil {
		return nil, fmt.Errorf("load per-product formula heads: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()

	type formulaHead struct {
		code        string
		name        string
		formulaType string
		expr        string
		resultParam string
	}

	// productOrder: preserves insertion order so topo-sort has a stable input.
	productOrder := map[int64][]string{}         // productSysID → []formulaID (ordered, deduped)
	seenInProduct := map[int64]map[string]bool{} // dedup within a product
	headByID := map[string]formulaHead{}

	for rows.Next() {
		var (
			productSysID int64
			formulaID    string
			head         formulaHead
		)
		if err := rows.Scan(&productSysID, &formulaID, &head.code, &head.name, &head.formulaType, &head.expr, &head.resultParam); err != nil {
			return nil, fmt.Errorf("scan per-product formula head: %w", err)
		}
		headByID[formulaID] = head
		if seenInProduct[productSysID] == nil {
			seenInProduct[productSysID] = map[string]bool{}
		}
		if !seenInProduct[productSysID][formulaID] {
			seenInProduct[productSysID][formulaID] = true
			productOrder[productSysID] = append(productOrder[productSysID], formulaID)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate per-product formula heads: %w", err)
	}
	if len(headByID) == 0 {
		return map[int64][]Formula{}, nil
	}

	// Load inputs only for the formula IDs we actually need.
	allIDs := make([]string, 0, len(headByID))
	for id := range headByID {
		allIDs = append(allIDs, id)
	}
	inputsByID, err := l.loadFormulaInputsByIDs(ctx, allIDs)
	if err != nil {
		return nil, err
	}

	// Assemble per-product Formula slices.
	out := map[int64][]Formula{}
	for productSysID, formulaIDs := range productOrder {
		formulas := make([]Formula, 0, len(formulaIDs))
		for i, fid := range formulaIDs {
			head := headByID[fid]
			formulas = append(formulas, Formula{
				FormulaCode:     head.code,
				FormulaName:     head.name,
				FormulaType:     head.formulaType,
				Expression:      head.expr,
				ResultParamCode: head.resultParam,
				InputParamCodes: inputsByID[fid],
				SortOrder:       i,
			})
		}
		out[productSysID] = formulas
	}
	if err := l.appendReferencedConstants(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// missingConstantInputs returns the input param codes of fs that no formula in fs
// produces and that are not attached to the product (attached = CAPP param
// codes). Those are the candidates for CONSTANT auto-loading. Result is sorted
// and deduped.
func missingConstantInputs(fs []Formula, attached map[string]bool) []string {
	produced := make(map[string]bool, len(fs))
	for _, f := range fs {
		produced[f.ResultParamCode] = true
	}
	seen := map[string]bool{}
	var missing []string
	for _, f := range fs {
		for _, code := range f.InputParamCodes {
			if produced[code] || attached[code] || seen[code] {
				continue
			}
			seen[code] = true
			missing = append(missing, code)
		}
	}
	sort.Strings(missing)
	return missing
}

// appendReferencedConstants adds, per product, active CONSTANT formulas whose
// result param is an input of a loaded formula but is neither produced by a
// loaded formula nor attached to the product via CAPP (CAPP wins). This makes
// defaults such as CAP_PACK_POY_DEFAULT / OIL_GAIN_POY_DEFAULT apply to new
// products without a manual attach. CONSTANT formulas have no inputs, so no
// recursion is needed; unreferenced CONSTANTs are never loaded.
func (l *productLoader) appendReferencedConstants(ctx context.Context, byProduct map[int64][]Formula) error {
	if len(byProduct) == 0 {
		return nil
	}
	productIDs := make([]int64, 0, len(byProduct))
	for id := range byProduct {
		productIDs = append(productIDs, id)
	}
	attached, err := l.loadAttachedParamCodes(ctx, productIDs)
	if err != nil {
		return err
	}
	missingByProduct := make(map[int64][]string, len(byProduct))
	codeSet := map[string]bool{}
	for id, fs := range byProduct {
		missing := missingConstantInputs(fs, attached[id])
		missingByProduct[id] = missing
		for _, c := range missing {
			codeSet[c] = true
		}
	}
	if len(codeSet) == 0 {
		return nil
	}
	codes := make([]string, 0, len(codeSet))
	for c := range codeSet {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	constByResult, err := l.loadConstantFormulasByResultCodes(ctx, codes)
	if err != nil {
		return err
	}
	for id, missing := range missingByProduct {
		for _, code := range missing {
			cf, ok := constByResult[code]
			if !ok {
				continue
			}
			cf.SortOrder = len(byProduct[id])
			byProduct[id] = append(byProduct[id], cf)
		}
	}
	return nil
}

// loadAttachedParamCodes returns product → set of param codes attached via
// cost_product_applicable_param.
func (l *productLoader) loadAttachedParamCodes(ctx context.Context, productSysIDs []int64) (map[int64]map[string]bool, error) {
	const q = `
		SELECT capp.capp_product_sys_id, mp.param_code
		FROM cost_product_applicable_param capp
		JOIN mst_parameter mp ON mp.id = capp.capp_param_id AND mp.deleted_at IS NULL
		WHERE capp.capp_product_sys_id = ANY($1)`
	rows, err := l.db.QueryContext(ctx, q, pq.Array(productSysIDs))
	if err != nil {
		return nil, fmt.Errorf("load attached param codes: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	out := map[int64]map[string]bool{}
	for rows.Next() {
		var (
			productSysID int64
			code         string
		)
		if err := rows.Scan(&productSysID, &code); err != nil {
			return nil, fmt.Errorf("scan attached param code: %w", err)
		}
		if out[productSysID] == nil {
			out[productSysID] = map[string]bool{}
		}
		out[productSysID][code] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate attached param codes: %w", err)
	}
	return out, nil
}

// loadConstantFormulasByResultCodes returns active CONSTANT formulas keyed by
// their result param code, restricted to the given codes.
func (l *productLoader) loadConstantFormulasByResultCodes(ctx context.Context, codes []string) (map[string]Formula, error) {
	const q = `
		SELECT f.formula_code, f.formula_name, f.formula_type, f.expression, p.param_code
		FROM mst_formula f
		JOIN mst_parameter p ON p.id = f.result_param_id
		WHERE f.formula_type = 'CONSTANT'
		  AND f.is_active = TRUE
		  AND f.deleted_at IS NULL
		  AND p.deleted_at IS NULL
		  AND p.param_code = ANY($1)
		ORDER BY f.formula_code`
	rows, err := l.db.QueryContext(ctx, q, pq.Array(codes))
	if err != nil {
		return nil, fmt.Errorf("load referenced constant formulas: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	out := map[string]Formula{}
	for rows.Next() {
		var f Formula
		if err := rows.Scan(&f.FormulaCode, &f.FormulaName, &f.FormulaType, &f.Expression, &f.ResultParamCode); err != nil {
			return nil, fmt.Errorf("scan referenced constant formula: %w", err)
		}
		if _, dup := out[f.ResultParamCode]; !dup {
			out[f.ResultParamCode] = f
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate referenced constant formulas: %w", err)
	}
	return out, nil
}

// loadFormulaInputsByIDs returns map[formulaID][]paramCode for a specific set
// of formula IDs. Used by loadPerProductFormulas to avoid loading inputs for
// global formulas that do not apply to the current chunk's products.
func (l *productLoader) loadFormulaInputsByIDs(ctx context.Context, formulaIDs []string) (map[string][]string, error) {
	const q = `
		SELECT fp.formula_id, p.param_code, fp.sort_order
		FROM formula_param fp
		JOIN mst_parameter p ON p.id = fp.param_id
		WHERE fp.formula_id = ANY($1)
		  AND p.deleted_at IS NULL
		ORDER BY fp.formula_id, fp.sort_order`
	rows, err := l.db.QueryContext(ctx, q, pq.Array(formulaIDs))
	if err != nil {
		return nil, fmt.Errorf("load formula inputs by IDs: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	out := map[string][]string{}
	for rows.Next() {
		var (
			formulaID string
			paramCode string
			sortOrder int
		)
		if err := rows.Scan(&formulaID, &paramCode, &sortOrder); err != nil {
			return nil, fmt.Errorf("scan formula input by ID: %w", err)
		}
		out[formulaID] = append(out[formulaID], paramCode)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate formula inputs by ID: %w", err)
	}
	return out, nil
}

// =============================================================================
// LoadSellingSnapshots
// =============================================================================

// LoadSellingSnapshots returns the cpc_param_snapshot JSONB from the most
// recent SELLING session result for each product+period.
// Used to inject marketing_result() values into the ACTUAL/FORECAST evaluator scope.
// Returns an empty inner map (not nil, not error) when no SELLING result exists.
func (l *productLoader) LoadSellingSnapshots(ctx context.Context, productSysIDs []int64, period string) (map[int64]map[string]float64, error) {
	defer observeLoad(loaderKindSellingSnapshot, time.Now())
	out := make(map[int64]map[string]float64, len(productSysIDs))
	for _, id := range productSysIDs {
		out[id] = map[string]float64{}
	}
	if len(productSysIDs) == 0 || period == "" {
		return out, nil
	}
	const q = `
		SELECT DISTINCT ON (cpc_product_sys_id)
			cpc_product_sys_id, cpc_param_snapshot
		FROM cst_product_cost
		WHERE cpc_product_sys_id = ANY($1)
		  AND cpc_period = $2
		  AND cpc_calculation_type = 'SELLING'
		  AND cpc_status <> 'SUPERSEDED'
		ORDER BY cpc_product_sys_id, cpc_version DESC`
	rows, err := l.db.QueryContext(ctx, q, pq.Array(productSysIDs), period)
	if err != nil {
		return nil, fmt.Errorf("load selling snapshots: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	for rows.Next() {
		var (
			productSysID int64
			snapshot     []byte
		)
		if scanErr := rows.Scan(&productSysID, &snapshot); scanErr != nil {
			return nil, fmt.Errorf("scan selling snapshot: %w", scanErr)
		}
		parsed := map[string]float64{}
		if len(snapshot) > 0 && string(snapshot) != "null" {
			if jErr := json.Unmarshal(snapshot, &parsed); jErr == nil {
				out[productSysID] = parsed
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate selling snapshot rows: %w", err)
	}
	return out, nil
}

// topoSortFormulas returns formulas in evaluation order (deepest dependencies
// first) using Kahn's algorithm. Returns calcdomain.ErrCycleDetected wrapped
// with context if a cycle is found.
func topoSortFormulas(fs []Formula) ([]Formula, error) { //nolint:gocognit,gocyclo // Kahn topological sort, cohesive
	if len(fs) == 0 {
		return fs, nil
	}
	// Index by result param code.
	byResult := make(map[string]int, len(fs))
	for i, f := range fs {
		// If two formulas produce the same result_param_code (shouldn't happen
		// per the unique index added in migration 000006) we keep the first.
		if _, exists := byResult[f.ResultParamCode]; !exists {
			byResult[f.ResultParamCode] = i
		}
	}

	// Build adjacency: edge from dependency → dependent. In-degree counts
	// inputs that are themselves produced by another formula in the set.
	inDegree := make([]int, len(fs))
	adj := make([][]int, len(fs))
	for i, f := range fs {
		for _, input := range f.InputParamCodes {
			depIdx, ok := byResult[input]
			if !ok {
				// Input is a CAPP / external param — not a formula edge.
				continue
			}
			if depIdx == i {
				continue
			}
			adj[depIdx] = append(adj[depIdx], i)
			inDegree[i]++
		}
	}

	queue := make([]int, 0, len(fs))
	for i, deg := range inDegree {
		if deg == 0 {
			queue = append(queue, i)
		}
	}

	sorted := make([]Formula, 0, len(fs))
	visited := 0
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		visited++
		f := fs[n]
		f.SortOrder = len(sorted)
		sorted = append(sorted, f)
		for _, next := range adj[n] {
			inDegree[next]--
			if inDegree[next] == 0 {
				queue = append(queue, next)
			}
		}
	}
	if visited != len(fs) {
		return nil, fmt.Errorf("topoSortFormulas: %w", calcdomain.ErrCycleDetected)
	}
	return sorted, nil
}

// =============================================================================
// LoadRMCosts
// =============================================================================

// RMCostRates carries every rate resolveRMUnitCost/resolveRMLandedCost might
// need for one cst_rm_cost row: the calc-type-selected cost_val (used as-is
// for ITEM-type RMs) plus the calc-type-agnostic cr_rate/sr_rate/pr_rate
// snapshot (used by RM_RATE's GROUP-type cascade instead of cost_val — see
// resolveRMUnitCost) and the cl_rate/sl_rate/fl_rate/sp_rate/pp_rate/fp_rate
// snapshot (used by RM_LANDED_COST's GROUP-type cascade instead — see
// resolveRMLandedCost).
type RMCostRates struct {
	CostVal float64
	// CostMark is the Forecast price (cost_mark) whatever the calc type; see
	// yarnCostVal.
	CostMark float64
	CrRate   float64
	SrRate   float64
	PrRate   float64
	ClRate   float64
	SlRate   float64
	FlRate   float64
	SpRate   float64
	PpRate   float64
	FpRate   float64
}

// LoadRMCosts returns the landed cost per RM identity. The returned map key is
// "<rm_code>|<item_code>" so callers can look up either a GROUP row (item_code
// empty → trailing pipe) or a specific ITEM row.
//
// itemCodes here is overloaded for input filtering — the engine passes both
// item codes (for ITEM-type RMs) and group codes (for GROUP-type RMs) since
// cst_rm_cost stores them all in rm_code.
func (l *productLoader) LoadRMCosts(ctx context.Context, itemCodes []string, period string, calcType string) (map[string]RMCostRates, error) {
	defer observeLoad(loaderKindRMCosts, time.Now())
	out := map[string]RMCostRates{}
	if len(itemCodes) == 0 || period == "" {
		return out, nil
	}
	const q = `
		SELECT rm_code, COALESCE(item_code, ''),
		       CASE $3
		           WHEN 'ACTUAL'   THEN COALESCE(cost_val,  0)
		           WHEN 'FORECAST' THEN COALESCE(cost_mark, 0)
		           WHEN 'SELLING'  THEN COALESCE(cost_sim,  0)
		           ELSE COALESCE(cost_val, 0)
		       END,
		       COALESCE(cost_mark, 0),
		       COALESCE(cr_rate, 0), COALESCE(sr_rate, 0), COALESCE(pr_rate, 0),
		       COALESCE(cl_rate, 0), COALESCE(sl_rate, 0), COALESCE(fl_rate, 0),
		       COALESCE(sp_rate, 0), COALESCE(pp_rate, 0), COALESCE(fp_rate, 0)
		FROM cst_rm_cost
		WHERE period = $1
		  AND rm_code = ANY($2)`
	rows, err := l.db.QueryContext(ctx, q, period, pq.Array(itemCodes), calcType)
	if err != nil {
		return nil, fmt.Errorf("load RM costs: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	for rows.Next() {
		var (
			rmCode   string
			itemCode string
			rates    RMCostRates
		)
		if err := rows.Scan(&rmCode, &itemCode, &rates.CostVal, &rates.CostMark,
			&rates.CrRate, &rates.SrRate, &rates.PrRate,
			&rates.ClRate, &rates.SlRate, &rates.FlRate,
			&rates.SpRate, &rates.PpRate, &rates.FpRate); err != nil {
			return nil, fmt.Errorf("scan RM cost row: %w", err)
		}
		out[rmCode+"|"+itemCode] = rates
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate RM cost rows: %w", err)
	}
	return out, nil
}

// =============================================================================
// LoadUpstreamCosts
// =============================================================================

// LoadUpstreamCosts returns the per-unit cost of upstream products that were already
// calculated in prior waves of the same job, for products referenced as PRODUCT-type
// RMs. Rows in SUPERSEDED status are excluded. The column read depends on the
// upstream's product type.
//
// # Yarn and every non-MB type: CAPTIVE_COST_QLTY_LOSS (cpc_captive_cost)
//
// Cost sheet row 61, NOT cpc_cost_per_unit. When a downstream stage references an
// upstream product as a PRODUCT-type RM, the upstream's captive cost becomes the
// downstream's RM_RATE (row 6) and RM_LANDED_COST (row 7) — visible in the export
// template, where row 61 of column k is byte-identical to row 6 of column k+1 across
// every adjacent pair of route stages. This is what the Oracle DSL in F_YARN_RM_RATE
// (migration 000408) already specifies: `upstream_product(rm_product_legacy_id).COST_CAP_FINAL`,
// where COST_CAP_FINAL is the pre-000406 alias of CAPTIVE_COST_QLTY_LOSS.
//
// cpc_cost_per_unit is the wrong source here: it is whatever resolveFinalCost's
// terminal-formula heuristic settled on, which for most yarn products is
// DELIVERY_COST_QLTY_LOSS (row 62) — delivery cost, one step past the captive
// hand-off. On 202604/ACTUAL it matched delivery for 3,133 rows, captive for only
// 573, and neither for 5,921.
//
// COALESCE to 0 rather than skipping NULL rows: a NULL cpc_captive_cost means the
// upstream was calculated before T3.1 fixed the snapshot keys. Returning 0 keeps the
// map entry present so resolveRMUnitCost reports a zero cost instead of the
// misleading ErrMissingUpstreamCost ("not calculated yet"). This legacy tolerance is
// deliberately yarn-only.
//
// # MB (cpt_type_code = 'MB'): cpc_cost_per_unit
//
// Captive cost is a yarn cost-sheet concept. mbbatch never computes one — it passes a
// literal 0 for the captive argument and the insert wraps that in NULLIF, so every MB
// row stores NULL. Reading captive for a nested-MB reference therefore COALESCEd to 0
// while keeping the map key present, which suppressed the ErrMissingUpstreamCost guard
// and silently deleted the whole nested contribution from the parent MB's RM cost
// (defect ENG-MB-02).
//
// cpc_cost_per_unit is what MB's own seeded formula already specifies: migration
// 000452's F_MB_RM_COST branches on `mbcm_source_type='MB'` to
// `cst_product_cost.cpc_cost_per_unit[MB_ref, period, cost_type]`.
//
// No COALESCE on this branch, by design: cpc_cost_per_unit is NOT NULL (migration
// 000228), so a present row always carries a real value and an absent row leaves the
// key absent — which is exactly what makes compute raise ErrMissingUpstreamCost and
// mark the parent BLOCKED instead of publishing a quietly wrong number.
//
// # Join safety
//
// Both JOINs are INNER over NOT NULL foreign keys (cpc_product_sys_id → 000228;
// cpm_product_type_id → 000106), so no row is lost. The partial unique index
// uk_cpc_active (000228) admits at most one non-SUPERSEDED row per
// (product, period, calc_type), so the JOINs cannot fan out into duplicate map keys.
func (l *productLoader) LoadUpstreamCosts(ctx context.Context, productSysIDs []int64, period, calcType string) (map[int64]float64, error) {
	defer observeLoad(loaderKindUpstream, time.Now())
	out := map[int64]float64{}
	if len(productSysIDs) == 0 {
		return out, nil
	}
	if period == "" || calcType == "" {
		return nil, errors.New("LoadUpstreamCosts: period and calcType are required")
	}
	const q = `
		SELECT pc.cpc_product_sys_id,
		       CASE WHEN pt.cpt_type_code = 'MB'
		            THEN pc.cpc_cost_per_unit
		            ELSE COALESCE(pc.cpc_captive_cost, 0)
		       END
		FROM cst_product_cost pc
		JOIN cost_product_master cpm ON cpm.cpm_product_sys_id = pc.cpc_product_sys_id
		JOIN cost_product_type   pt  ON pt.cpt_type_id         = cpm.cpm_product_type_id
		WHERE pc.cpc_product_sys_id = ANY($1)
		  AND pc.cpc_period = $2
		  AND pc.cpc_calculation_type = $3
		  AND pc.cpc_status <> 'SUPERSEDED'`
	rows, err := l.db.QueryContext(ctx, q, pq.Array(productSysIDs), period, calcType)
	if err != nil {
		return nil, fmt.Errorf("load upstream costs: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	for rows.Next() {
		var (
			productSysID int64
			cost         float64
		)
		if err := rows.Scan(&productSysID, &cost); err != nil {
			return nil, fmt.Errorf("scan upstream cost row: %w", err)
		}
		out[productSysID] = cost
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate upstream cost rows: %w", err)
	}
	return out, nil
}

// =============================================================================
// LoadMBCosts
// =============================================================================

// LoadMBCosts bulk-loads the latest active mbc_cost_value per (mbh_id, cost_type)
// from cst_mb_cost — the only table downstream MB-cost consumers (POY, etc.) ever
// read from. Mirrors LoadRMCosts/LoadUpstreamCosts's inline-SQL-against-l.db style
// rather than delegating to postgres.CstMBCostRepository (which takes a *postgres.DB
// wrapper, not the raw *sql.DB this loader holds).
func (l *productLoader) LoadMBCosts(ctx context.Context, mbhIDs []string) (map[string]map[string]float64, error) {
	defer observeLoad(loaderKindMBCosts, time.Now())
	out := map[string]map[string]float64{}
	if len(mbhIDs) == 0 {
		return out, nil
	}
	const q = `
		SELECT DISTINCT ON (mbc_mbh_id, mbc_cost_type)
		       mbc_mbh_id, mbc_cost_type, mbc_cost_value
		FROM cst_mb_cost
		WHERE mbc_mbh_id = ANY($1)
		  AND mbc_is_active = TRUE
		ORDER BY mbc_mbh_id, mbc_cost_type, mbc_period DESC`
	rows, err := l.db.QueryContext(ctx, q, pq.Array(mbhIDs))
	if err != nil {
		return nil, fmt.Errorf("load MB costs: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	for rows.Next() {
		var (
			mbhID    string
			costType string
			val      float64
		)
		if err := rows.Scan(&mbhID, &costType, &val); err != nil {
			return nil, fmt.Errorf("scan MB cost row: %w", err)
		}
		inner, ok := out[mbhID]
		if !ok {
			inner = map[string]float64{}
			out[mbhID] = inner
		}
		inner[costType] = val
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate MB cost rows: %w", err)
	}
	return out, nil
}

// =============================================================================
// LoadSpinFixedCost
// =============================================================================

// LoadSpinFixedCost reads the POY spin fixed-cost pool (migration 000474) and
// returns it keyed by the scope codes the 000476 formulas reference.
//
// Period resolution takes the newest live row at or before the requested period,
// which is an exact match when one exists. Legacy MST_PARAM_DATA group
// MST_SPIN_FIXED_COST_4_AVG is current-only — one global snapshot, no history — so
// recomputing an older period in legacy also read the current values. Carrying the
// nearest earlier row forward reproduces that while letting mst_spin_fixed_cost
// accumulate real history: once Finance enters a monthly row it takes over from its
// own period onward, with no code change.
//
// The cutoff matters as much as the fallback. Resolving to the globally newest row
// instead would let a future pool leak into a recompute of an earlier period — costing
// 202606 off the 202607 pool — which is wrong and hard to spot, because every value
// involved stays a plausible number.
//
// Returns a zero-value SpinPool — empty Period, nil Values — and no error when no
// live row sits at or before the period. Fatality is the caller's call, not the
// loader's: bulkLoad turns the empty Period into ErrMissingSpinFixedCost so the pool
// can never silently zero POY fixed cost (the pool arm's divide guards return 0, a
// valid number that raises no error).
func (l *productLoader) LoadSpinFixedCost(ctx context.Context, period string) (SpinPool, error) {
	defer observeLoad(loaderKindSpinFixedCost, time.Now())

	// msfc_period is a zero-padded YYYYMM string, so lexicographic <= is
	// chronological.
	const q = `
		SELECT msfc_period,
		       msfc_common_poy_denier, msfc_poy_production,
		       msfc_spin_power_month, msfc_spin_manpower_month,
		       msfc_spin_overheads_month, msfc_spin_conssprs_month
		FROM mst_spin_fixed_cost
		WHERE deleted_at IS NULL
		  AND msfc_is_active = TRUE
		  AND msfc_period <= $1
		ORDER BY msfc_period DESC
		LIMIT 1`

	var poolPeriod string
	var denier, production, power, manpower, overheads, conssprs float64
	err := l.db.QueryRowContext(ctx, q, period).Scan(
		&poolPeriod,
		&denier, &production, &power, &manpower, &overheads, &conssprs,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return SpinPool{}, nil
	}
	if err != nil {
		return SpinPool{}, fmt.Errorf("load spin fixed cost: %w", err)
	}

	out := map[string]float64{}
	out[ScopeKeySpinCommonPOYDenier] = denier
	out[ScopeKeySpinPOYProduction] = production
	out[ScopeKeySpinPowerMonth] = power
	out[ScopeKeySpinManpowerMonth] = manpower
	out[ScopeKeySpinOverheadsMonth] = overheads
	out[ScopeKeySpinConsSprsMonth] = conssprs
	return SpinPool{Period: poolPeriod, Values: out}, nil
}

// =============================================================================
// LoadRMRateOrder
// =============================================================================

// LoadRMRateOrder implements RMRateOrderLoader against F_YARN_RM_RATE's
// expression column (repurposed by migration 000518). Never fails: a missing
// row, query error, or unparseable/invalid expression is logged as a warning
// and resolved to DefaultRMRateOrder, since a config typo here must never
// block a cost computation.
func (l *productLoader) LoadRMRateOrder(ctx context.Context) []string {
	defer observeLoad(loaderKindRMRateOrder, time.Now())

	const q = `
		SELECT expression
		FROM mst_formula
		WHERE formula_code = $1
		  AND deleted_at IS NULL`

	var expr string
	err := l.db.QueryRowContext(ctx, q, rmRateOrderFormulaCode).Scan(&expr)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Warn().Err(err).Str("formula_code", rmRateOrderFormulaCode).
				Msg("load GROUP-RM cascade order: query failed, falling back to default CR,SR,PR order")
		}
		return append([]string(nil), DefaultRMRateOrder...)
	}

	order, ok := ParseRMRateOrder(expr)
	if !ok {
		log.Warn().Str("formula_code", rmRateOrderFormulaCode).Str("expression", expr).
			Msg("GROUP-RM cascade order is empty or invalid, falling back to default CR,SR,PR order")
		return append([]string(nil), DefaultRMRateOrder...)
	}
	return order
}

// =============================================================================
// LoadRMLandedOrder
// =============================================================================

// LoadRMLandedOrder implements RMLandedOrderLoader against F_YARN_RM_LANDED's
// expression column (repurposed by migration 000519). Never fails: a missing
// row or query error logs a warning and falls back to the hardcoded defaults
// for every calc_type; a section that fails to parse is simply absent from
// the returned map, and rmLandedOrderForCalcType resolves that calc_type to
// its own hardcoded default independently — a typo in one section must never
// affect the others.
func (l *productLoader) LoadRMLandedOrder(ctx context.Context) map[string][]string {
	defer observeLoad(loaderKindRMLandedOrder, time.Now())

	const q = `
		SELECT expression
		FROM mst_formula
		WHERE formula_code = $1
		  AND deleted_at IS NULL`

	var expr string
	err := l.db.QueryRowContext(ctx, q, rmLandedOrderFormulaCode).Scan(&expr)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Warn().Err(err).Str("formula_code", rmLandedOrderFormulaCode).
				Msg("load GROUP-RM landed cascade order: query failed, falling back to defaults")
		}
		return map[string][]string{}
	}

	cfg := ParseRMLandedOrder(expr)
	if len(cfg) == 0 {
		log.Warn().Str("formula_code", rmLandedOrderFormulaCode).Str("expression", expr).
			Msg("GROUP-RM landed cascade order is empty or invalid, falling back to defaults")
	}
	return cfg
}

// =============================================================================
// LoadCalculatedParams
// =============================================================================

// LoadCalculatedParams returns the per-product set of applicable param codes declared
// CALCULATED in mst_parameter. Only the category is read — whether a formula actually
// produces the param is decided in the compute pass, which is the only place that knows
// which formulas survived the is_active filter.
func (l *productLoader) LoadCalculatedParams(ctx context.Context, productSysIDs []int64) (map[int64]map[string]bool, error) {
	out := map[int64]map[string]bool{}
	if len(productSysIDs) == 0 {
		return out, nil
	}
	const q = `
		SELECT capp.capp_product_sys_id, mp.param_code
		FROM cost_product_applicable_param capp
		JOIN mst_parameter mp ON mp.id = capp.capp_param_id
		WHERE capp.capp_product_sys_id = ANY($1)
		  AND mp.param_category = 'CALCULATED'
		  AND mp.deleted_at IS NULL`
	rows, err := l.db.QueryContext(ctx, q, pq.Array(productSysIDs))
	if err != nil {
		return nil, fmt.Errorf("load calculated params: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()
	for rows.Next() {
		var (
			productSysID int64
			paramCode    string
		)
		if err := rows.Scan(&productSysID, &paramCode); err != nil {
			return nil, fmt.Errorf("scan calculated param row: %w", err)
		}
		inner, ok := out[productSysID]
		if !ok {
			inner = map[string]bool{}
			out[productSysID] = inner
		}
		inner[paramCode] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate calculated param rows: %w", err)
	}
	return out, nil
}
