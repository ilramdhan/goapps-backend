package postgres

import (
	"context"
	"fmt"
)

// tqmNextNo bumps the (kind, period) counter and returns the new value (TQ-03).
// The row lock taken by the upsert serializes concurrent submitters, and the
// bump rolls back with the caller's tx, so a failed submit consumes nothing.
func tqmNextNo(ctx context.Context, q tqmQueryer, kind string, year int) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `INSERT INTO tqm_sample_doc_counter (doc_kind, period_key, last_no)
		VALUES ($1, $2, 1)
		ON CONFLICT (doc_kind, period_key) DO UPDATE
		SET last_no = tqm_sample_doc_counter.last_no + 1, updated_at = NOW()
		RETURNING last_no`, kind, year).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("next tqm sample number %s/%d: %w", kind, year, err)
	}
	return n, nil
}
