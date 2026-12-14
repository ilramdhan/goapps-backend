package customer

import (
	"context"
	"time"
)

// Repository defines persistence operations for the customer master.
type Repository interface {
	Create(ctx context.Context, entity *Customer) error
	GetByID(ctx context.Context, id int64) (*Customer, error)
	// GetByCode retrieves a customer by its (case-insensitive) code. Used by TQM
	// sample requests to snapshot customer_name.
	GetByCode(ctx context.Context, code string) (*Customer, error)
	List(ctx context.Context, filter ListFilter) ([]*Customer, int64, error)
	Update(ctx context.Context, entity *Customer) error
	// UpsertSourced writes one Oracle-sourced row keyed on code. MANUAL rows are
	// never overwritten (OutcomeSkipped); an ORACLE row identical to the source is
	// also OutcomeSkipped, which makes a repeat sync report 0 inserted / 0 updated.
	UpsertSourced(ctx context.Context, src Sourced) (UpsertOutcome, error)
}

// UpsertOutcome reports what a sync upsert did to one row.
type UpsertOutcome int

// Upsert outcomes reported by UpsertSourced.
const (
	// OutcomeSkipped means the row was left untouched (empty code, MANUAL, or unchanged).
	OutcomeSkipped UpsertOutcome = iota
	// OutcomeInserted means a new row was created.
	OutcomeInserted
	// OutcomeUpdated means an existing row was refreshed from the source.
	OutcomeUpdated
)

// Sourced is one customer row as read from Oracle MGTDAT.OM_CUSTOMER.
type Sourced struct {
	Code            string
	Name            string
	ShortName       *string
	TaxNo           *string
	ParentCode      *string
	IsActive        bool
	SourceCreatedAt *time.Time
	SourceUpdatedAt *time.Time
}

// Source reads customer rows from the Oracle ERP; nil when Oracle is unconfigured.
type Source interface {
	ListCustomers(ctx context.Context) ([]Sourced, error)
}

// ListFilter contains filtering and pagination options for listing customers.
type ListFilter struct {
	Search       string
	IsActive     *bool
	SourceFilter string // ORACLE / MANUAL; empty = both
	Page         int
	PageSize     int
	SortBy       string
	SortOrder    string
}

// Validate normalizes pagination and sort defaults.
func (f *ListFilter) Validate() {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 {
		f.PageSize = 10
	}
	if f.PageSize > 100 {
		f.PageSize = 100
	}
	if f.SortBy == "" {
		f.SortBy = "code"
	}
	if f.SortOrder == "" {
		f.SortOrder = "asc"
	}
}

// Offset returns the SQL offset for pagination.
func (f *ListFilter) Offset() int { return (f.Page - 1) * f.PageSize }
