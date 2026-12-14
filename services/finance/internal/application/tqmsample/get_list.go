package tqmsample

import (
	"context"
	"time"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

var timeNow = time.Now

// QueryHandler serves reads. Every caller with request.view sees every
// request (Decision 2): no row-level filter.
type QueryHandler struct{ repo tqm.Repository }

// NewQueryHandler creates a QueryHandler.
func NewQueryHandler(repo tqm.Repository) *QueryHandler { return &QueryHandler{repo: repo} }

// Get returns one request with its detail.
func (h *QueryHandler) Get(ctx context.Context, id int64) (*tqm.Request, error) {
	return h.repo.GetByID(ctx, id)
}

// List returns a page of request headers; the filter is normalized here too.
func (h *QueryHandler) List(ctx context.Context, f tqm.ListFilter) ([]*tqm.Request, int64, error) {
	f.Normalize()
	return h.repo.List(ctx, f)
}
