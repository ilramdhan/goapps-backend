// Package mlrmatch runs the PLD-03 matcher over mlr_entry_staging (PL005): it
// resolves each MLR item to a finance product, links running entries to plan
// items, and lets PPC pin or unpin a link by hand.
package mlrmatch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	demanddomain "github.com/mutugading/goapps-backend/services/ppc/internal/domain/demand"
	domain "github.com/mutugading/goapps-backend/services/ppc/internal/domain/mlrmatch"
)

// Repo is the persistence surface of the matcher. Implemented by
// postgres.MlrMatchRepository.
type Repo interface {
	ListEntriesToMatch(ctx context.Context, since time.Time) ([]domain.Entry, error)
	ListPriors(ctx context.Context, sysIDs []string) (map[string]domain.Prior, error)
	ListPlanCandidates(ctx context.Context, since time.Time) ([]domain.PlanCandidate, error)
	ListDemandsForContracts(ctx context.Context, soNos []string) ([]domain.Demand, error)
	ClearLeftRunning(ctx context.Context) (int64, error)
	SaveResults(ctx context.Context, results []domain.Result) error
	Pin(ctx context.Context, sysID string, planItemID, userID int64) error
	Unpin(ctx context.Context, sysID string) error
	ListEntries(ctx context.Context, f domain.ListFilter) (*domain.ListResult, error)
	GetEntry(ctx context.Context, sysID string) (*domain.EntryView, error)
}

// Summary counts one matcher pass by outcome.
type Summary struct {
	Evaluated int
	Matched   int
	Unmatched int
	Ambiguous int
	Cleared   int64
	Skipped   bool // finance resolver degraded: nothing written
}

// Service runs matching passes. now is injectable for tests.
type Service struct {
	repo     Repo
	resolver demanddomain.ProductResolver
	now      func() time.Time
}

// NewService builds the matcher service. resolver may be nil (no finance
// connection), in which case passes are skipped rather than marking every
// entry NO_PRODUCT.
func NewService(repo Repo, resolver demanddomain.ProductResolver) *Service {
	return &Service{repo: repo, resolver: resolver, now: time.Now}
}

// Since is the start of the re-evaluation window: the first day of last month
// (PLD-03), so a pass stays at a few hundred rows.
func Since(now time.Time) time.Time {
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	return first.AddDate(0, -1, 0)
}

// Run executes one pass: clear entries that left status 5, then (re)match every
// status-5 non-pinned entry in the window. A degraded resolver skips the pass so
// existing matches are not wiped to NO_PRODUCT by a transient outage.
func (s *Service) Run(ctx context.Context) (Summary, error) {
	var sum Summary
	cleared, err := s.repo.ClearLeftRunning(ctx)
	if err != nil {
		return sum, err
	}
	sum.Cleared = cleared
	if s.resolver == nil {
		sum.Skipped = true
		return sum, nil
	}

	since := Since(s.now())
	entries, err := s.repo.ListEntriesToMatch(ctx, since)
	if err != nil {
		return sum, err
	}
	if len(entries) == 0 {
		return sum, nil
	}
	if err := s.resolveProducts(ctx, entries); err != nil {
		if errors.Is(err, demanddomain.ErrResolverDegraded) {
			log.Warn().Msg("mlr match: finance resolver degraded, skipping pass")
			sum.Skipped = true
			return sum, nil
		}
		return sum, err
	}

	in, err := s.loadInput(ctx, entries, since)
	if err != nil {
		return sum, err
	}
	results := domain.Match(in)
	if err := s.repo.SaveResults(ctx, results); err != nil {
		return sum, err
	}
	sum.Evaluated = len(results)
	for i := range results {
		switch results[i].Status {
		case domain.StatusMatched:
			sum.Matched++
		case domain.StatusAmbiguous:
			sum.Ambiguous++
		default:
			sum.Unmatched++
		}
	}
	return sum, nil
}

