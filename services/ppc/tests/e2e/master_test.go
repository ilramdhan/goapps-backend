package e2e_test

import (
	"testing"

	"google.golang.org/protobuf/proto"

	ppcv1 "github.com/mutugading/goapps-backend/gen/ppc/v1"
)

func TestMachineGroup_CRUD(t *testing.T) {
	skipIfNoE2E(t)
	c, ctx := ppcClient(t), adminCtx(t)
	name := "E2E-MG-" + uniq(t)

	cr, err := c.CreateMachineGroup(ctx, &ppcv1.CreateMachineGroupRequest{GroupName: name, GroupArea: ppcv1.AreaCode_AREA_CODE_TXT})
	requireOK(t, cr.GetBase(), err)
	id := cr.GetData().GetGroupId()
	if id <= 0 || cr.GetData().GetAudit().GetCreatedBy() != "e2e-user" {
		t.Fatalf("unexpected created row: %+v", cr.GetData())
	}

	gr, err := c.GetMachineGroup(ctx, &ppcv1.GetMachineGroupRequest{GroupId: id})
	requireOK(t, gr.GetBase(), err)
	if gr.GetData().GetGroupName() != name {
		t.Fatalf("get name = %q, want %q", gr.GetData().GetGroupName(), name)
	}

	lr, err := c.ListMachineGroups(ctx, &ppcv1.ListMachineGroupsRequest{Page: 1, PageSize: 10, Search: name})
	requireOK(t, lr.GetBase(), err)
	if len(lr.GetData()) != 1 || lr.GetData()[0].GetGroupId() != id {
		t.Fatalf("list by search: got %d rows", len(lr.GetData()))
	}

	newName := name + "-U"
	ur, err := c.UpdateMachineGroup(ctx, &ppcv1.UpdateMachineGroupRequest{GroupId: id, GroupName: proto.String(newName), GroupArea: ppcv1.AreaCode_AREA_CODE_SPG.Enum()})
	requireOK(t, ur.GetBase(), err)
	if ur.GetData().GetGroupName() != newName || ur.GetData().GetGroupArea() != ppcv1.AreaCode_AREA_CODE_SPG {
		t.Fatalf("update not applied: %+v", ur.GetData())
	}

	dup, err := c.CreateMachineGroup(ctx, &ppcv1.CreateMachineGroupRequest{GroupName: newName, GroupArea: ppcv1.AreaCode_AREA_CODE_SPG})
	requireStatus(t, dup.GetBase(), err, "409")

	dr, err := c.DeleteMachineGroup(ctx, &ppcv1.DeleteMachineGroupRequest{GroupId: id})
	requireOK(t, dr.GetBase(), err)
	// Hard delete: the row is gone.
	gone, err := c.GetMachineGroup(ctx, &ppcv1.GetMachineGroupRequest{GroupId: id})
	requireStatus(t, gone.GetBase(), err, "404")
}

func TestMachineGroup_InvalidArea_Rejected(t *testing.T) {
	skipIfNoE2E(t)
	resp, err := ppcClient(t).CreateMachineGroup(adminCtx(t), &ppcv1.CreateMachineGroupRequest{
		GroupName: "E2E-MG-" + uniq(t), GroupArea: ppcv1.AreaCode_AREA_CODE_UNSPECIFIED,
	})
	requireStatus(t, resp.GetBase(), err, "400")
}

