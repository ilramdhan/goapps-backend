// Package grpc provides gRPC server implementation for finance service.
package grpc

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	commonv1 "github.com/mutugading/goapps-backend/gen/common/v1"
	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	appmbspin "github.com/mutugading/goapps-backend/services/finance/internal/application/mbspin"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbcrosssection"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbdozing"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
	"github.com/mutugading/goapps-backend/services/finance/pkg/safeconv"
)

// MBSpinHandler implements financev1.MBSpinServiceServer.
type MBSpinHandler struct {
	financev1.UnimplementedMBSpinServiceServer
	createHandler *appmbspin.CreateHandler
	getHandler    *appmbspin.GetHandler
	listHandler   *appmbspin.ListHandler
	updateHandler *appmbspin.UpdateHandler
	deleteHandler *appmbspin.DeleteHandler
	// duplicateHandler is nil when the service was built without the recalc
	// collaborators; DuplicateMBSpin then reports Unimplemented instead of
	// pretending to work.
	duplicateHandler *appmbspin.DuplicateHandler
	// unsupersedeHandler is nil unless WithUnsuperseder was called.
	unsupersedeHandler *appmbspin.UnsupersedeHandler
	validation         *ValidationHelper
	// replaceHandler / previewReplaceHandler are nil unless WithReplacer was called.
	replaceHandler        *appmbspin.ReplaceHandler
	previewReplaceHandler *appmbspin.PreviewReplaceHandler
}

// NewMBSpinHandler constructs an MBSpinHandler without the duplicate/recalc
// collaborators. DuplicateMBSpin is unavailable on such a handler.
func NewMBSpinHandler(repo mbspin.Repository) (*MBSpinHandler, error) {
	return newMBSpinHandler(repo, nil, nil, nil)
}

// NewMBSpinHandlerWithRecalc constructs the full MBSpinHandler: duplicate spin
// plus the child-recalc cascade (dozing AND, Task D, LDR) on update.
//
// ⛔ None of the collaborators is a costing engine. recalcRepo writes spin rows
// and ONE audit row; impactRepo is READ-ONLY and merely counts the cost
// products bound to a spin; factorRepo (Task D) is READ-ONLY too — it only
// looks up a cross-section conversion factor, it never writes one.
// Recalculation stops at the child spin (D24) — ⛔ no yarn product is ever
// recomputed from here. factorRepo must be non-nil for the LDR cascade to be
// able to compute anything past the Scale step: RecalcService.NewRecalcService
// treats a nil factorRepo the same way recalcRepo is treated — never nil in
// practice — because GetByPair would otherwise be called on a nil interface.
func NewMBSpinHandlerWithRecalc(
	repo mbspin.Repository,
	recalcRepo mbspin.RecalcRepository,
	impactRepo mbdozing.ImpactRepository,
	factorRepo mbcrosssection.FactorRepository,
) (*MBSpinHandler, error) {
	return newMBSpinHandler(repo, recalcRepo, impactRepo, factorRepo)
}

func newMBSpinHandler(
	repo mbspin.Repository,
	recalcRepo mbspin.RecalcRepository,
	impactRepo mbdozing.ImpactRepository,
	factorRepo mbcrosssection.FactorRepository,
) (*MBSpinHandler, error) {
	v, err := NewValidationHelper()
	if err != nil {
		return nil, err
	}
	h := &MBSpinHandler{
		createHandler: appmbspin.NewCreateHandler(repo),
		getHandler:    appmbspin.NewGetHandler(repo),
		listHandler:   appmbspin.NewListHandler(repo),
		updateHandler: appmbspin.NewUpdateHandler(repo),
		deleteHandler: appmbspin.NewDeleteHandler(repo),
		validation:    v,
	}
	if recalcRepo != nil {
		svc := appmbspin.NewRecalcService(repo, recalcRepo, impactRepo, factorRepo)
		h.updateHandler = appmbspin.NewUpdateHandlerWithRecalc(repo, svc)
		h.duplicateHandler = appmbspin.NewDuplicateHandler(repo, svc)
	}
	if fgRepo, ok := repo.(mbspin.ManualFgRepository); ok {
		h.updateHandler = h.updateHandler.WithManualFg(fgRepo)
	}
	return h, nil
}

