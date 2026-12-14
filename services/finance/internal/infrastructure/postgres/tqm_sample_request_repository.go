package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// TqmSampleRequestRepository implements tqmsample.Repository and, bound to a tx
// inside InTx, tqmsample.TxRepository.
type TqmSampleRequestRepository struct {
	db *DB
	tx *sql.Tx
}

// NewTqmSampleRequestRepository creates the repository.
func NewTqmSampleRequestRepository(db *DB) *TqmSampleRequestRepository {
	return &TqmSampleRequestRepository{db: db}
}

var (
	_ tqm.Repository   = (*TqmSampleRequestRepository)(nil)
	_ tqm.TxRepository = (*TqmSampleRequestRepository)(nil)
)

func (r *TqmSampleRequestRepository) q() tqmQueryer {
	if r.tx != nil {
		return r.tx
	}
	return r.db
}

// InTx runs fn with a repository bound to one transaction.
func (r *TqmSampleRequestRepository) InTx(ctx context.Context, fn func(tqm.TxRepository) error) error {
	if r.tx != nil {
		return fn(r)
	}
	return r.db.Transaction(ctx, func(tx *sql.Tx) error {
		return fn(&TqmSampleRequestRepository{db: r.db, tx: tx})
	})
}

const tqmRequestCols = `r.request_id, r.type, COALESCE(r.request_no, ''), r.status, r.revision,
	COALESCE(r.customer_code, ''), r.customer_name, COALESCE(r.parent_id, 0), COALESCE(r.source_request_id, 0),
	COALESCE(r.source_variant_id, 0), r.requester_user_id, r.requester_name, COALESCE(r.approver_user_id, ''),
	COALESCE(r.approver_name, ''), r.submitted_at, r.decided_at, r.created_at, r.created_by, r.updated_at, r.updated_by`

func scanTqmRequest(s rowScanner) (*tqm.Request, error) {
	var (
		r         tqm.Request
		sub, dec  sql.NullTime
		upd       sql.NullTime
		updBy     sql.NullString
		typ, stat string
	)
	if err := s.Scan(&r.ID, &typ, &r.RequestNo, &stat, &r.Revision, &r.CustomerCode, &r.CustomerName, &r.ParentID,
		&r.SourceRequestID, &r.SourceVariantID, &r.RequesterUserID, &r.RequesterName, &r.ApproverUserID, &r.ApproverName,
		&sub, &dec, &r.CreatedAt, &r.CreatedBy, &upd, &updBy); err != nil {
		return nil, err
	}
	r.Type, r.Status = tqm.Type(typ), tqm.Status(stat)
	if sub.Valid {
		r.SubmittedAt = &sub.Time
	}
	if dec.Valid {
		r.DecidedAt = &dec.Time
	}
	if upd.Valid {
		r.UpdatedAt = &upd.Time
	}
	if updBy.Valid {
		r.UpdatedBy = &updBy.String
	}
	return &r, nil
}

func (r *TqmSampleRequestRepository) get(ctx context.Context, id int64, lock bool) (*tqm.Request, error) {
	query := `SELECT ` + tqmRequestCols + ` FROM tqm_sample_request r WHERE r.request_id = $1`
	if lock {
		query += ` FOR UPDATE`
	}
	req, err := scanTqmRequest(r.q().QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tqm.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get tqm sample request: %w", err)
	}
	if err := r.loadDetail(ctx, req); err != nil {
		return nil, err
	}
	return req, nil
}

// GetByID returns the request with its detail.
func (r *TqmSampleRequestRepository) GetByID(ctx context.Context, id int64) (*tqm.Request, error) {
	return r.get(ctx, id, false)
}

// GetForUpdate returns the request with its detail and locks the header row
// until the tx ends, so two concurrent transitions serialize on it.
func (r *TqmSampleRequestRepository) GetForUpdate(ctx context.Context, id int64) (*tqm.Request, error) {
	if r.tx == nil {
		return nil, errors.New("GetForUpdate needs InTx")
	}
	return r.get(ctx, id, true)
}

