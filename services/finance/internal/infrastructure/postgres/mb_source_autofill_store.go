package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbsourceautofill"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbsource"
)

// MBSourceAutoFillStore implements mbsourceautofill.Store.
type MBSourceAutoFillStore struct{ db *DB }

// NewMBSourceAutoFillStore creates the store.
func NewMBSourceAutoFillStore(db *DB) *MBSourceAutoFillStore { return &MBSourceAutoFillStore{db: db} }

// ownLiveFGSpin: the product owns a live FG spin of its own shade (pointer-less eligibility).
const ownLiveFGSpin = `EXISTS (SELECT 1 FROM mst_mb_spin o WHERE o.mbs_fg_product_id = m.cpm_product_sys_id
  AND o.deleted_at IS NULL AND o.mbs_is_active AND o.mbs_superseded_by_spin_id IS NULL
  AND UPPER(TRIM(o.mbs_shade_code)) = UPPER(TRIM(m.cpm_shade_code)))`

var (
	_ mbsourceautofill.Store            = (*MBSourceAutoFillStore)(nil)
	_ mbsourceautofill.ShadeRelinkStore = (*MBSourceAutoFillStore)(nil)
)

// ListTargetsByShades returns unlocked, non-MB products whose UPPER(TRIM(shade)) is in
// shades (already normalized) that either have an MB_SP_CODE spin pointer or (pointer-less)
// own a live FG spin of their shade, with the pointed spin's liveness (deleted_at NULL,
// active, not superseded; a missing spin = not live), text and FG product.
func (s *MBSourceAutoFillStore) ListTargetsByShades(ctx context.Context, shades []string) ([]mbsourceautofill.Target, error) {
	if len(shades) == 0 {
		return nil, nil
	}
	const q = `
SELECT m.cpm_product_sys_id, m.cpm_shade_code, c.cpp_value_mb_spin_id,
       COALESCE(c.cpp_value_text, ''), sp.mbs_fg_product_id,
       (sp.mbs_id IS NOT NULL AND sp.deleted_at IS NULL AND sp.mbs_is_active
        AND sp.mbs_superseded_by_spin_id IS NULL)
FROM cost_product_master m
JOIN cost_product_type t ON t.cpt_type_id = m.cpm_product_type_id
LEFT JOIN (SELECT cc.* FROM cost_product_parameter cc
            JOIN mst_parameter p ON p.id = cc.cpp_param_id AND p.param_code = $2 AND p.deleted_at IS NULL) c
       ON c.cpp_product_sys_id = m.cpm_product_sys_id
LEFT JOIN mst_mb_spin sp ON sp.mbs_id = c.cpp_value_mb_spin_id
WHERE UPPER(TRIM(m.cpm_shade_code)) = ANY($1)
  AND NOT m.cpm_is_locked
  AND t.cpt_type_code <> 'MB'
  AND (c.cpp_value_mb_spin_id IS NOT NULL OR ` + ownLiveFGSpin + `)
ORDER BY m.cpm_product_sys_id`
	rows, err := s.db.QueryContext(ctx, q, pq.Array(shades), mbsource.ParamSPCode)
	if err != nil {
		return nil, fmt.Errorf("list relink targets by shade: %w", err)
	}
	defer closeRows(rows)
	var out []mbsourceautofill.Target
	for rows.Next() {
		var (
			t    mbsourceautofill.Target
			spin sql.Null[uuid.UUID]
			fgp  sql.NullInt64
		)
		if err := rows.Scan(&t.ProductSysID, &t.Shade, &spin, &t.CurrentText, &fgp, &t.CurrentLive); err != nil {
			return nil, fmt.Errorf("scan relink target: %w", err)
		}
		if spin.Valid {
			t.CurrentSpinID = &spin.V
		}
		if fgp.Valid {
			t.CurrentFgProductID = &fgp.Int64
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// LockShades takes pg_advisory_xact_lock per shade (sorted) in one transaction that stays
// open until release. Production runs >=2 replicas, so the lock must be DB-level; a
// transaction-level lock is PgBouncer-transaction-pooling safe (session locks are not).
// ponytail: holds one pooled connection for the whole run (<=5 min timeout); if that hurts,
// lock per shade batch instead.
func (s *MBSourceAutoFillStore) LockShades(ctx context.Context, shades []string) (func(), error) {
	keys := append([]string(nil), shades...)
	sort.Strings(keys)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin lock tx: %w", err)
	}
	for _, k := range keys {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "mb_relink:"+k); err != nil {
			rollbackQuiet(tx)
			return nil, fmt.Errorf("advisory lock %q: %w", k, err)
		}
	}
	return func() { rollbackQuiet(tx) }, nil
}

// rollbackQuiet rolls back a read-only lock tx; nothing to lose on failure.
func rollbackQuiet(tx *sql.Tx) {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		_ = err
	}
}