// WithCrossSections enables the cross-section override on DuplicateMBSpin.
// Without it any mbs_cross_section override is rejected. No-op when the
// handler was built without the duplicate collaborators.
func (h *MBSpinHandler) WithCrossSections(cs appmbspin.CrossSectionLookup) *MBSpinHandler {
	if h.duplicateHandler != nil {
		h.duplicateHandler = h.duplicateHandler.WithCrossSections(cs)
	}
	return h
}

// WithAutoRelink re-links (after commit, best-effort) the products of a spin's shade after
// DuplicateMBSpin and after an UpdateMBSpin that changes is_active or the FG link.
func (h *MBSpinHandler) WithAutoRelink(r appmbspin.ShadeRelinker) *MBSpinHandler {
	h.updateHandler = h.updateHandler.WithAutoRelink(r)
	if h.duplicateHandler != nil {
		h.duplicateHandler = h.duplicateHandler.WithAutoRelink(r)
	}
	return h
}

// WithLookupSyncTrigger queues, after an UpdateMBSpin that changed a fill-source value of
// the spin (run LDR, adjustment, cc, rate, ...) or recalculated its children, a lookup sync
// so the product copies follow. nil disables it.
func (h *MBSpinHandler) WithLookupSyncTrigger(t appmbspin.LookupSyncTrigger) *MBSpinHandler {
	h.updateHandler = h.updateHandler.WithLookupSyncTrigger(t)
	return h
}

