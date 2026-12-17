package tqmsample

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/costattachment"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/storage"
)

// ErrStorageRequired is returned when no object storage is configured.
var ErrStorageRequired = errors.New("object storage is required for attachments")

const (
	mimePDF            = "application/pdf"
	attachmentURLValid = 5 * time.Minute
)

// UploadAttachmentCommand uploads one file to a request (VariantID 0 = request-level).
type UploadAttachmentCommand struct {
	RequestID int64
	VariantID int64
	Filename  string
	MimeType  string
	Content   []byte
	Actor     tqm.Actor
}

// AttachmentHandler runs the attachment use cases.
type AttachmentHandler struct {
	requests tqm.Repository
	repo     tqm.AttachmentRepository
	store    storage.Service
}

// NewAttachmentHandler creates an AttachmentHandler; store may be nil (every file use case then fails).
func NewAttachmentHandler(requests tqm.Repository, repo tqm.AttachmentRepository, store storage.Service) *AttachmentHandler {
	return &AttachmentHandler{requests: requests, repo: repo, store: store}
}

// Upload checks the file, puts the object first, then inserts the row; a failed
// insert removes the object again. Key: tqm-sample/{request_id}/{uuid}-{name}.
func (h *AttachmentHandler) Upload(ctx context.Context, cmd UploadAttachmentCommand) (*tqm.Attachment, error) {
	if h.store == nil {
		return nil, ErrStorageRequired
	}
	mimeType, err := checkAttachmentFile(cmd.MimeType, cmd.Content)
	if err != nil {
		return nil, err
	}
	if err := h.checkOwner(ctx, cmd.RequestID, cmd.VariantID); err != nil {
		return nil, err
	}
	if err := h.checkVariantScope(ctx, cmd.RequestID, cmd.VariantID, cmd.Actor); err != nil {
		return nil, err
	}
	key := fmt.Sprintf("tqm-sample/%d/%s-%s", cmd.RequestID, uuid.NewString(), costattachment.SanitizeFilename(cmd.Filename))
	size := int64(len(cmd.Content))
	if err := h.store.PutObject(ctx, key, bytes.NewReader(cmd.Content), size, mimeType); err != nil {
		return nil, fmt.Errorf("upload to storage: %w", err)
	}
	a := &tqm.Attachment{RequestID: cmd.RequestID, VariantID: cmd.VariantID, Filename: cmd.Filename, MimeType: mimeType,
		SizeBytes: size, StorageKey: key, UploadedBy: cmd.Actor.UserID}
	if err := h.repo.CreateAttachment(ctx, a); err != nil {
		h.removeObject(ctx, key)
		return nil, err
	}
	return a, nil
}

// checkOwner needs the request to exist and a non-zero variant to belong to it.
func (h *AttachmentHandler) checkOwner(ctx context.Context, requestID, variantID int64) error {
	if _, err := h.requests.GetByID(ctx, requestID); err != nil {
		return err
	}
	if variantID == 0 {
		return nil
	}
	_, owner, err := h.requests.VariantByID(ctx, variantID)
	if errors.Is(err, tqm.ErrLabNotFound) || (err == nil && owner != requestID) {
		return invalid("variant_id %d does not belong to request %d", variantID, requestID)
	}
	return err
}

// checkAttachmentFile accepts image/* (not SVG) and PDF, by the declared type and
// by the sniffed content, which must agree. It returns the sniffed type.
func checkAttachmentFile(declared string, content []byte) (string, error) {
	if len(content) == 0 || len(content) > tqm.MaxAttachmentBytes {
		return "", invalid("file must be 1 byte to %d MB", tqm.MaxAttachmentBytes>>20)
	}
	d, _, err := mime.ParseMediaType(declared)
	if err != nil || !allowedMime(d) {
		return "", invalid("mime_type %q: only images and PDF are allowed", declared)
	}
	sniffed := http.DetectContentType(content)
	if i := strings.IndexByte(sniffed, ';'); i >= 0 {
		sniffed = sniffed[:i]
	}
	if !allowedMime(sniffed) || (sniffed == mimePDF) != (d == mimePDF) {
		return "", invalid("file content is not the declared %s", d)
	}
	return sniffed, nil
}

