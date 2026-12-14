package tqmsamplemaster_test

import (
	"context"
	"errors"
	"testing"

	apptqm "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsamplemaster"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
)

// lookupRepoStub embeds the interface; only GetByID/Update are used by Update.
type lookupRepoStub struct {
	tqm.LookupRepository
	row     *tqm.Lookup
	updates int
}

func (s *lookupRepoStub) GetByID(context.Context, int64) (*tqm.Lookup, error) { return s.row, nil }
func (s *lookupRepoStub) Update(context.Context, *tqm.Lookup) error           { s.updates++; return nil }

func TestLookupUpdate_RejectsCurrency(t *testing.T) {
	repo := &lookupRepoStub{row: &tqm.Lookup{ID: 1, Category: tqm.CategoryCurrency, Code: "USD", Name: "Dollar"}}
	name := "x"
	_, err := apptqm.NewLookupService(repo).Update(context.Background(), 1, &name, nil, nil, "u")
	if !errors.Is(err, tqm.ErrCurrencyReadOnly) || repo.updates != 0 {
		t.Fatalf("err=%v updates=%d, want ErrCurrencyReadOnly and no write", err, repo.updates)
	}
}

func TestLookupUpdate_AllowsOtherCategories(t *testing.T) {
	repo := &lookupRepoStub{row: &tqm.Lookup{ID: 2, Category: tqm.CategorySendReason, Code: "A", Name: "Old"}}
	name := "New"
	if _, err := apptqm.NewLookupService(repo).Update(context.Background(), 2, &name, nil, nil, "u"); err != nil || repo.updates != 1 {
		t.Fatalf("err=%v updates=%d, want success", err, repo.updates)
	}
}
