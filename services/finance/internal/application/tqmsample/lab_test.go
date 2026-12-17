package tqmsample

import (
	"context"
	"errors"
	"testing"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// labRepo is an in-memory repo holding one request and one trial.
type labRepo struct {
	tqm.Repository
	req     tqm.Request
	trial   tqm.LabTrial
	nextNo  int
	history []tqm.Action
	filter  tqm.LabFilter
}

func (f *labRepo) InTx(_ context.Context, fn func(tqm.TxRepository) error) error { return fn(f) }
func (f *labRepo) GetForUpdate(context.Context, int64) (*tqm.Request, error) {
	c := f.req
	return &c, nil
}
func (f *labRepo) NextNo(context.Context, string, int) (int, error) { f.nextNo++; return f.nextNo, nil }
func (f *labRepo) Save(_ context.Context, r *tqm.Request) error     { f.req = *r; return nil }
func (f *labRepo) AddHistory(_ context.Context, h tqm.HistoryEntry) error {
	f.history = append(f.history, h.Action)
	return nil
}
func (f *labRepo) GetTrialForUpdate(context.Context, int64) (*tqm.LabTrial, error) {
	c := f.trial
	return &c, nil
}
func (f *labRepo) OpenTrial(context.Context, int64) (*tqm.LabTrial, error) { return nil, nil }
func (f *labRepo) SaveTrial(_ context.Context, t *tqm.LabTrial) error      { f.trial = *t; return nil }
func (f *labRepo) ListTrials(_ context.Context, lf tqm.LabFilter) ([]*tqm.LabTrial, int64, error) {
	f.filter = lf
	return nil, 0, nil
}

type actionNotifier struct{ got []tqm.Action }

func (n *actionNotifier) Notify(_ context.Context, _ *tqm.Request, a tqm.Action, _ tqm.Actor) {
	n.got = append(n.got, a)
}

func TestLabComplete_NotifiesOnlyOnSuccess(t *testing.T) {
	lab := tqm.Actor{UserID: "u-lab", Roles: []string{tqm.RoleLab}}
	repo := &labRepo{
		req:   tqm.Request{ID: 1, Type: tqm.TypeColor, Status: tqm.StatusLabTrial, RequestNo: "MGT-PD-001/2026"},
		trial: tqm.LabTrial{ID: 2, RequestID: 1, Status: tqm.TrialAccepted, SupplierInternal: true, Variants: []tqm.LabVariant{{DevNo: "D1"}}},
	}
	n := &actionNotifier{}
	h := NewLabHandler(repo, nil, nil)
	h.Notifier = n

	if _, err := h.Complete(context.Background(), 2, "", lab); !errors.Is(err, tqm.ErrLabIncomplete) {
		t.Fatalf("incomplete: err=%v", err)
	}
	if repo.nextNo != 0 || len(n.got) != 0 || len(repo.history) != 0 {
		t.Fatalf("failed complete consumed a number (%d), notified (%v) or wrote history (%v)", repo.nextNo, n.got, repo.history)
	}

	repo.trial.Variants[0].Result = tqm.ResultOK
	got, err := h.Complete(context.Background(), 2, " ok ", lab)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if got.ReceiptNo == "" || got.Note != "ok" || repo.req.Status != tqm.StatusResult {
		t.Errorf("trial=%+v request status=%s", got, repo.req.Status)
	}
	if len(n.got) != 1 || n.got[0] != tqm.ActionCompleteLab {
		t.Errorf("notifier got %v, want [COMPLETE_LAB]", n.got)
	}
}

func TestLabList_InternalOnlyForLabOnlyUsers(t *testing.T) {
	cases := map[string]struct {
		roles []string
		want  bool
	}{
		"lab":           {[]string{tqm.RoleLab}, true},
		"lab + officer": {[]string{tqm.RoleLab, tqm.RoleOfficer}, false},
		"requester":     {[]string{tqm.RoleRequester}, false},
		"super admin":   {[]string{tqm.RoleSuperAdmin}, false},
		"approver":      {[]string{tqm.RoleApprover}, false},
		"despatch only": {[]string{tqm.RoleDespatch}, true},
		"no tqm role":   {nil, true},
	}
	for name, c := range cases {
		repo := &labRepo{}
		if _, _, err := NewLabHandler(repo, nil, nil).List(context.Background(), tqm.LabFilter{}, tqm.Actor{Roles: c.roles}); err != nil {
			t.Fatal(err)
		}
		if repo.filter.InternalOnly != c.want || repo.filter.PageSize != 20 {
			t.Errorf("%s: filter=%+v, want InternalOnly=%v", name, repo.filter, c.want)
		}
	}
}
