package tqmsample

import (
	"context"
	"encoding/json"
	"strconv"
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

// CreateFromColorHandler creates a SAMPLE DRAFT from an OK lab variant of a COLOR request (K1, F2.6).
// It is the only writer of source_variant_id; the normal create/update path rejects it.
type CreateFromColorHandler struct {
	repo  ColorSourceRepository
	v     *Validator
	audit AuditEmitter
}

// ColorSourceRepository is what CreateFromColorHandler needs: the request reads plus
// InShipmentTx, whose tx also reads the trials under the COLOR row lock.
type ColorSourceRepository interface {
	tqm.Repository
	InShipmentTx(ctx context.Context, fn func(tx tqm.ShipmentTx) error) error
}

// NewCreateFromColorHandler creates a CreateFromColorHandler; audit may be nil.
func NewCreateFromColorHandler(repo ColorSourceRepository, v *Validator, audit AuditEmitter) *CreateFromColorHandler {
	return &CreateFromColorHandler{repo: repo, v: v, audit: audit}
}

// Handle copies customer and product/shade into a new SAMPLE DRAFT. Two calls make two drafts.
// A missing variant is ErrLabNotFound; every other reject is ErrInvalidInput.
func (h *CreateFromColorHandler) Handle(ctx context.Context, colorRequestID, variantID int64, actor tqm.Actor) (*tqm.Request, error) {
	if !tqm.CanDuplicate(actor) {
		return nil, tqm.ErrForbidden
	}
	// Cheap fail-fast outside the tx: a variant never changes owner. Its result and trial status are re-read under the lock.
	_, ownerID, err := h.repo.VariantByID(ctx, variantID)
	if err != nil {
		return nil, err
	}
	if ownerID != colorRequestID {
		return nil, invalid("variant %d belongs to request %d, not %d", variantID, ownerID, colorRequestID)
	}
	var r *tqm.Request
	// One tx with the COLOR row locked: a concurrent cancel cannot slip in between the checks and the insert.
	err = h.repo.InShipmentTx(ctx, func(tx tqm.ShipmentTx) error {
		src, err := tx.GetForUpdate(ctx, colorRequestID)
		if err != nil {
			return err
		}
		variant, err := h.source(ctx, tx, src, variantID)
		if err != nil {
			return err
		}
		now := time.Now()
		r = &tqm.Request{Type: tqm.TypeSample, Status: tqm.StatusDraft, CustomerCode: src.CustomerCode, CustomerName: src.CustomerName,
			SourceRequestID: colorRequestID, SourceVariantID: variantID, RequesterUserID: actor.UserID, RequesterName: actor.Name,
			CreatedAt: now, CreatedBy: actor.Name,
			Advice: &tqm.AdviceDetail{Items: []tqm.AdviceItem{{ProductName: src.Color.Product,
				ShadeCode: variant.ShadeCode, ShadeName: variant.ShadeName}}}}
		// Links is skipped on purpose: it rejects source_variant_id, and the source was checked above.
		if err := h.v.Customer(ctx, r); err != nil {
			return err
		}
		if err := h.v.Detail(ctx, r); err != nil {
			return err
		}
		return insertInTx(ctx, tx, r, tqm.ActionCreate, actor, "from color request "+strconv.FormatInt(colorRequestID, 10))
	})
	if err != nil {
		return nil, err
	}
	emitAudit(ctx, h.audit, r.ID, costauditlog.OpInsert, actor, nil, r)
	return r, nil
}

// source checks the locked COLOR request and returns the variant, which must be OK in a DONE trial.
func (h *CreateFromColorHandler) source(ctx context.Context, tx tqm.ShipmentTx, src *tqm.Request, variantID int64) (*tqm.LabVariant, error) {
	if src.Type != tqm.TypeColor || src.Color == nil {
		return nil, invalid("request %d is %s, must be COLOR", src.ID, src.Type)
	}
	if src.Status == tqm.StatusCancelled {
		return nil, invalid("request %d is CANCELLED", src.ID)
	}
	trials, err := tx.TrialsByRequest(ctx, src.ID)
	if err != nil {
		return nil, err
	}
	for _, t := range trials {
		for i := range t.Variants {
			v := &t.Variants[i]
			if v.ID != variantID {
				continue
			}
			if t.Status != tqm.TrialDone {
				return nil, invalid("variant %d is from trial %s which is %s, not DONE", variantID, t.TrialNo, t.Status)
			}
			if v.Result != tqm.ResultOK {
				return nil, invalid("variant %d result is %q, must be OK", variantID, v.Result)
			}
			return v, nil
		}
	}
	return nil, invalid("variant %d not found in request %d", variantID, src.ID)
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
		return insertInTx(ctx, tx, r, a, actor, note)
	})
}

func insertInTx(ctx context.Context, tx tqm.TxRepository, r *tqm.Request, a tqm.Action, actor tqm.Actor, note string) error {
	if err := tx.Save(ctx, r); err != nil {
		return err
	}
	return tx.AddHistory(ctx, tqm.HistoryEntry{RequestID: r.ID, Action: a, ToStatus: r.Status, Revision: r.Revision,
		ActorUserID: actor.UserID, ActorName: actor.Name, Note: note})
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