func TestDowntimeReason_CRUD(t *testing.T) {
	skipIfNoE2E(t)
	c, ctx := ppcClient(t), adminCtx(t)
	code := "E2E" + uniq(t) // ≤ 20 chars

	cr, err := c.CreateDowntimeReasonMaster(ctx, &ppcv1.CreateDowntimeReasonMasterRequest{
		Area: ppcv1.AreaCode_AREA_CODE_TXT, Code: code, Name: "E2E reason " + code, Category: "MACHINE_DOWN", SortOrder: 5,
	})
	requireOK(t, cr.GetBase(), err)
	id := cr.GetData().GetReasonId()
	if !cr.GetData().GetIsActive() {
		t.Fatal("new reason should be active")
	}

	gr, err := c.GetDowntimeReasonMaster(ctx, &ppcv1.GetDowntimeReasonMasterRequest{ReasonId: id})
	requireOK(t, gr.GetBase(), err)
	if gr.GetData().GetCode() != code || gr.GetData().GetCategory() != "MACHINE_DOWN" {
		t.Fatalf("get mismatch: %+v", gr.GetData())
	}

	lr, err := c.ListDowntimeReasonMasters(ctx, &ppcv1.ListDowntimeReasonMastersRequest{Page: 1, PageSize: 10, Search: code})
	requireOK(t, lr.GetBase(), err)
	if len(lr.GetData()) != 1 || lr.GetData()[0].GetReasonId() != id {
		t.Fatalf("list by search: got %d rows", len(lr.GetData()))
	}

	ur, err := c.UpdateDowntimeReasonMaster(ctx, &ppcv1.UpdateDowntimeReasonMasterRequest{
		ReasonId: id, Category: proto.String("IDLE_POSITION"), IsActive: proto.Bool(false),
	})
	requireOK(t, ur.GetBase(), err)
	if ur.GetData().GetCategory() != "IDLE_POSITION" || ur.GetData().GetIsActive() {
		t.Fatalf("update not applied: %+v", ur.GetData())
	}
	inactive, err := c.ListDowntimeReasonMasters(ctx, &ppcv1.ListDowntimeReasonMastersRequest{
		Page: 1, PageSize: 10, Search: code, ActiveFilter: ppcv1.ActiveFilter_ACTIVE_FILTER_ACTIVE,
	})
	requireOK(t, inactive.GetBase(), err)
	if len(inactive.GetData()) != 0 {
		t.Fatal("inactive reason must not appear under ACTIVE filter")
	}

	dr, err := c.DeleteDowntimeReasonMaster(ctx, &ppcv1.DeleteDowntimeReasonMasterRequest{ReasonId: id})
	requireOK(t, dr.GetBase(), err)
	gone, err := c.GetDowntimeReasonMaster(ctx, &ppcv1.GetDowntimeReasonMasterRequest{ReasonId: id})
	requireStatus(t, gone.GetBase(), err, "404")
}

func TestWasteCategory_CRUD(t *testing.T) {
	skipIfNoE2E(t)
	c, ctx := ppcClient(t), adminCtx(t)
	code := "E2E-WC-" + uniq(t)

	cr, err := c.CreateWasteCategoryMaster(ctx, &ppcv1.CreateWasteCategoryMasterRequest{
		Area: ppcv1.AreaCode_AREA_CODE_SPG, Type: "DOWNGRADE", Code: code, Name: "E2E waste " + code, GradeTarget: "B",
	})
	requireOK(t, cr.GetBase(), err)
	id := cr.GetData().GetCategoryId()

	gr, err := c.GetWasteCategoryMaster(ctx, &ppcv1.GetWasteCategoryMasterRequest{CategoryId: id})
	requireOK(t, gr.GetBase(), err)
	if gr.GetData().GetCode() != code || gr.GetData().GetGradeTarget() != "B" {
		t.Fatalf("get mismatch: %+v", gr.GetData())
	}

	lr, err := c.ListWasteCategoryMasters(ctx, &ppcv1.ListWasteCategoryMastersRequest{Page: 1, PageSize: 10, Search: code})
	requireOK(t, lr.GetBase(), err)
	if len(lr.GetData()) != 1 || lr.GetData()[0].GetCategoryId() != id {
		t.Fatalf("list by search: got %d rows", len(lr.GetData()))
	}

	ur, err := c.UpdateWasteCategoryMaster(ctx, &ppcv1.UpdateWasteCategoryMasterRequest{
		CategoryId: id, Name: proto.String("E2E renamed " + code), GradeTarget: proto.String("C"),
	})
	requireOK(t, ur.GetBase(), err)
	if ur.GetData().GetGradeTarget() != "C" || ur.GetData().GetName() != "E2E renamed "+code {
		t.Fatalf("update not applied: %+v", ur.GetData())
	}

	dr, err := c.DeleteWasteCategoryMaster(ctx, &ppcv1.DeleteWasteCategoryMasterRequest{CategoryId: id})
	requireOK(t, dr.GetBase(), err)
	gone, err := c.GetWasteCategoryMaster(ctx, &ppcv1.GetWasteCategoryMasterRequest{CategoryId: id})
	requireStatus(t, gone.GetBase(), err, "404")
}

// DOWNGRADE without a grade target violates a domain rule → 400, nothing written.
func TestWasteCategory_DowngradeWithoutGrade_Rejected(t *testing.T) {
	skipIfNoE2E(t)
	resp, err := ppcClient(t).CreateWasteCategoryMaster(adminCtx(t), &ppcv1.CreateWasteCategoryMasterRequest{
		Area: ppcv1.AreaCode_AREA_CODE_SPG, Type: "DOWNGRADE", Code: "E2E-WC-" + uniq(t), Name: "no grade",
	})
	requireStatus(t, resp.GetBase(), err, "400")
}
