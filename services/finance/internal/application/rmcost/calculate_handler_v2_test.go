package rmcost

import (
	"testing"

	"github.com/google/uuid"

	rmcostdomain "github.com/mutugading/goapps-backend/services/finance/internal/domain/rmcost"
	rmgroupdomain "github.com/mutugading/goapps-backend/services/finance/internal/domain/rmgroup"
)

// TestMdvFromExisting_NilOrUnset mirrors simRateFromExisting's zero-value
// contract for marketing_default_value: nil cost, nil V2Inputs, and unset
// MarketingDefaultValue must all resolve to 0 (no override).
func TestMdvFromExisting_NilOrUnset(t *testing.T) {
	if got := mdvFromExisting(nil); got != 0 {
		t.Errorf("nil existing: got %v, want 0", got)
	}

	comp := rmcostdomain.Computed{CostValuation: 1, CostMarketing: 1, CostSimulation: 1}
	cost, err := rmcostdomain.NewGroupCost("202604", "GRP-1", uuid.New(), "Group One", "KG", comp, "tester")
	if err != nil {
		t.Fatalf("NewGroupCost: %v", err)
	}
	if got := mdvFromExisting(cost); got != 0 {
		t.Errorf("nil V2Inputs: got %v, want 0", got)
	}

	cost.AttachV2(rmcostdomain.V2Inputs{ValuationFlag: flagAuto, MarketingFlag: flagAuto}, rmcostdomain.V2Rates{})
	if got := mdvFromExisting(cost); got != 0 {
		t.Errorf("unset MarketingDefaultValue: got %v, want 0", got)
	}
}

// TestMdvFromExisting_PreservesUserEditedValue locks the preservation
// contract: once a value has been snapshotted onto the existing cost row
// (via the "Edit Inputs" drawer), mdvFromExisting must surface it unchanged.
func TestMdvFromExisting_PreservesUserEditedValue(t *testing.T) {
	comp := rmcostdomain.Computed{CostValuation: 1, CostMarketing: 1, CostSimulation: 1}
	cost, err := rmcostdomain.NewGroupCost("202604", "GRP-1", uuid.New(), "Group One", "KG", comp, "tester")
	if err != nil {
		t.Fatalf("NewGroupCost: %v", err)
	}
	mdv := 42.5
	cost.AttachV2(rmcostdomain.V2Inputs{
		MarketingDefaultValue: &mdv,
		ValuationFlag:         flagAuto,
		MarketingFlag:         flagAuto,
	}, rmcostdomain.V2Rates{})

	if got := mdvFromExisting(cost); got != 42.5 {
		t.Errorf("got %v, want 42.5", got)
	}
}

// TestHeaderInputsV2FromHead_MDVOverride locks that headerInputsV2FromHead
// falls back to the master group head's marketing_default_value when no
// override is present (mdvOverride == 0), and otherwise takes the override
// (the user-edited value preserved by mdvFromExisting) over the head's value.
func TestHeaderInputsV2FromHead_MDVOverride(t *testing.T) {
	code, err := rmgroupdomain.NewCode("GRP-1")
	if err != nil {
		t.Fatalf("NewCode: %v", err)
	}
	head, err := rmgroupdomain.NewHead(code, "Group One", "", 5, 0.89, "tester")
	if err != nil {
		t.Fatalf("NewHead: %v", err)
	}
	headDefault := 10.0
	if err := head.AttachMarketingInputs(rmgroupdomain.MarketingInputs{DefaultValue: &headDefault}); err != nil {
		t.Fatalf("AttachMarketingInputs: %v", err)
	}

	// No override (0) — falls back to the head's default value.
	got := headerInputsV2FromHead(head, 0, 0)
	floatNear(t, "no override falls back to head default", got.MarketingDefaultValue, headDefault, 1e-9)

	// Override present — takes precedence over the head's default value.
	got = headerInputsV2FromHead(head, 0, 99.0)
	floatNear(t, "override wins over head default", got.MarketingDefaultValue, 99.0, 1e-9)
}

func TestApplyInitFlag_ValuationInit_ReturnsInitVal(t *testing.T) {
	init := 42.0
	v, used := applyInitFlag(rmgroupdomain.FlagInit, &init, 0, "NONE")
	if v != 42 || used != "INIT" {
		t.Errorf("got (%v, %q), want (42, INIT)", v, used)
	}
}

func TestApplyInitFlag_NonInitFlag_KeepsV2Result(t *testing.T) {
	init := 42.0
	v, used := applyInitFlag(rmgroupdomain.Flag("CONS"), &init, 1.5, "CL")
	if v != 1.5 || used != "CL" {
		t.Errorf("got (%v, %q), want (1.5, CL)", v, used)
	}
}

// INIT with init value 0 behaves like V1 SelectRate: cost 0, label INIT.
func TestApplyInitFlag_InitZero_ReturnsZeroLikeV1(t *testing.T) {
	init := 0.0
	v, used := applyInitFlag(rmgroupdomain.FlagInit, &init, 3.2, "CL")
	wantV, wantS := rmcostdomain.SelectRate(rmcostdomain.StageRates{}, rmcostdomain.StageInit, &init)
	if v != wantV || used != string(wantS) {
		t.Errorf("got (%v, %q), want V1 (%v, %q)", v, used, wantV, wantS)
	}
}

func TestApplyInitFlag_InitWithNilValue_KeepsV2Result(t *testing.T) {
	v, used := applyInitFlag(rmgroupdomain.FlagInit, nil, 2.5, "SL")
	if v != 2.5 || used != "SL" {
		t.Errorf("got (%v, %q), want (2.5, SL)", v, used)
	}
}

func TestKeepInitValue_InitRowKeepsStoredValue(t *testing.T) {
	t.Parallel()
	stored := 42.0
	cases := []struct {
		name   string
		used   rmcostdomain.Stage
		stored *float64
		want   float64
	}{
		{"INIT row keeps stored init price", rmcostdomain.StageInit, &stored, 42},
		{"INIT row without stored value uses computed", rmcostdomain.StageInit, nil, 7},
		{"non-INIT row uses computed", rmcostdomain.StageCons, &stored, 7},
		{"empty used flag uses computed", rmcostdomain.Stage(""), &stored, 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := keepInitValue(tc.used, tc.stored, 7); got != tc.want {
				t.Fatalf("keepInitValue = %v, want %v", got, tc.want)
			}
		})
	}
}
