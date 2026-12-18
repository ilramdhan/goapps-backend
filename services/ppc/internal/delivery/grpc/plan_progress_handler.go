package grpc

import (
	"context"

	ppcv1 "github.com/mutugading/goapps-backend/gen/ppc/v1"
	planprogressapp "github.com/mutugading/goapps-backend/services/ppc/internal/application/planprogress"
)

// planProgressHandler serves the plan item / demand progress RPCs derived from
// MLR actuals (PL009, PLD-04).
type planProgressHandler struct {
	svc *planprogressapp.Service
}

// newPlanProgressHandler builds the progress sub-handler.
func newPlanProgressHandler(svc *planprogressapp.Service) *planProgressHandler {
	return &planProgressHandler{svc: svc}
}

// GetPlanItemProgress returns actual vs target for the given plan items.
func (h *planProgressHandler) GetPlanItemProgress(ctx context.Context, req *ppcv1.GetPlanItemProgressRequest) (*ppcv1.GetPlanItemProgressResponse, error) {
	items, err := h.svc.PlanItems(ctx, req.GetPlanItemIds())
	if err != nil {
		return &ppcv1.GetPlanItemProgressResponse{Base: domainErrorToBaseResponse(err)}, nil
	}
	data := make([]*ppcv1.PlanItemProgress, len(items))
	for i := range items {
		p := &items[i]
		data[i] = &ppcv1.PlanItemProgress{
			PlanItemId:       p.PlanItemID,
			QtyTarget:        formatDecimal(p.QtyTarget),
			QtyActual:        formatDecimal(p.QtyActual),
			QtyRemaining:     formatDecimal(p.QtyRemaining()),
			Status:           p.Status(),
			RunningMachineNo: p.RunningMachineNo,
			RunningLotNo:     p.RunningLotNo,
		}
	}
	return &ppcv1.GetPlanItemProgressResponse{Base: successResponse("Plan item progress retrieved successfully"), Data: data}, nil
}

// GetDemandProgress returns actual vs original qty for the given demands.
func (h *planProgressHandler) GetDemandProgress(ctx context.Context, req *ppcv1.GetDemandProgressRequest) (*ppcv1.GetDemandProgressResponse, error) {
	items, err := h.svc.Demands(ctx, req.GetDemandIds())
	if err != nil {
		return &ppcv1.GetDemandProgressResponse{Base: domainErrorToBaseResponse(err)}, nil
	}
	data := make([]*ppcv1.DemandProgress, len(items))
	for i := range items {
		p := &items[i]
		data[i] = &ppcv1.DemandProgress{
			DemandId:     p.DemandID,
			QtyTarget:    formatDecimal(p.QtyTarget),
			QtyActual:    formatDecimal(p.QtyActual),
			QtyRemaining: formatDecimal(p.QtyRemaining()),
			Status:       p.Status(),
		}
	}
	return &ppcv1.GetDemandProgressResponse{Base: successResponse("Demand progress retrieved successfully"), Data: data}, nil
}

// GetUnallocatedActuals summarizes MLR actuals that reached no plan item.
func (h *planProgressHandler) GetUnallocatedActuals(ctx context.Context, req *ppcv1.GetUnallocatedActualsRequest) (*ppcv1.GetUnallocatedActualsResponse, error) {
	rows, err := h.svc.Unallocated(ctx, req.GetFromDate(), req.GetToDate())
	if err != nil {
		return &ppcv1.GetUnallocatedActualsResponse{Base: domainErrorToBaseResponse(err)}, nil
	}
	data := make([]*ppcv1.UnallocatedActual, len(rows))
	for i := range rows {
		data[i] = &ppcv1.UnallocatedActual{
			Reason:    rows[i].Reason,
			Rows:      rows[i].Rows,
			QtyBobbin: formatDecimal(rows[i].QtyBobbin),
		}
	}
	return &ppcv1.GetUnallocatedActualsResponse{Base: successResponse("Unallocated actuals retrieved successfully"), Data: data}, nil
}
