// Package planprogress serves plan item / demand progress derived from MLR
// actuals (PL009, PLD-04). Nothing is written: every number is computed at read
// time by the postgres PlanProgressRepository.
package planprogress

import (
	"context"
	"errors"
	"time"

	"github.com/mutugading/goapps-backend/services/ppc/internal/domain/planitem"
)

// Repo is the read surface of the progress queries. Implemented by
// postgres.PlanProgressRepository.
type Repo interface {
	ListPlanItemProgress(ctx context.Context, planItemIDs []int64) ([]planitem.PlanItemProgress, error)
	ListDemandProgress(ctx context.Context, demandIDs []int64) ([]planitem.DemandProgress, error)
	SummarizeUnallocated(ctx context.Context, from, to string) ([]planitem.UnallocatedActual, error)
}

// ErrInvalidRange is returned when the unallocated summary window is malformed.
var ErrInvalidRange = errors.New("invalid date range: from and to must be YYYY-MM-DD with from <= to")

// Service wraps the repository.
type Service struct {
	repo Repo
}

// NewService builds the progress service.
func NewService(repo Repo) *Service {
	return &Service{repo: repo}
}

// PlanItems returns progress for the given plan items (unknown ids omitted).
func (s *Service) PlanItems(ctx context.Context, ids []int64) ([]planitem.PlanItemProgress, error) {
	return s.repo.ListPlanItemProgress(ctx, ids)
}

// Demands returns progress for the given demands (unknown ids omitted).
func (s *Service) Demands(ctx context.Context, ids []int64) ([]planitem.DemandProgress, error) {
	return s.repo.ListDemandProgress(ctx, ids)
}

// Unallocated summarizes MLR actuals in [from, to] that reached no plan item.
func (s *Service) Unallocated(ctx context.Context, from, to string) ([]planitem.UnallocatedActual, error) {
	f, err := time.Parse("2006-01-02", from)
	if err != nil {
		return nil, ErrInvalidRange
	}
	t, err := time.Parse("2006-01-02", to)
	if err != nil || t.Before(f) {
		return nil, ErrInvalidRange
	}
	return s.repo.SummarizeUnallocated(ctx, from, to)
}
