package tqmsample

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costauditlog"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	master "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
)

// CreateShipmentCommand prepares the shipment of a request (SHIP).
type CreateShipmentCommand struct {
	RequestID       int64
	Subject         string
	RecipientUserID string
	Notes           string
	VariantIDs      []int64 // COLOR: OK variants of the latest DONE trial
	AdviceItemIDs   []int64 // SAMPLE: advice items of the request
	// ExpectedStatus, when set, must equal the locked request's status.
	ExpectedStatus tqm.Status
	Actor          tqm.Actor
}

// UpdateShipmentCommand replaces subject, notes and items of a READY shipment.
type UpdateShipmentCommand struct {
	ShipmentID    int64
	Subject       string
	Notes         string
	VariantIDs    []int64
	AdviceItemIDs []int64
	Actor         tqm.Actor
}

// DespatchCommand despatches a READY shipment.
type DespatchCommand struct {
	ShipmentID int64
	tqm.DespatchInput
	Actor tqm.Actor
}

// ShipmentHandler runs the shipment use cases. Every write is one tx that locks
// the request row first (like the lab and cancel paths), then the shipment row.
type ShipmentHandler struct {
	repo     tqm.ShipmentRepository
	lookups  LookupReader
	audit    AuditEmitter
	Notifier Notifier
	// Users resolves the recipient name snapshot (nil = names stay empty).
	Users UserNameResolver
	Clock func() time.Time
}

// UserNameResolver resolves a user id to a display name; an unknown user is tqm.ErrUserNotFound.
type UserNameResolver interface {
	UserName(ctx context.Context, userID string) (string, error)
}

// recipientLookupTimeout bounds the IAM call that resolves the recipient name.
const recipientLookupTimeout = 3 * time.Second

// resolveRecipient returns the name snapshot of recipient id: "" for an empty id
// or no resolver, ErrInvalidInput for an unknown user. Any other IAM failure
// (outage, timeout) degrades: it is logged and the name stays empty, so the
// shipment is still created (the name is a display snapshot only).
// It runs before the tx opens so the request row lock is not held over a network call.
func (h *ShipmentHandler) resolveRecipient(ctx context.Context, id string) (string, error) {
	if id == "" || h.Users == nil {
		return "", nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, recipientLookupTimeout)
	defer cancel()
	name, err := h.Users.UserName(lookupCtx, id)
	if errors.Is(err, tqm.ErrUserNotFound) {
		return "", invalid("recipient_user_id: user %q not found", id)
	}
	if err != nil {
		log.Warn().Err(err).Str("recipient_user_id", id).
			Msg("tqm sample shipment: IAM recipient lookup failed; recipient name left empty")
		return "", nil
	}
	return name, nil
}

// NewShipmentHandler creates a ShipmentHandler; audit may be nil.
func NewShipmentHandler(repo tqm.ShipmentRepository, lookups LookupReader, audit AuditEmitter) *ShipmentHandler {
	return &ShipmentHandler{repo: repo, lookups: lookups, audit: audit, Clock: time.Now}
}

