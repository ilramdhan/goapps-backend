package tqmsample

import "context"

// ListFilter is the request list input. Zero values mean "no filter".
type ListFilter struct {
	Page         int
	PageSize     int
	Search       string
	Type         Type
	Status       Status
	CustomerCode string
	DateFrom     string // YYYY-MM-DD inclusive
	DateTo       string // YYYY-MM-DD inclusive
	SortBy       string
	SortOrder    string
}

// Normalize clamps page to >= 1 and page size to 1..100 (default 20).
func (f *ListFilter) Normalize() {
	if f.Page < 1 {
		f.Page = 1
	}
	switch {
	case f.PageSize < 1:
		f.PageSize = 20
	case f.PageSize > 100:
		f.PageSize = 100
	}
}

// Repository persists requests. Reads outside InTx never lock.
type Repository interface {
	// InTx runs fn in one transaction; an fn error rolls everything back.
	InTx(ctx context.Context, fn func(tx TxRepository) error) error
	// GetByID returns the request with its detail, or ErrNotFound.
	GetByID(ctx context.Context, id int64) (*Request, error)
	// List returns a page of request headers (detail not loaded) and the total.
	List(ctx context.Context, f ListFilter) ([]*Request, int64, error)
	// ListHistory returns the history of a request, oldest first.
	ListHistory(ctx context.Context, requestID int64) ([]HistoryEntry, error)
	// ShadeExists reports whether cost_erp_shade has this id.
	ShadeExists(ctx context.Context, id int64) (bool, error)
}

// TxRepository is the repository bound to one transaction.
type TxRepository interface {
	// GetForUpdate loads the request with its detail and locks its row (SELECT ... FOR UPDATE).
	GetForUpdate(ctx context.Context, id int64) (*Request, error)
	// NextNo bumps and returns the counter for (kind, year) (TQ-03, rolls back with the tx).
	NextNo(ctx context.Context, kind string, year int) (int, error)
	// Save inserts (ID == 0, ID is set) or updates the request and replaces its detail.
	Save(ctx context.Context, r *Request) error
	// AddHistory appends a history row.
	AddHistory(ctx context.Context, h HistoryEntry) error
}
