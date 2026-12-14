package tqmsample

import (
	"context"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// History returns the status history of an existing request, oldest first.
func (h *QueryHandler) History(ctx context.Context, requestID int64) ([]tqm.HistoryEntry, error) {
	if _, err := h.repo.GetByID(ctx, requestID); err != nil {
		return nil, err
	}
	return h.repo.ListHistory(ctx, requestID)
}
