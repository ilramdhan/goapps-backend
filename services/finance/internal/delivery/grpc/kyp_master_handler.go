package grpc

import (
	"context"
	"errors"
	"time"

	commonv1 "github.com/mutugading/goapps-backend/gen/common/v1"
	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	appkyp "github.com/mutugading/goapps-backend/services/finance/internal/application/kypmaster"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
)

// KypMasterHandler implements financev1.KypMasterServiceServer (K003).
type KypMasterHandler struct {
	financev1.UnimplementedKypMasterServiceServer
	processTypes    *appkyp.ProcessTypeService
	classifications *appkyp.ClassificationService
	materialTypes   *appkyp.MaterialTypeService
	validate        *ValidationHelper
}

// NewKypMasterHandler constructs a KypMasterHandler.
func NewKypMasterHandler(
	processTypes *appkyp.ProcessTypeService, classifications *appkyp.ClassificationService,
	materialTypes *appkyp.MaterialTypeService,
) (*KypMasterHandler, error) {
	v, err := NewValidationHelper()
	if err != nil {
		return nil, err
	}
	return &KypMasterHandler{processTypes: processTypes, classifications: classifications, materialTypes: materialTypes, validate: v}, nil
}

// kypErrToBase maps KYP master domain errors to BaseResponse codes.
func kypErrToBase(err error) *commonv1.BaseResponse {
	switch {
	case errors.Is(err, kyp.ErrProcessTypeNotFound), errors.Is(err, kyp.ErrClassificationNotFound),
		errors.Is(err, kyp.ErrMaterialTypeNotFound):
		return NotFoundResponse(err.Error())
	case errors.Is(err, kyp.ErrAlreadyExists):
		return ConflictResponse(err.Error())
	case errors.Is(err, kyp.ErrEmptyCode), errors.Is(err, kyp.ErrInvalidCode), errors.Is(err, kyp.ErrEmptyName),
		errors.Is(err, kyp.ErrNameTooLong), errors.Is(err, kyp.ErrInvalidSortOrder), errors.Is(err, kyp.ErrInvalidParam),
		errors.Is(err, kyp.ErrTooManyParams), errors.Is(err, kyp.ErrInvalidField), errors.Is(err, kyp.ErrTooManyFields),
		errors.Is(err, kyp.ErrDuplicateField), errors.Is(err, kyp.ErrEmptyActor):
		return BadRequestResponse(err.Error())
	default:
		return InternalErrorResponse("internal error")
	}
}

func kypAuditProto(a kyp.Audit) *commonv1.AuditInfo {
	p := &commonv1.AuditInfo{CreatedAt: a.CreatedAt.Format(time.RFC3339), CreatedBy: a.CreatedBy}
	if a.UpdatedAt != nil {
		p.UpdatedAt = a.UpdatedAt.Format(time.RFC3339)
	}
	if a.UpdatedBy != nil {
		p.UpdatedBy = *a.UpdatedBy
	}
	return p
}

func kypProcessTypeProto(p *kyp.ProcessType) *financev1.KypProcessType {
	params := make([]*financev1.KypParamTemplate, len(p.Params))
	for i, t := range p.Params {
		params[i] = &financev1.KypParamTemplate{Label: t.Label, Unit: t.Unit, SortOrder: t.SortOrder}
	}
	return &financev1.KypProcessType{ProcessTypeId: p.ID, Code: p.Code, Name: p.Name, SortOrder: p.SortOrder,
		IsActive: p.IsActive, Params: params, Audit: kypAuditProto(p.Audit)}
}

func kypClassificationProto(c *kyp.Classification) *financev1.KypClassification {
	return &financev1.KypClassification{ClassificationId: c.ID, Code: c.Code, Name: c.Name, SortOrder: c.SortOrder,
		IsActive: c.IsActive, Audit: kypAuditProto(c.Audit)}
}

func kypMaterialTypeProto(m *kyp.MaterialType) *financev1.KypMaterialType {
	return &financev1.KypMaterialType{MaterialTypeId: m.ID, Code: m.Code, Name: m.Name, SortOrder: m.SortOrder,
		IsActive: m.IsActive, RelevantFields: m.RelevantFields, Audit: kypAuditProto(m.Audit)}
}

