package costcalc

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/costcalc/evaluator"
	costcalcdom "github.com/mutugading/goapps-backend/services/finance/internal/domain/costcalc"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costroute"
)

// --- fixture helpers -------------------------------------------------------

func buildOneStageRoute(productSysID int64, rmType, refCode string, ratio float64) *costroute.Graph {
	rm := &costroute.Rm{
		RmID:         1,
		SeqID:        1,
		RmType:       rmType,
		RouteRmRatio: ratio,
	}
	switch rmType {
	case costroute.RmTypeItem:
		rm.RmItemCode = refCode
	case costroute.RmTypeGroup:
		rm.RmGroupCode = refCode
	case costroute.RmTypeProduct:
		// refCode unused; caller wires RmProductSysID directly when needed.
	}
	return &costroute.Graph{
		Head: &costroute.Head{HeadID: 1, ProductSysID: productSysID, RoutingStatus: costroute.StatusComplete},
		Seqs: []*costroute.Seq{
			{SeqID: 1, HeadID: 1, ProductSysID: productSysID, RouteLevel: 1, RouteSeq: 1, Rms: []*costroute.Rm{rm}},
		},
	}
}

func buildTwoStageRoute(fgProductSysID, upstreamProductSysID int64, fgRatio float64) *costroute.Graph {
	upstreamRm := &costroute.Rm{
		RmID:           1,
		SeqID:          1,
		RmType:         costroute.RmTypeProduct,
		RmProductSysID: upstreamProductSysID,
		RouteRmRatio:   fgRatio,
	}
	return &costroute.Graph{
		Head: &costroute.Head{HeadID: 1, ProductSysID: fgProductSysID, RoutingStatus: costroute.StatusComplete},
		Seqs: []*costroute.Seq{
			// Level-1 FG seq consumes the upstream PRODUCT.
			{SeqID: 1, HeadID: 1, ProductSysID: fgProductSysID, RouteLevel: 1, RouteSeq: 1, Rms: []*costroute.Rm{upstreamRm}},
			// Level-2 upstream seq (its cost is sourced from UpstreamCosts, not
			// recomputed in this product's compute pass).
			{SeqID: 2, HeadID: 1, ProductSysID: upstreamProductSysID, RouteLevel: 2, RouteSeq: 1, Rms: nil},
		},
	}
}

func multiLevelOnSameProduct(productSysID int64) *costroute.Graph {
	// Two seqs both producing the same FG product but at different levels —
	// exercises the per-level aggregation in CostByLevel.
	rm1 := &costroute.Rm{RmID: 1, SeqID: 1, RmType: costroute.RmTypeItem, RmItemCode: "RM_A", RouteRmRatio: 1.0}
	rm2 := &costroute.Rm{RmID: 2, SeqID: 2, RmType: costroute.RmTypeItem, RmItemCode: "RM_B", RouteRmRatio: 2.0}
	return &costroute.Graph{
		Head: &costroute.Head{HeadID: 1, ProductSysID: productSysID, RoutingStatus: costroute.StatusComplete},
		Seqs: []*costroute.Seq{
			{SeqID: 1, HeadID: 1, ProductSysID: productSysID, RouteLevel: 1, RouteSeq: 1, Rms: []*costroute.Rm{rm1}},
			{SeqID: 2, HeadID: 1, ProductSysID: productSysID, RouteLevel: 2, RouteSeq: 1, Rms: []*costroute.Rm{rm2}},
		},
	}
}

func finalCostFormula(expr string) Formula {
	return Formula{
		FormulaCode:     "F_FINAL",
		FormulaName:     "Final cost",
		Expression:      expr,
		ResultParamCode: ScopeKeyFinalCost,
		InputParamCodes: []string{ScopeKeyCostRMTotal, "WASTE_PCT"},
	}
}

// --- tests -----------------------------------------------------------------

func TestComputeProduct_HappyPath_OneItem(t *testing.T) {
	in := ComputeInput{
		ProductSysID: 42,
		Period:       "202604",
		CalcType:     costcalcdom.CalcTypeActual,
		Route:        buildOneStageRoute(42, costroute.RmTypeItem, "RM001", 1.0),
		CAPP:         map[string]float64{"WASTE_PCT": 5.0},
		Formulas:     []Formula{finalCostFormula("COST_RM_TOTAL * (1 + WASTE_PCT/100)")},
		RMCosts:      map[string]RMCostRates{"RM001|": {CostVal: 100.0}},
		EvalCache:    evaluator.NewCache(),
	}

	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.InDelta(t, 105.0, out.CostPerUnit, 1e-9)
	assert.InDelta(t, 100.0, out.TotalRMCost, 1e-9)
	assert.Len(t, out.RMCostDetail, 1)
	assert.Equal(t, "RM001", out.RMCostDetail[0].RefCode)
	assert.Len(t, out.FormulaTrace, 1)
	assert.Equal(t, ScopeKeyFinalCost, out.FormulaTrace[0].ResultParamCode)
}

// TestComputeProduct_GroupRM_CascadesCrSrPr covers resolveRMUnitCost's
// GROUP-type cascade: cr_rate → sr_rate → pr_rate, in that fixed order,
// overriding whatever cost_val the group's valuation_flag_v2 selected.
func TestComputeProduct_GroupRM_CascadesCrSrPr(t *testing.T) {
	baseIn := func(rates RMCostRates) ComputeInput {
		return ComputeInput{
			ProductSysID: 1,
			Period:       "202604",
			CalcType:     costcalcdom.CalcTypeActual,
			Route:        buildOneStageRoute(1, costroute.RmTypeGroup, "GRP001", 1.0),
			CAPP:         map[string]float64{},
			Formulas:     []Formula{finalCostFormula("COST_RM_TOTAL")},
			RMCosts:      map[string]RMCostRates{"GRP001|": rates},
			EvalCache:    evaluator.NewCache(),
		}
	}

	t.Run("cr_rate zero, sr_rate positive -> uses sr_rate", func(t *testing.T) {
		out, err := ComputeProduct(context.Background(), baseIn(RMCostRates{
			CostVal: 999.0, // must be ignored for GROUP-type RMs
			CrRate:  0,
			SrRate:  7.5,
			PrRate:  20.0,
		}))
		require.NoError(t, err)
		assert.InDelta(t, 7.5, out.CostPerUnit, 1e-9)
	})

	t.Run("cr_rate and sr_rate zero, pr_rate positive -> uses pr_rate", func(t *testing.T) {
		out, err := ComputeProduct(context.Background(), baseIn(RMCostRates{
			CostVal: 999.0,
			CrRate:  0,
			SrRate:  0,
			PrRate:  20.0,
		}))
		require.NoError(t, err)
		assert.InDelta(t, 20.0, out.CostPerUnit, 1e-9)
	})

	t.Run("cr_rate positive -> uses cr_rate regardless of sr/pr", func(t *testing.T) {
		out, err := ComputeProduct(context.Background(), baseIn(RMCostRates{
			CostVal: 999.0,
			CrRate:  3.25,
			SrRate:  7.5,
			PrRate:  20.0,
		}))
		require.NoError(t, err)
		assert.InDelta(t, 3.25, out.CostPerUnit, 1e-9)
	})

	t.Run("all three zero, cost_val 999 -> falls back to cost_val", func(t *testing.T) {
		out, err := ComputeProduct(context.Background(), baseIn(RMCostRates{CostVal: 999.0}))
		require.NoError(t, err)
		assert.InDelta(t, 999.0, out.CostPerUnit, 1e-9)
	})

	t.Run("all four zero -> zero cost, not an error", func(t *testing.T) {
		out, err := ComputeProduct(context.Background(), baseIn(RMCostRates{}))
		require.NoError(t, err)
		assert.InDelta(t, 0, out.CostPerUnit, 1e-9)
	})
}

func TestResolveRMUnitCost_Group_CostValFallback(t *testing.T) {
	rm := &costroute.Rm{RmType: costroute.RmTypeGroup, RmGroupCode: "GRP001"}
	tests := []struct {
		name    string
		rates   map[string]RMCostRates
		want    float64
		wantErr error
	}{
		{"cr non-zero ignores cost_val", map[string]RMCostRates{"GRP001|": {CostVal: 5, CrRate: 3}}, 3, nil},
		{"all zero uses cost_val", map[string]RMCostRates{"GRP001|": {CostVal: 5}}, 5, nil},
		{"all zero + cost_val 0 is zero", map[string]RMCostRates{"GRP001|": {}}, 0, nil},
		{"missing row errors", map[string]RMCostRates{}, 0, costcalcdom.ErrMissingRMCost},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveRMUnitCost(ComputeInput{RMCosts: tt.rates}, rm)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.InDelta(t, tt.want, got, 1e-9)
		})
	}
}

