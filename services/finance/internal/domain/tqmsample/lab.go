package tqmsample

import (
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// TrialStatus is a lab trial state (matches chk_tqm_sample_lab_trial_status).
type TrialStatus string

// Lab trial statuses. SENT and ACCEPTED are open; at most one open trial per request.
const (
	TrialSent      TrialStatus = "SENT"
	TrialAccepted  TrialStatus = "ACCEPTED"
	TrialDone      TrialStatus = "DONE"
	TrialCancelled TrialStatus = "CANCELLED"
)

// LabResult is the lab verdict on a variant; "" = not decided yet.
type LabResult string

// Lab verdicts (matches chk_tqm_sample_lab_result_result).
const (
	ResultOK    LabResult = "OK"
	ResultNotOK LabResult = "NOT_OK"
)

// LabVariant is one development variant of a trial (tqm_sample_lab_result row).
// Shade stays typed text (TQ-05).
type LabVariant struct {
	ID          int64
	DevNo       string
	DevName     string
	ShadeCode   string
	ShadeName   string
	DosingRange string
	MbLdr       string
	TrNo        string
	Result      LabResult
	Notes       string
}

// LabTrial is one send of a COLOR request to a supplier. *By fields hold user ids.
type LabTrial struct {
	ID               int64
	RequestID        int64
	RequestNo        string // read-only, joined from the request
	TrialNo          string
	ReceiptNo        string
	Status           TrialStatus
	SupplierID       int64
	SupplierCode     string // read-only, joined from the supplier master
	SupplierName     string // read-only
	SupplierInternal bool   // read-only; drives CanWorkTrial
	SupplierActive   bool   // read-only; the supplier's is_active as of the read
	RefName          string
	RefCode          string
	MatchingProduct  string
	PoyKg            decimal.NullDecimal
	QtyBobbin        int32
	SentAt           time.Time
	SentBy           string
	AcceptedAt       *time.Time
	AcceptedBy       string
	CompletedAt      *time.Time
	CompletedBy      string
	Note             string
	Variants         []LabVariant
}

// IsOpen reports a SENT or ACCEPTED trial.
func (t *LabTrial) IsOpen() bool { return t.Status == TrialSent || t.Status == TrialAccepted }

// check gates a trial action: the actor must be able to work this supplier's
// trials (checked first, so a LAB user learns nothing about external trials),
// then the trial must be in status st.
func (t *LabTrial) check(actor Actor, st TrialStatus) error {
	if !CanWorkTrial(actor, t.SupplierInternal) {
		return ErrForbidden
	}
	if t.Status != st {
		return fmt.Errorf("%w: trial is %s, expected %s", ErrInvalidTransition, t.Status, st)
	}
	return nil
}

// Accept moves a SENT trial to ACCEPTED.
func (t *LabTrial) Accept(actor Actor, now time.Time) error {
	if err := t.check(actor, TrialSent); err != nil {
		return err
	}
	t.Status, t.AcceptedAt, t.AcceptedBy = TrialAccepted, &now, actor.UserID
	return nil
}

// SaveResults replaces the variants of an ACCEPTED trial. dev_no is trimmed,
// required and unique within the trial; ids are checked by the repository.
func (t *LabTrial) SaveResults(actor Actor, vs []LabVariant) error {
	if err := t.check(actor, TrialAccepted); err != nil {
		return err
	}
	seen := make(map[string]bool, len(vs))
	for i := range vs {
		v := &vs[i]
		v.DevNo = strings.TrimSpace(v.DevNo)
		switch {
		case v.DevNo == "":
			return fmt.Errorf("%w: variant %d has no dev_no", ErrInvalidInput, i+1)
		case seen[v.DevNo]:
			return fmt.Errorf("%w: dev_no %s is used twice", ErrInvalidInput, v.DevNo)
		case v.Result != "" && v.Result != ResultOK && v.Result != ResultNotOK:
			return fmt.Errorf("%w: unknown result %q", ErrInvalidInput, v.Result)
		}
		seen[v.DevNo] = true
	}
	t.Variants = vs
	return nil
}

// Complete moves an ACCEPTED trial to DONE. It needs at least one variant and a
// result on every variant. The receipt number is issued by the caller.
func (t *LabTrial) Complete(actor Actor, now time.Time) error {
	if err := t.check(actor, TrialAccepted); err != nil {
		return err
	}
	if len(t.Variants) == 0 {
		return ErrLabIncomplete
	}
	for _, v := range t.Variants {
		if v.Result == "" {
			return fmt.Errorf("%w: dev_no %s has no result", ErrLabIncomplete, v.DevNo)
		}
	}
	t.Status, t.CompletedAt, t.CompletedBy = TrialDone, &now, actor.UserID
	return nil
}

// Cancel closes an open trial together with its request (Decision 6). The
// request transition has already authorized the actor.
func (t *LabTrial) Cancel() error {
	if !t.IsOpen() {
		return fmt.Errorf("%w: trial is %s", ErrInvalidTransition, t.Status)
	}
	t.Status = TrialCancelled
	return nil
}
