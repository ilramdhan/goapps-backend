package tqmsample

import (
	"context"
	"time"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costauditlog"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// UpdateCommand changes a DRAFT. Nil fields stay unchanged; a set detail
// replaces the whole detail and must match the request type.
type UpdateCommand struct {
	RequestID    int64
	CustomerCode *string
	CustomerName *string
	Color        *tqm.ColorDetail
	Advice       *tqm.AdviceDetail
	Actor        tqm.Actor
}

// UpdateHandler updates DRAFT requests.
type UpdateHandler struct {
	repo  tqm.Repository
	v     *Validator
	audit AuditEmitter
	Clock func() time.Time
}

// NewUpdateHandler creates an UpdateHandler; audit may be nil.
func NewUpdateHandler(repo tqm.Repository, v *Validator, audit AuditEmitter) *UpdateHandler {
	return &UpdateHandler{repo: repo, v: v, audit: audit, Clock: time.Now}
}

// Handle locks the row, checks the update right (transition table), validates
// and saves. No history row: update is not a status change.
func (h *UpdateHandler) Handle(ctx context.Context, cmd UpdateCommand) (*tqm.Request, error) {
	var req *tqm.Request
	err := h.repo.InTx(ctx, func(tx tqm.TxRepository) error {
		var err error
		if req, err = tx.GetForUpdate(ctx, cmd.RequestID); err != nil {
			return err
		}
		if _, err = tqm.Transition(tqm.ActionUpdate, req.Status, cmd.Actor, req.RequesterUserID); err != nil {
			return err
		}
		if err = h.applyFields(ctx, req, cmd); err != nil {
			return err
		}
		req.Apply(tqm.ActionUpdate, req.Status, cmd.Actor, h.Clock())
		return tx.Save(ctx, req)
	})
	if err != nil {
		return nil, err
	}
	emitAudit(ctx, h.audit, req.ID, costauditlog.OpUpdate, cmd.Actor, nil, req)
	return req, nil
}

func (h *UpdateHandler) applyFields(ctx context.Context, req *tqm.Request, cmd UpdateCommand) error {
	if cmd.CustomerCode != nil {
		req.CustomerCode = *cmd.CustomerCode
	}
	if cmd.CustomerName != nil {
		req.CustomerName = *cmd.CustomerName
	}
	if cmd.CustomerCode != nil || cmd.CustomerName != nil {
		if err := h.v.Customer(ctx, req); err != nil {
			return err
		}
	}
	if cmd.Color == nil && cmd.Advice == nil {
		return nil
	}
	if cmd.Color != nil {
		req.Color, req.Advice = cmd.Color, nil
	} else {
		req.Color, req.Advice = nil, cmd.Advice
	}
	return h.v.Detail(ctx, req)
}