// TestComputeProduct_GroupRM_RespectsLoadedRMRateOrder proves that a
// non-default cascade order loaded from F_YARN_RM_RATE's expression
// (migration 000518, costcalc.ParseRMRateOrder) is actually honored by
// resolveRMUnitCost, rather than the hardcoded CR->SR->PR order always
// winning regardless of ComputeInput.RMRateOrder.
func TestComputeProduct_GroupRM_RespectsLoadedRMRateOrder(t *testing.T) {
	baseIn := func(rates RMCostRates, order []string) ComputeInput {
		return ComputeInput{
			ProductSysID: 1,
			Period:       "202604",
			CalcType:     costcalcdom.CalcTypeActual,
			Route:        buildOneStageRoute(1, costroute.RmTypeGroup, "GRP001", 1.0),
			CAPP:         map[string]float64{},
			Formulas:     []Formula{finalCostFormula("COST_RM_TOTAL")},
			RMCosts:      map[string]RMCostRates{"GRP001|": rates},
			EvalCache:    evaluator.NewCache(),
			RMRateOrder:  order,
		}
	}

	t.Run("order PR,SR,CR -> pr_rate wins even though cr_rate is also positive", func(t *testing.T) {
		out, err := ComputeProduct(context.Background(), baseIn(RMCostRates{
			CostVal: 999.0,
			CrRate:  3.25,
			SrRate:  7.5,
			PrRate:  20.0,
		}, []string{"PR", "SR", "CR"}))
		require.NoError(t, err)
		assert.InDelta(t, 20.0, out.CostPerUnit, 1e-9)
	})

	t.Run("order SR,PR -> falls to pr_rate when sr_rate is zero, ignoring cr_rate entirely", func(t *testing.T) {
		out, err := ComputeProduct(context.Background(), baseIn(RMCostRates{
			CostVal: 999.0,
			CrRate:  3.25,
			SrRate:  0,
			PrRate:  20.0,
		}, []string{"SR", "PR"}))
		require.NoError(t, err)
		assert.InDelta(t, 20.0, out.CostPerUnit, 1e-9)
	})

	t.Run("nil order -> falls back to default CR,SR,PR", func(t *testing.T) {
		out, err := ComputeProduct(context.Background(), baseIn(RMCostRates{
			CostVal: 999.0,
			CrRate:  0,
			SrRate:  7.5,
			PrRate:  20.0,
		}, nil))
		require.NoError(t, err)
		assert.InDelta(t, 7.5, out.CostPerUnit, 1e-9)
	})
}

// TestComputeProduct_ItemRM_StillUsesCostVal locks the ITEM-type behavior as
// unchanged: it reads cost_val exactly as before the GROUP-type cascade was
// introduced, never cr_rate/sr_rate/pr_rate.
func TestComputeProduct_ItemRM_StillUsesCostVal(t *testing.T) {
	in := ComputeInput{
		ProductSysID: 1,
		Period:       "202604",
		CalcType:     costcalcdom.CalcTypeActual,
		Route:        buildOneStageRoute(1, costroute.RmTypeItem, "ITM001", 1.0),
		CAPP:         map[string]float64{},
		Formulas:     []Formula{finalCostFormula("COST_RM_TOTAL")},
		RMCosts: map[string]RMCostRates{"ITM001|": {
			CostVal: 42.0,
			CrRate:  0,
			SrRate:  100.0, // must be ignored for ITEM-type RMs
			PrRate:  200.0, // must be ignored for ITEM-type RMs
		}},
		EvalCache: evaluator.NewCache(),
	}
	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)
	assert.InDelta(t, 42.0, out.CostPerUnit, 1e-9)
}

func TestComputeProduct_TwoStage_PRODUCTUpstream(t *testing.T) {
	in := ComputeInput{
		ProductSysID:  10,
		Period:        "202604",
		CalcType:      costcalcdom.CalcTypeActual,
		Route:         buildTwoStageRoute(10, 20, 2.0),
		CAPP:          map[string]float64{"WASTE_PCT": 0.0},
		Formulas:      []Formula{finalCostFormula("COST_RM_TOTAL * (1 + WASTE_PCT/100)")},
		UpstreamCosts: map[int64]float64{20: 50.0},
		EvalCache:     evaluator.NewCache(),
	}

	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)
	assert.InDelta(t, 100.0, out.TotalRMCost, 1e-9) // 50 * 2.0
	assert.InDelta(t, 100.0, out.CostPerUnit, 1e-9)
	assert.Equal(t, "product:20", out.RMCostDetail[0].RefCode)
}

func TestComputeProduct_MissingCAPP_DefaultsToZero(t *testing.T) {
	// CAPP omits WASTE_PCT; the engine pre-fills missing input params with 0
	// so the expression evaluates as COST_RM_TOTAL * (1 + 0/100) = RM_TOTAL.
	// This prevents nil-arithmetic panics for products that have partial CAPP data.
	in := ComputeInput{
		ProductSysID: 1,
		Route:        buildOneStageRoute(1, costroute.RmTypeItem, "X", 1.0),
		CAPP:         map[string]float64{},
		Formulas: []Formula{
			{
				FormulaCode:     "F_FINAL",
				Expression:      "COST_RM_TOTAL * (1 + WASTE_PCT/100)",
				ResultParamCode: "COST_STAGE_OUT",
				InputParamCodes: []string{"WASTE_PCT"},
			},
		},
		RMCosts:   map[string]RMCostRates{"X|": {CostVal: 10.0}},
		EvalCache: evaluator.NewCache(),
	}
	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)
	// WASTE_PCT defaults to 0 → 10.0 * (1 + 0/100) = 10.0
	require.InDelta(t, 10.0, out.CostPerUnit, 0.001)
}

func TestComputeProduct_MissingRMCost(t *testing.T) {
	in := ComputeInput{
		ProductSysID: 1,
		Route:        buildOneStageRoute(1, costroute.RmTypeItem, "RM_MISSING", 1.0),
		CAPP:         map[string]float64{},
		Formulas:     []Formula{finalCostFormula("COST_RM_TOTAL")},
		RMCosts:      map[string]RMCostRates{},
		EvalCache:    evaluator.NewCache(),
	}
	_, err := ComputeProduct(context.Background(), in)
	require.Error(t, err)
	require.ErrorIs(t, err, costcalcdom.ErrMissingRMCost)
}

func TestComputeProduct_MBCostLookup_ResolvesFromPreFetchedMap(t *testing.T) {
	in := ComputeInput{
		ProductSysID: 1,
		CalcType:     costcalcdom.CalcTypeActual,
		Route:        buildOneStageRoute(1, costroute.RmTypeItem, "RM001", 0), // no RM contribution
		Formulas: []Formula{
			{
				FormulaCode:     "F_MB_LOOKUP",
				FormulaType:     FormulaTypeMBCostLookup,
				ResultParamCode: ScopeKeyFinalCost,
			},
		},
		RMCosts:   map[string]RMCostRates{"RM001|": {CostVal: 0}},
		MBCosts:   map[string]float64{"ACTUAL": 42.5, "SELLING": 43.0},
		EvalCache: evaluator.NewCache(),
	}

	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.InDelta(t, 42.5, out.CostPerUnit, 1e-9)
	require.Len(t, out.FormulaTrace, 1)
	assert.Equal(t, "F_MB_LOOKUP", out.FormulaTrace[0].FormulaCode)
}

func TestComputeProduct_MBCostLookup_MissingCostType_ReturnsErrMissingMBCost(t *testing.T) {
	in := ComputeInput{
		ProductSysID: 1,
		CalcType:     costcalcdom.CalcTypeForecast,
		Route:        buildOneStageRoute(1, costroute.RmTypeItem, "RM001", 0),
		Formulas: []Formula{
			{
				FormulaCode:     "F_MB_LOOKUP",
				FormulaType:     FormulaTypeMBCostLookup,
				ResultParamCode: ScopeKeyFinalCost,
			},
		},
		RMCosts:   map[string]RMCostRates{"RM001|": {CostVal: 0}},
		MBCosts:   map[string]float64{"ACTUAL": 42.5}, // no FORECAST entry
		EvalCache: evaluator.NewCache(),
	}

	_, err := ComputeProduct(context.Background(), in)
	require.Error(t, err)
	require.ErrorIs(t, err, costcalcdom.ErrMissingMBCost)
}

func TestComputeProduct_MissingUpstream(t *testing.T) {
	in := ComputeInput{
		ProductSysID:  10,
		Route:         buildTwoStageRoute(10, 20, 1.0),
		Formulas:      []Formula{finalCostFormula("COST_RM_TOTAL")},
		UpstreamCosts: map[int64]float64{}, // empty → upstream 20 missing
		EvalCache:     evaluator.NewCache(),
	}
	_, err := ComputeProduct(context.Background(), in)
	require.Error(t, err)
	require.ErrorIs(t, err, costcalcdom.ErrMissingUpstreamCost)
}

