package customer

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/customer"
)

// SyncResult summarizes one Oracle-to-Postgres customer sync run.
type SyncResult struct {
	TotalRows int
	Inserted  int
	Updated   int
	Skipped   int
	Duration  time.Duration
}

// SyncHandler orchestrates the Oracle -> Postgres customer sync, mirroring the
// shade SyncHandler. It does not use the job/execution system (see shade for why).
type SyncHandler struct {
	oracleRepo customer.Source
	pgRepo     customer.Repository
	logger     zerolog.Logger
}

// NewSyncHandler creates a SyncHandler. oracleRepo may be nil if Oracle is
// unconfigured; Execute then returns customer.ErrSyncNotConfigured.
func NewSyncHandler(oracleRepo customer.Source, pgRepo customer.Repository, logger zerolog.Logger) *SyncHandler {
	return &SyncHandler{oracleRepo: oracleRepo, pgRepo: pgRepo, logger: logger}
}

// Execute fetches the full customer master from Oracle and upserts it into
// mst_customer. MANUAL rows are left untouched; customers missing from Oracle
// are left as-is (no auto soft-delete); frozen customers become inactive, never deleted.
func (h *SyncHandler) Execute(ctx context.Context) (*SyncResult, error) {
	if h.oracleRepo == nil {
		return nil, customer.ErrSyncNotConfigured
	}

	start := time.Now()
	items, err := h.oracleRepo.ListCustomers(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch customer master from oracle: %w", err)
	}
	h.logger.Info().Int("rows", len(items)).Msg("Fetched customer master from Oracle")

	result := &SyncResult{TotalRows: len(items)}
	for _, item := range items {
		outcome, upsertErr := h.pgRepo.UpsertSourced(ctx, item)
		if upsertErr != nil {
			return nil, fmt.Errorf("upsert customer %q: %w", item.Code, upsertErr)
		}
		switch outcome {
		case customer.OutcomeInserted:
			result.Inserted++
		case customer.OutcomeUpdated:
			result.Updated++
		case customer.OutcomeSkipped:
			result.Skipped++
		}
	}
	result.Duration = time.Since(start)

	h.logger.Info().
		Int("total", result.TotalRows).Int("inserted", result.Inserted).
		Int("updated", result.Updated).Int("skipped", result.Skipped).
		Dur("duration", result.Duration).Msg("Customer master sync completed")
	return result, nil
}
