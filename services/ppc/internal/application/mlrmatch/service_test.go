package mlrmatch

import (
	"context"
	"errors"
	"testing"
	"time"

	demanddomain "github.com/mutugading/goapps-backend/services/ppc/internal/domain/demand"
	domain "github.com/mutugading/goapps-backend/services/ppc/internal/domain/mlrmatch"
)

type stubRepo struct {
	entries  []domain.Entry
	plans    []domain.PlanCandidate
	demands  []domain.Demand
	saved    []domain.Result
	since    time.Time
	soNos    []string
	cleared  int64
	unpinned string
	listed   domain.ListFilter
}

func (r *stubRepo) ListEntriesToMatch(_ context.Context, since time.Time) ([]domain.Entry, error) {
	r.since = since
	return r.entries, nil
}

func (r *stubRepo) ListPriors(_ context.Context, _ []string) (map[string]domain.Prior, error) {
	return map[string]domain.Prior{}, nil
}

func (r *stubRepo) ListPlanCandidates(_ context.Context, _ time.Time) ([]domain.PlanCandidate, error) {
	return r.plans, nil
}

func (r *stubRepo) ListDemandsForContracts(_ context.Context, soNos []string) ([]domain.Demand, error) {
	r.soNos = soNos
	return r.demands, nil
}

func (r *stubRepo) ClearLeftRunning(_ context.Context) (int64, error) { return r.cleared, nil }

func (r *stubRepo) SaveResults(_ context.Context, res []domain.Result) error {
	r.saved = res
	return nil
}

func (r *stubRepo) Pin(_ context.Context, _ string, _, _ int64) error { return nil }

func (r *stubRepo) Unpin(_ context.Context, sysID string) error {
	r.unpinned = sysID
	return nil
}

func (r *stubRepo) ListEntries(_ context.Context, f domain.ListFilter) (*domain.ListResult, error) {
	r.listed = f
	return &domain.ListResult{}, nil
}

func (r *stubRepo) GetEntry(_ context.Context, sysID string) (*domain.EntryView, error) {
	return &domain.EntryView{SysID: sysID}, nil
}

type stubResolver struct {
	byItem map[string]int64 // "ITEM|SHADE" -> product
	err    error
	got    []demanddomain.StagingPair
}

func (s *stubResolver) ResolveByErpCode(_ context.Context, pairs []demanddomain.StagingPair) ([]demanddomain.ProductResolution, error) {
	s.got = pairs
	if s.err != nil {
		return nil, s.err
	}
	out := make([]demanddomain.ProductResolution, 0, len(pairs))
	for _, p := range pairs {
		r := demanddomain.ProductResolution{Pair: p}
		if id, ok := s.byItem[p.ItemCode+"|"+p.ShadeCode]; ok {
			v := id
			r.MatchCount, r.CpmProductSysID = 1, &v
		}
		out = append(out, r)
	}
	return out, nil
}

func newTestService(repo *stubRepo, res *stubResolver) *Service {
	s := NewService(repo, res)
	s.now = func() time.Time { return time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC) }
	return s
}

func TestRun_ResolvesByItemAndShadeThenMatches(t *testing.T) {
	gid := int64(4)
	demand := int64(1)
	repo := &stubRepo{
		entries: []domain.Entry{
			{SysID: "A", Area: domain.AreaTXT, Date: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), SoNo: " lsc-1",
				ItemCode: "pty1 ", ShadeCode: "nl", MachineGroupID: &gid},
			{SysID: "B", Area: domain.AreaTXT, Date: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), SoNo: "LSC-1",
				ItemCode: "PTY1", ShadeCode: "Z1"}, // other shade -> not resolved
		},
		plans: []domain.PlanCandidate{{ID: 9, Type: "FG_DELIVERY", Status: "CONFIRMED", DemandID: &demand,
			ProductID: 100, Month: "2026-12"}},
		demands: []domain.Demand{{ID: 1, ContractNo: "LSC-1", ProductID: 100}},
		cleared: 2,
	}
	res := &stubResolver{byItem: map[string]int64{"PTY1|NL": 100}}
	sum, err := newTestService(repo, res).Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !repo.since.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("window should start at first day of last month, got %v", repo.since)
	}
	if len(res.got) != 2 {
		t.Errorf("want 2 distinct normalized pairs, got %v", res.got)
	}
	if len(repo.soNos) != 1 || repo.soNos[0] != "LSC-1" {
		t.Errorf("want normalized SO list [LSC-1], got %v", repo.soNos)
	}
	if sum.Matched != 1 || sum.Unmatched != 1 || sum.Cleared != 2 || sum.Evaluated != 2 {
		t.Fatalf("unexpected summary %+v", sum)
	}
	for _, r := range repo.saved {
		switch r.SysID {
		case "A":
			if r.Status != domain.StatusMatched || *r.PlanItemID != 9 || *r.ProductID != 100 {
				t.Errorf("A: %+v", r)
			}
		case "B":
			if r.Status != domain.StatusUnmatched || r.Reason != domain.ReasonNoProduct {
				t.Errorf("B: %+v", r)
			}
		}
	}
}