// TestComputeProduct_YarnVB1Loss_FixedFormula checks the ENG-YARN-01 formula fix.
// Before the fix: VB1_LOSS = CHANGE_OVER_QLTY_LOSS / VOLUME_BUCKET_1_QTY (kg/MT)
// which gave kg-per-MT instead of USD/kg, inflating final cost ~2×.
// After the fix: (CHANGE_OVER_QLTY_LOSS * RM_LANDED_COST) / (VOLUME_BUCKET_1_QTY * 1000)
// = (kg × USD/kg) / (MT × 1000 kg/MT) = USD/kg — a per-kg cost.
func TestComputeProduct_YarnVB1Loss_FixedFormula(t *testing.T) {
	// Simplify to just verify the new expression computes and the chain produces
	// a final cost equal to VB1_DEL_COST when it's the deepest terminal.
	// Use small round values: 10 kg lost, $2/kg, 0.5 MT batch.
	// New VB1_LOSS = (10 * 2) / (0.5 * 1000) = 20 / 500 = 0.04 USD/kg
	// Old VB1_LOSS = 10 / 0.5 = 20 (kg-per-MT, wrong unit)
	in := ComputeInput{
		ProductSysID: 1,
		Route:        buildOneStageRoute(1, costroute.RmTypeItem, "CHIP", 1.0),
		CAPP: map[string]float64{
			"CHANGE_OVER_QLTY_LOSS":      10,
			"VOLUME_BUCKET_1_QTY":        0.5,
			"RM_LANDED_COST":             2,
			"RM_NORMS":                   1,
			"ONLY_CONV_DEL_PACK_EXCL_MB": 0.5,
			"MB_COST_MKT":                0,
			"DELIVERY_COST_BEFORE_QLOSS": 2.5,
			"QLTY_LOSS_DELIVERY_COST":    0.1,
		},
		Formulas: []Formula{
			// F_YARN_RM_LANDED: pass-through RM_RATE → RM_LANDED_COST (already in CAPP, skipped)
			// F_YARN_DEL_PRE_QL (000532): RM_NORMS * RM_LANDED_COST + ONLY_CONV_DEL_PACK_EXCL_MB + MB_COST_MKT
			{
				FormulaCode:     "F_YARN_DEL_PRE_QL",
				Expression:      delPreQLExpr,
				ResultParamCode: "DELIVERY_COST_BEFORE_QLOSS",
				InputParamCodes: []string{"RM_NORMS", "RM_LANDED_COST", "ONLY_CONV_DEL_PACK_EXCL_MB", "MB_COST_MKT"},
			},
			// F_YARN_DEL_FINAL: DELIVERY_COST_BEFORE_QLOSS + QLTY_LOSS_DELIVERY_COST
			{
				FormulaCode:     "F_YARN_DEL_FINAL",
				Expression:      "DELIVERY_COST_BEFORE_QLOSS + QLTY_LOSS_DELIVERY_COST",
				ResultParamCode: "DELIVERY_COST_QLTY_LOSS",
				InputParamCodes: []string{"DELIVERY_COST_BEFORE_QLOSS", "QLTY_LOSS_DELIVERY_COST"},
			},
			// F_YARN_VB1_LOSS: (CHANGE_OVER_QLTY_LOSS * RM_LANDED_COST) / (VOLUME_BUCKET_1_QTY * 1000)
			{
				FormulaCode:     "F_YARN_VB1_LOSS",
				Expression:      "VOLUME_BUCKET_1_QTY > 0 ? (CHANGE_OVER_QLTY_LOSS * RM_LANDED_COST) / (VOLUME_BUCKET_1_QTY * 1000) : 0",
				ResultParamCode: "VOLUME_BUCKET_1_LOSS",
				InputParamCodes: []string{"CHANGE_OVER_QLTY_LOSS", "RM_LANDED_COST", "VOLUME_BUCKET_1_QTY"},
			},
			// F_YARN_VB1_DEL: DELIVERY_COST_QLTY_LOSS + VOLUME_BUCKET_1_LOSS
			{
				FormulaCode:     "F_YARN_VB1_DEL",
				Expression:      "DELIVERY_COST_QLTY_LOSS + VOLUME_BUCKET_1_LOSS",
				ResultParamCode: "VOLUME_BUCKET_1_DEL_COST",
				InputParamCodes: []string{"DELIVERY_COST_QLTY_LOSS", "VOLUME_BUCKET_1_LOSS"},
			},
		},
		RMCosts:   map[string]RMCostRates{"CHIP|": {CostVal: 2.0}},
		EvalCache: evaluator.NewCache(),
	}
	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)

	// DEL_COST_PRE_QL = 1*2 + 0.5 = 2.5
	// COST_DEL_FINAL   = 2.5 + 0.1 = 2.6
	// VB1_LOSS         = (10*2) / (0.5*1000) = 20/500 = 0.04
	// VB1_DEL_COST     = 2.6 + 0.04 = 2.64
	// findTerminalFormula picks VB1_DEL_COST (deepest chain: 4 ancestors) over
	// DELIVERY_COST_BEFORE_QLOSS (0 ancestors) and DELIVERY_COST_QLTY_LOSS (2).
	assert.InDelta(t, 2.64, out.CostPerUnit, 0.001)
	assert.InDelta(t, 2.0, out.TotalRMCost, 0.001)
	assert.InDelta(t, 0.64, out.TotalConversion, 0.001)
}

func TestComputeProduct_DivByZero_ReturnsZeroCost(t *testing.T) {
	// Division by zero produces NaN/Inf which the evaluator converts to 0.
	// The product computes successfully with 0 cost rather than blocking.
	in := ComputeInput{
		ProductSysID: 1,
		Route:        buildOneStageRoute(1, costroute.RmTypeItem, "X", 1.0),
		CAPP:         map[string]float64{"DIVISOR": 0.0},
		Formulas: []Formula{{
			FormulaCode:     "F_FINAL",
			Expression:      "COST_RM_TOTAL / DIVISOR",
			ResultParamCode: ScopeKeyFinalCost,
			InputParamCodes: []string{ScopeKeyCostRMTotal, "DIVISOR"},
		}},
		RMCosts:   map[string]RMCostRates{"X|": {CostVal: 10.0}},
		EvalCache: evaluator.NewCache(),
	}
	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)
	require.Equal(t, float64(0), out.CostPerUnit)
}

func TestComputeProduct_NoFinalCostKey_SingleTerminal_Succeeds(t *testing.T) {
	// A product with one formula that does not output COST_STAGE_OUT should
	// succeed: the sole terminal formula's output becomes the final cost.
	// RM cost = 10.0; formula: SOMETHING_ELSE = COST_RM_TOTAL = 10.
	in := ComputeInput{
		ProductSysID: 1,
		Route:        buildOneStageRoute(1, costroute.RmTypeItem, "X", 1.0),
		Formulas: []Formula{{
			FormulaCode:     "F_SOMETHING_ELSE",
			Expression:      "COST_RM_TOTAL",
			ResultParamCode: "SOMETHING_ELSE",
			InputParamCodes: []string{ScopeKeyCostRMTotal},
		}},
		RMCosts:   map[string]RMCostRates{"X|": {CostVal: 10.0}},
		EvalCache: evaluator.NewCache(),
	}
	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)
	assert.Equal(t, 10.0, out.CostPerUnit)
}

func TestComputeProduct_NoFinalCostKey_MultipleTerminals_PicksDeepest(t *testing.T) {
	// Two terminal formulas with different chain depths.
	// F_B is deeper (F_A's output feeds F_B's sibling chain, making F_B
	// accumulate more ancestors), so F_B's output should be chosen as final cost.
	// Actually for simplicity: F_DEEP uses OUT_A as input (depth=2),
	// F_SHALLOW uses only COST_RM_TOTAL (depth=1).
	// Engine picks F_DEEP's output as final cost without error.
	in := ComputeInput{
		ProductSysID: 1,
		Route:        buildOneStageRoute(1, costroute.RmTypeItem, "X", 1.0),
		Formulas: []Formula{
			{
				FormulaCode:     "F_SHALLOW",
				Expression:      "COST_RM_TOTAL",
				ResultParamCode: "OUT_SHALLOW",
				InputParamCodes: []string{ScopeKeyCostRMTotal},
			},
			{
				// depth=2: consumes OUT_SHALLOW which itself has depth=1
				FormulaCode:     "F_DEEP",
				Expression:      "OUT_SHALLOW * 1",
				ResultParamCode: "OUT_DEEP",
				InputParamCodes: []string{"OUT_SHALLOW"},
			},
			{
				// pure helper, depth=1, terminal
				FormulaCode:     "F_HELPER",
				Expression:      "COST_RM_TOTAL",
				ResultParamCode: "OUT_HELPER",
				InputParamCodes: []string{ScopeKeyCostRMTotal},
			},
		},
		RMCosts:   map[string]RMCostRates{"X|": {CostVal: 10.0}},
		EvalCache: evaluator.NewCache(),
	}
	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)
	// F_DEEP has depth 2 → picked as final; its output = OUT_SHALLOW * 1 = totalRM = 10
	require.InDelta(t, 10.0, out.CostPerUnit, 0.001)
}

