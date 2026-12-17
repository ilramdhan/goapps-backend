package tqmsample

import (
	"context"
	"errors"
	"testing"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// colorRepo adds variants and trials to txRepo.
type colorRepo struct {
	txRepo
	variants map[int64]*tqm.LabVariant
	owner    map[int64]int64 // variant id -> request id
	trials   map[int64][]*tqm.LabTrial
	saved    *tqm.Request
	history  []tqm.HistoryEntry
}

func (f *colorRepo) InTx(_ context.Context, fn func(tqm.TxRepository) error) error { return fn(f) }
func (f *colorRepo) Save(_ context.Context, r *tqm.Request) error                  { r.ID = 99; f.saved = r; return nil }
func (f *colorRepo) AddHistory(_ context.Context, h tqm.HistoryEntry) error {
	f.history = append(f.history, h)
	return nil
}
func (f *colorRepo) VariantByID(_ context.Context, id int64) (*tqm.LabVariant, int64, error) {
	if v, ok := f.variants[id]; ok {
		return v, f.owner[id], nil
	}
	return nil, 0, tqm.ErrLabNotFound
}
func (f *colorRepo) TrialsByRequest(_ context.Context, id int64) ([]*tqm.LabTrial, error) {
	return f.trials[id], nil
}
func (f *colorRepo) GetForUpdate(ctx context.Context, id int64) (*tqm.Request, error) {
	return f.GetByID(ctx, id)
}

// colorTx is the ShipmentTx the handler gets; only the methods it uses are served.
type colorTx struct {
	tqm.ShipmentTx
	r *colorRepo
}

func (t colorTx) GetForUpdate(ctx context.Context, id int64) (*tqm.Request, error) {
	return t.r.GetForUpdate(ctx, id)
}
func (t colorTx) TrialsByRequest(ctx context.Context, id int64) ([]*tqm.LabTrial, error) {
	return t.r.TrialsByRequest(ctx, id)
}
func (t colorTx) Save(ctx context.Context, r *tqm.Request) error { return t.r.Save(ctx, r) }
func (t colorTx) AddHistory(ctx context.Context, h tqm.HistoryEntry) error {
	return t.r.AddHistory(ctx, h)
}

func (f *colorRepo) InShipmentTx(_ context.Context, fn func(tqm.ShipmentTx) error) error {
	return fn(colorTx{r: f})
}

func TestTqmSampleCreateFromColor(t *testing.T) {
	base := newTestValidator()
	newRepo := func() *colorRepo {
		reqs := base.repo.(fakeRepo).reqs
		reqs[10] = &tqm.Request{ID: 10, Type: tqm.TypeColor, Status: tqm.StatusApproved, CustomerCode: "C001", CustomerName: "x",
			Color: &tqm.ColorDetail{Product: "POY 75/36"}}
		reqs[11] = &tqm.Request{ID: 11, Type: tqm.TypeColor, Status: tqm.StatusCancelled, CustomerName: "Prospect",
			Color: &tqm.ColorDetail{Product: "p"}}
		return &colorRepo{
			txRepo: txRepo{fakeRepo: base.repo.(fakeRepo)},
			variants: map[int64]*tqm.LabVariant{
				1: {ID: 1, ShadeCode: "S-1", ShadeName: "Red", Result: tqm.ResultOK},
				2: {ID: 2, Result: tqm.ResultNotOK},
				3: {ID: 3},
				4: {ID: 4, Result: tqm.ResultOK},
				5: {ID: 5, Result: tqm.ResultOK},
				6: {ID: 6, Result: tqm.ResultOK},
				7: {ID: 7, Result: tqm.ResultOK},
				8: {ID: 8, Result: tqm.ResultOK},
			},
			owner: map[int64]int64{1: 10, 2: 10, 3: 10, 4: 3, 5: 11, 6: 10, 7: 10, 8: 12},
			trials: map[int64][]*tqm.LabTrial{
				10: {{Status: tqm.TrialDone, Variants: []tqm.LabVariant{
					{ID: 1, ShadeCode: "S-1", ShadeName: "Red", Result: tqm.ResultOK},
					{ID: 2, Result: tqm.ResultNotOK}, {ID: 3}}},
					{Status: tqm.TrialCancelled, Variants: []tqm.LabVariant{{ID: 6, Result: tqm.ResultOK}}},
					{TrialNo: "TQ-SUPP-1", Status: tqm.TrialAccepted, Variants: []tqm.LabVariant{{ID: 7, Result: tqm.ResultOK}}}},
			},
		}
	}
	officer := tqm.Actor{UserID: "u1", Name: "Ofc", Roles: []string{tqm.RoleOfficer}}
	run := func(repo *colorRepo, colorID, variantID int64, actor tqm.Actor) (*tqm.Request, error) {
		return NewCreateFromColorHandler(repo, NewValidator(repo, base.customers, base.lookups), nil).
			Handle(context.Background(), colorID, variantID, actor)
	}

	repo := newRepo()
	got, err := run(repo, 10, 1, officer)
	if err != nil {
		t.Fatalf("happy path: %v", err)
	}
	if got.Type != tqm.TypeSample || got.Status != tqm.StatusDraft || got.SourceRequestID != 10 || got.SourceVariantID != 1 ||
		got.CustomerCode != "C001" || got.CustomerName != "Master Name" || got.RequesterUserID != "u1" {
		t.Errorf("header wrong: %+v", got)
	}
	if got.Advice == nil || len(got.Advice.Items) != 1 {
		t.Fatalf("want one advice item, got %+v", got.Advice)
	}
	if it := got.Advice.Items[0]; it.ProductName != "POY 75/36" || it.ShadeCode != "S-1" || it.ShadeName != "Red" {
		t.Errorf("item wrong: %+v", it)
	}
	if len(repo.history) != 1 || repo.history[0].Action != tqm.ActionCreate || repo.history[0].RequestID != 99 {
		t.Errorf("history = %+v, want one CREATE", repo.history)
	}
	if again, err := run(repo, 10, 1, officer); err != nil || again == nil { // two clicks, two drafts
		t.Errorf("second click: %v", err)
	}

	invalidCases := map[string][2]int64{
		"variant NOT_OK":       {10, 2},
		"result unset":         {10, 3},
		"variant of another":   {10, 4},
		"COLOR cancelled":      {11, 5},
		"trial cancelled":      {10, 6},
		"request is SAMPLE":    {3, 4},
		"trial ACCEPTED":       {10, 7},
		"variant of other req": {999, 1}, // owner is 10, so the owner check rejects it
	}
	for name, c := range invalidCases {
		repo = newRepo()
		if _, err := run(repo, c[0], c[1], officer); !errors.Is(err, tqm.ErrInvalidInput) || repo.saved != nil {
			t.Errorf("%s: err=%v saved=%v, want ErrInvalidInput and nothing saved", name, err, repo.saved)
		}
	}
	// Variant 8 belongs to request 12, which does not exist: the locked read reports ErrNotFound.
	repo = newRepo()
	if _, err := run(repo, 12, 8, officer); !errors.Is(err, tqm.ErrNotFound) || repo.saved != nil {
		t.Errorf("color request missing: err=%v saved=%v, want ErrNotFound and nothing saved", err, repo.saved)
	}
	if _, err := run(newRepo(), 10, 404, officer); !errors.Is(err, tqm.ErrLabNotFound) {
		t.Errorf("missing variant: err=%v, want ErrLabNotFound", err)
	}
	if _, err := run(newRepo(), 10, 1, tqm.Actor{UserID: "x", Roles: []string{tqm.RoleApprover}}); !errors.Is(err, tqm.ErrForbidden) {
		t.Errorf("approver: err=%v, want ErrForbidden", err)
	}
}
