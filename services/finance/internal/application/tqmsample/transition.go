package tqmsample

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costauditlog"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// AuditEntityType is the cost_audit_log entity type of a request.
const AuditEntityType = "TQM_SAMPLE_REQUEST"

// wib is Asia/Jakarta (UTC+7, no DST). A fixed zone avoids depending on tzdata in the image.
var wib = time.FixedZone("WIB", 7*60*60)

// AuditEmitter appends audit rows (costauditlog application Emitter).
type AuditEmitter interface {
	Emit(ctx context.Context, in costauditlog.NewInput) error
}

// Notifier is told about a committed transition (Q013 sets it; nil = none).
type Notifier interface {
	Notify(ctx context.Context, req *tqm.Request, a tqm.Action, actor tqm.Actor)
}

// TransitionCommand asks for one state-machine action.
type TransitionCommand struct {
	RequestID int64
	Action    tqm.Action
	Actor     tqm.Actor
	Note      string
	// ExpectedStatus, when set, must equal the locked row's status (optimistic
	// precondition: a lost race fails instead of acting on a changed request).
	ExpectedStatus tqm.Status
}

// TransitionHandler runs a transition in one tx: lock, check, number on first
// submit, snapshot on revise, save, history. Audit and Notifier run after commit.
type TransitionHandler struct {
	repo     tqm.Repository
	v        *Validator
	audit    AuditEmitter
	Notifier Notifier
	Clock    func() time.Time
}

// NewTransitionHandler creates a TransitionHandler; audit may be nil. v
// re-validates a DRAFT on submit.
func NewTransitionHandler(repo tqm.Repository, v *Validator, audit AuditEmitter) *TransitionHandler {
	return &TransitionHandler{repo: repo, v: v, audit: audit, Clock: time.Now}
}

// Handle applies the command and returns the saved request.
func (h *TransitionHandler) Handle(ctx context.Context, cmd TransitionCommand) (*tqm.Request, error) {
	cmd.Note = strings.TrimSpace(cmd.Note)
	if tqm.RequiresReason(cmd.Action) && cmd.Note == "" {
		return nil, fmt.Errorf("%w: %s", tqm.ErrReasonRequired, cmd.Action)
	}
	var (
		req  *tqm.Request
		from tqm.Status
	)
	err := h.repo.InTx(ctx, func(tx tqm.TxRepository) error {
		var err error
		if req, err = tx.GetForUpdate(ctx, cmd.RequestID); err != nil {
			return err
		}
		from = req.Status
		return h.apply(ctx, tx, req, cmd)
	})
	if err != nil {
		return nil, err
	}
	emitAudit(ctx, h.audit, req.ID, costauditlog.OpStatusChange, cmd.Actor,
		map[string]any{"status": from}, map[string]any{"status": req.Status, "action": cmd.Action, "request_no": req.RequestNo})
	if h.Notifier != nil {
		h.Notifier.Notify(ctx, req, cmd.Action, cmd.Actor)
	}
	return req, nil
}

func (h *TransitionHandler) apply(ctx context.Context, tx tqm.TxRepository, req *tqm.Request, cmd TransitionCommand) error {
	from, rev := req.Status, req.Revision
	if cmd.ExpectedStatus != "" && from != cmd.ExpectedStatus {
		return fmt.Errorf("%w: status is %s, expected %s", tqm.ErrInvalidTransition, from, cmd.ExpectedStatus)
	}
	to, err := tqm.Transition(cmd.Action, subject(req), cmd.Actor)
	if err != nil {
		return err
	}
	if cmd.Action == tqm.ActionCancel {
		if err := cancelOpenTrial(ctx, tx, req.ID); err != nil {
			return err
		}
	}
	if cmd.Action == tqm.ActionSubmit {
		// Masters may have changed since the draft was saved (inactive customer,
		// lookup or currency): re-check before a number is consumed.
		if err := h.v.Customer(ctx, req); err != nil {
			return err
		}
		if err := h.v.Detail(ctx, req); err != nil {
			return err
		}
	}
	var snapshot []byte
	if cmd.Action == tqm.ActionRevise {
		if snapshot, err = req.SnapshotJSON(); err != nil {
			return fmt.Errorf("snapshot request: %w", err)
		}
	}
	now := h.Clock()
	if cmd.Action == tqm.ActionSubmit && req.RequestNo == "" {
		year := now.In(wib).Year()
		n, err := tx.NextNo(ctx, tqm.DocKind(req.Type), year)
		if err != nil {
			return err
		}
		req.RequestNo = tqm.FormatRequestNo(req.Type, n, year)
	}
	req.Apply(cmd.Action, to, cmd.Actor, now)
	if err := tx.Save(ctx, req); err != nil {
		return err
	}
	return tx.AddHistory(ctx, tqm.HistoryEntry{RequestID: req.ID, Action: cmd.Action, FromStatus: from, ToStatus: to,
		Revision: rev, ActorUserID: cmd.Actor.UserID, ActorName: cmd.Actor.Name, Note: cmd.Note, Snapshot: snapshot})
}

// subject is the request as the state machine sees it (no lab trial scope).
func subject(r *tqm.Request) tqm.Subject {
	return tqm.Subject{Type: r.Type, Status: r.Status, OwnerUserID: r.RequesterUserID}
}

// cancelOpenTrial cancels the request's open lab trial, if any (Decision 6).
// The request row is already locked, so the trial is locked second.
func cancelOpenTrial(ctx context.Context, tx tqm.TxRepository, requestID int64) error {
	t, err := tx.OpenTrial(ctx, requestID)
	if err != nil || t == nil {
		return err
	}
	if err := t.Cancel(); err != nil {
		return err
	}
	return tx.SaveTrial(ctx, t)
}

// emitAudit writes a best-effort audit row; a failure is logged, never returned
// (the business change is already committed).
func emitAudit(ctx context.Context, e AuditEmitter, id int64, op string, actor tqm.Actor, before, after any) {
	if e == nil {
		return
	}
	in := costauditlog.NewInput{EntityType: AuditEntityType, EntityID: id, Operation: op, UserID: actor.UserID,
		BeforeData: jsonOrEmpty(before), AfterData: jsonOrEmpty(after)}
	if err := e.Emit(ctx, in); err != nil {
		log.Warn().Err(err).Str("request_id", strconv.FormatInt(id, 10)).Str("op", op).Msg("tqm sample request audit emit failed")
	}
}