func TestComputeProduct_CostStageOut_WinsOverDeepestTerminalTieBreak(t *testing.T) {
	// Regression guard for E-13: when scope["COST_STAGE_OUT"] (ScopeKeyFinalCost)
	// is produced by an explicit formula, ComputeProduct MUST use it as the
	// final cost and MUST NOT fall through to resolveFinalCost/findTerminalFormula's
	// depth + FormulaCode-ASC tie-break (compute.go:868).
	//
	// Fixture mirrors TestComputeProduct_NoFinalCostKey_MultipleTerminals_PicksDeepest:
	// F_DEEP is the deepest terminal candidate (depth 2) and would win the
	// tie-break heuristic if it ran. But here an explicit F_STAGE_OUT formula
	// also writes COST_STAGE_OUT, so branch (a) (compute.go:227) must resolve
	// the cost to F_STAGE_OUT's output (5.0), not F_DEEP's (10.0).
	in := ComputeInput{
		ProductSysID: 1,
		Route:        buildOneStageRoute(1, costroute.RmTypeItem, "X", 1.0),
		Formulas: []Formula{
			{
				FormulaCode:     "F_SHALLOW",
				Expression:      "COST_RM_TOTAL",
				ResultParamCode: "OUT_SHALLOW",
				InputParamCodes: []string{ScopeKeyCostRMTotal},
			},
			{
				// depth=2: the tie-break's would-be winner if COST_STAGE_OUT were absent.
				FormulaCode:     "F_DEEP",
				Expression:      "OUT_SHALLOW * 1",
				ResultParamCode: "OUT_DEEP",
				InputParamCodes: []string{"OUT_SHALLOW"},
			},
			{
				// Explicit terminal sink — must win regardless of F_DEEP's depth.
				FormulaCode:     "F_STAGE_OUT",
				Expression:      "5",
				ResultParamCode: ScopeKeyFinalCost, // "COST_STAGE_OUT"
				InputParamCodes: []string{},
			},
		},
		RMCosts:   map[string]RMCostRates{"X|": {CostVal: 10.0}},
		EvalCache: evaluator.NewCache(),
	}
	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)
	// If this ever regresses to 10.0 (F_DEEP's output), branch (a) died again
	// and cpc_cost_per_unit is back to being decided by the tie-break heuristic.
	assert.Equal(t, 5.0, out.CostPerUnit, "COST_STAGE_OUT must win over the deepest-terminal tie-break (E-13)")
}

func TestComputeProduct_SnapshotIncludesInputs(t *testing.T) {
	in := ComputeInput{
		ProductSysID: 1,
		Route:        buildOneStageRoute(1, costroute.RmTypeItem, "X", 1.0),
		CAPP:         map[string]float64{"WASTE_PCT": 5.0, "OTHER": 99.0},
		Formulas:     []Formula{finalCostFormula("COST_RM_TOTAL * (1 + WASTE_PCT/100)")},
		RMCosts:      map[string]RMCostRates{"X|": {CostVal: 100.0}},
		EvalCache:    evaluator.NewCache(),
	}
	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)

	snap := out.ParamSnapshot
	assert.Contains(t, snap, "WASTE_PCT")
	assert.Contains(t, snap, "OTHER")
	assert.Contains(t, snap, ScopeKeyCostRMTotal)
	assert.Contains(t, snap, ScopeKeyFinalCost)
	assert.InDelta(t, 5.0, snap["WASTE_PCT"], 1e-9)
	assert.InDelta(t, 99.0, snap["OTHER"], 1e-9)
	assert.InDelta(t, 100.0, snap[ScopeKeyCostRMTotal], 1e-9)
}

func TestComputeProduct_InputHashIsStable(t *testing.T) {
	mk := func() ComputeInput {
		return ComputeInput{
			ProductSysID: 7,
			Period:       "202604",
			CalcType:     costcalcdom.CalcTypeActual,
			Route:        buildOneStageRoute(7, costroute.RmTypeItem, "RM", 1.0),
			CAPP:         map[string]float64{"A": 1.0, "B": 2.0},
			Formulas:     []Formula{finalCostFormula("COST_RM_TOTAL")},
			RMCosts:      map[string]RMCostRates{"RM|": {CostVal: 50.0}},
			EvalCache:    evaluator.NewCache(),
		}
	}
	out1, err := ComputeProduct(context.Background(), mk())
	require.NoError(t, err)
	out2, err := ComputeProduct(context.Background(), mk())
	require.NoError(t, err)
	assert.Equal(t, out1.InputHash, out2.InputHash)
	assert.NotEmpty(t, out1.InputHash)
}

func TestComputeProduct_CostByLevel_Aggregates(t *testing.T) {
	in := ComputeInput{
		ProductSysID: 99,
		Route:        multiLevelOnSameProduct(99),
		CAPP:         map[string]float64{},
		Formulas:     []Formula{finalCostFormula("COST_RM_TOTAL")},
		RMCosts: map[string]RMCostRates{
			"RM_A|": {CostVal: 10.0}, // contribution = 10 * 1.0 = 10 at level 1
			"RM_B|": {CostVal: 20.0}, // contribution = 20 * 2.0 = 40 at level 2
		},
		EvalCache: evaluator.NewCache(),
	}
	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)
	require.Len(t, out.CostByLevel, 2)
	assert.Equal(t, int32(1), out.CostByLevel[0].Level)
	assert.InDelta(t, 10.0, out.CostByLevel[0].RMCost, 1e-9)
	assert.Equal(t, int32(2), out.CostByLevel[1].Level)
	assert.InDelta(t, 40.0, out.CostByLevel[1].RMCost, 1e-9)
	assert.InDelta(t, 50.0, out.TotalRMCost, 1e-9)
}

// TestComputePTYMELANGEOracleReference verifies the Oracle yarn formula chain
// produces correct values for a PTY MELANGE product with standard machine inputs.
//
// Route RM: GROUP "RM_TEST" ratio=1.0, rate=1.85 → COST_RM_TOTAL=1.85.
// Computed reference values for the given CAPP inputs:
//
//	RM_NORMS       ≈ 1.00704  (1/(1-0.7%))
//	NET_PRODUCTION ≈ 4451.3   kg/day  (504 pos × 800 m/min × 92% × 1440 × 75D / 9M)
//	NET_BOB_WT     ≈ 6.40     (4.8 × sum-of-grade-fractions)
//	COST_CAP_FINAL ≈ 3.238    (RM norms + conversion + quality loss)
//	COST_DEL_FINAL ≈ 3.244    (delivery packing slightly higher)
//	VB1_DEL_COST   ≈ 3.264    (COST_DEL_FINAL + 100/5000)
//	VB2_DEL_COST   ≈ 3.254    (COST_DEL_FINAL + 100/10000)
func TestComputeProduct_MarketingResult_UsesSellingSnapshot(t *testing.T) {
	// Formula calls marketing_result(product,'CAPTIVE_NO_OF_BOB',period).
	// SellingSnapshot has CAPTIVE_NO_OF_BOB=4.8 → COST_STAGE_OUT = 100 + 4.8 = 104.8.
	// (AX_WT is deliberately not used here: it is manual-input-only and never
	// read from the snapshot — see TestComputeProduct_AXWT_ManualInputBeatsSellingSnapshot.)
	in := ComputeInput{
		ProductSysID: 55,
		Period:       "202606",
		CalcType:     costcalcdom.CalcTypeActual,
		Route:        buildOneStageRoute(55, costroute.RmTypeItem, "RM_X", 1.0),
		CAPP:         map[string]float64{},
		Formulas: []Formula{{
			FormulaCode:     "F_YARN_CAP_NO_BOB_FROM_MKT",
			Expression:      "COST_RM_TOTAL + marketing_result(1, \"CAPTIVE_NO_OF_BOB\", \"202606\")",
			ResultParamCode: ScopeKeyFinalCost,
			InputParamCodes: []string{ScopeKeyCostRMTotal},
		}},
		RMCosts:         map[string]RMCostRates{"RM_X|": {CostVal: 100.0}},
		EvalCache:       evaluator.NewCache(),
		SellingSnapshot: map[string]float64{"CAPTIVE_NO_OF_BOB": 4.8},
	}
	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)
	assert.InDelta(t, 104.8, out.CostPerUnit, 1e-9)
}