// CreateMBSpin creates a new MB spin record.
func (h *MBSpinHandler) CreateMBSpin(ctx context.Context, req *financev1.CreateMBSpinRequest) (*financev1.CreateMBSpinResponse, error) {
	if baseResp := h.validation.ValidateRequest(req); baseResp != nil {
		RecordMBSpinOperation("create", false)
		return &financev1.CreateMBSpinResponse{Base: baseResp}, nil
	}

	headID, err := uuid.Parse(req.MbhId)
	if err != nil {
		RecordMBSpinOperation("create", false)
		return &financev1.CreateMBSpinResponse{Base: invalidIDResponse("mbh_id")}, nil //nolint:nilerr // BaseResponse pattern: error returned in response body
	}

	var filament *int
	if req.MbsFilament != nil {
		v := int(*req.MbsFilament)
		filament = &v
	}

	entity, err := h.createHandler.Handle(ctx, appmbspin.CreateCommand{
		HeadID:          headID,
		MgtName:         req.MbsMgtName,
		OracleSysID:     req.MbsOracleSysId,
		Denier:          req.MbsDenier,
		Filament:        filament,
		Dozing:          req.MbsDozing,
		MBCosting:       req.MbsMbCosting,
		CC:              req.MbsCc,
		CostRateMkt:     req.MbsCostRateMkt,
		MBSStatus:       req.MbsStatus,
		MBSLdrPrsn:      req.MbsLdrPrsn,
		MBSRunLdrPct:    req.MbsRunLdrPct,
		MBSFinalProduct: req.MbsFinalProduct,
		LDRIsFixed:      req.MbsLdrIsFixed,
		DozingIsFixed:   req.MbsDozingIsFixed,
		VSNumber:        req.MbsVsNumber,
		CreatedBy:       getUserFromContext(ctx),
	})
	if err != nil {
		RecordMBSpinOperation("create", false)
		return &financev1.CreateMBSpinResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	RecordMBSpinOperation("create", true)
	return &financev1.CreateMBSpinResponse{
		Base: successResponse("MB spin created successfully"),
		Data: mbSpinEntityToProto(entity),
	}, nil
}

// GetMBSpin retrieves an MB spin record by ID.
func (h *MBSpinHandler) GetMBSpin(ctx context.Context, req *financev1.GetMBSpinRequest) (*financev1.GetMBSpinResponse, error) {
	if baseResp := h.validation.ValidateRequest(req); baseResp != nil {
		RecordMBSpinOperation("get", false)
		return &financev1.GetMBSpinResponse{Base: baseResp}, nil
	}

	id, err := uuid.Parse(req.MbsId)
	if err != nil {
		RecordMBSpinOperation("get", false)
		return &financev1.GetMBSpinResponse{Base: invalidIDResponse("mbs_id")}, nil //nolint:nilerr // BaseResponse pattern: error returned in response body
	}

	entity, err := h.getHandler.Handle(ctx, appmbspin.GetQuery{ID: id})
	if err != nil {
		RecordMBSpinOperation("get", false)
		return &financev1.GetMBSpinResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	RecordMBSpinOperation("get", true)
	return &financev1.GetMBSpinResponse{
		Base: successResponse("MB spin retrieved successfully"),
		Data: mbSpinEntityToProto(entity),
	}, nil
}

// UpdateMBSpin updates an existing MB spin record.
func (h *MBSpinHandler) UpdateMBSpin(ctx context.Context, req *financev1.UpdateMBSpinRequest) (*financev1.UpdateMBSpinResponse, error) {
	if baseResp := h.validation.ValidateRequest(req); baseResp != nil {
		RecordMBSpinOperation("update", false)
		return &financev1.UpdateMBSpinResponse{Base: baseResp}, nil
	}

	id, err := uuid.Parse(req.MbsId)
	if err != nil {
		RecordMBSpinOperation("update", false)
		return &financev1.UpdateMBSpinResponse{Base: invalidIDResponse("mbs_id")}, nil //nolint:nilerr // BaseResponse pattern: error returned in response body
	}

	var filament *int
	if req.MbsFilament != nil {
		v := int(*req.MbsFilament)
		filament = &v
	}

	result, err := h.updateHandler.HandleWithRecalc(ctx, appmbspin.UpdateCommand{
		ID:               id,
		MgtName:          req.MbsMgtName,
		MBCosting:        req.MbsMbCosting,
		Denier:           req.MbsDenier,
		Filament:         filament,
		Dozing:           req.MbsDozing,
		CC:               req.MbsCc,
		CostRateMkt:      req.MbsCostRateMkt,
		MBSStatus:        req.MbsStatus,
		MBSLdrPrsn:       req.MbsLdrPrsn,
		MBSRunLdrPct:     req.MbsRunLdrPct,
		MBSFinalProduct:  req.MbsFinalProduct,
		LDRIsFixed:       req.MbsLdrIsFixed,
		DozingIsFixed:    req.MbsDozingIsFixed,
		IsActive:         req.MbsIsActive,
		LDRAdjustmentPct: req.MbsLdrAdjustmentPct,
		LDRLockActual:    req.MbsLdrLockActual,
		VSNumber:         req.MbsVsNumber,
		FgProductID:      req.FgProductId,
		UpdatedBy:        getUserFromContext(ctx),
	})
	if err != nil {
		RecordMBSpinOperation("update", false)
		return &financev1.UpdateMBSpinResponse{Base: mbSpinErrorToBaseResponse(err)}, nil //nolint:nilerr // BaseResponse pattern: error returned in response body
	}

	RecordMBSpinOperation("update", true)
	resp := &financev1.UpdateMBSpinResponse{
		Base: successResponse("MB spin updated successfully"),
		Data: mbSpinEntityToProto(result.Entity),
	}
	applyRecalcToUpdateResponse(resp, result.Recalc)
	return resp, nil
}

// DeleteMBSpin soft-deletes an MB spin record.
func (h *MBSpinHandler) DeleteMBSpin(ctx context.Context, req *financev1.DeleteMBSpinRequest) (*financev1.DeleteMBSpinResponse, error) {
	if baseResp := h.validation.ValidateRequest(req); baseResp != nil {
		RecordMBSpinOperation("delete", false)
		return &financev1.DeleteMBSpinResponse{Base: baseResp}, nil
	}

	id, err := uuid.Parse(req.MbsId)
	if err != nil {
		RecordMBSpinOperation("delete", false)
		return &financev1.DeleteMBSpinResponse{Base: invalidIDResponse("mbs_id")}, nil //nolint:nilerr // BaseResponse pattern: error returned in response body
	}

	if err := h.deleteHandler.Handle(ctx, appmbspin.DeleteCommand{ID: id, DeletedBy: getUserFromContext(ctx)}); err != nil {
		RecordMBSpinOperation("delete", false)
		return &financev1.DeleteMBSpinResponse{Base: mbSpinErrorToBaseResponse(err)}, nil //nolint:nilerr // BaseResponse pattern: error returned in response body
	}

	RecordMBSpinOperation("delete", true)
	return &financev1.DeleteMBSpinResponse{Base: successResponse("MB spin deleted successfully")}, nil
}

// ListMBSpins lists MB spin records for a given head with search, filter, and pagination.
func (h *MBSpinHandler) ListMBSpins(ctx context.Context, req *financev1.ListMBSpinsRequest) (*financev1.ListMBSpinsResponse, error) {
	var headID uuid.UUID
	if req.MbhId != "" {
		var parseErr error
		headID, parseErr = uuid.Parse(req.MbhId)
		if parseErr != nil {
			RecordMBSpinOperation("list", false)
			return &financev1.ListMBSpinsResponse{Base: invalidIDResponse("mbh_id")}, nil //nolint:nilerr // BaseResponse pattern: error returned in response body
		}
	}

	page := int(req.Page)
	if page == 0 {
		page = 1
	}
	pageSize := int(req.PageSize)
	if pageSize == 0 {
		pageSize = 10
	}

	query := appmbspin.ListQuery{
		HeadID:    headID,
		Page:      page,
		PageSize:  pageSize,
		Search:    req.Search,
		SortBy:    req.SortBy,
		SortOrder: req.SortOrder,

		FgProductID:       req.GetFgProductId(),
		FgSearch:          req.GetFgSearch(),
		IncludeSuperseded: req.GetIncludeSuperseded(),
		ShadeCode:         req.GetShadeCode(),
	}

	switch req.ActiveFilter {
	case financev1.ActiveFilter_ACTIVE_FILTER_ACTIVE:
		t := true
		query.IsActive = &t
	case financev1.ActiveFilter_ACTIVE_FILTER_INACTIVE:
		f := false
		query.IsActive = &f
	default:
	}

	result, err := h.listHandler.Handle(ctx, query)
	if err != nil {
		RecordMBSpinOperation("list", false)
		return &financev1.ListMBSpinsResponse{Base: domainErrorToBaseResponse(err)}, nil
	}

	RecordMBSpinOperation("list", true)

	items := make([]*financev1.MBSpin, len(result.Items))
	for i, e := range result.Items {
		items[i] = mbSpinEntityToProto(e)
	}

	return &financev1.ListMBSpinsResponse{
		Base: successResponse("MB spins retrieved successfully"),
		Data: items,
		Pagination: &commonv1.PaginationResponse{
			CurrentPage: result.CurrentPage,
			PageSize:    result.PageSize,
			TotalItems:  result.TotalItems,
			TotalPages:  result.TotalPages,
		},
	}, nil
}

// ExportMBSpins is not yet implemented.
func (h *MBSpinHandler) ExportMBSpins(_ context.Context, _ *financev1.ExportMBSpinsRequest) (*financev1.ExportMBSpinsResponse, error) {
	return nil, status.Error(codes.Unimplemented, "ExportMBSpins not implemented")
}

// ImportMBSpins is not yet implemented.
func (h *MBSpinHandler) ImportMBSpins(_ context.Context, _ *financev1.ImportMBSpinsRequest) (*financev1.ImportMBSpinsResponse, error) {
	return nil, status.Error(codes.Unimplemented, "ImportMBSpins not implemented")
}

// DownloadMBSpinTemplate is not yet implemented.
func (h *MBSpinHandler) DownloadMBSpinTemplate(_ context.Context, _ *financev1.DownloadMBSpinTemplateRequest) (*financev1.DownloadMBSpinTemplateResponse, error) {
	return nil, status.Error(codes.Unimplemented, "DownloadMBSpinTemplate not implemented")
}

// mbSpinEntityToProto converts a domain MBSpin entity to its proto representation.
func mbSpinEntityToProto(e *mbspin.Entity) *financev1.MBSpin {
	p := &financev1.MBSpin{
		MbsId:       e.ID().String(),
		MbsMbhId:    e.HeadID().String(),
		MbsMgtName:  e.MgtName(),
		MbsIsActive: e.IsActive(),
		Audit: &commonv1.AuditInfo{
			CreatedAt: e.CreatedAt().Format(time.RFC3339),
			CreatedBy: e.CreatedBy(),
		},
	}
	if e.OracleSysID() != nil {
		p.MbsOracleSysId = *e.OracleSysID()
	}
	if e.OrionItemCode() != nil {
		p.MbsOrionItemCode = *e.OrionItemCode()
	}
	p.MbsDenier = e.Denier()
	if e.Filament() != nil {
		v := safeconv.IntToInt32(*e.Filament())
		p.MbsFilament = &v
	}
	p.MbsDozing = e.Dozing()
	if e.MBCosting() != nil {
		p.MbsMbCosting = *e.MBCosting()
	}
	p.MbsCc = e.CC()
	p.MbsCostRateMkt = e.CostRateMkt()
	p.MbsStatus = e.MBSStatus()
	p.MbsLdrPrsn = e.MBSLdrPrsn()
	p.MbsRunLdrPct = e.MBSRunLdrPct()
	p.MbsFinalProduct = e.MBSFinalProduct()
	// Absence-vs-zero: nil stays nil so the UI can tell "unknown" from "computed".
	p.MbsLdrIsFixed = e.LDRIsFixed()
	p.MbsDozingIsFixed = e.DozingIsFixed()
	p.MbsLdrType = e.LDRType()
	p.MbsLdrCalculatedPct = e.LDRCalculatedPct()
	p.MbsLdrAdjustmentPct = e.LDRAdjustmentPct()
	p.MbsLdrIsActual = e.LDRIsActual()
	if pid := e.ParentSpinID(); pid != nil {
		p.ParentSpinId = pid.String()
	}
	p.MbsVsNumber = e.VSNumber()
	if e.ShadeCode() != nil {
		p.MbsShadeCode = *e.ShadeCode()
	}
	if e.ShadeName() != nil {
		p.MbsShadeName = *e.ShadeName()
	}
	if e.CrossSection() != nil {
		p.MbsCrossSection = *e.CrossSection()
	}
	mbSpinFgToProto(p, e)
	if e.UpdatedAt() != nil {
		p.Audit.UpdatedAt = e.UpdatedAt().Format(time.RFC3339)
	}
	if e.UpdatedBy() != nil {
		p.Audit.UpdatedBy = *e.UpdatedBy()
	}
	return p
}

// mbSpinFgToProto maps the FG link and supersede fields (proto 28-35).
func mbSpinFgToProto(p *financev1.MBSpin, e *mbspin.Entity) {
	if v := e.FgProductID(); v != nil {
		p.FgProductId = *v
	}
	if v := e.FgItemCode(); v != nil {
		p.FgItemCode = *v
	}
	if v := e.FgProductCode(); v != nil {
		p.FgProductCode = *v
	}
	if v := e.FgProductName(); v != nil {
		p.FgProductName = *v
	}
	if v := e.FgLinkSource(); v != nil {
		p.FgLinkSource = *v
	}
	if v := e.SupersededBySpinID(); v != nil {
		p.SupersededBySpinId = v.String()
	}
	if v := e.SupersededAt(); v != nil {
		p.SupersededAt = v.Format(time.RFC3339)
	}
	if v := e.SupersededBySpinCode(); v != nil {
		p.SupersededBySpinCode = *v
	}
}

// =============================================================================
// Duplicate spin (P8)
// =============================================================================

// DuplicateMBSpin clones one MB spin into a fresh R&D child.
//
// ⛔ THE RESPONSE'S impact_* FIELDS ARE A PREVIEW, NOT A RESULT (decision D24).
// Duplicating a spin does NOT recalculate a single yarn product: the numbers
// below are counted by a read-only SELECT over the products bound to the source
// spin's ORION item code. ⛔ No costing engine is invoked anywhere on this path.
//
// skipped[] reports the source spin's DIRECT children that a recalc would have
// left alone because they hold actual production values (rule A7). It is one
// level deep only (R13).
func (h *MBSpinHandler) DuplicateMBSpin(ctx context.Context, req *financev1.DuplicateMBSpinRequest) (*financev1.DuplicateMBSpinResponse, error) {
	if baseResp := h.validation.ValidateRequest(req); baseResp != nil {
		RecordMBSpinOperation("duplicate", false)
		return &financev1.DuplicateMBSpinResponse{Base: baseResp}, nil
	}
	if h.duplicateHandler == nil {
		RecordMBSpinOperation("duplicate", false)
		return nil, status.Error(codes.Unimplemented, "DuplicateMBSpin is not enabled on this server build")
	}

	spinID, err := uuid.Parse(req.GetMbsId())
	if err != nil {
		RecordMBSpinOperation("duplicate", false)
		return &financev1.DuplicateMBSpinResponse{Base: invalidIDResponse("mbs_id")}, nil //nolint:nilerr // BaseResponse pattern: error returned in response body
	}
	headID, err := uuid.Parse(req.GetMbhId())
	if err != nil {
		RecordMBSpinOperation("duplicate", false)
		return &financev1.DuplicateMBSpinResponse{Base: invalidIDResponse("mbh_id")}, nil //nolint:nilerr // BaseResponse pattern: error returned in response body
	}

	var filament *int
	if req.MbsFilament != nil {
		v := int(*req.MbsFilament)
		filament = &v
	}

	var fgID *int64
	if v := req.GetFgProductId(); v > 0 {
		fgID = &v
	}

	result, err := h.duplicateHandler.Handle(ctx, appmbspin.DuplicateCommand{
		RequireLiveHead: true,
		FgProductID:     fgID,
		RunLDRPct:       req.MbsRunLdrPct,
		CrossSection:    req.MbsCrossSection,
		SourceSpinID:    spinID,
		HeadID:          &headID,
		MgtName:         req.MbsMgtName,
		Denier:          req.MbsDenier,
		Filament:        filament,
		// OrionItemCode stays nil: D19 requires the clone's ERP keys to be NULL,
		// which is why DuplicateMBSpinRequest carries no such field.
		ActorUserID: getUserFromContext(ctx),
	})
	if err != nil {
		RecordMBSpinOperation("duplicate", false)
		return &financev1.DuplicateMBSpinResponse{Base: mbSpinErrorToBaseResponse(err)}, nil //nolint:nilerr // BaseResponse pattern: error returned in response body
	}

	RecordMBSpinOperation("duplicate", true)
	resp := &financev1.DuplicateMBSpinResponse{
		Base: successResponse("MB spin duplicated successfully"),
		Data: mbSpinEntityToProto(result.Clone),
	}
	applyRecalcToDuplicateResponse(resp, result.Recalc)
	return resp, nil
}

// recalcSkippedToProto maps the shared skip-list rows produced by RecalcResult
// onto their proto representation. Shared by both the duplicate and update
// gRPC response mappers so the skip/impact shape stays identical on both
// cascade-surfacing paths.
func recalcSkippedToProto(skipped []appmbspin.SkippedChild) []*financev1.MBSpinRecalcSkipped {
	out := make([]*financev1.MBSpinRecalcSkipped, 0, len(skipped))
	for i := range skipped {
		s := skipped[i]
		out = append(out, &financev1.MBSpinRecalcSkipped{
			MbsId:      s.SpinID.String(),
			MbsMgtName: s.MgtName,
			MbsStatus:  s.Status,
			Reason:     s.Reason,
		})
	}
	return out
}

// recalcImpactRowsToProto maps the shared D24 impact PREVIEW rows produced by
// RecalcResult onto their proto representation.
//
// ⛔ Every impact number here comes from mbdozing.ImpactRepository, a read-only
// repository that SELECTs the products carrying this spin's code. ⛔ Nothing was
// recalculated to produce them.
func recalcImpactRowsToProto(rows []mbdozing.ImpactRow) []*financev1.DozingImpactRow {
	out := make([]*financev1.DozingImpactRow, 0, len(rows))
	for i := range rows {
		r := rows[i]
		out = append(out, &financev1.DozingImpactRow{
			CpmProductSysId: r.ProductSysID,
			CpmProductCode:  r.ProductCode,
			CpmProductName:  r.ProductName,
			CpmIsLocked:     r.IsLocked,
			FrozenDozing:    r.FrozenDozing,
		})
	}
	return out
}

// applyRecalcToDuplicateResponse copies the skip list and the D24 impact PREVIEW
// onto the response.
func applyRecalcToDuplicateResponse(resp *financev1.DuplicateMBSpinResponse, recalc *appmbspin.RecalcResult) {
	if recalc == nil {
		return
	}
	skipped := recalcSkippedToProto(recalc.Skipped)
	resp.Skipped = skipped
	resp.SkippedCount = safeconv.IntToInt32(len(skipped))

	resp.ImpactPreview = recalcImpactRowsToProto(recalc.ImpactRows)
	resp.ImpactTotalAffected = safeconv.IntToInt32(recalc.ImpactTotals.TotalAffected)
	resp.ImpactTotalLocked = safeconv.IntToInt32(recalc.ImpactTotals.TotalLocked)
	resp.ImpactTruncated = recalc.ImpactTruncated
}

// applyRecalcToUpdateResponse copies the skip list and the D24 impact PREVIEW
// onto an UpdateMBSpinResponse, using the exact same field shapes/mapping as
// applyRecalcToDuplicateResponse (P7-T5).
func applyRecalcToUpdateResponse(resp *financev1.UpdateMBSpinResponse, recalc *appmbspin.RecalcResult) {
	if recalc == nil {
		return
	}
	skipped := recalcSkippedToProto(recalc.Skipped)
	resp.Skipped = skipped
	resp.SkippedCount = safeconv.IntToInt32(len(skipped))

	resp.ImpactPreview = recalcImpactRowsToProto(recalc.ImpactRows)
	resp.ImpactTotalAffected = safeconv.IntToInt32(recalc.ImpactTotals.TotalAffected)
	resp.ImpactTotalLocked = safeconv.IntToInt32(recalc.ImpactTotals.TotalLocked)
	resp.ImpactTruncated = recalc.ImpactTruncated
}

// mbSpinErrorToBaseResponse maps the P8 duplicate/recalc sentinels, the
// Task E LDR lock sentinel, and the delete-guard sentinels onto HTTP-ish
// status codes.
//
// The generic domainErrorToBaseResponse matches on substrings ("not found",
// "already exists", "invalid") and none of these sentinels contains one, so
// without this they would all surface as 500s — a cycle, a duplicate ERP code, a
// too-wide fan-out, a rejected adjustment on a locked spin, or a delete blocked
// by live children/cost-product usage are all CLIENT-correctable conditions,
// not server faults.
func mbSpinErrorToBaseResponse(err error) *commonv1.BaseResponse {
	switch {
	case errors.Is(err, mbspin.ErrDuplicateOrionItemCode),
		errors.Is(err, mbspin.ErrReplaceConflict): // before the ErrReplaceOldNotLive 400 case
		return ConflictResponse(err.Error())
	case errors.Is(err, mbspin.ErrAlreadyDuplicated),
		errors.Is(err, mbspin.ErrSpinShadeFgExists),
		errors.Is(err, mbspin.ErrUnsupersedeConflict),
		errors.Is(err, mbspin.ErrUnsupersedeNoBatch):
		return ConflictResponse(err.Error())
	case errors.Is(err, mbspin.ErrNotFound):
		return NotFoundResponse(err.Error())
	case errors.Is(err, mbspin.ErrNotSuperseded),
		errors.Is(err, mbspin.ErrSpinSuperseded),
		errors.Is(err, mbspin.ErrFgSpinNotLive),
		errors.Is(err, mbspin.ErrFgNotPoy),
		errors.Is(err, mbspin.ErrFgShadeMismatch),
		errors.Is(err, mbspin.ErrReplaceSameSpin),
		errors.Is(err, mbspin.ErrReplaceOldNotLive),
		errors.Is(err, mbspin.ErrReplaceNewNotReady),
		errors.Is(err, mbspin.ErrReplaceSameHead),
		errors.Is(err, mbspin.ErrReplaceShadeMismatch):
		return BadRequestResponse(err.Error())
	case errors.Is(err, mbspin.ErrParentCycle),
		errors.Is(err, mbspin.ErrMaxDuplicateDepth),
		errors.Is(err, mbspin.ErrAlreadyDeleted),
		errors.Is(err, mbspin.ErrDuplicateSourceNotLive),
		errors.Is(err, mbspin.ErrInvalidDuplicateLDR),
		errors.Is(err, mbspin.ErrInvalidCrossSection),
		errors.Is(err, mbspin.ErrLDRLockedActual):
		return BadRequestResponse(err.Error())
	case errors.Is(err, mbspin.ErrTooManyChildren):
		return BadRequestResponse(err.Error() + "; recalculate the affected child spins manually")
	case errors.Is(err, mbspin.ErrHasChildren):
		return ConflictResponse("cannot delete: this MB Spin has one or more duplicated children")
	case errors.Is(err, mbspin.ErrInUse):
		return ConflictResponse("cannot delete: this MB Spin is used by a Master Product's cost parameter")
	default:
		return domainErrorToBaseResponse(err)
	}
}
