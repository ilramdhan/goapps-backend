package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
)

// sqlStateFKViolation is SQLSTATE 23503 (foreign_key_violation).
const sqlStateFKViolation = "23503"

// KypDocumentRepository implements kyp.DocumentRepository (K004).
type KypDocumentRepository struct{ db *DB }

// NewKypDocumentRepository creates the repository.
func NewKypDocumentRepository(db *DB) *KypDocumentRepository {
	return &KypDocumentRepository{db: db}
}

var _ kyp.DocumentRepository = (*KypDocumentRepository)(nil)

// kypMapWriteErr maps constraint violations of a document write to domain errors.
func kypMapWriteErr(err error) error {
	state, constraint, ok := pgErrorInfo(err)
	switch {
	case ok && state == sqlStateUniqueViolation && constraint == "uq_kyp_head_name":
		return kyp.ErrKypNameExists
	case ok && state == sqlStateUniqueViolation && (strings.HasPrefix(constraint, "uq_kyp_step_input_") || constraint == "uq_kyp_material_source"):
		return kyp.ErrDuplicateInput
	case ok && state == sqlStateFKViolation:
		return kypFKError(constraint)
	default:
		return err
	}
}

// kypFKNames maps FK constraints of the kyp_* tables to the field the client sent, so the
// error names the field instead of the database constraint.
var kypFKNames = map[string]string{
	"kyp_revision_classification_code_fkey": "classification_code",
	"kyp_material_material_type_code_fkey":  "material_type_code",
	"kyp_step_process_type_code_fkey":       "process_type_code",
	"kyp_step_machine_machine_id_fkey":      "machine_id",
}

func kypFKError(constraint string) error {
	if field, ok := kypFKNames[constraint]; ok {
		return fmt.Errorf("%w: %s", kyp.ErrUnknownMasterCode, field)
	}
	return kyp.ErrUnknownMasterCode
}