func TestComputeProduct_MarketingResult_EmptySnapshot_ReturnsZero(t *testing.T) {
	// No SELLING session available — SellingSnapshot is empty.
	// marketing_result() should return 0 gracefully; COST_STAGE_OUT = 100 + 0 = 100.
	in := ComputeInput{
		ProductSysID: 56,
		Period:       "202606",
		CalcType:     costcalcdom.CalcTypeActual,
		Route:        buildOneStageRoute(56, costroute.RmTypeItem, "RM_Y", 1.0),
		CAPP:         map[string]float64{},
		Formulas: []Formula{{
			FormulaCode:     "F_YARN_CAP_NO_BOB_FROM_MKT",
			Expression:      "COST_RM_TOTAL + marketing_result(1, \"CAPTIVE_NO_OF_BOB\", \"202606\")",
			ResultParamCode: ScopeKeyFinalCost,
			InputParamCodes: []string{ScopeKeyCostRMTotal},
		}},
		RMCosts:         map[string]RMCostRates{"RM_Y|": {CostVal: 100.0}},
		EvalCache:       evaluator.NewCache(),
		SellingSnapshot: map[string]float64{}, // no SELLING result yet
	}
	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)
	assert.InDelta(t, 100.0, out.CostPerUnit, 1e-9)
}

func TestComputePTYMELANGEOracleReference(t *testing.T) {
	t.Parallel()

	const productID int64 = 1

	capp := map[string]float64{
		"YARN_DENIER":      75.0,
		"NO_OF_POSITION":   504.0,
		"MC_SPEED":         800.0,
		"MC_EFFICIENCY":    92.0,
		"NO_OF_END":        1.0,
		"AX_WT":            4.8,
		"AX_PERC":          75.0,
		"AE_PERC":          15.0,
		"A9_PERC":          5.0,
		"A_PERC":           3.0,
		"B_PERC":           1.5,
		"C_PERC":           0.5,
		"WASTE_PCT":        0.7,
		"OPU":              2.2,
		"CAP_NO_OF_BOB":    6.0,
		"DEL_NO_OF_BOB":    6.0,
		"CAP_BOB_RATE":     0.35,
		"DEL_BOB_RATE":     0.35,
		"CAP_BOX_RATE":     1.2,
		"DEL_BOX_RATE":     1.4,
		"CHANGE_OVER_KG":   100.0,
		"VOL_BUCKET_1_QTY": 5000.0,
		"VOL_BUCKET_2_QTY": 10000.0,
		"VOL_BUCKET_3_QTY": 0.0,
		"VOL_BUCKET_4_QTY": 0.0,
		"VOL_BUCKET_5_QTY": 0.0,
		"POWER_PER_DAY":    2500.0,
		"MANPOWER_PER_DAY": 1800.0,
		"OVERHEAD_PER_DAY": 900.0,
		"SPARES_PER_DAY":   400.0,
		"MB_DOZING_PCT":    0.0,
		"MB_RATE":          0.0,
		"OIL_RATE":         0.0,
		"BC_PERC":          2.0,
		"NON_STD_PERC":     3.0,
		"BC_RECOVERY_RATE": 80.0,
		"SPECIAL_COST_1":   0.0,
		"INTERMINGLE_COST": 0.0,
	}

	route := &costroute.Graph{
		Head: &costroute.Head{HeadID: 1, ProductSysID: productID},
		Seqs: []*costroute.Seq{{
			HeadID:       1,
			ProductSysID: productID,
			RouteLevel:   1,
			Rms: []*costroute.Rm{{
				RmType:       costroute.RmTypeGroup,
				RmGroupCode:  "RM_TEST",
				RouteRmRatio: 1.0,
			}},
		}},
	}

	in := ComputeInput{
		ProductSysID: productID,
		Period:       "202606",
		CalcType:     costcalcdom.CalcTypeActual,
		Route:        route,
		CAPP:         capp,
		Formulas:     buildOracleYarnFormulaChain(),
		// GROUP-type RM: resolveRMUnitCost cascades cr_rate → sr_rate → pr_rate,
		// not cost_val. CrRate carries the reference value so this test's
		// downstream assertions (Oracle formula chain) are unaffected.
		RMCosts:       map[string]RMCostRates{"RM_TEST|": {CrRate: 1.85}},
		UpstreamCosts: map[int64]float64{},
		EvalCache:     evaluator.NewCache(),
	}

	out, err := ComputeProduct(context.Background(), in)
	require.NoError(t, err)
	require.NotNil(t, out)

	const tol = 0.01 // 1-cent tolerance for floating-point rounding

	snap := out.ParamSnapshot
	assert.InDelta(t, 1.00704, snap["RM_NORMS"], tol, "RM_NORMS")
	assert.InDelta(t, 4451.3, snap["NET_PRODUCTION"], 1.0, "NET_PRODUCTION (kg/day)")
	assert.InDelta(t, 6.40, snap["NET_BOB_WT"], tol, "NET_BOB_WT")
	assert.InDelta(t, 3.238, snap["COST_CAP_FINAL"], tol, "COST_CAP_FINAL")
	assert.InDelta(t, 3.244, snap["COST_DEL_FINAL"], tol, "COST_DEL_FINAL")
	assert.InDelta(t, 3.264, snap["VB1_DEL_COST"], tol, "VB1_DEL_COST")
	assert.InDelta(t, 3.254, snap["VB2_DEL_COST"], tol, "VB2_DEL_COST")
	// VB3-5: VOL_BUCKET_N_QTY = 0 → guard returns 0 → VBN_DEL_COST = COST_DEL_FINAL.
	assert.InDelta(t, snap["COST_DEL_FINAL"], snap["VB3_DEL_COST"], tol, "VB3_DEL_COST")
	assert.InDelta(t, snap["COST_DEL_FINAL"], snap["VB4_DEL_COST"], tol, "VB4_DEL_COST")
	assert.InDelta(t, snap["COST_DEL_FINAL"], snap["VB5_DEL_COST"], tol, "VB5_DEL_COST")
	// Terminal formula passes COST_DEL_FINAL → COST_STAGE_OUT → CostPerUnit.
	assert.InDelta(t, snap["COST_DEL_FINAL"], out.CostPerUnit, tol, "CostPerUnit == COST_DEL_FINAL")
}

