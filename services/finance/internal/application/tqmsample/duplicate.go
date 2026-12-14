package tqmsample

import (
	"context"
	"strconv"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costauditlog"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// DuplicateHandler copies a request into a new DRAFT (F2.5). Not a transition:
// any source status is fine, the actor needs REQUESTER or OFFICER.
type DuplicateHandler struct {
	repo  tqm.Repository
	v     *Validator
	audit AuditEmitter
}

// NewDuplicateHandler creates a DuplicateHandler; audit may be nil.
func NewDuplicateHandler(repo tqm.Repository, v *Validator, audit AuditEmitter) *DuplicateHandler {
	return &DuplicateHandler{repo: repo, v: v, audit: audit}
}

// Handle creates the copy with a DUPLICATE history row noting the source id.
func (h *DuplicateHandler) Handle(ctx context.Context, id int64, actor tqm.Actor) (*tqm.Request, error) {
	if !tqm.CanDuplicate(actor) {
		return nil, tqm.ErrForbidden
	}
	src, err := h.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	d := src.Duplicate(actor, timeNow())
	// Re-validate the copy against today's masters (inactive customer/lookup/currency
	// -> ErrInvalidInput); Detail also recomputes total_invoice.
	if err := h.v.Customer(ctx, d); err != nil {
		return nil, err
	}
	if err := h.v.Detail(ctx, d); err != nil {
		return nil, err
	}
	if err := insertWithHistory(ctx, h.repo, d, tqm.ActionDuplicate, actor, "duplicated from request "+strconv.FormatInt(id, 10)); err != nil {
		return nil, err
	}
	emitAudit(ctx, h.audit, d.ID, costauditlog.OpInsert, actor, nil, d)
	return d, nil
}