// nullIfEmpty stores "" as NULL for the nullable text columns.
func nullIfEmpty(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

// trimDecimal renders a NUMERIC text without trailing fractional zeros ("2.000" -> "2").
func trimDecimal(ns sql.NullString) string {
	if !ns.Valid {
		return ""
	}
	s := ns.String
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// Create inserts the head and its empty DRAFT revision 0 in one transaction.
func (r *KypDocumentRepository) Create(ctx context.Context, name string, h kyp.Header, actor string) (*kyp.Document, error) {
	var id int64
	err := r.db.Transaction(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `INSERT INTO kyp_head (name, created_by) VALUES ($1, $2) RETURNING kyp_id`,
			name, actor).Scan(&id); err != nil {
			return kypMapWriteErr(err)
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO kyp_revision (kyp_id, rev_no, status, classification_code,
			development_date, product_description, product_desc_display, sr_no, customer_code, customer_name, created_by)
			VALUES ($1, 0, 'DRAFT', $2, $3, $4, $5, $6, $7, $8, $9)`,
			id, nullIfEmpty(h.ClassificationCode), nullIfEmpty(h.DevelopmentDate), h.ProductDescription,
			nullIfEmpty(h.ProductDescDisplay), nullIfEmpty(h.SrNo), nullIfEmpty(h.CustomerCode), nullIfEmpty(h.CustomerName), actor)
		if err != nil {
			return kypMapWriteErr(err)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("create kyp: %w", err)
	}
	doc, _, err := r.Get(ctx, id)
	return doc, err
}

// kypDocSelect selects a head with a summary of its newest revision (lr).
const kypDocSelect = `
SELECT h.kyp_id, h.name, COALESCE(h.duplicated_from_kyp_id, 0), COALESCE(src.name, ''), COALESCE(h.duplicate_note, ''),
       lr.rev_no, lr.status,
       EXISTS (SELECT 1 FROM kyp_revision d WHERE d.kyp_id = h.kyp_id AND d.status = 'DRAFT'),
       (SELECT COUNT(*) FROM kyp_revision c WHERE c.kyp_id = h.kyp_id),
       COALESCE(lr.classification_code, ''), COALESCE(cl.name, ''),
       COALESCE(lr.customer_code, ''), COALESCE(lr.customer_name, ''), lr.product_description,
       COALESCE(to_char(lr.development_date, 'YYYY-MM-DD'), ''),
       h.created_at, h.created_by, h.updated_at, h.updated_by
FROM kyp_head h
JOIN LATERAL (SELECT * FROM kyp_revision x WHERE x.kyp_id = h.kyp_id ORDER BY x.rev_no DESC LIMIT 1) lr ON TRUE
LEFT JOIN kyp_classification cl ON cl.code = lr.classification_code
LEFT JOIN kyp_head src ON src.kyp_id = h.duplicated_from_kyp_id`

func scanKypDocument(r rowScanner) (*kyp.Document, error) {
	var (
		d      kyp.Document
		status string
		a      kypAudit
	)
	if err := r.Scan(&d.ID, &d.Name, &d.DuplicatedFromID, &d.DuplicatedFromName, &d.DuplicateNote,
		&d.LatestRevNo, &status, &d.HasDraft, &d.RevisionCount,
		&d.ClassificationCode, &d.ClassificationName, &d.CustomerCode, &d.CustomerName, &d.ProductDescription,
		&d.DevelopmentDate, &a.createdAt, &a.createdBy, &a.updatedAt, &a.updatedBy); err != nil {
		return nil, err
	}
	d.LatestStatus = kyp.RevisionStatus(status)
	d.Audit = a.domain()
	return &d, nil
}

var kypDocSortCols = map[string]string{
	"name": "lower(h.name)", "classification": "lr.classification_code", "customer": "lr.customer_name",
	"status": "lr.status", sortKeyCreatedAt: "h.created_at", "updated_at": "COALESCE(h.updated_at, h.created_at)",
}

func kypDocWhere(f kyp.DocumentFilter) (string, []any) {
	where, args := " WHERE TRUE", []any{}
	if f.Search != "" {
		args = append(args, "%"+escapeLikePattern(f.Search)+"%")
		where += fmt.Sprintf(` AND (h.name ILIKE $%[1]d ESCAPE '\' OR lr.product_description ILIKE $%[1]d ESCAPE '\')`, len(args))
	}
	if f.ClassificationCode != "" {
		args = append(args, f.ClassificationCode)
		where += fmt.Sprintf(" AND lr.classification_code = $%d", len(args))
	}
	if f.Status != "" {
		args = append(args, string(f.Status))
		where += fmt.Sprintf(" AND lr.status = $%d", len(args))
	}
	if f.Customer != "" {
		args = append(args, f.Customer, "%"+escapeLikePattern(f.Customer)+"%")
		where += fmt.Sprintf(` AND (lower(lr.customer_code) = lower($%d) OR lr.customer_name ILIKE $%d ESCAPE '\')`, len(args)-1, len(args))
	}
	return where, args
}

// List returns a page of KYPs with their newest revision summary (PRD F2.5).
func (r *KypDocumentRepository) List(ctx context.Context, f kyp.DocumentFilter) ([]*kyp.Document, int64, error) {
	where, args := kypDocWhere(f)
	var total int64
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM kyp_head h
		JOIN LATERAL (SELECT * FROM kyp_revision x WHERE x.kyp_id = h.kyp_id ORDER BY x.rev_no DESC LIMIT 1) lr ON TRUE`+where,
		args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count kyp: %w", err)
	}
	col := "COALESCE(h.updated_at, h.created_at)"
	if mapped, ok := kypDocSortCols[f.SortBy]; ok {
		col = mapped
	}
	dir := sortDESC
	if strings.EqualFold(f.SortOrder, "asc") || (f.SortOrder == "" && f.SortBy == "name") {
		dir = sortASC
	}
	args = append(args, f.PageSize, f.Offset())
	rows, err := r.db.QueryContext(ctx, fmt.Sprintf(`%s%s ORDER BY %s %s NULLS LAST, h.kyp_id %s LIMIT $%d OFFSET $%d`,
		kypDocSelect, where, col, dir, dir, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list kyp: %w", err)
	}
	defer closeRows(rows)
	items := make([]*kyp.Document, 0, f.PageSize)
	for rows.Next() {
		d, err := scanKypDocument(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan kyp: %w", err)
		}
		items = append(items, d)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate kyp: %w", err)
	}
	return items, total, nil
}

// Get returns one KYP and its revision history, newest first.
func (r *KypDocumentRepository) Get(ctx context.Context, kypID int64) (*kyp.Document, []kyp.RevisionSummary, error) {
	d, err := scanKypDocument(r.db.QueryRowContext(ctx, kypDocSelect+` WHERE h.kyp_id = $1`, kypID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, kyp.ErrKypNotFound
	}
	if err != nil {
		return nil, nil, fmt.Errorf("get kyp: %w", err)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT revision_id, rev_no, status, released_at, COALESCE(released_by, ''), notes,
		`+kypAuditCols+` FROM kyp_revision WHERE kyp_id = $1 ORDER BY rev_no DESC`, kypID)
	if err != nil {
		return nil, nil, fmt.Errorf("list kyp revisions: %w", err)
	}
	defer closeRows(rows)
	revs := make([]kyp.RevisionSummary, 0, d.RevisionCount)
	for rows.Next() {
		var (
			s        kyp.RevisionSummary
			status   string
			released sql.NullTime
			a        kypAudit
		)
		if err := rows.Scan(&s.ID, &s.RevNo, &status, &released, &s.ReleasedBy, &s.Notes,
			&a.createdAt, &a.createdBy, &a.updatedAt, &a.updatedBy); err != nil {
			return nil, nil, fmt.Errorf("scan kyp revision: %w", err)
		}
		s.Status, s.ReleasedAt, s.Audit = kyp.RevisionStatus(status), nullTimePtr(released), a.domain()
		revs = append(revs, s)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate kyp revisions: %w", err)
	}
	return d, revs, nil
}

// touchHead stamps the head audit after a content change.
func touchHead(ctx context.Context, tx *sql.Tx, kypID int64, actor string, at time.Time) error {
	if _, err := tx.ExecContext(ctx, `UPDATE kyp_head SET updated_at = $2, updated_by = $3 WHERE kyp_id = $1`,
		kypID, at, actor); err != nil {
		return fmt.Errorf("touch kyp head: %w", err)
	}
	return nil
}
