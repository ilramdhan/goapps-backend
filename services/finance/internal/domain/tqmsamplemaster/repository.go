package tqmsamplemaster

import "context"

// UpsertOutcome reports what an upsert did to one row (same semantics as customer.UpsertOutcome).
type UpsertOutcome int

// Upsert outcomes.
const (
	// OutcomeSkipped means the row was left untouched (unchanged).
	OutcomeSkipped UpsertOutcome = iota
	// OutcomeInserted means a new row was created.
	OutcomeInserted
	// OutcomeUpdated means an existing row was changed.
	OutcomeUpdated
)

// ListFilter is shared pagination/search/sort input.
type ListFilter struct {
	Search    string
	IsActive  *bool
	Category  string // lookups only
	BaseColor int64  // colors only; 0 = all
	Page      int
	PageSize  int // 0 with Page 0 = no paging (export)
	SortBy    string
	SortOrder string
}

// Offset returns the SQL offset.
func (f ListFilter) Offset() int { return (f.Page - 1) * f.PageSize }

// Normalize applies paging defaults (use for API lists, not exports).
func (f *ListFilter) Normalize() {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 {
		f.PageSize = 10
	}
	if f.PageSize > 100 {
		f.PageSize = 100
	}
}

// LookupRepository persists lookups.
type LookupRepository interface {
	Create(ctx context.Context, l *Lookup) error
	GetByID(ctx context.Context, id int64) (*Lookup, error)
	// GetActive returns the active lookup or ErrLookupNotFound (missing or inactive). Used by Q012.
	GetActive(ctx context.Context, c Category, code string) (*Lookup, error)
	// GetByCode returns the lookup regardless of its active flag.
	GetByCode(ctx context.Context, c Category, code string) (*Lookup, error)
	List(ctx context.Context, f ListFilter) ([]*Lookup, int64, error)
	Update(ctx context.Context, l *Lookup) error
	// UpsertByCode keys on (category, code); sets name, sort_order, is_active and decimal_places (Q011).
	UpsertByCode(ctx context.Context, l Lookup) (UpsertOutcome, error)
}

// BaseColorRepository persists base colors.
type BaseColorRepository interface {
	Create(ctx context.Context, b *BaseColor) error
	GetByID(ctx context.Context, id int64) (*BaseColor, error)
	GetByCode(ctx context.Context, code string) (*BaseColor, error)
	List(ctx context.Context, f ListFilter) ([]*BaseColor, int64, error)
	Update(ctx context.Context, b *BaseColor) error
	UpsertByCode(ctx context.Context, b BaseColor) (UpsertOutcome, error)
}

// ColorRepository persists the color master.
type ColorRepository interface {
	// CreateNext issues the next code for the base color in one tx (atomic last_seq bump).
	CreateNext(ctx context.Context, baseColorID int64, name, actor string) (*Color, error)
	GetByID(ctx context.Context, id int64) (*Color, error)
	List(ctx context.Context, f ListFilter) ([]*Color, int64, error)
	Update(ctx context.Context, c *Color) error
	// UpsertLegacy keeps a legacy code verbatim and bumps last_seq to the code's sequence when it matches <base>\d{3} (Q011).
	UpsertLegacy(ctx context.Context, baseColorID int64, code, name string, active bool) (UpsertOutcome, error)
	// InTx runs fn inside one tx with a repository bound to it; an fn error rolls everything back.
	InTx(ctx context.Context, fn func(ColorRepository) error) error
	// GetByCode returns the color with this exact code.
	GetByCode(ctx context.Context, code string) (*Color, error)
	// InSavepoint runs fn inside a SAVEPOINT of the current InTx transaction: an fn error
	// rolls back only fn's writes and leaves the tx usable. Outside InTx it just runs fn.
	InSavepoint(ctx context.Context, fn func() error) error
}

// SupplierRepository persists suppliers.
type SupplierRepository interface {
	Create(ctx context.Context, s *Supplier) error
	GetByID(ctx context.Context, id int64) (*Supplier, error)
	GetByCode(ctx context.Context, code string) (*Supplier, error)
	List(ctx context.Context, f ListFilter) ([]*Supplier, int64, error)
	Update(ctx context.Context, s *Supplier) error
	UpsertByCode(ctx context.Context, s Supplier) (UpsertOutcome, error)
}