// buildOracleYarnFormulaChain returns the Oracle yarn formula chain in dependency order.
func buildOracleYarnFormulaChain() []Formula {
	return []Formula{
		// SEQ 0
		{FormulaCode: "F_YARN_RM_NORMS", Expression: "1.0 / (1.0 - WASTE_PCT / 100.0)", ResultParamCode: "RM_NORMS"},
		// SEQ 1a
		{FormulaCode: "F_YARN_AE_WT", Expression: "AX_WT * AE_PERC / AX_PERC", ResultParamCode: "AE_WT"},
		{FormulaCode: "F_YARN_A9_WT", Expression: "AX_WT * A9_PERC / AX_PERC", ResultParamCode: "A9_WT"},
		{FormulaCode: "F_YARN_A_WT", Expression: "AX_WT * A_PERC / AX_PERC", ResultParamCode: "A_WT"},
		{FormulaCode: "F_YARN_B_WT", Expression: "AX_WT * B_PERC / AX_PERC", ResultParamCode: "B_WT"},
		{FormulaCode: "F_YARN_C_WT", Expression: "AX_WT * C_PERC / AX_PERC", ResultParamCode: "C_WT"},
		{FormulaCode: "F_YARN_NET_BOB_WT", Expression: "AX_WT + AE_WT + A9_WT + A_WT + B_WT + C_WT", ResultParamCode: "NET_BOB_WT"},
		// SEQ 1c
		// 000524 by-product-type expression. This fixture supplies no Oil context
		// (IS_PTY/IS_POY/IS_SUPERBA all injected as 0) and CAPP OIL_RATE is 0, so
		// OIL_COST stays 0 exactly as under the old 'OIL_RATE * OPU / 100.0' — no
		// expectation below depended on a non-zero oil cost, none needed recomputing.
		{FormulaCode: "F_YARN_OIL_COST", Expression: oilCostExpr, ResultParamCode: "OIL_COST", InputParamCodes: []string{"OIL_RATE", "OPU", "WASTE_PERC"}},
		{FormulaCode: "F_YARN_MB_COST", Expression: "MB_RATE * MB_DOZING_PCT / 100.0", ResultParamCode: "MB_COST"},
		{FormulaCode: "F_YARN_RP_DOZING", Expression: "MB_DOZING_PCT > 0 ? MB_DOZING_PCT : 0", ResultParamCode: "RP_DOZING"},
		// SEQ 2
		{FormulaCode: "F_YARN_NET_PROD", Expression: "NO_OF_POSITION * MC_SPEED * (MC_EFFICIENCY / 100.0) * 1440.0 * YARN_DENIER / 9000000.0", ResultParamCode: "NET_PRODUCTION"},
		{FormulaCode: "F_YARN_POWER_KG", Expression: "NET_PRODUCTION > 0 ? POWER_PER_DAY / NET_PRODUCTION : 0", ResultParamCode: "POWER_PER_KG"},
		{FormulaCode: "F_YARN_MANPOWER_KG", Expression: "NET_PRODUCTION > 0 ? MANPOWER_PER_DAY / NET_PRODUCTION : 0", ResultParamCode: "MANPOWER_PER_KG"},
		{FormulaCode: "F_YARN_OVERHEAD_KG", Expression: "NET_PRODUCTION > 0 ? OVERHEAD_PER_DAY * NO_OF_END / NET_PRODUCTION : 0", ResultParamCode: "OVERHEAD_PER_KG"},
		{FormulaCode: "F_YARN_SPARES_KG", Expression: "NET_PRODUCTION > 0 ? SPARES_PER_DAY / NET_PRODUCTION : 0", ResultParamCode: "SPARES_PER_KG"},
		{FormulaCode: "F_YARN_TOTAL_FIXED", Expression: "POWER_PER_KG + MANPOWER_PER_KG + OVERHEAD_PER_KG + SPARES_PER_KG", ResultParamCode: "TOTAL_FIXED_COST"},
		// SEQ 3
		{FormulaCode: "F_YARN_CAP_BOX_WT", Expression: "CAP_NO_OF_BOB * NET_BOB_WT * RM_NORMS", ResultParamCode: "CAP_BOX_WT"},
		{FormulaCode: "F_YARN_DEL_BOX_WT", Expression: "DEL_NO_OF_BOB * NET_BOB_WT * RM_NORMS", ResultParamCode: "DEL_BOX_WT"},
		// SEQ 4
		{FormulaCode: "F_YARN_CAP_PACK", Expression: "CAP_BOX_WT > 0 ? (CAP_NO_OF_BOB * CAP_BOB_RATE + CAP_BOX_RATE) / CAP_BOX_WT : 0", ResultParamCode: "CAP_PACK_COST"},
		{FormulaCode: "F_YARN_DEL_PACK", Expression: "DEL_BOX_WT > 0 ? (DEL_NO_OF_BOB * DEL_BOB_RATE + DEL_BOX_RATE) / DEL_BOX_WT : 0", ResultParamCode: "DEL_PACK_COST"},
		// SEQ 5
		{FormulaCode: "F_YARN_CONV_CAP", Expression: "TOTAL_FIXED_COST + CAP_PACK_COST + OIL_COST + INTERMINGLE_COST + SPECIAL_COST_1", ResultParamCode: "CONV_CAP_EX_MB"},
		{FormulaCode: "F_YARN_CONV_DEL", Expression: "TOTAL_FIXED_COST + DEL_PACK_COST + OIL_COST + INTERMINGLE_COST + SPECIAL_COST_1", ResultParamCode: "CONV_DEL_EX_MB"},
		// SEQ 6: COST_RM_TOTAL is injected by aggregateRMCost before formula eval.
		{FormulaCode: "F_YARN_CAP_PRE_QL", Expression: "RM_NORMS * COST_RM_TOTAL + CONV_CAP_EX_MB", ResultParamCode: "CAP_COST_PRE_QL"},
		{FormulaCode: "F_YARN_DEL_PRE_QL", Expression: "RM_NORMS * COST_RM_TOTAL + CONV_DEL_EX_MB", ResultParamCode: "DEL_COST_PRE_QL"},
		// SEQ 7
		{FormulaCode: "F_YARN_NON_STD_LOSS", Expression: "CAP_COST_PRE_QL * (NON_STD_PERC / 100.0) * (1.0 - BC_RECOVERY_RATE / 100.0)", ResultParamCode: "NON_STD_LOSS"},
		{FormulaCode: "F_YARN_BC_LOSS_CAP", Expression: "CAP_COST_PRE_QL * (BC_PERC / 100.0) * (1.0 - BC_RECOVERY_RATE / 100.0)", ResultParamCode: "BC_LOSS_CAP"},
		{FormulaCode: "F_YARN_BC_LOSS_DEL", Expression: "DEL_COST_PRE_QL * (BC_PERC / 100.0) * (1.0 - BC_RECOVERY_RATE / 100.0)", ResultParamCode: "BC_LOSS_DEL"},
		// SEQ 8
		{FormulaCode: "F_YARN_QLOSS_CAP", Expression: "BC_LOSS_CAP + NON_STD_LOSS", ResultParamCode: "QLOSS_CAP"},
		{FormulaCode: "F_YARN_QLOSS_DEL", Expression: "BC_LOSS_DEL + NON_STD_LOSS", ResultParamCode: "QLOSS_DEL"},
		// SEQ 9
		{FormulaCode: "F_YARN_CAP_FINAL", Expression: "CAP_COST_PRE_QL + QLOSS_CAP", ResultParamCode: "COST_CAP_FINAL"},
		{FormulaCode: "F_YARN_DEL_FINAL", Expression: "DEL_COST_PRE_QL + QLOSS_DEL", ResultParamCode: "COST_DEL_FINAL"},
		// SEQ 10
		{FormulaCode: "F_YARN_VB1_LOSS", Expression: "VOL_BUCKET_1_QTY > 0 ? CHANGE_OVER_KG / VOL_BUCKET_1_QTY : 0", ResultParamCode: "VB1_LOSS"},
		{FormulaCode: "F_YARN_VB2_LOSS", Expression: "VOL_BUCKET_2_QTY > 0 ? CHANGE_OVER_KG / VOL_BUCKET_2_QTY : 0", ResultParamCode: "VB2_LOSS"},
		{FormulaCode: "F_YARN_VB3_LOSS", Expression: "VOL_BUCKET_3_QTY > 0 ? CHANGE_OVER_KG / VOL_BUCKET_3_QTY : 0", ResultParamCode: "VB3_LOSS"},
		{FormulaCode: "F_YARN_VB4_LOSS", Expression: "VOL_BUCKET_4_QTY > 0 ? CHANGE_OVER_KG / VOL_BUCKET_4_QTY : 0", ResultParamCode: "VB4_LOSS"},
		{FormulaCode: "F_YARN_VB5_LOSS", Expression: "VOL_BUCKET_5_QTY > 0 ? CHANGE_OVER_KG / VOL_BUCKET_5_QTY : 0", ResultParamCode: "VB5_LOSS"},
		{FormulaCode: "F_YARN_VB1_DEL", Expression: "COST_DEL_FINAL + VB1_LOSS", ResultParamCode: "VB1_DEL_COST"},
		{FormulaCode: "F_YARN_VB2_DEL", Expression: "COST_DEL_FINAL + VB2_LOSS", ResultParamCode: "VB2_DEL_COST"},
		{FormulaCode: "F_YARN_VB3_DEL", Expression: "COST_DEL_FINAL + VB3_LOSS", ResultParamCode: "VB3_DEL_COST"},
		{FormulaCode: "F_YARN_VB4_DEL", Expression: "COST_DEL_FINAL + VB4_LOSS", ResultParamCode: "VB4_DEL_COST"},
		{FormulaCode: "F_YARN_VB5_DEL", Expression: "COST_DEL_FINAL + VB5_LOSS", ResultParamCode: "VB5_DEL_COST"},
		// Terminal: COST_STAGE_OUT = engine ScopeKeyFinalCost.
		{FormulaCode: "F_YARN_STAGE_OUT", Expression: "COST_DEL_FINAL", ResultParamCode: "COST_STAGE_OUT"},
	}
}

// --- POY-only VB loss inheritance (vb_loss_inheritance.go) -------------------

// vbLossFormulas is the F_YARN_VB1..5_LOSS (000516 multiply form) +
// F_YARN_VB1..5_DEL (000408) chain, plus an explicit COST_STAGE_OUT sink so the
// final cost does not depend on terminal selection.
func vbLossFormulas() []Formula {
	fs := make([]Formula, 0, 11)
	for i, code := range vbLossParamCodes {
		n := i + 1
		qty := fmt.Sprintf("VOLUME_BUCKET_%d_QTY", n)
		fs = append(fs, Formula{
			FormulaCode:     fmt.Sprintf("F_YARN_VB%d_LOSS", n),
			FormulaType:     "CALCULATION",
			Expression:      fmt.Sprintf("%s > 0 ? (CHANGE_OVER_QLTY_LOSS * RM_LANDED_COST * %s) / 1000 : 0", qty, qty),
			ResultParamCode: code,
			InputParamCodes: []string{"RM_LANDED_COST", "CHANGE_OVER_QLTY_LOSS", qty},
		})
	}
	for i, code := range vbLossParamCodes {
		fs = append(fs, Formula{
			FormulaCode:     fmt.Sprintf("F_YARN_VB%d_DEL", i+1),
			FormulaType:     "CALCULATION",
			Expression:      "DELIVERY_COST_QLTY_LOSS + " + code,
			ResultParamCode: snapKeysVolumeBucketDelCost[i],
			InputParamCodes: []string{"DELIVERY_COST_QLTY_LOSS", code},
		})
	}
	return append(fs, Formula{
		FormulaCode:     "F_STAGE_OUT",
		FormulaType:     "CALCULATION",
		Expression:      "COST_RM_TOTAL",
		ResultParamCode: ScopeKeyFinalCost,
		InputParamCodes: []string{ScopeKeyCostRMTotal},
	})
}

