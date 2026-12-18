// Package grpc provides gRPC server implementation for the PPC service.
package grpc

import (
	"context"

	ppcv1 "github.com/mutugading/goapps-backend/gen/ppc/v1"
	mlrmatchapp "github.com/mutugading/goapps-backend/services/ppc/internal/application/mlrmatch"
	mlrdomain "github.com/mutugading/goapps-backend/services/ppc/internal/domain/mlrmatch"
)

// mlrMatchHandler serves the MLR match screen RPCs (PL008, PLD-03): list the
// MLR entries with their plan item match, and pin / unpin one by hand.
type mlrMatchHandler struct {
	svc *mlrmatchapp.Service
}

// newMlrMatchHandler builds the MLR match sub-handler.
func newMlrMatchHandler(svc *mlrmatchapp.Service) *mlrMatchHandler {
	return &mlrMatchHandler{svc: svc}
}

// ListMlrEntries lists MLR entries with their match result and status counts.
func (h *mlrMatchHandler) ListMlrEntries(ctx context.Context, req *ppcv1.ListMlrEntriesRequest) (*ppcv1.ListMlrEntriesResponse, error) {
	result, err := h.svc.List(ctx, mlrdomain.ListFilter{
		Page:        req.GetPage(),
		PageSize:    req.GetPageSize(),
		MatchStatus: req.GetMatchStatus(),
		MatchReason: req.GetMatchReason(),
		Area:        req.GetArea(),
		Month:       req.GetMonth(),
		Search:      req.GetSearch(),
		PlanItemID:  req.PlanItemId,
	})
	if err != nil {
		return &ppcv1.ListMlrEntriesResponse{Base: domainErrorToBaseResponse(err)}, nil
	}
	data := make([]*ppcv1.MlrEntry, len(result.Items))
	for i := range result.Items {
		data[i] = mlrEntryToProto(&result.Items[i])
	}
	return &ppcv1.ListMlrEntriesResponse{
		Base:       successResponse("MLR entries retrieved successfully"),
		Data:       data,
		Pagination: paginationProto(result.CurrentPage, result.PageSize, result.TotalItems, result.TotalPages),
		Summary: &ppcv1.MlrMatchSummary{
			Matched:      result.Counts.Matched,
			Unmatched:    result.Counts.Unmatched,
			Ambiguous:    result.Counts.Ambiguous,
			Pinned:       result.Counts.Pinned,
			NotEvaluated: result.Counts.NotEvaluated,
		},
	}, nil
}

// PinMlrEntry links an MLR entry to a plan item by hand.
func (h *mlrMatchHandler) PinMlrEntry(ctx context.Context, req *ppcv1.PinMlrEntryRequest) (*ppcv1.PinMlrEntryResponse, error) {
	if err := h.svc.Pin(ctx, req.GetSysId(), req.GetPlanItemId(), actorID(ctx)); err != nil {
		return &ppcv1.PinMlrEntryResponse{Base: domainErrorToBaseResponse(err)}, nil
	}
	entry, err := h.svc.Get(ctx, req.GetSysId())
	if err != nil {
		return &ppcv1.PinMlrEntryResponse{Base: domainErrorToBaseResponse(err)}, nil
	}
	return &ppcv1.PinMlrEntryResponse{
		Base: successResponse("MLR entry pinned successfully"),
		Data: mlrEntryToProto(entry),
	}, nil
}

// UnpinMlrEntry drops a manual link; the matcher evaluates the entry again.
func (h *mlrMatchHandler) UnpinMlrEntry(ctx context.Context, req *ppcv1.UnpinMlrEntryRequest) (*ppcv1.UnpinMlrEntryResponse, error) {
	if err := h.svc.Unpin(ctx, req.GetSysId()); err != nil {
		return &ppcv1.UnpinMlrEntryResponse{Base: domainErrorToBaseResponse(err)}, nil
	}
	entry, err := h.svc.Get(ctx, req.GetSysId())
	if err != nil {
		return &ppcv1.UnpinMlrEntryResponse{Base: domainErrorToBaseResponse(err)}, nil
	}
	return &ppcv1.UnpinMlrEntryResponse{
		Base: successResponse("MLR entry unpinned successfully"),
		Data: mlrEntryToProto(entry),
	}, nil
}

// mlrEntryToProto maps a domain entry view to its proto message.
func mlrEntryToProto(e *mlrdomain.EntryView) *ppcv1.MlrEntry {
	return &ppcv1.MlrEntry{
		SysId:          e.SysID,
		TransNo:        e.TransNo,
		Area:           e.Area,
		Date:           formatDate(e.Date),
		MachineNo:      e.MachineNo,
		LotNo:          e.LotNo,
		SoNo:           e.SoNo,
		ItemCode:       e.ItemCode,
		ShadeCode:      e.ShadeCode,
		ItemDesc:       e.ItemDesc,
		Qty:            e.Qty,
		MlrStatus:      e.MlrStatus,
		SysIdRef:       e.SysIDRef,
		MatchStatus:    e.MatchStatus,
		MatchRule:      e.MatchRule,
		MatchReason:    e.MatchReason,
		PlanItemId:     e.PlanItemID,
		PlanItemType:   e.PlanItemType,
		PlanItemStatus: e.PlanItemStatus,
		PlanItemMonth:  e.PlanItemMonth,
		MatchedAt:      formatTimePtr(e.MatchedAt),
		PinnedAt:       formatTimePtr(e.PinnedAt),
		PinnedBy:       e.PinnedBy,
	}
}