// NextNo bumps the doc counter inside the current tx.
func (r *TqmSampleRequestRepository) NextNo(ctx context.Context, kind string, year int) (int, error) {
	return tqmNextNo(ctx, r.q(), kind, year)
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// Save inserts (ID 0) or updates the header, then replaces the detail. The
// immutable columns (type, requester, parent, source, created_*) are written
// only on insert.
func (r *TqmSampleRequestRepository) Save(ctx context.Context, req *tqm.Request) error {
	var err error
	if req.ID == 0 {
		err = r.q().QueryRowContext(ctx, `INSERT INTO tqm_sample_request (type, request_no, status, revision, customer_code,
			customer_name, is_prospect, parent_id, source_request_id, source_variant_id, requester_user_id, requester_name,
			approver_user_id, approver_name, submitted_at, decided_at, created_at, created_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18) RETURNING request_id`,
			string(req.Type), nullStr(req.RequestNo), string(req.Status), req.Revision, nullStr(req.CustomerCode),
			req.CustomerName, req.IsProspect(), nullID(req.ParentID), nullID(req.SourceRequestID), nullID(req.SourceVariantID),
			req.RequesterUserID, req.RequesterName, nullStr(req.ApproverUserID), nullStr(req.ApproverName),
			req.SubmittedAt, req.DecidedAt, req.CreatedAt, req.CreatedBy).Scan(&req.ID)
		if err != nil {
			return fmt.Errorf("insert tqm sample request: %w", err)
		}
	} else {
		err = tqmUpdate(ctx, r.q(), `UPDATE tqm_sample_request SET request_no = $2, status = $3, revision = $4,
			customer_code = $5, customer_name = $6, is_prospect = $7, approver_user_id = $8, approver_name = $9,
			submitted_at = $10, decided_at = $11, updated_at = $12, updated_by = $13 WHERE request_id = $1`, tqm.ErrNotFound,
			req.ID, nullStr(req.RequestNo), string(req.Status), req.Revision, nullStr(req.CustomerCode), req.CustomerName,
			req.IsProspect(), nullStr(req.ApproverUserID), nullStr(req.ApproverName), req.SubmittedAt, req.DecidedAt,
			req.UpdatedAt, req.UpdatedBy)
		if err != nil {
			return err
		}
	}
	return r.saveDetail(ctx, req)
}

// AddHistory appends a history row.
func (r *TqmSampleRequestRepository) AddHistory(ctx context.Context, h tqm.HistoryEntry) error {
	var snap any
	if h.Snapshot != nil {
		snap = string(h.Snapshot)
	}
	_, err := r.q().ExecContext(ctx, `INSERT INTO tqm_sample_request_history (request_id, action, from_status, to_status,
		revision, actor_user_id, actor_name, note, snapshot) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb)`,
		h.RequestID, string(h.Action), nullStr(string(h.FromStatus)), string(h.ToStatus), h.Revision, h.ActorUserID,
		h.ActorName, h.Note, snap)
	if err != nil {
		return fmt.Errorf("add tqm sample request history: %w", err)
	}
	return nil
}

// ListHistory returns the history of a request, oldest first.
func (r *TqmSampleRequestRepository) ListHistory(ctx context.Context, requestID int64) ([]tqm.HistoryEntry, error) {
	rows, err := r.q().QueryContext(ctx, `SELECT history_id, request_id, action, COALESCE(from_status, ''), to_status,
		revision, actor_user_id, actor_name, note, snapshot, created_at FROM tqm_sample_request_history
		WHERE request_id = $1 ORDER BY created_at, history_id`, requestID)
	if err != nil {
		return nil, fmt.Errorf("list tqm sample request history: %w", err)
	}
	defer closeRows(rows)
	out := []tqm.HistoryEntry{}
	for rows.Next() {
		var (
			h             tqm.HistoryEntry
			act, from, to string
			snap          []byte
		)
		if err := rows.Scan(&h.ID, &h.RequestID, &act, &from, &to, &h.Revision, &h.ActorUserID, &h.ActorName,
			&h.Note, &snap, &h.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan tqm sample request history: %w", err)
		}
		h.Action, h.FromStatus, h.ToStatus, h.Snapshot = tqm.Action(act), tqm.Status(from), tqm.Status(to), snap
		out = append(out, h)
	}
	return out, rows.Err()
}

// ShadeExists reports whether cost_erp_shade has this id.
func (r *TqmSampleRequestRepository) ShadeExists(ctx context.Context, id int64) (bool, error) {
	var ok bool
	if err := r.q().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM cost_erp_shade WHERE ces_shade_id = $1)`, id).
		Scan(&ok); err != nil {
		return false, fmt.Errorf("check shade: %w", err)
	}
	return ok, nil
}

var tqmRequestSort = map[string]string{
	"request_no": "r.request_no", "customer": "r.customer_name", "status": "r.status", "type": "r.type",
	"created_at": "r.created_at", "updated_at": "r.updated_at",
}

// List returns a page of request headers; no per-user read filter (Decision 2).
func (r *TqmSampleRequestRepository) List(ctx context.Context, f tqm.ListFilter) ([]*tqm.Request, int64, error) {
	where, args := tqmRequestWhere(f)
	from := ` FROM tqm_sample_request r LEFT JOIN tqm_sample_request_color c ON c.request_id = r.request_id` + where
	var total int64
	if err := r.q().QueryRowContext(ctx, `SELECT COUNT(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count tqm sample requests: %w", err)
	}
	col, ok := tqmRequestSort[f.SortBy]
	if !ok {
		col = "r.created_at"
	}
	dir := "DESC"
	if strings.EqualFold(f.SortOrder, "asc") {
		dir = "ASC"
	}
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := r.q().QueryContext(ctx, `SELECT `+tqmRequestCols+from+fmt.Sprintf(` ORDER BY %s %s, r.request_id DESC LIMIT $%d OFFSET $%d`,
		col, dir, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list tqm sample requests: %w", err)
	}
	defer closeRows(rows)
	out := []*tqm.Request{}
	for rows.Next() {
		req, err := scanTqmRequest(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan tqm sample request: %w", err)
		}
		out = append(out, req)
	}
	return out, total, rows.Err()
}

func tqmRequestWhere(f tqm.ListFilter) (string, []any) {
	var (
		conds []string
		args  []any
	)
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	if s := strings.TrimSpace(f.Search); s != "" {
		add(`(r.request_no ILIKE $%[1]d ESCAPE '\' OR r.customer_name ILIKE $%[1]d ESCAPE '\' OR r.customer_code ILIKE $%[1]d ESCAPE '\' OR c.product ILIKE $%[1]d ESCAPE '\')`,
			"%"+escapeLikePattern(s)+"%")
	}
	if f.Type != "" {
		add(`r.type = $%d`, string(f.Type))
	}
	if f.Status != "" {
		add(`r.status = $%d`, string(f.Status))
	}
	if f.CustomerCode != "" {
		add(`LOWER(r.customer_code) = LOWER($%d)`, f.CustomerCode)
	}
	if f.DateFrom != "" {
		add(`r.created_at >= $%d::date`, f.DateFrom)
	}
	if f.DateTo != "" {
		add(`r.created_at < $%d::date + 1`, f.DateTo)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}