func TestRun_DegradedResolverSkipsWithoutWriting(t *testing.T) {
	repo := &stubRepo{entries: []domain.Entry{{SysID: "A", Area: domain.AreaTXT, ItemCode: "X"}}}
	res := &stubResolver{err: demanddomain.ErrResolverDegraded}
	sum, err := newTestService(repo, res).Run(context.Background())
	if err != nil {
		t.Fatalf("degraded resolver must not error: %v", err)
	}
	if !sum.Skipped || repo.saved != nil {
		t.Fatalf("want skipped pass and nothing saved, got %+v saved=%v", sum, repo.saved)
	}
}

func TestRun_ResolverErrorPropagates(t *testing.T) {
	repo := &stubRepo{entries: []domain.Entry{{SysID: "A", Area: domain.AreaTXT, ItemCode: "X"}}}
	res := &stubResolver{err: errors.New("boom")}
	if _, err := newTestService(repo, res).Run(context.Background()); err == nil {
		t.Fatal("want error")
	}
}

func TestPinUnpin_Validation(t *testing.T) {
	repo := &stubRepo{}
	s := newTestService(repo, &stubResolver{})
	if err := s.Pin(context.Background(), " ", 1, 1); !errors.Is(err, ErrInvalidPin) {
		t.Errorf("empty id: %v", err)
	}
	if err := s.Pin(context.Background(), "A", 0, 1); !errors.Is(err, ErrInvalidPin) {
		t.Errorf("zero plan: %v", err)
	}
	if err := s.Unpin(context.Background(), " A "); err != nil || repo.unpinned != "A" {
		t.Errorf("unpin: err=%v id=%q", err, repo.unpinned)
	}
}

func TestList_DefaultsPagingAndTrimsSearch(t *testing.T) {
	repo := &stubRepo{}
	s := newTestService(repo, &stubResolver{})
	if _, err := s.List(context.Background(), domain.ListFilter{Search: "  abc "}); err != nil {
		t.Fatal(err)
	}
	if repo.listed.Page != 1 || repo.listed.PageSize != 20 || repo.listed.Search != "abc" {
		t.Errorf("filter not normalised: %+v", repo.listed)
	}
	if _, err := s.Get(context.Background(), " "); !errors.Is(err, ErrInvalidPin) {
		t.Errorf("empty id: %v", err)
	}
}

type countRunner struct{ n chan struct{} }

func (c *countRunner) Run(_ context.Context) (Summary, error) {
	c.n <- struct{}{}
	return Summary{}, nil
}

func TestTrigger_CoalescesAndNilSafe(t *testing.T) {
	var nilTrigger *Trigger
	nilTrigger.Notify() // must not panic

	r := &countRunner{n: make(chan struct{}, 10)}
	tr := NewTrigger(r)
	tr.Notify()
	tr.Notify()
	tr.Notify() // coalesced: only one pending
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go tr.Start(ctx)
	select {
	case <-r.n:
	case <-time.After(time.Second):
		t.Fatal("trigger did not run")
	}
	select {
	case <-r.n:
		t.Fatal("burst should coalesce into one pass")
	case <-time.After(100 * time.Millisecond):
	}
}
