package tqmsample

import (
	"context"
	"time"
)

// MaxAttachmentBytes is the largest attachment (matches chk_tqm_sample_attachment_size).
const MaxAttachmentBytes = 10 << 20

// Attachment is a file on a request (tqm_sample_attachment row). VariantID 0 = request-level.
type Attachment struct {
	ID         int64
	RequestID  int64
	VariantID  int64
	Filename   string
	MimeType   string
	SizeBytes  int64
	StorageKey string
	UploadedBy string
	CreatedAt  time.Time
}

// AttachmentRepository persists attachment metadata; the bytes live in object storage.
type AttachmentRepository interface {
	// CreateAttachment inserts the row and sets a.ID and a.CreatedAt.
	CreateAttachment(ctx context.Context, a *Attachment) error
	// GetAttachment returns one attachment, or ErrAttachmentNotFound.
	GetAttachment(ctx context.Context, id int64) (*Attachment, error)
	// ListAttachments returns the request's attachments, oldest first.
	ListAttachments(ctx context.Context, requestID int64) ([]*Attachment, error)
	// DeleteAttachment removes the row, or returns ErrAttachmentNotFound.
	DeleteAttachment(ctx context.Context, id int64) error
}
