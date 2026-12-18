package workorder_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	workorderapp "github.com/mutugading/goapps-backend/services/ppc/internal/application/workorder"
	workorderdomain "github.com/mutugading/goapps-backend/services/ppc/internal/domain/workorder"
)

// groupDefs serves parameter definitions per display group.
type groupDefs map[string][]workorderdomain.ParamDef

func (g groupDefs) ListParamDefs(_ context.Context, group string) ([]workorderdomain.ParamDef, error) {
	return g[group], nil
}

// productVals serves per-product values keyed by param id.
type productVals map[string]workorderdomain.TypedValue

func (p productVals) ProductValues(context.Context, int64, []string) (map[string]workorderdomain.TypedValue, error) {
	return p, nil
}

type stubLotSpec struct {
	item, shade string
	err         error
}

func (s stubLotSpec) LotSpec(context.Context, int64) (string, string, error) {
	return s.item, s.shade, s.err
}

type stubPlanProduct struct{ id int64 }

func (s stubPlanProduct) ProductSysID(context.Context, int64) (int64, error) { return s.id, nil }

func sptr(v string) *string { return &v }

func snapshotResolver() *workorderdomain.Resolver {
	defs := groupDefs{
		workorderapp.SnapshotSpecGroup: {
			{ParamID: "p-den", ParamCode: "DENIER", DataType: "NUMBER"},
			{ParamID: "p-fil", ParamCode: "NO_OF_FILAMENTS", DataType: "NUMBER"},
			{ParamID: "p-xs", ParamCode: "CROSS_SECTION", DataType: "TEXT"},
			{ParamID: "p-spx", ParamCode: "SPANDEX_DRAFT", DataType: "NUMBER", DefaultValue: "3"},
		},
		workorderapp.SnapshotPackingGroup: {
			{ParamID: "p-pack", ParamCode: "DELIVERY_PACK_CODE", DataType: "TEXT"},
			{ParamID: "p-bob", ParamCode: "DELIVERY_NO_OF_BOB", DataType: "NUMBER"},
		},
	}
	vals := productVals{
		"p-den":  {Num: fptr(150)},
		"p-fil":  {Num: fptr(48)},
		"p-xs":   {Text: sptr("TBL")},
		"p-pack": {Text: sptr("T-H")},
		"p-bob":  {Num: fptr(6)},
	}
	return workorderdomain.NewResolver(defs, nil, vals, nil)
}

func TestParamSnapshotBuilder_BuildSnapshots_SpecAndPacking(t *testing.T) {
	b := workorderapp.NewParamSnapshotBuilder(snapshotResolver(), stubLotSpec{item: "PTY0001333", shade: "Z445T"})

	spec, packing, err := b.BuildSnapshots(context.Background(), 31445)
	require.NoError(t, err)

	assert.Equal(t, map[string]any{
		"denier": 150.0, "no_of_filaments": 48.0, "filament_count": 48.0,
		"cross_section": "TBL", "item_code": "PTY0001333", "shade_code": "Z445T",
	}, spec, "default-only params (spandex_draft) are not frozen")
	assert.Equal(t, map[string]any{"delivery_pack_code": "T-H", "delivery_no_of_bob": 6.0}, packing)
}

func TestParamSnapshotBuilder_BuildSnapshots_LotSpecFailureKeepsParams(t *testing.T) {
	b := workorderapp.NewParamSnapshotBuilder(snapshotResolver(), stubLotSpec{err: errors.New("finance down")})

	spec, _, err := b.BuildSnapshots(context.Background(), 31445)
	require.NoError(t, err)
	assert.Equal(t, 150.0, spec["denier"])
	assert.NotContains(t, spec, "item_code")
}

func TestApproveWO_PMApprovalStoresSnapshots(t *testing.T) {
	r := newMemRepo()
	src := seedSourceWO(t, r)
	svc := workorderapp.NewService(r, workorderapp.Deps{
		PlanItems: stubPlanProduct{id: 31445},
		Snapshots: workorderapp.NewParamSnapshotBuilder(snapshotResolver(), nil),
	})
	require.NoError(t, r.orders[src.ID()].Submit())

	_, err := svc.ApproveWO(context.Background(), src.ID(), workorderdomain.ApprovalSidePC, 4)
	require.NoError(t, err)
	wo, err := svc.ApproveWO(context.Background(), src.ID(), workorderdomain.ApprovalSidePM, 5)
	require.NoError(t, err)

	assert.Equal(t, workorderdomain.StatusApproved, wo.Status())
	assert.Equal(t, 150.0, wo.SpecSnapshot()["denier"])
	assert.Equal(t, "T-H", wo.PackingSnapshot()["delivery_pack_code"])
}
