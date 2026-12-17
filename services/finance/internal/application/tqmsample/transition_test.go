package tqmsample

import (
	"context"
	"errors"
	"testing"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// txRepo wraps fakeRepo with an in-memory tx holding one request.
type txRepo struct {
	fakeRepo
	req    *tqm.Request
	nextNo int
	saved  bool
}

func (f *txRepo) InTx(_ context.Context, fn func(tqm.TxRepository) error) error { return fn(f) }
func (f *txRepo) GetForUpdate(context.Context, int64) (*tqm.Request, error) {
	c := *f.req
	return &c, nil
}
func (f *txRepo) NextNo(context.Context, string, int) (int, error)   { f.nextNo++; return f.nextNo, nil }
func (f *txRepo) Save(context.Context, *tqm.Request) error           { f.saved = true; return nil }
func (f *txRepo) AddHistory(context.Context, tqm.HistoryEntry) error { return nil }
func (f *txRepo) GetTrialForUpdate(context.Context, int64) (*tqm.LabTrial, error) {
	return nil, tqm.ErrLabNotFound
}
func (f *txRepo) OpenTrial(context.Context, int64) (*tqm.LabTrial, error) { return nil, nil }
func (f *txRepo) SaveTrial(context.Context, *tqm.LabTrial) error          { return nil }

func TestTransition_SubmitRevalidatesDraft(t *testing.T) {
	owner := tqm.Actor{UserID: "u1", Roles: []string{tqm.RoleRequester}}
	draft := func(code string, c *tqm.ColorDetail) *tqm.Request {
		return &tqm.Request{ID: 1, Type: tqm.TypeColor, Status: tqm.StatusDraft, RequesterUserID: "u1",
			CustomerCode: code, CustomerName: "x", Color: c}
	}
	cases := map[string]struct {
		req     *tqm.Request
		wantErr bool
	}{
		"valid draft":       {draft("C001", &tqm.ColorDetail{MgtPolymer: "PET"}), false},
		"inactive customer": {draft("C002", &tqm.ColorDetail{}), true},
		"inactive lookup":   {draft("C001", &tqm.ColorDetail{MgtPolymer: "NYLON"}), true},
	}
	for name, c := range cases {
		v := newTestValidator()
		repo := &txRepo{fakeRepo: v.repo.(fakeRepo), req: c.req}
		h := NewTransitionHandler(repo, NewValidator(repo, v.customers, v.lookups), nil)
		got, err := h.Handle(context.Background(), TransitionCommand{RequestID: 1, Action: tqm.ActionSubmit, Actor: owner})
		if !c.wantErr {
			if err != nil || got.RequestNo == "" || !repo.saved {
				t.Errorf("%s: err=%v no=%q saved=%v", name, err, got.RequestNo, repo.saved)
			}
			continue
		}
		if !errors.Is(err, tqm.ErrInvalidInput) || repo.nextNo != 0 || repo.saved {
			t.Errorf("%s: err=%v nextNo=%d saved=%v, want ErrInvalidInput and no number", name, err, repo.nextNo, repo.saved)
		}
	}
}
