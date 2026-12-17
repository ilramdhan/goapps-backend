package tqmsample

import (
	"errors"
	"testing"
	"time"
)

var labNow = time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)

func trial(st TrialStatus, internal bool, vs ...LabVariant) *LabTrial {
	return &LabTrial{ID: 1, RequestID: 9, Status: st, SupplierInternal: internal, Variants: vs}
}

func TestLabTrial_Complete(t *testing.T) {
	ok := LabVariant{DevNo: "D1", Result: ResultOK}
	cases := []struct {
		name  string
		t     *LabTrial
		actor Actor
		err   error
	}{
		{"no variants", trial(TrialAccepted, true), lab, ErrLabIncomplete},
		{"one unset result", trial(TrialAccepted, true, ok, LabVariant{DevNo: "D2"}), lab, ErrLabIncomplete},
		{"already done", trial(TrialDone, true, ok), lab, ErrInvalidTransition},
		{"still sent", trial(TrialSent, true, ok), lab, ErrInvalidTransition},
		{"lab on external", trial(TrialAccepted, false, ok), lab, ErrForbidden},
		{"officer on external", trial(TrialAccepted, false, ok), officer, nil},
		{"lab on internal", trial(TrialAccepted, true, ok, LabVariant{DevNo: "D2", Result: ResultNotOK}), lab, nil},
	}
	for _, c := range cases {
		err := c.t.Complete(c.actor, labNow)
		if !errors.Is(err, c.err) {
			t.Errorf("%s: err=%v, want %v", c.name, err, c.err)
			continue
		}
		if c.err == nil && (c.t.Status != TrialDone || c.t.CompletedBy != c.actor.UserID || c.t.CompletedAt == nil) {
			t.Errorf("%s: trial not completed: %+v", c.name, c.t)
		}
	}
}

func TestLabTrial_Accept(t *testing.T) {
	tr := trial(TrialSent, true)
	if err := tr.Accept(lab, labNow); err != nil || tr.Status != TrialAccepted || tr.AcceptedBy != lab.UserID {
		t.Fatalf("accept: err=%v trial=%+v", err, tr)
	}
	if err := tr.Accept(lab, labNow); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("accept twice: err=%v", err)
	}
	if err := trial(TrialSent, false).Accept(lab, labNow); !errors.Is(err, ErrForbidden) {
		t.Errorf("lab accepts external: err=%v", err)
	}
	if err := trial(TrialSent, true).Accept(despatch, labNow); !errors.Is(err, ErrForbidden) {
		t.Errorf("despatch accepts: err=%v", err)
	}
}

func TestLabTrial_SaveResults(t *testing.T) {
	vs := []LabVariant{{ID: 4, DevNo: "D1", Result: ResultOK}, {DevNo: "D2"}}
	if err := trial(TrialSent, true).SaveResults(lab, vs); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("save on SENT: err=%v", err)
	}
	bad := map[string][]LabVariant{
		"empty dev_no":     {{DevNo: " "}},
		"duplicate dev_no": {{DevNo: "D1"}, {DevNo: "D1"}},
		"unknown result":   {{DevNo: "D1", Result: "MAYBE"}},
	}
	for name, in := range bad {
		if err := trial(TrialAccepted, true).SaveResults(lab, in); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: err=%v, want ErrInvalidInput", name, err)
		}
	}
	tr := trial(TrialAccepted, true, LabVariant{ID: 3, DevNo: "OLD"})
	if err := tr.SaveResults(lab, vs); err != nil || len(tr.Variants) != 2 || tr.Variants[0].ID != 4 {
		t.Errorf("save: err=%v variants=%+v", err, tr.Variants)
	}
	if err := trial(TrialAccepted, false).SaveResults(lab, vs); !errors.Is(err, ErrForbidden) {
		t.Errorf("lab saves external: err=%v", err)
	}
}

func TestLabTrial_Cancel(t *testing.T) {
	for _, st := range []TrialStatus{TrialSent, TrialAccepted} {
		tr := trial(st, true)
		if err := tr.Cancel(); err != nil || tr.Status != TrialCancelled {
			t.Errorf("cancel %s: err=%v status=%s", st, err, tr.Status)
		}
	}
	for _, st := range []TrialStatus{TrialDone, TrialCancelled} {
		if err := trial(st, true).Cancel(); !errors.Is(err, ErrInvalidTransition) {
			t.Errorf("cancel %s: err=%v", st, err)
		}
	}
}