// Create makes the READY shipment, issues the TQM_MKT number for COLOR and
// moves the request to READY_TO_SEND. A second shipment is ErrShipmentExists.
func (h *ShipmentHandler) Create(ctx context.Context, cmd CreateShipmentCommand) (*tqm.Shipment, error) {
	// Outside the tx: lookups and the IAM call must not run under the request row lock.
	subj, recipient, recipientName, err := h.prepareCreate(ctx, cmd)
	if err != nil {
		return nil, err
	}
	var (
		req  *tqm.Request
		sh   *tqm.Shipment
		from tqm.Status
	)
	err = h.repo.InShipmentTx(ctx, func(tx tqm.ShipmentTx) error {
		var err error
		if req, err = tx.GetForUpdate(ctx, cmd.RequestID); err != nil {
			return err
		}
		from = req.Status
		if err := requireNoShipment(ctx, tx, req.ID); err != nil {
			return err
		}
		if cmd.ExpectedStatus != "" && from != cmd.ExpectedStatus {
			return fmt.Errorf("%w: status is %s, expected %s", tqm.ErrInvalidTransition, from, cmd.ExpectedStatus)
		}
		to, err := tqm.Transition(tqm.ActionShip, subject(req), cmd.Actor)
		if err != nil {
			return err
		}
		items, err := shipmentItems(ctx, tx, req, cmd.VariantIDs, cmd.AdviceItemIDs)
		if err != nil {
			return err
		}
		now := h.Clock()
		sh = &tqm.Shipment{RequestID: req.ID, Status: tqm.ShipmentReady, Subject: subj,
			RecipientUserID: recipient, RecipientName: recipientName, Notes: strings.TrimSpace(cmd.Notes),
			CurrencyCode: tqm.DefaultShipmentCurrency, CreatedAt: now, CreatedBy: cmd.Actor.Name, Items: items}
		if req.Type == tqm.TypeColor {
			if sh.ShipmentNo, err = nextTqmNo(ctx, tx, tqm.DocKindMkt, now); err != nil {
				return err
			}
		}
		if err := tx.SaveShipment(ctx, sh); err != nil {
			return err
		}
		return moveRequest(ctx, tx, req, tqm.ActionShip, to, cmd.Actor, now, sh.ShipmentNo)
	})
	if err != nil {
		return nil, err
	}
	h.statusAudit(ctx, req, from, tqm.ActionShip, cmd.Actor, sh)
	return h.withRequest(ctx, sh)
}

// prepareCreate checks the subject and resolves the recipient name snapshot.
func (h *ShipmentHandler) prepareCreate(ctx context.Context, cmd CreateShipmentCommand) (subj, recipient, name string, err error) {
	subj = strings.TrimSpace(cmd.Subject)
	if _, err = activeLookup(ctx, h.lookups, "subject", master.CategorySendSubject, subj); err != nil {
		return "", "", "", err
	}
	recipient = strings.TrimSpace(cmd.RecipientUserID)
	if name, err = h.resolveRecipient(ctx, recipient); err != nil {
		return "", "", "", err
	}
	return subj, recipient, name, nil
}

// requireNoShipment gives ErrShipmentExists when the request already has a shipment.
func requireNoShipment(ctx context.Context, tx tqm.ShipmentTx, requestID int64) error {
	_, err := tx.ShipmentByRequest(ctx, requestID)
	switch {
	case err == nil:
		return tqm.ErrShipmentExists
	case errors.Is(err, tqm.ErrShipmentNotFound):
		return nil
	}
	return err
}

// Update replaces subject, notes and items of a READY shipment. The request
// status stays READY_TO_SEND; a history row records it.
func (h *ShipmentHandler) Update(ctx context.Context, cmd UpdateShipmentCommand) (*tqm.Shipment, error) {
	subj := strings.TrimSpace(cmd.Subject)
	if _, err := activeLookup(ctx, h.lookups, "subject", master.CategorySendSubject, subj); err != nil {
		return nil, err
	}
	var (
		req *tqm.Request
		sh  *tqm.Shipment
	)
	err := h.repo.InShipmentTx(ctx, func(tx tqm.ShipmentTx) error {
		var err error
		if sh, err = tx.GetShipmentForUpdate(ctx, cmd.ShipmentID); err != nil {
			return err
		}
		if req, err = tx.GetForUpdate(ctx, sh.RequestID); err != nil {
			return err
		}
		if req.Status != tqm.StatusReadyToSend {
			return fmt.Errorf("%w: request is %s", tqm.ErrInvalidTransition, req.Status)
		}
		if err := sh.CheckEditable(cmd.Actor); err != nil {
			return err
		}
		items, err := shipmentItems(ctx, tx, req, cmd.VariantIDs, cmd.AdviceItemIDs)
		if err != nil {
			return err
		}
		now := h.Clock()
		if err := sh.Edit(subj, cmd.Notes, items, cmd.Actor, now); err != nil {
			return err
		}
		if err := tx.SaveShipment(ctx, sh); err != nil {
			return err
		}
		return tx.AddHistory(ctx, tqm.HistoryEntry{RequestID: req.ID, Action: tqm.ActionUpdateShipment, FromStatus: req.Status,
			ToStatus: req.Status, Revision: req.Revision, ActorUserID: cmd.Actor.UserID, ActorName: cmd.Actor.Name, Note: sh.ShipmentNo})
	})
	if err != nil {
		return nil, err
	}
	emitAudit(ctx, h.audit, req.ID, costauditlog.OpUpdate, cmd.Actor, nil,
		map[string]any{"action": tqm.ActionUpdateShipment, "shipment_no": sh.ShipmentNo, "items": len(sh.Items)})
	return h.withRequest(ctx, sh)
}

