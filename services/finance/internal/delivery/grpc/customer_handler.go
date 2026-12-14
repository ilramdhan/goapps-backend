package grpc

import (
	"context"
	"errors"
	"time"

	commonv1 "github.com/mutugading/goapps-backend/gen/common/v1"
	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	appcustomer "github.com/mutugading/goapps-backend/services/finance/internal/application/customer"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/customer"
)

// CustomerHandler implements financev1.CustomerServiceServer.
type CustomerHandler struct {
	financev1.UnimplementedCustomerServiceServer
	createHandler *appcustomer.CreateHandler
	getHandler    *appcustomer.GetHandler
	listHandler   *appcustomer.ListHandler
	updateHandler *appcustomer.UpdateHandler
	syncHandler   *appcustomer.SyncHandler
	validation    *ValidationHelper
}

// NewCustomerHandler constructs a CustomerHandler. The sync handler's Oracle source
// may be nil; SyncCustomers then reports customer.ErrSyncNotConfigured in the response.
func NewCustomerHandler(
	createHandler *appcustomer.CreateHandler,
	getHandler *appcustomer.GetHandler,
	listHandler *appcustomer.ListHandler,
	updateHandler *appcustomer.UpdateHandler,
	syncHandler *appcustomer.SyncHandler,
) (*CustomerHandler, error) {
	v, err := NewValidationHelper()
	if err != nil {
		return nil, err
	}
	return &CustomerHandler{
		createHandler: createHandler, getHandler: getHandler, listHandler: listHandler,
		updateHandler: updateHandler, syncHandler: syncHandler, validation: v,
	}, nil
}

// CreateCustomer creates a hand-authored (MANUAL) customer.
func (h *CustomerHandler) CreateCustomer(ctx context.Context, req *financev1.CreateCustomerRequest) (*financev1.CreateCustomerResponse, error) {
	if baseResp := h.validation.ValidateRequest(req); baseResp != nil {
		return &financev1.CreateCustomerResponse{Base: baseResp}, nil
	}
	entity, err := h.createHandler.Handle(ctx, appcustomer.CreateCommand{
		Code: req.GetCustomerCode(), Name: req.GetCustomerName(),
		ShortName:  optionalString(req.GetCustomerShortName()),
		TaxNo:      optionalString(req.GetCustomerTaxNo()),
		ParentCode: optionalString(req.GetCustomerParentCode()),
		CreatedBy:  getUserFromContext(ctx),
	})
	if err != nil {
		return &financev1.CreateCustomerResponse{Base: customerErrToBase(err)}, nil
	}
	return &financev1.CreateCustomerResponse{Base: successResponse("Customer created successfully"), Data: customerEntityToProto(entity)}, nil
}

// GetCustomer retrieves a customer by id.
func (h *CustomerHandler) GetCustomer(ctx context.Context, req *financev1.GetCustomerRequest) (*financev1.GetCustomerResponse, error) {
	if baseResp := h.validation.ValidateRequest(req); baseResp != nil {
		return &financev1.GetCustomerResponse{Base: baseResp}, nil
	}
	entity, err := h.getHandler.HandleByID(ctx, req.GetCustomerId())
	if err != nil {
		return &financev1.GetCustomerResponse{Base: customerErrToBase(err)}, nil
	}
	return &financev1.GetCustomerResponse{Base: successResponse("Customer retrieved successfully"), Data: customerEntityToProto(entity)}, nil
}

// UpdateCustomer updates editable fields and/or the active status.
func (h *CustomerHandler) UpdateCustomer(ctx context.Context, req *financev1.UpdateCustomerRequest) (*financev1.UpdateCustomerResponse, error) {
	if baseResp := h.validation.ValidateRequest(req); baseResp != nil {
		return &financev1.UpdateCustomerResponse{Base: baseResp}, nil
	}
	entity, err := h.updateHandler.Handle(ctx, appcustomer.UpdateCommand{
		ID: req.GetCustomerId(), Name: req.CustomerName, ShortName: req.CustomerShortName,
		TaxNo: req.CustomerTaxNo, ParentCode: req.CustomerParentCode, IsActive: req.IsActive,
		UpdatedBy: getUserFromContext(ctx),
	})
	if err != nil {
		return &financev1.UpdateCustomerResponse{Base: customerErrToBase(err)}, nil
	}
	return &financev1.UpdateCustomerResponse{Base: successResponse("Customer updated successfully"), Data: customerEntityToProto(entity)}, nil
}