func kypParamsFromProto(in []*financev1.KypParamTemplate) []kyp.ParamTemplate {
	out := make([]kyp.ParamTemplate, len(in))
	for i, t := range in {
		out[i] = kyp.ParamTemplate{Label: t.GetLabel(), Unit: t.GetUnit(), SortOrder: t.GetSortOrder()}
	}
	return out
}

func kypListFilter(page, size int32, search string, active financev1.ActiveFilter, sortBy, sortOrder string) kyp.ListFilter {
	return kyp.ListFilter{Page: int(page), PageSize: int(size), Search: search, IsActive: activeFilterToBoolPtr(active),
		SortBy: sortBy, SortOrder: sortOrder}
}

// --- process types ---

// CreateKypProcessType creates a process type.
func (h *KypMasterHandler) CreateKypProcessType(ctx context.Context, req *financev1.CreateKypProcessTypeRequest) (*financev1.CreateKypProcessTypeResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.CreateKypProcessTypeResponse{Base: b}, nil
	}
	p, err := h.processTypes.Create(ctx, req.GetCode(), req.GetName(), req.GetSortOrder(), kypParamsFromProto(req.GetParams()), getUserFromContext(ctx))
	if err != nil {
		return &financev1.CreateKypProcessTypeResponse{Base: kypErrToBase(err)}, nil
	}
	return &financev1.CreateKypProcessTypeResponse{Base: successResponse("Process type created successfully"), Data: kypProcessTypeProto(p)}, nil
}

// GetKypProcessType returns one process type.
func (h *KypMasterHandler) GetKypProcessType(ctx context.Context, req *financev1.GetKypProcessTypeRequest) (*financev1.GetKypProcessTypeResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.GetKypProcessTypeResponse{Base: b}, nil
	}
	p, err := h.processTypes.Get(ctx, req.GetProcessTypeId())
	if err != nil {
		return &financev1.GetKypProcessTypeResponse{Base: kypErrToBase(err)}, nil
	}
	return &financev1.GetKypProcessTypeResponse{Base: successResponse("Process type retrieved successfully"), Data: kypProcessTypeProto(p)}, nil
}

// ListKypProcessTypes lists process types.
func (h *KypMasterHandler) ListKypProcessTypes(ctx context.Context, req *financev1.ListKypProcessTypesRequest) (*financev1.ListKypProcessTypesResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ListKypProcessTypesResponse{Base: b}, nil
	}
	r, err := h.processTypes.List(ctx, kypListFilter(req.GetPage(), req.GetPageSize(), req.GetSearch(), req.GetActiveFilter(), req.GetSortBy(), req.GetSortOrder()))
	if err != nil {
		return &financev1.ListKypProcessTypesResponse{Base: kypErrToBase(err)}, nil
	}
	data := make([]*financev1.KypProcessType, len(r.Items))
	for i, p := range r.Items {
		data[i] = kypProcessTypeProto(p)
	}
	return &financev1.ListKypProcessTypesResponse{Base: successResponse("Process types retrieved successfully"), Data: data,
		Pagination: paginationResponse(req.GetPage(), req.GetPageSize(), r.Total)}, nil
}

// UpdateKypProcessType updates a process type.
func (h *KypMasterHandler) UpdateKypProcessType(ctx context.Context, req *financev1.UpdateKypProcessTypeRequest) (*financev1.UpdateKypProcessTypeResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.UpdateKypProcessTypeResponse{Base: b}, nil
	}
	patch := kyp.MasterPatch{Name: req.Name, SortOrder: req.SortOrder, IsActive: req.IsActive}
	p, err := h.processTypes.Update(ctx, req.GetProcessTypeId(), patch, req.GetReplaceParams(), kypParamsFromProto(req.GetParams()), getUserFromContext(ctx))
	if err != nil {
		return &financev1.UpdateKypProcessTypeResponse{Base: kypErrToBase(err)}, nil
	}
	return &financev1.UpdateKypProcessTypeResponse{Base: successResponse("Process type updated successfully"), Data: kypProcessTypeProto(p)}, nil
}