// Despatch checks courier and currency against the masters, fills the
// shipment, moves the request to DESPATCHED and notifies the requester.
func (h *ShipmentHandler) Despatch(ctx context.Context, cmd DespatchCommand) (*tqm.Shipment, error) {
	cmd.CurrencyCode = strings.TrimSpace(cmd.CurrencyCode)
	if cmd.CurrencyCode == "" {
		cmd.CurrencyCode = tqm.DefaultShipmentCurrency
	}
	cmd.Courier = strings.TrimSpace(cmd.Courier)
	if err := h.checkLookups(ctx, "", cmd.Courier, cmd.CurrencyCode); err != nil {
		return nil, err
	}
	var (
		req  *tqm.Request
		sh   *tqm.Shipment
		from tqm.Status
	)
	err := h.repo.InShipmentTx(ctx, func(tx tqm.ShipmentTx) error {
		var err error
		if sh, err = tx.GetShipmentForUpdate(ctx, cmd.ShipmentID); err != nil {
			return err
		}
		if req, err = tx.GetForUpdate(ctx, sh.RequestID); err != nil {
			return err
		}
		from = req.Status
		to, err := tqm.Transition(tqm.ActionDespatch, subject(req), cmd.Actor)
		if err != nil {
			return err
		}
		if err := h.checkLookups(ctx, sh.Subject, "", ""); err != nil { // the subject may have been deactivated since create
			return err
		}
		in := cmd.DespatchInput
		if strings.TrimSpace(in.ShipAddress) == "" && req.Advice != nil {
			in.ShipAddress = req.Advice.ShipAddress // SAMPLE: default to the advice address
		}
		now := h.Clock()
		if err := sh.Despatch(in, cmd.Actor, now); err != nil {
			return err
		}
		if err := tx.SaveShipment(ctx, sh); err != nil {
			return err
		}
		return moveRequest(ctx, tx, req, tqm.ActionDespatch, to, cmd.Actor, now, sh.Courier)
	})
	if err != nil {
		return nil, err
	}
	h.statusAudit(ctx, req, from, tqm.ActionDespatch, cmd.Actor, sh)
	if h.Notifier != nil {
		h.Notifier.Notify(ctx, req, tqm.ActionDespatch, cmd.Actor)
	}
	return h.withRequest(ctx, sh)
}

// ByRequest returns the shipment of a request, or ErrShipmentNotFound.
func (h *ShipmentHandler) ByRequest(ctx context.Context, requestID int64) (*tqm.Shipment, error) {
	return h.repo.ShipmentByRequest(ctx, requestID)
}

// List returns a page of shipments (the despatch queue).
func (h *ShipmentHandler) List(ctx context.Context, f tqm.ShipmentFilter) ([]*tqm.Shipment, int64, error) {
	f.Normalize()
	return h.repo.ListShipments(ctx, f)
}

