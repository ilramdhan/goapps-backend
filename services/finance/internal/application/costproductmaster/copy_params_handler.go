package costproductmaster

import (
	"context"

	domain "github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
)

// CopyParamsCommand copies params from SourceProductSysID onto the existing product ProductSysID.
type CopyParamsCommand struct {
	ProductSysID       int64
	SourceProductSysID int64
	ActorUserID        string
}

// CopyParamsHandler copies applicable params and values between two existing products.
type CopyParamsHandler struct{ repo domain.Repository }

// NewCopyParamsHandler constructs a CopyParamsHandler.
func NewCopyParamsHandler(r domain.Repository) *CopyParamsHandler { return &CopyParamsHandler{repo: r} }

// Handle validates the pair and delegates to the repository's transactional copy.
func (h *CopyParamsHandler) Handle(ctx context.Context, cmd CopyParamsCommand) (domain.CopyParamsOutput, error) {
	if cmd.ProductSysID <= 0 || cmd.SourceProductSysID <= 0 {
		return domain.CopyParamsOutput{}, domain.ErrNotFound
	}
	if cmd.ProductSysID == cmd.SourceProductSysID {
		return domain.CopyParamsOutput{}, domain.ErrCopyParamsSameProduct
	}
	return h.repo.CopyParams(ctx, domain.CopyParamsInput(cmd))
}