// DeactivateCustomer soft-deactivates a customer. Not a delete.
func (h *CustomerHandler) DeactivateCustomer(ctx context.Context, req *financev1.DeactivateCustomerRequest) (*financev1.DeactivateCustomerResponse, error) {
	if baseResp := h.validation.ValidateRequest(req); baseResp != nil {
		return &financev1.DeactivateCustomerResponse{Base: baseResp}, nil
	}
	inactive := false
	entity, err := h.updateHandler.Handle(ctx, appcustomer.UpdateCommand{
		ID: req.GetCustomerId(), IsActive: &inactive, UpdatedBy: getUserFromContext(ctx),
	})
	if err != nil {
		return &financev1.DeactivateCustomerResponse{Base: customerErrToBase(err)}, nil
	}
	return &financev1.DeactivateCustomerResponse{Base: successResponse("Customer deactivated successfully"), Data: customerEntityToProto(entity)}, nil
}

// ListCustomers lists customers with search, filter, and pagination.
func (h *CustomerHandler) ListCustomers(ctx context.Context, req *financev1.ListCustomersRequest) (*financev1.ListCustomersResponse, error) {
	if baseResp := h.validation.ValidateRequest(req); baseResp != nil {
		return &financev1.ListCustomersResponse{Base: baseResp}, nil
	}
	query := appcustomer.ListQuery{
		Page: int(req.GetPage()), PageSize: int(req.GetPageSize()), Search: req.GetSearch(),
		SourceFilter: req.GetSourceFilter(), SortBy: req.GetSortBy(), SortOrder: req.GetSortOrder(),
	}
	switch req.GetActiveFilter() {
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
		return &financev1.ListCustomersResponse{Base: customerErrToBase(err)}, nil
	}
	items := make([]*financev1.FinanceCustomer, len(result.Customers))
	for i, e := range result.Customers {
		items[i] = customerEntityToProto(e)
	}
	return &financev1.ListCustomersResponse{
		Base: successResponse("Customers retrieved successfully"),
		Data: items,
		Pagination: &commonv1.PaginationResponse{
			CurrentPage: result.CurrentPage, PageSize: result.PageSize,
			TotalItems: result.TotalItems, TotalPages: result.TotalPages,
		},
	}, nil
}

// SyncCustomers pulls the customer master from Oracle into mst_customer.
func (h *CustomerHandler) SyncCustomers(ctx context.Context, _ *financev1.SyncCustomersRequest) (*financev1.SyncCustomersResponse, error) {
	result, err := h.syncHandler.Execute(ctx)
	if err != nil {
		return &financev1.SyncCustomersResponse{Base: customerErrToBase(err)}, nil
	}
	return &financev1.SyncCustomersResponse{
		Base:       successResponse("Customer sync completed"),
		TotalRows:  safeIntToInt32(result.TotalRows),
		Inserted:   safeIntToInt32(result.Inserted),
		Updated:    safeIntToInt32(result.Updated),
		Skipped:    safeIntToInt32(result.Skipped),
		DurationMs: result.Duration.Milliseconds(),
	}, nil
}

func customerErrToBase(err error) *commonv1.BaseResponse {
	switch {
	case errors.Is(err, customer.ErrNotFound):
		return NotFoundResponse(err.Error())
	case errors.Is(err, customer.ErrAlreadyExists):
		return ConflictResponse(err.Error())
	case errors.Is(err, customer.ErrSyncNotConfigured):
		return ErrorResponse("409", err.Error())
	default:
		return domainErrorToBaseResponse(err)
	}
}

func customerEntityToProto(e *customer.Customer) *financev1.FinanceCustomer {
	p := &financev1.FinanceCustomer{
		CustomerId: e.ID(), CustomerCode: e.Code(), CustomerName: e.Name(),
		IsActive: e.IsActive(), CustomerSource: e.Source(),
		Audit: &commonv1.AuditInfo{CreatedAt: e.CreatedAt().Format(time.RFC3339), CreatedBy: e.CreatedBy()},
	}
	if v := e.ShortName(); v != nil {
		p.CustomerShortName = *v
	}
	if v := e.TaxNo(); v != nil {
		p.CustomerTaxNo = *v
	}
	if v := e.ParentCode(); v != nil {
		p.CustomerParentCode = *v
	}
	if v := e.SourceCreatedAt(); v != nil {
		p.SourceCreatedAt = v.Format(time.RFC3339)
	}
	if v := e.SourceUpdatedAt(); v != nil {
		p.SourceUpdatedAt = v.Format(time.RFC3339)
	}
	if v := e.SyncedAt(); v != nil {
		p.SyncedAt = v.Format(time.RFC3339)
	}
	if v := e.UpdatedAt(); v != nil {
		p.Audit.UpdatedAt = v.Format(time.RFC3339)
	}
	if v := e.UpdatedBy(); v != nil {
		p.Audit.UpdatedBy = *v
	}
	return p
}
