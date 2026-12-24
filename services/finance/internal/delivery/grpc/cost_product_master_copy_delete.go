package grpc

import (
	"context"
	"encoding/json"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	app "github.com/mutugading/goapps-backend/services/finance/internal/application/costproductmaster"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costauditlog"
	domain "github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
)

// CopyProductParams copies applicable params and values from another product onto an existing one.
func (h *CostProductMasterHandler) CopyProductParams(ctx context.Context, req *financev1.CopyProductParamsRequest) (*financev1.CopyProductParamsResponse, error) {
	if baseResp := h.validation.ValidateRequest(req); baseResp != nil {
		return &financev1.CopyProductParamsResponse{Base: baseResp}, nil
	}
	actor, _ := GetUserIDFromCtx(ctx)
	out, err := h.copyParamsHandler.Handle(ctx, app.CopyParamsCommand{
		ProductSysID:       req.GetProductSysId(),
		SourceProductSysID: req.GetSourceProductSysId(),
		ActorUserID:        actor,
	})
	if err != nil {
		return &financev1.CopyProductParamsResponse{Base: productMasterErrToBase(err)}, nil
	}
	h.emitOverrideAudit(ctx, req.GetProductSysId(), actor, nil, map[string]any{
		"kind":                  "copy_params",
		"source_product_sys_id": req.GetSourceProductSysId(),
		"applicable_count":      out.ApplicableCount,
		"value_count":           out.ValueCount,
		"skipped_param_codes":   out.SkippedParamCodes,
	})
	return &financev1.CopyProductParamsResponse{
		Base:              successResponse("Product parameters copied"),
		ApplicableCount:   safeIntToInt32(int(out.ApplicableCount)),
		ValueCount:        safeIntToInt32(int(out.ValueCount)),
		SkippedParamCodes: out.SkippedParamCodes,
	}, nil
}

// DeleteCostProductMaster permanently deletes a product that nothing else refers to.
func (h *CostProductMasterHandler) DeleteCostProductMaster(ctx context.Context, req *financev1.DeleteCostProductMasterRequest) (*financev1.DeleteCostProductMasterResponse, error) {
	if baseResp := h.validation.ValidateRequest(req); baseResp != nil {
		return &financev1.DeleteCostProductMasterResponse{Base: baseResp}, nil
	}
	actor, _ := GetUserIDFromCtx(ctx)
	p, err := h.deleteHandler.Handle(ctx, app.DeleteCommand{ProductSysID: req.GetProductSysId()})
	if err != nil {
		return &financev1.DeleteCostProductMasterResponse{Base: productMasterErrToBase(err)}, nil
	}
	h.emitDeleteAudit(ctx, p, actor)
	return &financev1.DeleteCostProductMasterResponse{Base: successResponse("Cost product master deleted")}, nil
}

// emitDeleteAudit records the identity of the deleted product: its row is gone, so the id alone
// would no longer say what was deleted. Best-effort.
func (h *CostProductMasterHandler) emitDeleteAudit(ctx context.Context, p *domain.CostProductMaster, actor string) {
	if h.auditRepo == nil {
		return
	}
	before, err := json.Marshal(map[string]any{
		"product_code": p.ProductCode(), "product_name": p.ProductName(),
		"shade_code": p.ShadeCode(), "item_code": p.ItemCode(),
	})
	if err != nil {
		return
	}
	if err := h.auditRepo.Emit(ctx, costauditlog.NewInput{
		EntityType: "cost_product_master",
		EntityID:   p.ProductSysID(),
		Operation:  costauditlog.OpDelete,
		BeforeData: string(before),
		UserID:     actor,
	}); err != nil {
		_ = err // best-effort: audit never blocks a mutation
	}
}
