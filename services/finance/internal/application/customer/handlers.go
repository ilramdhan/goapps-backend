// Package customer provides application layer handlers for the finance customer master (Q004).
package customer

import (
	"context"
	"errors"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/customer"
	"github.com/mutugading/goapps-backend/services/finance/pkg/safeconv"
)

// --- create ---

// CreateCommand is the create customer command (manual/hand-authored customer).
type CreateCommand struct {
	Code       string
	Name       string
	ShortName  *string
	TaxNo      *string
	ParentCode *string
	CreatedBy  string
}

// CreateHandler handles the CreateCustomer command.
type CreateHandler struct{ repo customer.Repository }

// NewCreateHandler creates a new CreateHandler.
func NewCreateHandler(repo customer.Repository) *CreateHandler { return &CreateHandler{repo: repo} }

// Handle executes the create customer command.
func (h *CreateHandler) Handle(ctx context.Context, cmd CreateCommand) (*customer.Customer, error) {
	existing, err := h.repo.GetByCode(ctx, cmd.Code)
	if err != nil && !errors.Is(err, customer.ErrNotFound) {
		return nil, err
	}
	if existing != nil {
		return nil, customer.ErrAlreadyExists
	}
	entity, err := customer.New(customer.NewParams{
		Code: cmd.Code, Name: cmd.Name, ShortName: cmd.ShortName, TaxNo: cmd.TaxNo,
		ParentCode: cmd.ParentCode, CreatedBy: cmd.CreatedBy,
	})
	if err != nil {
		return nil, err
	}
	if err := h.repo.Create(ctx, entity); err != nil {
		return nil, err
	}
	return entity, nil
}

// --- get ---

// GetHandler handles fetching a single customer.
type GetHandler struct{ repo customer.Repository }

// NewGetHandler creates a new GetHandler.
func NewGetHandler(repo customer.Repository) *GetHandler { return &GetHandler{repo: repo} }

// HandleByID fetches a customer by its ID.
func (h *GetHandler) HandleByID(ctx context.Context, id int64) (*customer.Customer, error) {
	return h.repo.GetByID(ctx, id)
}

// HandleByCode fetches a customer by its code.
func (h *GetHandler) HandleByCode(ctx context.Context, code string) (*customer.Customer, error) {
	return h.repo.GetByCode(ctx, code)
}

// --- list ---

// ListQuery represents the list customers query.
type ListQuery struct {
	Page         int
	PageSize     int
	Search       string
	IsActive     *bool
	SourceFilter string
	SortBy       string
	SortOrder    string
}

// ListResult represents the list customers result.
type ListResult struct {
	Customers   []*customer.Customer
	TotalItems  int64
	TotalPages  int32
	CurrentPage int32
	PageSize    int32
}

// ListHandler handles the ListCustomers query.
type ListHandler struct{ repo customer.Repository }

// NewListHandler creates a new ListHandler.
func NewListHandler(repo customer.Repository) *ListHandler { return &ListHandler{repo: repo} }

// Handle executes the list customers query.
func (h *ListHandler) Handle(ctx context.Context, q ListQuery) (*ListResult, error) {
	filter := customer.ListFilter{
		Search: q.Search, IsActive: q.IsActive, SourceFilter: q.SourceFilter,
		Page: q.Page, PageSize: q.PageSize, SortBy: q.SortBy, SortOrder: q.SortOrder,
	}
	filter.Validate()

	items, total, err := h.repo.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	var totalPages int32
	if total > 0 {
		totalPages = safeconv.Int64ToInt32((total + int64(filter.PageSize) - 1) / int64(filter.PageSize))
	}
	return &ListResult{
		Customers: items, TotalItems: total, TotalPages: totalPages,
		CurrentPage: safeconv.IntToInt32(filter.Page), PageSize: safeconv.IntToInt32(filter.PageSize),
	}, nil
}

// --- update ---

// UpdateCommand is the update customer command. IsActive=false is the manual
// deactivate path; there is no delete (deactivate, never hard-delete a master row).
type UpdateCommand struct {
	ID         int64
	Name       *string
	ShortName  *string
	TaxNo      *string
	ParentCode *string
	IsActive   *bool
	UpdatedBy  string
}

// UpdateHandler handles the UpdateCustomer command.
type UpdateHandler struct{ repo customer.Repository }

// NewUpdateHandler creates a new UpdateHandler.
func NewUpdateHandler(repo customer.Repository) *UpdateHandler { return &UpdateHandler{repo: repo} }

// Handle executes the update customer command.
func (h *UpdateHandler) Handle(ctx context.Context, cmd UpdateCommand) (*customer.Customer, error) {
	entity, err := h.repo.GetByID(ctx, cmd.ID)
	if err != nil {
		return nil, err
	}
	if err := entity.Update(customer.UpdateParams{
		Name: cmd.Name, ShortName: cmd.ShortName, TaxNo: cmd.TaxNo, ParentCode: cmd.ParentCode,
		IsActive: cmd.IsActive, UpdatedBy: cmd.UpdatedBy,
	}); err != nil {
		return nil, err
	}
	if err := h.repo.Update(ctx, entity); err != nil {
		return nil, err
	}
	return entity, nil
}
