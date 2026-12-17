package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// Lab trials live on TqmSampleRequestRepository so they share its tx (InTx).

const (
	tqmTrialCols = `t.trial_id, t.request_id, COALESCE(r.request_no, ''), t.trial_no, COALESCE(t.receipt_no, ''), t.status,
	t.supplier_id, s.code, s.name, s.is_internal, s.is_active, t.ref_name, t.ref_code, t.matching_product, t.poy_kg, t.qty_bobbin,
	t.sent_at, t.sent_by, t.accepted_at, COALESCE(t.accepted_by, ''), t.completed_at, COALESCE(t.completed_by, ''), t.note`
	tqmTrialFrom = ` FROM tqm_sample_lab_trial t JOIN tqm_sample_request r ON r.request_id = t.request_id
	JOIN tqm_sample_supplier s ON s.supplier_id = t.supplier_id`
	tqmVariantCols  = `dev_no, dev_name, shade_code, shade_name, dosing_range, mb_ldr, tr_no, result, notes`
	tqmVariantRead  = `v.variant_id, v.dev_no, v.dev_name, v.shade_code, v.shade_name, v.dosing_range, v.mb_ldr, v.tr_no, COALESCE(v.result, ''), v.notes`
	uixOpenLabTrial = "uix_tqm_sample_lab_trial_open"
)

func scanTqmTrial(s rowScanner) (*tqm.LabTrial, error) {
	var (
		t         tqm.LabTrial
		st        string
		acc, comp sql.NullTime
	)
	if err := s.Scan(&t.ID, &t.RequestID, &t.RequestNo, &t.TrialNo, &t.ReceiptNo, &st, &t.SupplierID, &t.SupplierCode,
		&t.SupplierName, &t.SupplierInternal, &t.SupplierActive, &t.RefName, &t.RefCode, &t.MatchingProduct, &t.PoyKg, &t.QtyBobbin,
		&t.SentAt, &t.SentBy, &acc, &t.AcceptedBy, &comp, &t.CompletedBy, &t.Note); err != nil {
		return nil, err
	}
	t.Status = tqm.TrialStatus(st)
	if acc.Valid {
		t.AcceptedAt = &acc.Time
	}
	if comp.Valid {
		t.CompletedAt = &comp.Time
	}
	return &t, nil
}

func scanTqmVariant(s rowScanner, extra ...any) (tqm.LabVariant, error) {
	var (
		v   tqm.LabVariant
		res string
	)
	err := s.Scan(append([]any{&v.ID, &v.DevNo, &v.DevName, &v.ShadeCode, &v.ShadeName, &v.DosingRange, &v.MbLdr, &v.TrNo,
		&res, &v.Notes}, extra...)...)
	v.Result = tqm.LabResult(res)
	return v, err
}

func tqmVariantArgs(v *tqm.LabVariant) []any {
	return []any{v.DevNo, v.DevName, v.ShadeCode, v.ShadeName, v.DosingRange, v.MbLdr, v.TrNo, nullStr(string(v.Result)), v.Notes}
}