// DeleteKypProcessType soft-deletes a process type.
func (h *KypMasterHandler) DeleteKypProcessType(ctx context.Context, req *financev1.DeleteKypProcessTypeRequest) (*financev1.DeleteKypProcessTypeResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.DeleteKypProcessTypeResponse{Base: b}, nil
	}
	if err := h.processTypes.Delete(ctx, req.GetProcessTypeId(), getUserFromContext(ctx)); err != nil {
		return &financev1.DeleteKypProcessTypeResponse{Base: kypErrToBase(err)}, nil
	}
	return &financev1.DeleteKypProcessTypeResponse{Base: successResponse("Process type deleted successfully")}, nil
}

// --- classifications ---

// CreateKypClassification creates a classification.
func (h *KypMasterHandler) CreateKypClassification(ctx context.Context, req *financev1.CreateKypClassificationRequest) (*financev1.CreateKypClassificationResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.CreateKypClassificationResponse{Base: b}, nil
	}
	c, err := h.classifications.Create(ctx, req.GetCode(), req.GetName(), req.GetSortOrder(), getUserFromContext(ctx))
	if err != nil {
		return &financev1.CreateKypClassificationResponse{Base: kypErrToBase(err)}, nil
	}
	return &financev1.CreateKypClassificationResponse{Base: successResponse("Classification created successfully"), Data: kypClassificationProto(c)}, nil
}

// GetKypClassification returns one classification.
func (h *KypMasterHandler) GetKypClassification(ctx context.Context, req *financev1.GetKypClassificationRequest) (*financev1.GetKypClassificationResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.GetKypClassificationResponse{Base: b}, nil
	}
	c, err := h.classifications.Get(ctx, req.GetClassificationId())
	if err != nil {
		return &financev1.GetKypClassificationResponse{Base: kypErrToBase(err)}, nil
	}
	return &financev1.GetKypClassificationResponse{Base: successResponse("Classification retrieved successfully"), Data: kypClassificationProto(c)}, nil
}

// ListKypClassifications lists classifications.
func (h *KypMasterHandler) ListKypClassifications(ctx context.Context, req *financev1.ListKypClassificationsRequest) (*financev1.ListKypClassificationsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ListKypClassificationsResponse{Base: b}, nil
	}
	r, err := h.classifications.List(ctx, kypListFilter(req.GetPage(), req.GetPageSize(), req.GetSearch(), req.GetActiveFilter(), req.GetSortBy(), req.GetSortOrder()))
	if err != nil {
		return &financev1.ListKypClassificationsResponse{Base: kypErrToBase(err)}, nil
	}
	data := make([]*financev1.KypClassification, len(r.Items))
	for i, c := range r.Items {
		data[i] = kypClassificationProto(c)
	}
	return &financev1.ListKypClassificationsResponse{Base: successResponse("Classifications retrieved successfully"), Data: data,
		Pagination: paginationResponse(req.GetPage(), req.GetPageSize(), r.Total)}, nil
}

// UpdateKypClassification updates a classification.
func (h *KypMasterHandler) UpdateKypClassification(ctx context.Context, req *financev1.UpdateKypClassificationRequest) (*financev1.UpdateKypClassificationResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.UpdateKypClassificationResponse{Base: b}, nil
	}
	patch := kyp.MasterPatch{Name: req.Name, SortOrder: req.SortOrder, IsActive: req.IsActive}
	c, err := h.classifications.Update(ctx, req.GetClassificationId(), patch, getUserFromContext(ctx))
	if err != nil {
		return &financev1.UpdateKypClassificationResponse{Base: kypErrToBase(err)}, nil
	}
	return &financev1.UpdateKypClassificationResponse{Base: successResponse("Classification updated successfully"), Data: kypClassificationProto(c)}, nil
}

// DeleteKypClassification soft-deletes a classification.
func (h *KypMasterHandler) DeleteKypClassification(ctx context.Context, req *financev1.DeleteKypClassificationRequest) (*financev1.DeleteKypClassificationResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.DeleteKypClassificationResponse{Base: b}, nil
	}
	if err := h.classifications.Delete(ctx, req.GetClassificationId(), getUserFromContext(ctx)); err != nil {
		return &financev1.DeleteKypClassificationResponse{Base: kypErrToBase(err)}, nil
	}
	return &financev1.DeleteKypClassificationResponse{Base: successResponse("Classification deleted successfully")}, nil
}