// resolveProducts fills Entry.ProductID from (item, shade) via the finance
// resolver; only a unique match counts (ambiguous / not found stay nil).
func (s *Service) resolveProducts(ctx context.Context, entries []domain.Entry) error {
	seen := make(map[demanddomain.StagingPair]bool)
	pairs := make([]demanddomain.StagingPair, 0)
	for i := range entries {
		p := pairOf(&entries[i])
		if p.ItemCode == "" || seen[p] {
			continue
		}
		seen[p] = true
		pairs = append(pairs, p)
	}
	if len(pairs) == 0 {
		return nil
	}
	resolutions, err := s.resolver.ResolveByErpCode(ctx, pairs)
	if err != nil {
		return fmt.Errorf("resolve mlr items: %w", err)
	}
	byPair := make(map[demanddomain.StagingPair]*int64, len(resolutions))
	for _, r := range resolutions {
		if r.MatchStatus() == demanddomain.MatchStatusAuto {
			byPair[normalizePair(r.Pair)] = r.CpmProductSysID
		}
	}
	for i := range entries {
		entries[i].ProductID = byPair[pairOf(&entries[i])]
	}
	return nil
}

func (s *Service) loadInput(ctx context.Context, entries []domain.Entry, since time.Time) (domain.Input, error) {
	in := domain.Input{Entries: entries}
	inBatch := make(map[string]bool, len(entries))
	soSet := make(map[string]bool)
	for i := range entries {
		inBatch[entries[i].SysID] = true
		if so := strings.ToUpper(strings.TrimSpace(entries[i].SoNo)); so != "" {
			soSet[so] = true
		}
	}
	var refs []string
	for i := range entries {
		if ref := strings.TrimSpace(entries[i].SysIDRef); ref != "" && !inBatch[ref] {
			refs = append(refs, ref)
		}
	}
	priors, err := s.repo.ListPriors(ctx, refs)
	if err != nil {
		return in, err
	}
	in.Priors = priors
	if in.Plans, err = s.repo.ListPlanCandidates(ctx, since); err != nil {
		return in, err
	}
	soNos := make([]string, 0, len(soSet))
	for so := range soSet {
		soNos = append(soNos, so)
	}
	if in.Demands, err = s.repo.ListDemandsForContracts(ctx, soNos); err != nil {
		return in, err
	}
	return in, nil
}

// Pin links an MLR entry to a plan item by hand.
func (s *Service) Pin(ctx context.Context, sysID string, planItemID, userID int64) error {
	if strings.TrimSpace(sysID) == "" || planItemID <= 0 {
		return ErrInvalidPin
	}
	return s.repo.Pin(ctx, strings.TrimSpace(sysID), planItemID, userID)
}

// Unpin removes a manual link and re-runs matching so the entry gets an
// automatic result straight away.
func (s *Service) Unpin(ctx context.Context, sysID string) error {
	if strings.TrimSpace(sysID) == "" {
		return ErrInvalidPin
	}
	if err := s.repo.Unpin(ctx, strings.TrimSpace(sysID)); err != nil {
		return err
	}
	_, err := s.Run(ctx)
	return err
}

// List returns one page of MLR entries with their match result (PL008).
func (s *Service) List(ctx context.Context, f domain.ListFilter) (*domain.ListResult, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 {
		f.PageSize = 20
	}
	f.Search = strings.TrimSpace(f.Search)
	return s.repo.ListEntries(ctx, f)
}

// Get returns one MLR entry with its match result.
func (s *Service) Get(ctx context.Context, sysID string) (*domain.EntryView, error) {
	if strings.TrimSpace(sysID) == "" {
		return nil, ErrInvalidPin
	}
	return s.repo.GetEntry(ctx, strings.TrimSpace(sysID))
}

// ErrInvalidPin is returned for an empty entry id or a non-positive plan item id.
var ErrInvalidPin = errors.New("mlr pin: entry id and plan item id are required")

func pairOf(e *domain.Entry) demanddomain.StagingPair {
	return normalizePair(demanddomain.StagingPair{ItemCode: e.ItemCode, ShadeCode: e.ShadeCode})
}

func normalizePair(p demanddomain.StagingPair) demanddomain.StagingPair {
	return demanddomain.StagingPair{
		ItemCode:  strings.ToUpper(strings.TrimSpace(p.ItemCode)),
		ShadeCode: strings.ToUpper(strings.TrimSpace(p.ShadeCode)),
	}
}
