package grpc

import (
	"errors"
	"time"

	commonv1 "github.com/mutugading/goapps-backend/gen/common/v1"
	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	apptqm "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsamplemaster"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
	"github.com/mutugading/goapps-backend/services/shared/excel"
)

// TqmSampleMasterHandler implements financev1.TqmSampleMasterServiceServer.
// The RPC methods live in tqm_sample_master_rpcs.go.
type TqmSampleMasterHandler struct {
	financev1.UnimplementedTqmSampleMasterServiceServer
	lookups   *apptqm.LookupService
	bases     *apptqm.BaseColorService
	colors    *apptqm.ColorService
	suppliers *apptqm.SupplierService
	validate  *ValidationHelper
}

// NewTqmSampleMasterHandler constructs a TqmSampleMasterHandler.
func NewTqmSampleMasterHandler(
	lookups *apptqm.LookupService, bases *apptqm.BaseColorService,
	colors *apptqm.ColorService, suppliers *apptqm.SupplierService,
) (*TqmSampleMasterHandler, error) {
	v, err := NewValidationHelper()
	if err != nil {
		return nil, err
	}
	return &TqmSampleMasterHandler{lookups: lookups, bases: bases, colors: colors, suppliers: suppliers, validate: v}, nil
}

// tqmErrToBase maps master data domain errors to BaseResponse codes.
func tqmErrToBase(err error) *commonv1.BaseResponse {
	switch {
	case errors.Is(err, tqm.ErrLookupNotFound), errors.Is(err, tqm.ErrBaseColorNotFound),
		errors.Is(err, tqm.ErrColorNotFound), errors.Is(err, tqm.ErrSupplierNotFound):
		return NotFoundResponse(err.Error())
	case errors.Is(err, tqm.ErrAlreadyExists), errors.Is(err, tqm.ErrColorSeqExhausted):
		return ConflictResponse(err.Error())
	case errors.Is(err, tqm.ErrInvalidCategory), errors.Is(err, tqm.ErrCurrencyReadOnly), errors.Is(err, tqm.ErrEmptyCode),
		errors.Is(err, tqm.ErrEmptyName), errors.Is(err, tqm.ErrBaseColorInactive):
		return BadRequestResponse(err.Error())
	default:
		return InternalErrorResponse("internal error")
	}
}

func tqmAuditProto(a tqm.Audit) *commonv1.AuditInfo {
	p := &commonv1.AuditInfo{CreatedAt: a.CreatedAt.Format(time.RFC3339), CreatedBy: a.CreatedBy}
	if a.UpdatedAt != nil {
		p.UpdatedAt = a.UpdatedAt.Format(time.RFC3339)
	}
	if a.UpdatedBy != nil {
		p.UpdatedBy = *a.UpdatedBy
	}
	return p
}

func tqmLookupProto(l *tqm.Lookup) *financev1.TqmSampleLookup {
	return &financev1.TqmSampleLookup{LookupId: l.ID, Category: string(l.Category), Code: l.Code, Name: l.Name,
		SortOrder: l.SortOrder, DecimalPlaces: l.DecimalPlaces, IsActive: l.IsActive, Audit: tqmAuditProto(l.Audit)}
}

func tqmBaseColorProto(b *tqm.BaseColor) *financev1.TqmSampleBaseColor {
	return &financev1.TqmSampleBaseColor{BaseColorId: b.ID, Code: b.Code, Name: b.Name, IsActive: b.IsActive, Audit: tqmAuditProto(b.Audit)}
}

func tqmColorProto(c *tqm.Color) *financev1.TqmSampleColor {
	return &financev1.TqmSampleColor{ColorId: c.ID, BaseColorId: c.BaseColorID, ColorCode: c.ColorCode, Name: c.Name,
		IsActive: c.IsActive, BaseColorCode: c.BaseColorCode, BaseColorName: c.BaseColorName, Audit: tqmAuditProto(c.Audit)}
}

func tqmSupplierProto(s *tqm.Supplier) *financev1.TqmSampleSupplier {
	return &financev1.TqmSampleSupplier{SupplierId: s.ID, Code: s.Code, Name: s.Name, IsInternal: s.IsInternal,
		IsActive: s.IsActive, Audit: tqmAuditProto(s.Audit)}
}

func tqmPagination(page, size int32, total int64) *commonv1.PaginationResponse {
	return paginationResponse(page, size, total)
}

func tqmImportErrors(errs []excel.ImportError) []*financev1.ImportError {
	out := make([]*financev1.ImportError, len(errs))
	for i, e := range errs {
		out[i] = &financev1.ImportError{RowNumber: e.RowNumber, Field: e.Field, Message: e.Message}
	}
	return out
}

// tqmListFilter builds the shared list filter (page/size are normalized by the services).
func tqmListFilter(page, size int32, search string, active financev1.ActiveFilter, sortBy, sortOrder string) tqm.ListFilter {
	return tqm.ListFilter{Page: int(page), PageSize: int(size), Search: search, IsActive: activeFilterToBoolPtr(active),
		SortBy: sortBy, SortOrder: sortOrder}
}

func tqmImportCmd(content []byte, name, action string, actor string) apptqm.ImportCommand {
	if action == "" {
		action = apptqm.DupSkip
	}
	return apptqm.ImportCommand{FileContent: content, FileName: name, DuplicateAction: action, Actor: actor}
}
