package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/rs/zerolog/log"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// TqmSampleAttachmentRepository implements tqm.AttachmentRepository.
type TqmSampleAttachmentRepository struct{ db *DB }

// NewTqmSampleAttachmentRepository creates the repository.
func NewTqmSampleAttachmentRepository(db *DB) *TqmSampleAttachmentRepository {
	return &TqmSampleAttachmentRepository{db: db}
}

var _ tqm.AttachmentRepository = (*TqmSampleAttachmentRepository)(nil)

const tqmAttachmentCols = `attachment_id, request_id, COALESCE(variant_id, 0), filename, mime_type, size_bytes, storage_key, uploaded_by, created_at`

func scanTqmAttachment(s rowScanner) (*tqm.Attachment, error) {
	var a tqm.Attachment
	if err := s.Scan(&a.ID, &a.RequestID, &a.VariantID, &a.Filename, &a.MimeType, &a.SizeBytes, &a.StorageKey, &a.UploadedBy, &a.CreatedAt); err != nil {
		return nil, err
	}
	return &a, nil
}

// CreateAttachment inserts the row; variant 0 is stored as NULL.
func (r *TqmSampleAttachmentRepository) CreateAttachment(ctx context.Context, a *tqm.Attachment) error {
	var variant sql.NullInt64
	if a.VariantID != 0 {
		variant = sql.NullInt64{Int64: a.VariantID, Valid: true}
	}
	err := r.db.QueryRowContext(ctx, `INSERT INTO tqm_sample_attachment
		(request_id, variant_id, filename, mime_type, size_bytes, storage_key, uploaded_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING attachment_id, created_at`,
		a.RequestID, variant, a.Filename, a.MimeType, a.SizeBytes, a.StorageKey, a.UploadedBy).Scan(&a.ID, &a.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert tqm sample attachment: %w", err)
	}
	return nil
}

// GetAttachment returns one attachment, or ErrAttachmentNotFound.
func (r *TqmSampleAttachmentRepository) GetAttachment(ctx context.Context, id int64) (*tqm.Attachment, error) {
	a, err := scanTqmAttachment(r.db.QueryRowContext(ctx, `SELECT `+tqmAttachmentCols+` FROM tqm_sample_attachment WHERE attachment_id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tqm.ErrAttachmentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get tqm sample attachment: %w", err)
	}
	return a, nil
}

// ListAttachments returns the request's attachments, oldest first.
func (r *TqmSampleAttachmentRepository) ListAttachments(ctx context.Context, requestID int64) ([]*tqm.Attachment, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+tqmAttachmentCols+` FROM tqm_sample_attachment
		WHERE request_id = $1 ORDER BY created_at, attachment_id`, requestID)
	if err != nil {
		return nil, fmt.Errorf("list tqm sample attachments: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			log.Warn().Err(cerr).Msg("tqm sample attachment: close rows")
		}
	}()
	var out []*tqm.Attachment
	for rows.Next() {
		a, err := scanTqmAttachment(rows)
		if err != nil {
			return nil, fmt.Errorf("scan tqm sample attachment: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list tqm sample attachments: %w", err)
	}
	return out, nil
}

// DeleteAttachment removes the row, or returns ErrAttachmentNotFound.
func (r *TqmSampleAttachmentRepository) DeleteAttachment(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM tqm_sample_attachment WHERE attachment_id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete tqm sample attachment: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete tqm sample attachment rows affected: %w", err)
	}
	if n == 0 {
		return tqm.ErrAttachmentNotFound
	}
	return nil
}