// trialOne loads one trial with its variants; no row = (nil, nil).
func (r *TqmSampleRequestRepository) trialOne(ctx context.Context, where string, args ...any) (*tqm.LabTrial, error) {
	t, err := scanTqmTrial(r.q().QueryRowContext(ctx, `SELECT `+tqmTrialCols+tqmTrialFrom+` WHERE `+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // no row is a normal outcome (OpenTrial: no open trial)
	}
	if err != nil {
		return nil, fmt.Errorf("get tqm sample lab trial: %w", err)
	}
	if t.Variants, err = r.loadVariants(ctx, t.ID); err != nil {
		return nil, err
	}
	return t, nil
}

func (r *TqmSampleRequestRepository) loadVariants(ctx context.Context, trialID int64) ([]tqm.LabVariant, error) {
	rows, err := r.q().QueryContext(ctx, `SELECT `+tqmVariantRead+` FROM tqm_sample_lab_result v
		WHERE v.trial_id = $1 ORDER BY v.variant_id`, trialID)
	if err != nil {
		return nil, fmt.Errorf("load lab variants: %w", err)
	}
	defer closeRows(rows)
	out := []tqm.LabVariant{}
	for rows.Next() {
		v, err := scanTqmVariant(rows)
		if err != nil {
			return nil, fmt.Errorf("scan lab variant: %w", err)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetTrialForUpdate locks the owning request row, then the trial row (the
// order every writer uses), and returns the trial with its variants.
func (r *TqmSampleRequestRepository) GetTrialForUpdate(ctx context.Context, trialID int64) (*tqm.LabTrial, error) {
	if r.tx == nil {
		return nil, errors.New("GetTrialForUpdate needs InTx")
	}
	var reqID int64
	err := r.q().QueryRowContext(ctx, `SELECT request_id FROM tqm_sample_request
		WHERE request_id = (SELECT request_id FROM tqm_sample_lab_trial WHERE trial_id = $1) FOR UPDATE`, trialID).Scan(&reqID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tqm.ErrLabNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock request of lab trial: %w", err)
	}
	t, err := r.trialOne(ctx, `t.trial_id = $1 FOR UPDATE OF t`, trialID)
	if err == nil && t == nil {
		return nil, tqm.ErrLabNotFound
	}
	return t, err
}

// OpenTrial locks and returns the request's SENT/ACCEPTED trial, or nil.
func (r *TqmSampleRequestRepository) OpenTrial(ctx context.Context, requestID int64) (*tqm.LabTrial, error) {
	if r.tx == nil {
		return nil, errors.New("OpenTrial needs InTx")
	}
	return r.trialOne(ctx, `t.request_id = $1 AND t.status IN ('SENT', 'ACCEPTED') FOR UPDATE OF t`, requestID)
}

// SaveTrial inserts (ID 0) or updates the trial, then replaces its variants. A
// second open trial on the request hits uix_tqm_sample_lab_trial_open and
// becomes ErrInvalidTransition.
func (r *TqmSampleRequestRepository) SaveTrial(ctx context.Context, t *tqm.LabTrial) error {
	var err error
	if t.ID == 0 {
		err = r.q().QueryRowContext(ctx, `INSERT INTO tqm_sample_lab_trial (request_id, trial_no, status, supplier_id, ref_name,
			ref_code, matching_product, poy_kg, qty_bobbin, sent_at, sent_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
			RETURNING trial_id`, t.RequestID, t.TrialNo, string(t.Status), t.SupplierID, t.RefName, t.RefCode, t.MatchingProduct,
			t.PoyKg, t.QtyBobbin, t.SentAt, t.SentBy).Scan(&t.ID)
	} else {
		err = tqmUpdate(ctx, r.q(), `UPDATE tqm_sample_lab_trial SET status = $2, receipt_no = $3, accepted_at = $4,
			accepted_by = $5, completed_at = $6, completed_by = $7, note = $8 WHERE trial_id = $1`, tqm.ErrLabNotFound,
			t.ID, string(t.Status), nullStr(t.ReceiptNo), t.AcceptedAt, nullStr(t.AcceptedBy), t.CompletedAt,
			nullStr(t.CompletedBy), t.Note)
	}
	if err != nil {
		if _, c, ok := pgErrorInfo(err); ok && c == uixOpenLabTrial {
			return fmt.Errorf("%w: request already has an open lab trial", tqm.ErrInvalidTransition)
		}
		return fmt.Errorf("save tqm sample lab trial: %w", err)
	}
	return r.saveVariants(ctx, t.ID, t.Variants)
}

// saveVariants keeps variants with an id (updated in place, ids stay stable),
// inserts id 0, and deletes the rest. uq (trial_id, dev_no) is deferred, so
// dev numbers can be swapped inside the tx.
func (r *TqmSampleRequestRepository) saveVariants(ctx context.Context, trialID int64, vs []tqm.LabVariant) error {
	keep := make([]int64, 0, len(vs))
	for _, v := range vs {
		if v.ID > 0 {
			keep = append(keep, v.ID)
		}
	}
	if _, err := r.q().ExecContext(ctx, `DELETE FROM tqm_sample_lab_result WHERE trial_id = $1 AND NOT (variant_id = ANY($2))`,
		trialID, keep); err != nil {
		return fmt.Errorf("delete removed lab variants: %w", err)
	}
	for i := range vs {
		v := &vs[i]
		if v.ID > 0 {
			res, err := r.q().ExecContext(ctx, `UPDATE tqm_sample_lab_result SET (`+tqmVariantCols+`) = (`+placeholders(3, 9)+`)
				WHERE variant_id = $1 AND trial_id = $2`, append([]any{v.ID, trialID}, tqmVariantArgs(v)...)...)
			if err != nil {
				return fmt.Errorf("update lab variant %d: %w", v.ID, err)
			}
			k, err := res.RowsAffected()
			if err != nil {
				return fmt.Errorf("update lab variant %d result: %w", v.ID, err)
			}
			if k != 1 {
				return fmt.Errorf("%w: variant %d does not belong to trial %d", tqm.ErrInvalidInput, v.ID, trialID)
			}
			continue
		}
		if err := r.q().QueryRowContext(ctx, `INSERT INTO tqm_sample_lab_result (trial_id, `+tqmVariantCols+`)
			VALUES ($1, `+placeholders(2, 9)+`) RETURNING variant_id`, append([]any{trialID}, tqmVariantArgs(v)...)...).
			Scan(&v.ID); err != nil {
			return fmt.Errorf("insert lab variant: %w", err)
		}
	}
	return nil
}

// ListTrials returns a page of trial headers, newest first.
func (r *TqmSampleRequestRepository) ListTrials(ctx context.Context, f tqm.LabFilter) ([]*tqm.LabTrial, int64, error) {
	where, args := tqmTrialWhere(f)
	var total int64
	if err := r.q().QueryRowContext(ctx, `SELECT COUNT(*)`+tqmTrialFrom+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count tqm sample lab trials: %w", err)
	}
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := r.q().QueryContext(ctx, `SELECT `+tqmTrialCols+tqmTrialFrom+where+
		fmt.Sprintf(` ORDER BY t.trial_id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list tqm sample lab trials: %w", err)
	}
	defer closeRows(rows)
	out := []*tqm.LabTrial{}
	for rows.Next() {
		t, err := scanTqmTrial(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan tqm sample lab trial: %w", err)
		}
		out = append(out, t)
	}
	return out, total, rows.Err()
}

func tqmTrialWhere(f tqm.LabFilter) (string, []any) {
	var (
		conds []string
		args  []any
	)
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	if s := strings.TrimSpace(f.Search); s != "" {
		add(`(t.trial_no ILIKE $%[1]d ESCAPE '\' OR t.receipt_no ILIKE $%[1]d ESCAPE '\' OR r.request_no ILIKE $%[1]d ESCAPE '\'
			OR t.ref_name ILIKE $%[1]d ESCAPE '\' OR t.ref_code ILIKE $%[1]d ESCAPE '\')`, "%"+escapeLikePattern(s)+"%")
	}
	if f.Status != "" {
		add(`t.status = $%d`, string(f.Status))
	}
	if f.SupplierID > 0 {
		add(`t.supplier_id = $%d`, f.SupplierID)
	}
	if f.InternalOnly {
		conds = append(conds, `s.is_internal`)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// TrialsByRequest returns every trial of a request with its variants, oldest first.
func (r *TqmSampleRequestRepository) TrialsByRequest(ctx context.Context, requestID int64) ([]*tqm.LabTrial, error) {
	rows, err := r.q().QueryContext(ctx, `SELECT `+tqmTrialCols+tqmTrialFrom+` WHERE t.request_id = $1 ORDER BY t.trial_id`, requestID)
	if err != nil {
		return nil, fmt.Errorf("list lab trials of request: %w", err)
	}
	out := []*tqm.LabTrial{}
	for rows.Next() {
		t, err := scanTqmTrial(rows)
		if err != nil {
			closeRows(rows)
			return nil, fmt.Errorf("scan tqm sample lab trial: %w", err)
		}
		out = append(out, t)
	}
	closeRows(rows) // before loading variants: one connection inside a tx
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list lab trials of request: %w", err)
	}
	for _, t := range out {
		if t.Variants, err = r.loadVariants(ctx, t.ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// VariantByID returns a variant and the request id of its trial.
func (r *TqmSampleRequestRepository) VariantByID(ctx context.Context, id int64) (*tqm.LabVariant, int64, error) {
	var reqID int64
	v, err := scanTqmVariant(r.q().QueryRowContext(ctx, `SELECT `+tqmVariantRead+`, t.request_id FROM tqm_sample_lab_result v
		JOIN tqm_sample_lab_trial t ON t.trial_id = v.trial_id WHERE v.variant_id = $1`, id), &reqID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, tqm.ErrLabNotFound
	}
	if err != nil {
		return nil, 0, fmt.Errorf("get lab variant: %w", err)
	}
	return &v, reqID, nil
}
