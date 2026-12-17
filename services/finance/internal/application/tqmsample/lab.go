package tqmsample

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costauditlog"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	master "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
)

// SupplierReader reads the TQM sample supplier master.
type SupplierReader interface {
	GetByID(ctx context.Context, id int64) (*master.Supplier, error)
}

// SendToLabCommand sends a COLOR request to a supplier and opens a trial.
type SendToLabCommand struct {
	RequestID       int64
	SupplierID      int64
	RefName         string
	RefCode         string
	MatchingProduct string
	PoyKg           decimal.NullDecimal
	QtyBobbin       int32
	// ExpectedStatus, when set, must equal the locked request's status.
	ExpectedStatus tqm.Status
	Actor          tqm.Actor
}

// LabHandler runs the lab trial use cases. Every write is one tx that locks the
// request row, then the trial row (the order cancel uses too), so a complete
// and a cancel on the same request serialize and exactly one wins.
type LabHandler struct {
	repo      tqm.Repository
	suppliers SupplierReader
	audit     AuditEmitter
	Notifier  Notifier
	Clock     func() time.Time
}

// NewLabHandler creates a LabHandler; audit may be nil.
func NewLabHandler(repo tqm.Repository, suppliers SupplierReader, audit AuditEmitter) *LabHandler {
	return &LabHandler{repo: repo, suppliers: suppliers, audit: audit, Clock: time.Now}
}

// Send opens a SENT trial with a TQM_SUPP number and moves the request to LAB_TRIAL.
func (h *LabHandler) Send(ctx context.Context, cmd SendToLabCommand) (*tqm.LabTrial, error) {
	sup, err := h.activeSupplier(ctx, cmd.SupplierID)
	if err != nil {
		return nil, err
	}
	var (
		req  *tqm.Request
		t    *tqm.LabTrial
		from tqm.Status
	)
	err = h.repo.InTx(ctx, func(tx tqm.TxRepository) error {
		var err error
		if req, err = tx.GetForUpdate(ctx, cmd.RequestID); err != nil {
			return err
		}
		from = req.Status
		if cmd.ExpectedStatus != "" && from != cmd.ExpectedStatus {
			return fmt.Errorf("%w: status is %s, expected %s", tqm.ErrInvalidTransition, from, cmd.ExpectedStatus)
		}
		to, err := tqm.Transition(tqm.ActionSendToLab, subject(req), cmd.Actor)
		if err != nil {
			return err
		}
		now := h.Clock()
		t = &tqm.LabTrial{RequestID: req.ID, RequestNo: req.RequestNo, Status: tqm.TrialSent, SupplierID: sup.ID,
			SupplierCode: sup.Code, SupplierName: sup.Name, SupplierInternal: sup.IsInternal, SupplierActive: sup.IsActive, RefName: cmd.RefName,
			RefCode: cmd.RefCode, MatchingProduct: cmd.MatchingProduct, PoyKg: cmd.PoyKg, QtyBobbin: cmd.QtyBobbin,
			SentAt: now, SentBy: cmd.Actor.UserID, Variants: []tqm.LabVariant{}}
		if t.TrialNo, err = nextTqmNo(ctx, tx, tqm.DocKindSupp, now); err != nil {
			return err
		}
		if err := tx.SaveTrial(ctx, t); err != nil {
			return err
		}
		return moveRequest(ctx, tx, req, tqm.ActionSendToLab, to, cmd.Actor, now, t.TrialNo)
	})
	if err != nil {
		return nil, err
	}
	h.statusAudit(ctx, req, from, tqm.ActionSendToLab, cmd.Actor, t)
	return t, nil
}

// Accept moves a SENT trial to ACCEPTED.
func (h *LabHandler) Accept(ctx context.Context, trialID int64, actor tqm.Actor) (*tqm.LabTrial, error) {
	return h.trialOnly(ctx, trialID, tqm.ActionAcceptLab, actor, func(t *tqm.LabTrial, now time.Time) error {
		return t.Accept(actor, now)
	})
}

// SaveResults replaces the variants of an ACCEPTED trial.
func (h *LabHandler) SaveResults(ctx context.Context, trialID int64, vs []tqm.LabVariant, actor tqm.Actor) (*tqm.LabTrial, error) {
	return h.trialOnly(ctx, trialID, tqm.ActionSaveResults, actor, func(t *tqm.LabTrial, _ time.Time) error {
		return t.SaveResults(actor, vs)
	})
}

// Complete closes an ACCEPTED trial with a TQM_RECV number, moves the request
// to RESULT and notifies the requester (Decision 9).
func (h *LabHandler) Complete(ctx context.Context, trialID int64, note string, actor tqm.Actor) (*tqm.LabTrial, error) {
	var from tqm.Status
	req, t, err := h.onTrial(ctx, trialID, func(tx tqm.TxRepository, req *tqm.Request, t *tqm.LabTrial) error {
		now := h.Clock()
		if err := t.Complete(actor, now); err != nil {
			return err
		}
		from = req.Status
		s := subject(req)
		s.LabInternal = t.SupplierInternal
		to, err := tqm.Transition(tqm.ActionCompleteLab, s, actor)
		if err != nil {
			return err
		}
		if t.ReceiptNo, err = nextTqmNo(ctx, tx, tqm.DocKindRecv, now); err != nil {
			return err
		}
		t.Note = strings.TrimSpace(note)
		if err := tx.SaveTrial(ctx, t); err != nil {
			return err
		}
		return moveRequest(ctx, tx, req, tqm.ActionCompleteLab, to, actor, now, t.ReceiptNo)
	})
	if err != nil {
		return nil, err
	}
	h.statusAudit(ctx, req, from, tqm.ActionCompleteLab, actor, t)
	if h.Notifier != nil {
		h.Notifier.Notify(ctx, req, tqm.ActionCompleteLab, actor)
	}
	return t, nil
}

