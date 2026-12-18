package planprogress

import (
	"context"
	"errors"
	"testing"

	"github.com/mutugading/goapps-backend/services/ppc/internal/domain/planitem"
)

type stubRepo struct {
	from, to string
}

func (r *stubRepo) ListPlanItemProgress(context.Context, []int64) ([]planitem.PlanItemProgress, error) {
	return nil, nil
}

func (r *stubRepo) ListDemandProgress(context.Context, []int64) ([]planitem.DemandProgress, error) {
	return nil, nil
}

func (r *stubRepo) SummarizeUnallocated(_ context.Context, from, to string) ([]planitem.UnallocatedActual, error) {
	r.from, r.to = from, to
	return []planitem.UnallocatedActual{{Reason: "NO_MLR", Rows: 2, QtyBobbin: 10}}, nil
}

func TestUnallocatedRejectsBadRange(t *testing.T) {
	cases := [][2]string{
		{"", "2026-12-01"},
		{"2026-12-01", "x"},
		{"2026-12-10", "2026-12-01"},
	}
	for _, c := range cases {
		svc := NewService(&stubRepo{})
		if _, err := svc.Unallocated(context.Background(), c[0], c[1]); !errors.Is(err, ErrInvalidRange) {
			t.Errorf("Unallocated(%q, %q) err = %v, want ErrInvalidRange", c[0], c[1], err)
		}
	}
}

func TestUnallocatedPassesWindowToRepo(t *testing.T) {
	repo := &stubRepo{}
	out, err := NewService(repo).Unallocated(context.Background(), "2026-12-01", "2026-12-31")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if repo.from != "2026-12-01" || repo.to != "2026-12-31" || len(out) != 1 {
		t.Errorf("repo got %s..%s, out=%v", repo.from, repo.to, out)
	}
}