// --- material types ---

// CreateKypMaterialType creates a material type.
func (h *KypMasterHandler) CreateKypMaterialType(ctx context.Context, req *financev1.CreateKypMaterialTypeRequest) (*financev1.CreateKypMaterialTypeResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.CreateKypMaterialTypeResponse{Base: b}, nil
	}
	m, err := h.materialTypes.Create(ctx, req.GetCode(), req.GetName(), req.GetSortOrder(), req.GetRelevantFields(), getUserFromContext(ctx))
	if err != nil {
		return &financev1.CreateKypMaterialTypeResponse{Base: kypErrToBase(err)}, nil
	}
	return &financev1.CreateKypMaterialTypeResponse{Base: successResponse("Material type created successfully"), Data: kypMaterialTypeProto(m)}, nil
}

// GetKypMaterialType returns one material type.
func (h *KypMasterHandler) GetKypMaterialType(ctx context.Context, req *financev1.GetKypMaterialTypeRequest) (*financev1.GetKypMaterialTypeResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.GetKypMaterialTypeResponse{Base: b}, nil
	}
	m, err := h.materialTypes.Get(ctx, req.GetMaterialTypeId())
	if err != nil {
		return &financev1.GetKypMaterialTypeResponse{Base: kypErrToBase(err)}, nil
	}
	return &financev1.GetKypMaterialTypeResponse{Base: successResponse("Material type retrieved successfully"), Data: kypMaterialTypeProto(m)}, nil
}

// ListKypMaterialTypes lists material types.
func (h *KypMasterHandler) ListKypMaterialTypes(ctx context.Context, req *financev1.ListKypMaterialTypesRequest) (*financev1.ListKypMaterialTypesResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ListKypMaterialTypesResponse{Base: b}, nil
	}
	r, err := h.materialTypes.List(ctx, kypListFilter(req.GetPage(), req.GetPageSize(), req.GetSearch(), req.GetActiveFilter(), req.GetSortBy(), req.GetSortOrder()))
	if err != nil {
		return &financev1.ListKypMaterialTypesResponse{Base: kypErrToBase(err)}, nil
	}
	data := make([]*financev1.KypMaterialType, len(r.Items))
	for i, m := range r.Items {
		data[i] = kypMaterialTypeProto(m)
	}
	return &financev1.ListKypMaterialTypesResponse{Base: successResponse("Material types retrieved successfully"), Data: data,
		Pagination: paginationResponse(req.GetPage(), req.GetPageSize(), r.Total)}, nil
}

// UpdateKypMaterialType updates a material type.
func (h *KypMasterHandler) UpdateKypMaterialType(ctx context.Context, req *financev1.UpdateKypMaterialTypeRequest) (*financev1.UpdateKypMaterialTypeResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.UpdateKypMaterialTypeResponse{Base: b}, nil
	}
	patch := kyp.MasterPatch{Name: req.Name, SortOrder: req.SortOrder, IsActive: req.IsActive}
	m, err := h.materialTypes.Update(ctx, req.GetMaterialTypeId(), patch, req.GetReplaceRelevantFields(), req.GetRelevantFields(), getUserFromContext(ctx))
	if err != nil {
		return &financev1.UpdateKypMaterialTypeResponse{Base: kypErrToBase(err)}, nil
	}
	return &financev1.UpdateKypMaterialTypeResponse{Base: successResponse("Material type updated successfully"), Data: kypMaterialTypeProto(m)}, nil
}

// DeleteKypMaterialType soft-deletes a material type.
func (h *KypMasterHandler) DeleteKypMaterialType(ctx context.Context, req *financev1.DeleteKypMaterialTypeRequest) (*financev1.DeleteKypMaterialTypeResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.DeleteKypMaterialTypeResponse{Base: b}, nil
	}
	if err := h.materialTypes.Delete(ctx, req.GetMaterialTypeId(), getUserFromContext(ctx)); err != nil {
		return &financev1.DeleteKypMaterialTypeResponse{Base: kypErrToBase(err)}, nil
	}
	return &financev1.DeleteKypMaterialTypeResponse{Base: successResponse("Material type deleted successfully")}, nil
}