// allowedMime reports image/* (SVG can carry script, so it is out) or PDF.
func allowedMime(m string) bool {
	return m == mimePDF || (strings.HasPrefix(m, "image/") && m != "image/svg+xml")
}

// List returns the request's attachments, oldest first. The request must exist.
// A LAB-only actor does not get files tied to variants of external-supplier trials
// (Decision 1), the same scoping as LabHandler.ByRequest.
func (h *AttachmentHandler) List(ctx context.Context, requestID int64, actor tqm.Actor) ([]*tqm.Attachment, error) {
	if _, err := h.requests.GetByID(ctx, requestID); err != nil {
		return nil, err
	}
	rows, err := h.repo.ListAttachments(ctx, requestID)
	if err != nil {
		return nil, err
	}
	hidden, err := h.externalVariants(ctx, requestID, actor)
	if err != nil || len(hidden) == 0 {
		return rows, err
	}
	return slices.DeleteFunc(rows, func(a *tqm.Attachment) bool { return hidden[a.VariantID] }), nil
}

// externalVariants returns the variant ids of external-supplier trials of the
// request that actor may not touch; empty for an actor who sees every trial.
func (h *AttachmentHandler) externalVariants(ctx context.Context, requestID int64, actor tqm.Actor) (map[int64]bool, error) {
	if !labOnly(actor) {
		return map[int64]bool{}, nil
	}
	trials, err := h.requests.TrialsByRequest(ctx, requestID)
	if err != nil {
		return nil, err
	}
	out := map[int64]bool{}
	for _, t := range trials {
		if t.SupplierInternal {
			continue
		}
		for _, v := range t.Variants {
			out[v.ID] = true
		}
	}
	return out, nil
}

// checkVariantScope is ErrForbidden when actor may not touch a variant-tied file.
func (h *AttachmentHandler) checkVariantScope(ctx context.Context, requestID, variantID int64, actor tqm.Actor) error {
	if variantID == 0 {
		return nil
	}
	hidden, err := h.externalVariants(ctx, requestID, actor)
	if err != nil {
		return err
	}
	if hidden[variantID] {
		return fmt.Errorf("%w: variant %d belongs to an external-supplier trial", tqm.ErrForbidden, variantID)
	}
	return nil
}

// DownloadURL returns a 5-minute presigned URL and its validity in seconds.
func (h *AttachmentHandler) DownloadURL(ctx context.Context, id int64, actor tqm.Actor) (string, int32, error) {
	if h.store == nil {
		return "", 0, ErrStorageRequired
	}
	a, err := h.repo.GetAttachment(ctx, id)
	if err != nil {
		return "", 0, err
	}
	if err := h.checkVariantScope(ctx, a.RequestID, a.VariantID, actor); err != nil {
		return "", 0, err
	}
	// Uploads are image/* or PDF only, so inline preview is always safe.
	url, err := h.store.PresignedGetURLWithDisposition(ctx, a.StorageKey, attachmentURLValid, a.Filename, "inline")
	if err != nil {
		return "", 0, fmt.Errorf("presigned url: %w", err)
	}
	return url, int32(attachmentURLValid / time.Second), nil
}

// Delete removes the row, then the object. Only the uploader or an officer may.
// A failed object removal is logged, not returned: the row is already gone.
// (costattachment removes the object first and fails on error; here the row goes first
// so a storage outage never leaves a listed file whose bytes are gone.)
func (h *AttachmentHandler) Delete(ctx context.Context, id int64, actor tqm.Actor) error {
	a, err := h.repo.GetAttachment(ctx, id)
	if err != nil {
		return err
	}
	if a.UploadedBy != actor.UserID && !actor.Has(tqm.RoleOfficer) {
		return fmt.Errorf("%w: only the uploader or an officer can delete an attachment", tqm.ErrForbidden)
	}
	if err := h.repo.DeleteAttachment(ctx, id); err != nil {
		return err
	}
	if h.store != nil {
		h.removeObject(ctx, a.StorageKey)
	}
	return nil
}

func (h *AttachmentHandler) removeObject(ctx context.Context, key string) {
	if err := h.store.RemoveObject(ctx, key); err != nil {
		log.Warn().Err(err).Str("key", key).Msg("tqm sample attachment: remove object failed")
	}
}