// vbLossCAPP returns machine inputs for the VB loss formulas. qtyScale lets a
// test give a downstream stage inputs that would compute a different VB loss.
func vbLossCAPP(changeOver, qtyScale float64) map[string]float64 {
	return map[string]float64{
		"CHANGE_OVER_QLTY_LOSS":   changeOver,
		"RM_LANDED_COST":          2.0,
		"DELIVERY_COST_QLTY_LOSS": 3.0,
		"VOLUME_BUCKET_1_QTY":     0.25 * qtyScale,
		"VOLUME_BUCKET_2_QTY":     0.125 * qtyScale,
		"VOLUME_BUCKET_3_QTY":     0.08 * qtyScale,
		"VOLUME_BUCKET_4_QTY":     0.04 * qtyScale,
		"VOLUME_BUCKET_5_QTY":     0.02 * qtyScale,
	}
}

// vbSnap builds an upstream param snapshot carrying the five VB loss values.
func vbSnap(v [5]float64) map[string]float64 {
	out := make(map[string]float64, 5)
	for i, code := range vbLossParamCodes {
		out[code] = v[i]
	}
	return out
}

// buildMultiUpstreamRoute builds a route where fg consumes each upstream
// product as a PRODUCT RM with the given ratio.
func buildMultiUpstreamRoute(fg int64, upstream map[int64]float64) *costroute.Graph {
	rms := make([]*costroute.Rm, 0, len(upstream))
	seqs := []*costroute.Seq{{SeqID: 1, HeadID: 1, ProductSysID: fg, RouteLevel: 1, RouteSeq: 1}}
	rmID := int64(1)
	for id, ratio := range upstream {
		rms = append(rms, &costroute.Rm{RmID: rmID, SeqID: 1, RmType: costroute.RmTypeProduct, RmProductSysID: id, RouteRmRatio: ratio})
		seqs = append(seqs, &costroute.Seq{SeqID: rmID + 1, HeadID: 1, ProductSysID: id, RouteLevel: 2, RouteSeq: int32(rmID)})
		rmID++
	}
	seqs[0].Rms = rms
	return &costroute.Graph{Head: &costroute.Head{HeadID: 1, ProductSysID: fg, RoutingStatus: costroute.StatusComplete}, Seqs: seqs}
}

// expectedOwnVBLoss is what F_YARN_VBn_LOSS computes from vbLossCAPP.
func expectedOwnVBLoss(capp map[string]float64) [5]float64 {
	var out [5]float64
	for i := range out {
		qty := capp[fmt.Sprintf("VOLUME_BUCKET_%d_QTY", i+1)]
		out[i] = capp["CHANGE_OVER_QLTY_LOSS"] * capp["RM_LANDED_COST"] * qty / 1000
	}
	return out
}

func assertVBLoss(t *testing.T, out *ComputeOutput, want [5]float64, delCostQL float64) {
	t.Helper()
	for i, code := range vbLossParamCodes {
		got, ok := out.ParamSnapshot[code]
		require.True(t, ok, "%s must be persisted in ParamSnapshot", code)
		assert.InDelta(t, want[i], got, 1e-9, code)
		assert.InDelta(t, delCostQL+want[i], out.ParamSnapshot[snapKeysVolumeBucketDelCost[i]], 1e-9,
			"%s must use the VB loss value", snapKeysVolumeBucketDelCost[i])
	}
}

func TestComputeProduct_VBLoss_POYComputesOwnFormula(t *testing.T) {
	capp := vbLossCAPP(40, 1)
	out, err := ComputeProduct(context.Background(), ComputeInput{
		ProductSysID: 20,
		CalcType:     costcalcdom.CalcTypeActual,
		Route:        buildOneStageRoute(20, costroute.RmTypeItem, "CHIP", 1.0),
		CAPP:         capp,
		Formulas:     vbLossFormulas(),
		RMCosts:      map[string]RMCostRates{"CHIP|": {CostVal: 2.0}},
		EvalCache:    evaluator.NewCache(),
		VBLoss:       &VBLossInheritance{ProductTypeCode: "POY"},
	})
	require.NoError(t, err)
	assertVBLoss(t, out, expectedOwnVBLoss(capp), 3.0)
	assert.InDelta(t, 0.02, out.ParamSnapshot["VOLUME_BUCKET_1_LOSS"], 1e-9) // 40*2*0.25/1000
}

func TestComputeProduct_VBLoss_DTYInheritsPOYNotRecomputed(t *testing.T) {
	poy := [5]float64{0.02, 0.01, 0.0064, 0.0032, 0.0016}
	// The DTY's own machine inputs would compute a very different VB loss.
	capp := vbLossCAPP(90, 3)
	require.NotEqual(t, poy, expectedOwnVBLoss(capp))

	out, err := ComputeProduct(context.Background(), ComputeInput{
		ProductSysID:  10,
		CalcType:      costcalcdom.CalcTypeActual,
		Route:         buildTwoStageRoute(10, 20, 1.05),
		CAPP:          capp,
		Formulas:      vbLossFormulas(),
		UpstreamCosts: map[int64]float64{20: 5.0},
		EvalCache:     evaluator.NewCache(),
		VBLoss: &VBLossInheritance{
			ProductTypeCode:        "DTY",
			UpstreamTypeCodes:      map[int64]string{20: "POY"},
			UpstreamParamSnapshots: map[int64]map[string]float64{20: vbSnap(poy)},
		},
	})
	require.NoError(t, err)
	assertVBLoss(t, out, poy, 3.0)
	assert.InDelta(t, 5.25, out.CostPerUnit, 1e-9, "final cost path is untouched")

	// The skipped VB loss formulas are traced as inherited, not evaluated.
	for _, tr := range out.FormulaTrace {
		if slices.Contains(vbLossParamCodes[:], tr.ResultParamCode) {
			assert.Equal(t, inheritedVBLossExpression, tr.Expression, tr.FormulaCode)
		}
	}
}

func TestComputeProduct_VBLoss_FGInheritsThroughDTYChain(t *testing.T) {
	poy := [5]float64{0.02, 0.01, 0.0064, 0.0032, 0.0016}
	dtyOut, err := ComputeProduct(context.Background(), ComputeInput{
		ProductSysID:  10,
		CalcType:      costcalcdom.CalcTypeActual,
		Route:         buildTwoStageRoute(10, 20, 1.0),
		CAPP:          vbLossCAPP(70, 2),
		Formulas:      vbLossFormulas(),
		UpstreamCosts: map[int64]float64{20: 5.0},
		EvalCache:     evaluator.NewCache(),
		VBLoss: &VBLossInheritance{
			ProductTypeCode:        "DTY",
			UpstreamTypeCodes:      map[int64]string{20: "POY"},
			UpstreamParamSnapshots: map[int64]map[string]float64{20: vbSnap(poy)},
		},
	})
	require.NoError(t, err)

	// The FG has neither the VB params in CAPP nor any VB formula: the
	// inherited values must still land in its snapshot so a further stage
	// could inherit them in turn.
	fgOut, err := ComputeProduct(context.Background(), ComputeInput{
		ProductSysID:  5,
		CalcType:      costcalcdom.CalcTypeActual,
		Route:         buildTwoStageRoute(5, 10, 1.0),
		CAPP:          map[string]float64{"WASTE_PCT": 0},
		Formulas:      []Formula{finalCostFormula("COST_RM_TOTAL")},
		UpstreamCosts: map[int64]float64{10: 6.0},
		EvalCache:     evaluator.NewCache(),
		VBLoss: &VBLossInheritance{
			ProductTypeCode:        "FG",
			UpstreamTypeCodes:      map[int64]string{10: "DTY"},
			UpstreamParamSnapshots: map[int64]map[string]float64{10: dtyOut.ParamSnapshot},
		},
	})
	require.NoError(t, err)
	for i, code := range vbLossParamCodes {
		assert.InDelta(t, poy[i], fgOut.ParamSnapshot[code], 1e-9, code)
	}
}

func TestComputeProduct_VBLoss_BlendIsRatioWeightedAverage(t *testing.T) {
	a := [5]float64{0.10, 0.20, 0.30, 0.40, 0.50}
	b := [5]float64{0.20, 0.40, 0.60, 0.80, 1.00}
	out, err := ComputeProduct(context.Background(), ComputeInput{
		ProductSysID:  10,
		CalcType:      costcalcdom.CalcTypeActual,
		Route:         buildMultiUpstreamRoute(10, map[int64]float64{21: 0.75, 22: 0.25}),
		CAPP:          vbLossCAPP(40, 1),
		Formulas:      vbLossFormulas(),
		UpstreamCosts: map[int64]float64{21: 4.0, 22: 8.0},
		EvalCache:     evaluator.NewCache(),
		VBLoss: &VBLossInheritance{
			ProductTypeCode:        "DTY",
			UpstreamTypeCodes:      map[int64]string{21: "POY", 22: "POY"},
			UpstreamParamSnapshots: map[int64]map[string]float64{21: vbSnap(a), 22: vbSnap(b)},
		},
	})
	require.NoError(t, err)
	var want [5]float64
	for i := range want {
		want[i] = (a[i]*0.75 + b[i]*0.25) / 1.0
	}
	assertVBLoss(t, out, want, 3.0)
	assert.InDelta(t, 0.125, out.ParamSnapshot["VOLUME_BUCKET_1_LOSS"], 1e-9)
}