// checkLookups validates the non-empty codes against the active lookups.
func (h *ShipmentHandler) checkLookups(ctx context.Context, subj, courier, currency string) error {
	for _, f := range []lookupField{{"subject", master.CategorySendSubject, subj}, {"courier", master.CategoryCourier, courier},
		{"currency_code", master.CategoryCurrency, currency}} {
		if _, err := activeLookup(ctx, h.lookups, f.name, f.cat, f.value); err != nil {
			return err
		}
	}
	return nil
}

// withRequest reloads the saved shipment with its joined request columns.
func (h *ShipmentHandler) withRequest(ctx context.Context, sh *tqm.Shipment) (*tqm.Shipment, error) {
	return h.repo.ShipmentByRequest(ctx, sh.RequestID)
}

func (h *ShipmentHandler) statusAudit(ctx context.Context, req *tqm.Request, from tqm.Status, a tqm.Action, actor tqm.Actor, sh *tqm.Shipment) {
	after := map[string]any{"status": req.Status, "action": a, "request_no": req.RequestNo, "shipment_no": sh.ShipmentNo}
	if a == tqm.ActionDespatch {
		after["courier"], after["despatch_date"] = sh.Courier, sh.DespatchDate
	}
	emitAudit(ctx, h.audit, req.ID, costauditlog.OpStatusChange, actor, map[string]any{"status": from}, after)
}

// shipmentItems resolves the ids to shipment items. COLOR items must be OK
// variants of the latest DONE trial, SAMPLE items advice items of the request;
// the other id list must be empty and there must be at least one item.
func shipmentItems(ctx context.Context, tx tqm.ShipmentTx, req *tqm.Request, variantIDs, adviceIDs []int64) ([]tqm.ShipmentItem, error) {
	var (
		items []tqm.ShipmentItem
		err   error
	)
	if req.Type == tqm.TypeColor {
		items, err = colorItems(ctx, tx, req, variantIDs, adviceIDs)
	} else {
		items, err = sampleItems(req, variantIDs, adviceIDs)
	}
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, invalid("a shipment needs at least one item")
	}
	return items, nil
}

func colorItems(ctx context.Context, tx tqm.ShipmentTx, req *tqm.Request, variantIDs, adviceIDs []int64) ([]tqm.ShipmentItem, error) {
	if len(adviceIDs) > 0 {
		return nil, invalid("advice_item_ids apply to SAMPLE requests; a COLOR shipment takes variant_ids")
	}
	trials, err := tx.TrialsByRequest(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	var latest *tqm.LabTrial
	for _, t := range trials { // oldest first
		if t.Status == tqm.TrialDone {
			latest = t
		}
	}
	if latest == nil {
		return nil, invalid("request %d has no completed lab trial", req.ID)
	}
	byID := make(map[int64]tqm.LabVariant, len(latest.Variants))
	for _, v := range latest.Variants {
		byID[v.ID] = v
	}
	items := make([]tqm.ShipmentItem, 0, len(variantIDs))
	for _, id := range variantIDs {
		v, ok := byID[id]
		if !ok {
			return nil, invalid("variant %d is not in the latest completed trial %s", id, latest.TrialNo)
		}
		if v.Result != tqm.ResultOK {
			return nil, invalid("variant %d (%s) is not OK", id, v.DevNo)
		}
		items = append(items, tqm.ShipmentItem{VariantID: id})
	}
	return items, nil
}

func sampleItems(req *tqm.Request, variantIDs, adviceIDs []int64) ([]tqm.ShipmentItem, error) {
	if len(variantIDs) > 0 {
		return nil, invalid("variant_ids apply to COLOR requests; a SAMPLE shipment takes advice_item_ids")
	}
	known := map[int64]bool{}
	if req.Advice != nil {
		for _, it := range req.Advice.Items {
			known[it.ID] = true
		}
	}
	items := make([]tqm.ShipmentItem, 0, len(adviceIDs))
	for _, id := range adviceIDs {
		if !known[id] {
			return nil, invalid("advice item %d does not belong to request %d", id, req.ID)
		}
		items = append(items, tqm.ShipmentItem{AdviceItemID: id})
	}
	return items, nil
}
