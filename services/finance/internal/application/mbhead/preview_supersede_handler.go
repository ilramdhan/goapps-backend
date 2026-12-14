package mbhead

import (
	"context"

	"github.com/google/uuid"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbhead"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

// errSupersedeReaderMissing is returned when the handler was built without a reader.

// PreviewSupersedeQuery asks which live spins a Validate of MbhID would supersede.
type PreviewSupersedeQuery struct {
	MbhID uuid.UUID
}

// PreviewSupersedeHandler backs PreviewMBHeadSupersede (read-only, design §2.3).
type PreviewSupersedeHandler struct {
	repo mbhead.Repository
}

// NewPreviewSupersedeHandler creates a PreviewSupersedeHandler.
func NewPreviewSupersedeHandler(repo mbhead.Repository, _ mbspin.SupersedeReader) *PreviewSupersedeHandler {
	return &PreviewSupersedeHandler{repo: repo}
}

// Handle returns an empty preview: Validate never supersedes since 2026-12-14 (recipe no
// longer drives spin FG; supersede happens via Replace-with). The head is still loaded so a
// missing id stays mbhead.ErrNotFound.
func (h *PreviewSupersedeHandler) Handle(ctx context.Context, q PreviewSupersedeQuery) (*mbspin.SupersedePreview, error) {
	if _, err := h.repo.GetByID(ctx, q.MbhID); err != nil {
		return nil, err
	}
	return &mbspin.SupersedePreview{}, nil
}