func TestComputeProduct_VBLoss_MissingUpstreamCountsAsZeroKeepsWeight(t *testing.T) {
	a := [5]float64{0.10, 0.20, 0.30, 0.40, 0.50}
	partial := vbSnap(a)
	delete(partial, "VOLUME_BUCKET_5_LOSS") // key missing on the one present upstream
	out, err := ComputeProduct(context.Background(), ComputeInput{
		ProductSysID:  10,
		CalcType:      costcalcdom.CalcTypeActual,
		Route:         buildMultiUpstreamRoute(10, map[int64]float64{21: 0.5, 22: 1.5}),
		CAPP:          vbLossCAPP(40, 1),
		Formulas:      vbLossFormulas(),
		UpstreamCosts: map[int64]float64{21: 4.0, 22: 8.0},
		EvalCache:     evaluator.NewCache(),
		VBLoss: &VBLossInheritance{
			ProductTypeCode:   "DTY",
			UpstreamTypeCodes: map[int64]string{21: "POY", 22: "POY"},
			// 22 has no committed snapshot at all.
			UpstreamParamSnapshots: map[int64]map[string]float64{21: partial},
		},
	})
	require.NoError(t, err)
	want := [5]float64{0.10 * 0.5 / 2, 0.20 * 0.5 / 2, 0.30 * 0.5 / 2, 0.40 * 0.5 / 2, 0}
	assertVBLoss(t, out, want, 3.0)
}

func TestComputeProduct_VBLoss_NoUpstreamProductIsZero(t *testing.T) {
	// FDY spun from chips: no PRODUCT RM, so nothing to inherit -> 0, and the
	// zeros are real values persisted in the snapshot (not zero-fill).
	out, err := ComputeProduct(context.Background(), ComputeInput{
		ProductSysID: 30,
		CalcType:     costcalcdom.CalcTypeActual,
		Route:        buildOneStageRoute(30, costroute.RmTypeItem, "CHIP", 1.0),
		CAPP:         vbLossCAPP(40, 1),
		Formulas:     vbLossFormulas(),
		RMCosts:      map[string]RMCostRates{"CHIP|": {CostVal: 2.0}},
		EvalCache:    evaluator.NewCache(),
		VBLoss:       &VBLossInheritance{ProductTypeCode: "FDY"},
	})
	require.NoError(t, err)
	assertVBLoss(t, out, [5]float64{}, 3.0)
}

func TestComputeProduct_VBLoss_MBUpstreamIsSkipped(t *testing.T) {
	poy := [5]float64{0.10, 0.20, 0.30, 0.40, 0.50}
	out, err := ComputeProduct(context.Background(), ComputeInput{
		ProductSysID:  10,
		CalcType:      costcalcdom.CalcTypeActual,
		Route:         buildMultiUpstreamRoute(10, map[int64]float64{20: 0.98, 90: 0.02}),
		CAPP:          vbLossCAPP(40, 1),
		Formulas:      vbLossFormulas(),
		UpstreamCosts: map[int64]float64{20: 4.0, 90: 30.0},
		EvalCache:     evaluator.NewCache(),
		VBLoss: &VBLossInheritance{
			ProductTypeCode:   "DTY",
			UpstreamTypeCodes: map[int64]string{20: "POY", 90: "MB"},
			// The MB carries no VB loss; it must neither contribute nor dilute.
			UpstreamParamSnapshots: map[int64]map[string]float64{20: vbSnap(poy)},
		},
	})
	require.NoError(t, err)
	assertVBLoss(t, out, poy, 3.0)
}

func TestComputeProduct_VBLoss_MBUnknownAndNilComputeAsBefore(t *testing.T) {
	cases := map[string]*VBLossInheritance{
		"MB product":             {ProductTypeCode: "MB"},
		"unknown type code":      {ProductTypeCode: ""},
		"no inheritance context": nil, // mbbatch / pre-rule callers
	}
	for name, vb := range cases {
		t.Run(name, func(t *testing.T) {
			capp := vbLossCAPP(40, 1)
			if vb != nil {
				// Present upstream values that must NOT be picked up.
				vb.UpstreamTypeCodes = map[int64]string{20: "POY"}
				vb.UpstreamParamSnapshots = map[int64]map[string]float64{20: vbSnap([5]float64{9, 9, 9, 9, 9})}
			}
			out, err := ComputeProduct(context.Background(), ComputeInput{
				ProductSysID:  10,
				CalcType:      costcalcdom.CalcTypeActual,
				Route:         buildTwoStageRoute(10, 20, 1.0),
				CAPP:          capp,
				Formulas:      vbLossFormulas(),
				UpstreamCosts: map[int64]float64{20: 5.0},
				EvalCache:     evaluator.NewCache(),
				VBLoss:        vb,
			})
			require.NoError(t, err)
			assertVBLoss(t, out, expectedOwnVBLoss(capp), 3.0)
		})
	}
}

// TestResolveRMUnitCost_GroupUseCostVal covers MB costing (GroupRMUseCostVal,
// spec 000452): ACTUAL uses CostVal and keeps 0, FORECAST/SELLING fall back to
// CR->SR->PR when CostVal is 0, and yarn (flag off) still runs CR->SR->PR.
func TestResolveRMUnitCost_GroupUseCostVal(t *testing.T) {
	rm := &costroute.Rm{RmType: costroute.RmTypeGroup, RmGroupCode: "GRP001"}
	tests := []struct {
		name     string
		flag     bool
		calcType costcalcdom.CalculationType
		rates    RMCostRates
		want     float64
	}{
		{"MB ACTUAL uses cost_val over cr", true, costcalcdom.CalcTypeActual, RMCostRates{CrRate: 1.36559, CostVal: 1.39371819}, 1.39371819},
		{"MB ACTUAL cost_val 0 stays 0", true, costcalcdom.CalcTypeActual, RMCostRates{CrRate: 1.36559}, 0},
		{"MB FORECAST cost_val 0 falls back to cascade", true, costcalcdom.CalcTypeForecast, RMCostRates{SrRate: 2, PrRate: 3}, 2},
		{"MB SELLING cost_val 0 falls back to cascade", true, costcalcdom.CalcTypeSelling, RMCostRates{PrRate: 3}, 3},
		{"MB FORECAST uses cost_val when set", true, costcalcdom.CalcTypeForecast, RMCostRates{CrRate: 1, CostVal: 4}, 4},
		{"yarn still CR first", false, costcalcdom.CalcTypeActual, RMCostRates{CrRate: 1, SrRate: 2, PrRate: 3, CostVal: 4}, 1},
		{"yarn still SR then PR", false, costcalcdom.CalcTypeActual, RMCostRates{PrRate: 3, CostVal: 4}, 3},
		{"yarn SELLING no rates, cost_sim 0 uses cost_mark", false, costcalcdom.CalcTypeSelling, RMCostRates{CostMark: 6}, 6},
		{"yarn SELLING no rates, cost_sim wins", false, costcalcdom.CalcTypeSelling, RMCostRates{CostVal: 4, CostMark: 6}, 4},
		{"yarn SELLING cascade wins over cost_mark", false, costcalcdom.CalcTypeSelling, RMCostRates{PrRate: 3, CostMark: 6}, 3},
		{"yarn ACTUAL ignores cost_mark", false, costcalcdom.CalcTypeActual, RMCostRates{CostMark: 6}, 0},
		{"yarn FORECAST ignores cost_mark field", false, costcalcdom.CalcTypeForecast, RMCostRates{CostMark: 6}, 0},
		{"MB SELLING ignores cost_mark", true, costcalcdom.CalcTypeSelling, RMCostRates{PrRate: 3, CostMark: 6}, 3},
		{"MB SELLING nothing but cost_mark stays 0", true, costcalcdom.CalcTypeSelling, RMCostRates{CostMark: 6}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveRMUnitCost(ComputeInput{
				CalcType:          tt.calcType,
				RMCosts:           map[string]RMCostRates{"GRP001|": tt.rates},
				GroupRMUseCostVal: tt.flag,
			}, rm)
			require.NoError(t, err)
			assert.InDelta(t, tt.want, got, 1e-9)
		})
	}

	_, err := resolveRMUnitCost(ComputeInput{GroupRMUseCostVal: true, RMCosts: map[string]RMCostRates{}}, rm)
	require.ErrorIs(t, err, costcalcdom.ErrMissingRMCost)
}