// HeadSpinShades returns the distinct normalized shades of the live (not deleted) spins of
// one MB head, active or not: a deactivation must re-link products away from them.
func (s *MBSourceAutoFillStore) HeadSpinShades(ctx context.Context, headID uuid.UUID) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT UPPER(TRIM(mbs_shade_code)) FROM mst_mb_spin
		WHERE mbs_mbh_id = $1 AND deleted_at IS NULL AND COALESCE(TRIM(mbs_shade_code), '') <> ''`, headID)
	if err != nil {
		return nil, fmt.Errorf("list head spin shades: %w", err)
	}
	defer closeRows(rows)
	var out []string
	for rows.Next() {
		var sh string
		if err := rows.Scan(&sh); err != nil {
			return nil, fmt.Errorf("scan head spin shade: %w", err)
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

// HeadSpinIDs returns the ids of the live (not deleted) spins of one MB head.
func (s *MBSourceAutoFillStore) HeadSpinIDs(ctx context.Context, headID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT mbs_id FROM mst_mb_spin WHERE mbs_mbh_id = $1 AND deleted_at IS NULL`, headID)
	if err != nil {
		return nil, fmt.Errorf("list head spin ids: %w", err)
	}
	defer closeRows(rows)
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan head spin id: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func scanTargets(rows *sql.Rows) ([]mbsourceautofill.Target, error) {
	defer closeRows(rows)
	var out []mbsourceautofill.Target
	for rows.Next() {
		var t mbsourceautofill.Target
		if err := rows.Scan(&t.ProductSysID, &t.Shade); err != nil {
			return nil, fmt.Errorf("scan mb source target: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListTargets returns unlocked, non-MB products with a shade whose MB_SP_CODE has no value.
func (s *MBSourceAutoFillStore) ListTargets(ctx context.Context, ids []int64) ([]mbsourceautofill.Target, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	const q = `
SELECT m.cpm_product_sys_id, m.cpm_shade_code
FROM cost_product_master m
JOIN cost_product_type t ON t.cpt_type_id = m.cpm_product_type_id
WHERE m.cpm_product_sys_id = ANY($1)
  AND NOT m.cpm_is_locked
  AND t.cpt_type_code <> 'MB'
  AND COALESCE(TRIM(m.cpm_shade_code), '') <> ''
  AND NOT EXISTS (
    SELECT 1 FROM cost_product_parameter c
    JOIN mst_parameter p ON p.id = c.cpp_param_id AND p.param_code = $2 AND p.deleted_at IS NULL
    WHERE c.cpp_product_sys_id = m.cpm_product_sys_id
      AND COALESCE(c.cpp_value_text, '') <> '')`
	rows, err := s.db.QueryContext(ctx, q, pq.Array(ids), mbsource.ParamSPCode)
	if err != nil {
		return nil, fmt.Errorf("list mb source targets: %w", err)
	}
	return scanTargets(rows)
}

// Apply attaches the MB_SP_CODE group to the product and writes the empty values, in one tx.
func (s *MBSourceAutoFillStore) Apply(ctx context.Context, ps mbsourceautofill.ParamSet, plan mbsourceautofill.Plan, actor string) (err error) {
	if actor == "" {
		actor = mbsource.FilledBy
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if err != nil {
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				_ = rbErr
			}
		}
	}()

	const attach = `INSERT INTO cost_product_applicable_param (capp_product_sys_id, capp_param_id, capp_is_required, capp_created_by)
	                VALUES ($1, $2, FALSE, $3) ON CONFLICT (capp_product_sys_id, capp_param_id) DO NOTHING`
	// Value write: new row, or fill an existing row ONLY when it is still empty text.
	const put = `INSERT INTO cost_product_parameter
	   (cpp_product_sys_id, cpp_param_id, cpp_value_numeric, cpp_value_text, cpp_value_mb_spin_id,
	    cpp_filled_by, cpp_created_by)
	 VALUES ($1, $2, $3, $4, $5, $6, $6)
	 ON CONFLICT (cpp_product_sys_id, cpp_param_id) DO UPDATE SET
	    cpp_value_numeric = EXCLUDED.cpp_value_numeric, cpp_value_text = EXCLUDED.cpp_value_text,
	    cpp_value_mb_spin_id = EXCLUDED.cpp_value_mb_spin_id,
	    cpp_filled_at = NOW(), cpp_filled_by = EXCLUDED.cpp_filled_by,
	    cpp_updated_at = NOW(), cpp_updated_by = EXCLUDED.cpp_filled_by
	 WHERE cost_product_parameter.cpp_value_numeric IS NULL
	   AND cost_product_parameter.cpp_value_flag IS NULL
	   AND COALESCE(cost_product_parameter.cpp_value_text, '') = ''`

	attachIDs := []uuid.UUID{ps.TriggerID}
	for _, id := range ps.Children {
		attachIDs = append(attachIDs, id)
	}
	for _, id := range attachIDs {
		if _, err = tx.ExecContext(ctx, attach, plan.ProductSysID, id, actor); err != nil {
			return fmt.Errorf("attach capp: %w", err)
		}
	}
	if err = writeMBSourceValues(ctx, tx, put, ps, plan); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// writeMBSourceValues writes MB_SP_CODE (+ spin companion id) and each non-empty child.
func writeMBSourceValues(ctx context.Context, tx *sql.Tx, put string, ps mbsourceautofill.ParamSet, plan mbsourceautofill.Plan) error {
	res := plan.Resolution
	var spinID interface{}
	if res.SpinID != nil {
		spinID = *res.SpinID
	}
	if _, err := tx.ExecContext(ctx, put, plan.ProductSysID, ps.TriggerID, nil, res.SPCode, spinID, mbsource.FilledBy); err != nil {
		return fmt.Errorf("write %s: %w", mbsource.ParamSPCode, err)
	}
	for code, v := range res.Children {
		pid, ok := ps.Children[code]
		if !ok {
			continue
		}
		var num, txt interface{}
		switch {
		case v.Num != nil:
			num = *v.Num
		case v.Text != nil && *v.Text != "":
			txt = *v.Text
		default:
			continue
		}
		if _, err := tx.ExecContext(ctx, put, plan.ProductSysID, pid, num, txt, nil, mbsource.FilledBy); err != nil {
			return fmt.Errorf("write %s: %w", code, err)
		}
	}
	return nil
}