// List returns a page of trial headers; a LAB-only user sees internal-supplier trials only.
func (h *LabHandler) List(ctx context.Context, f tqm.LabFilter, actor tqm.Actor) ([]*tqm.LabTrial, int64, error) {
	f.Normalize()
	f.InternalOnly = labOnly(actor)
	return h.repo.ListTrials(ctx, f)
}

// ByRequest returns every trial of an existing request, oldest first, scoped like List.
func (h *LabHandler) ByRequest(ctx context.Context, requestID int64, actor tqm.Actor) ([]*tqm.LabTrial, error) {
	if _, err := h.repo.GetByID(ctx, requestID); err != nil {
		return nil, err
	}
	ts, err := h.repo.TrialsByRequest(ctx, requestID)
	if err != nil || !labOnly(actor) {
		return ts, err
	}
	return slices.DeleteFunc(ts, func(t *tqm.LabTrial) bool { return !t.SupplierInternal }), nil
}

// labOnly reports a user limited to internal-supplier trials (Decision 1). It
// is an allow-list: only OFFICER, REQUESTER or APPROVER (super admin via Has)
// see every trial; everyone else, LAB included, sees internal trials only.
func labOnly(a tqm.Actor) bool {
	return !a.Has(tqm.RoleOfficer) && !a.Has(tqm.RoleRequester) && !a.Has(tqm.RoleApprover)
}

// onTrial runs fn in one tx on the locked request and trial (request row first,
// see TxRepository.GetTrialForUpdate).
func (h *LabHandler) onTrial(ctx context.Context, trialID int64,
	fn func(tx tqm.TxRepository, req *tqm.Request, t *tqm.LabTrial) error) (*tqm.Request, *tqm.LabTrial, error) {
	var (
		req *tqm.Request
		t   *tqm.LabTrial
	)
	err := h.repo.InTx(ctx, func(tx tqm.TxRepository) error {
		var err error
		if t, err = tx.GetTrialForUpdate(ctx, trialID); err != nil {
			return err
		}
		if req, err = tx.GetForUpdate(ctx, t.RequestID); err != nil {
			return err
		}
		return fn(tx, req, t)
	})
	return req, t, err
}

// trialOnly applies a trial change that keeps the request status; the history
// row records it with from = to.
func (h *LabHandler) trialOnly(ctx context.Context, trialID int64, a tqm.Action, actor tqm.Actor,
	change func(*tqm.LabTrial, time.Time) error) (*tqm.LabTrial, error) {
	req, t, err := h.onTrial(ctx, trialID, func(tx tqm.TxRepository, req *tqm.Request, t *tqm.LabTrial) error {
		if err := change(t, h.Clock()); err != nil {
			return err
		}
		if err := tx.SaveTrial(ctx, t); err != nil {
			return err
		}
		return tx.AddHistory(ctx, tqm.HistoryEntry{RequestID: req.ID, Action: a, FromStatus: req.Status,
			ToStatus: req.Status, Revision: req.Revision, ActorUserID: actor.UserID, ActorName: actor.Name, Note: t.TrialNo})
	})
	if err != nil {
		return nil, err
	}
	emitAudit(ctx, h.audit, req.ID, costauditlog.OpUpdate, actor, nil,
		map[string]any{"action": a, "trial_no": t.TrialNo, "trial_status": t.Status, "variants": len(t.Variants)})
	return t, nil
}

func (h *LabHandler) statusAudit(ctx context.Context, req *tqm.Request, from tqm.Status, a tqm.Action, actor tqm.Actor, t *tqm.LabTrial) {
	emitAudit(ctx, h.audit, req.ID, costauditlog.OpStatusChange, actor, map[string]any{"status": from},
		map[string]any{"status": req.Status, "action": a, "request_no": req.RequestNo, "trial_no": t.TrialNo, "receipt_no": t.ReceiptNo})
}

func (h *LabHandler) activeSupplier(ctx context.Context, id int64) (*master.Supplier, error) {
	sup, err := h.suppliers.GetByID(ctx, id)
	if errors.Is(err, master.ErrSupplierNotFound) {
		return nil, fmt.Errorf("%w: supplier %d not found", tqm.ErrInvalidInput, id)
	}
	if err != nil {
		return nil, err
	}
	if !sup.IsActive {
		return nil, fmt.Errorf("%w: supplier %s is inactive", tqm.ErrInvalidInput, sup.Code)
	}
	return sup, nil
}

// moveRequest applies a lab transition to the locked request: save and history.
func moveRequest(ctx context.Context, tx tqm.TxRepository, req *tqm.Request, a tqm.Action, to tqm.Status,
	actor tqm.Actor, now time.Time, note string) error {
	from, rev := req.Status, req.Revision
	req.Apply(a, to, actor, now)
	if err := tx.Save(ctx, req); err != nil {
		return err
	}
	return tx.AddHistory(ctx, tqm.HistoryEntry{RequestID: req.ID, Action: a, FromStatus: from, ToStatus: to,
		Revision: rev, ActorUserID: actor.UserID, ActorName: actor.Name, Note: note})
}

// nextTqmNo issues a TQM/NNN/<month>/YYYY number of kind; month and year are WIB.
func nextTqmNo(ctx context.Context, tx tqm.TxRepository, kind string, now time.Time) (string, error) {
	w := now.In(wib)
	n, err := tx.NextNo(ctx, kind, w.Year())
	if err != nil {
		return "", err
	}
	return tqm.FormatTqmNo(n, int(w.Month()), w.Year()), nil
}
