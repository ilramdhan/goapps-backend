package costproductmaster

import (
	"context"

	domain "github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
)

// DeleteCommand identifies the product to delete permanently.
type DeleteCommand struct{ ProductSysID int64 }

// DeleteHandler permanently deletes a product that nothing else refers to.
type DeleteHandler struct{ repo domain.Repository }

// NewDeleteHandler constructs a DeleteHandler.
func NewDeleteHandler(r domain.Repository) *DeleteHandler { return &DeleteHandler{repo: r} }

// Handle deletes the product and returns it as it was before, so the caller can audit it.
func (h *DeleteHandler) Handle(ctx context.Context, cmd DeleteCommand) (*domain.CostProductMaster, error) {
	p, err := h.repo.GetBySysID(ctx, cmd.ProductSysID)
	if err != nil {
		return nil, err
	}
	if err := h.repo.Delete(ctx, cmd.ProductSysID); err != nil {
		return nil, err
	}
	return p, nil
}
