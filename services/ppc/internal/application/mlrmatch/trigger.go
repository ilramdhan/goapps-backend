package mlrmatch

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"
)

// Runner is one matching pass. Satisfied by *Service.
type Runner interface {
	Run(ctx context.Context) (Summary, error)
}

// Trigger runs the matcher in the background when plan items change. Requests
// coalesce: a burst of edits (e.g. an FG item plus its cascade) causes at most
// one pending pass. Nil-safe: Notify on a nil *Trigger is a no-op.
type Trigger struct {
	runner  Runner
	pending chan struct{}
	timeout time.Duration
}

// NewTrigger builds a trigger; call Start once to begin serving requests.
func NewTrigger(runner Runner) *Trigger {
	return &Trigger{runner: runner, pending: make(chan struct{}, 1), timeout: 2 * time.Minute}
}

// Notify asks for a matcher pass without blocking the caller.
func (t *Trigger) Notify() {
	if t == nil {
		return
	}
	select {
	case t.pending <- struct{}{}:
	default: // a pass is already queued
	}
}

// Start serves Notify requests until ctx is cancelled. Call in a goroutine.
func (t *Trigger) Start(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.pending:
			t.runOnce(ctx)
		}
	}
}

func (t *Trigger) runOnce(ctx context.Context) {
	runCtx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	sum, err := t.runner.Run(runCtx)
	if err != nil {
		log.Error().Err(err).Msg("mlr match (plan change) failed")
		return
	}
	logSummary("plan_change", sum)
}

func logSummary(source string, sum Summary) {
	log.Info().Str("trigger", source).
		Int("evaluated", sum.Evaluated).Int("matched", sum.Matched).
		Int("unmatched", sum.Unmatched).Int("ambiguous", sum.Ambiguous).
		Int64("cleared", sum.Cleared).Bool("skipped", sum.Skipped).
		Msg("mlr match pass completed")
}

// AfterETL runs one pass right after an MLR ETL run and logs it. Errors are
// logged, not returned: a failed match must not fail the ETL run.
func (s *Service) AfterETL(ctx context.Context) {
	sum, err := s.Run(ctx)
	if err != nil {
		log.Error().Err(err).Msg("mlr match (after ETL) failed")
		return
	}
	logSummary("etl", sum)
}
