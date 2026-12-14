package tqmsample

import (
	"context"
	"encoding/json"
	"time"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costauditlog"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// CreateCommand creates a DRAFT. Type follows the detail that is set.
type CreateCommand struct {
	CustomerCode    string
	CustomerName    string
	ParentID        int64
	SourceRequestID int64
	Color           *tqm.ColorDetail
	Advice          *tqm.AdviceDetail
	Actor           tqm.Actor
}

// CreateHandler creates requests.
type CreateHandler struct {
	repo  tqm.Repository
	v     *Validator
	audit AuditEmitter
}

// NewCreateHandler creates a CreateHandler; audit may be nil.
func NewCreateHandler(repo tqm.Repository, v *Validator, audit AuditEmitter) *CreateHandler {
	return &CreateHandler{repo: repo, v: v, audit: audit}
}

// Handle validates and inserts the DRAFT with a CREATE history row.
func (h *CreateHandler) Handle(ctx context.Context, cmd CreateCommand) (*tqm.Request, error) {
	if !tqm.CanDuplicate(cmd.Actor) { // same right as create: REQUESTER or OFFICER
		return nil, tqm.ErrForbidden
	}
	now := time.Now()
	r := &tqm.Request{Type: tqm.TypeColor, Status: tqm.StatusDraft, CustomerCode: cmd.CustomerCode,
		CustomerName: cmd.CustomerName, ParentID: cmd.ParentID, SourceRequestID: cmd.SourceRequestID,
		RequesterUserID: cmd.Actor.UserID, RequesterName: cmd.Actor.Name, CreatedAt: now, CreatedBy: cmd.Actor.Name,
		Color: cmd.Color, Advice: cmd.Advice}
	if cmd.Advice != nil {
		r.Type = tqm.TypeSample
	}
	if err := h.validate(ctx, r); err != nil {
		return nil, err
	}
	if err := insertWithHistory(ctx, h.repo, r, tqm.ActionCreate, cmd.Actor, ""); err != nil {
		return nil, err
	}
	emitAudit(ctx, h.audit, r.ID, costauditlog.OpInsert, cmd.Actor, nil, r)
	return r, nil
}

func (h *CreateHandler) validate(ctx context.Context, r *tqm.Request) error {
	if err := h.v.Customer(ctx, r); err != nil {
		return err
	}
	if err := h.v.Links(ctx, r); err != nil {
		return err
	}
	return h.v.Detail(ctx, r)
}

func insertWithHistory(ctx context.Context, repo tqm.Repository, r *tqm.Request, a tqm.Action, actor tqm.Actor, note string) error {
	return repo.InTx(ctx, func(tx tqm.TxRepository) error {
		if err := tx.Save(ctx, r); err != nil {
			return err
		}
		return tx.AddHistory(ctx, tqm.HistoryEntry{RequestID: r.ID, Action: a, ToStatus: r.Status, Revision: r.Revision,
			ActorUserID: actor.UserID, ActorName: actor.Name, Note: note})
	})
}

func jsonOrEmpty(v any) string {
	if v == nil {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}
