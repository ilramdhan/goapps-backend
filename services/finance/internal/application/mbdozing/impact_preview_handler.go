package mbdozing

import (
	"context"

	"github.com/google/uuid"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbdozing"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

// DefaultImpactLimit is the row cap applied when the caller sends limit = 0.
const DefaultImpactLimit = 20

// ImpactCommand identifies the MB spin whose downstream impact is previewed.
type ImpactCommand struct {
	// MBSID is the MB spin UUID.
	MBSID uuid.UUID
	// Limit caps the returned rows. 0 means DefaultImpactLimit.
	Limit int
}

// ImpactResult is the outcome of the preview use case.
type ImpactResult struct {
	// Rows are the affected products, already capped by the limit.
	Rows []mbdozing.ImpactRow
	// Totals are the un-truncated counts.
	Totals mbdozing.Totals
	// Truncated reports that Totals.TotalAffected exceeds len(Rows).
	Truncated bool
	// Note reports a data anomaly that made the preview inconclusive; empty
	// when the preview is complete.
	Note string
}

// ImpactPreviewHandler resolves an MB spin and reads its downstream products.
//
// READ-ONLY (user decision K-18): it issues SELECTs only.
type ImpactPreviewHandler struct {
	spinRepo   mbspin.Repository
	impactRepo mbdozing.ImpactRepository
}

// NewImpactPreviewHandler constructs an ImpactPreviewHandler.
func NewImpactPreviewHandler(spinRepo mbspin.Repository, impactRepo mbdozing.ImpactRepository) *ImpactPreviewHandler {
	return &ImpactPreviewHandler{spinRepo: spinRepo, impactRepo: impactRepo}
}

// Handle checks the spin exists and previews the products that reference it.
func (h *ImpactPreviewHandler) Handle(ctx context.Context, cmd ImpactCommand) (*ImpactResult, error) {
	limit := cmd.Limit
	if limit <= 0 {
		limit = DefaultImpactLimit
	}

	if _, err := h.spinRepo.GetByID(ctx, cmd.MBSID); err != nil {
		return nil, err
	}

	rows, totals, err := h.impactRepo.ImpactBySpinID(ctx, cmd.MBSID, limit)
	if err != nil {
		return nil, err
	}

	return &ImpactResult{
		Rows:      rows,
		Totals:    totals,
		Truncated: totals.TotalAffected > len(rows),
	}, nil
}
