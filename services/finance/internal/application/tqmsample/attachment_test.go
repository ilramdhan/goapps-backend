package tqmsample

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/storage"
)

const pngHead = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

// fakeStore is an in-memory object store.
type fakeStore struct {
	storage.Service
	objects map[string]string
	removed []string
	putErr  error
	rmErr   error
}

func newFakeStore() *fakeStore { return &fakeStore{objects: map[string]string{}} }

func (s *fakeStore) PutObject(_ context.Context, key string, r io.Reader, _ int64, ct string) error {
	if s.putErr != nil {
		return s.putErr
	}
	b, _ := io.ReadAll(r)
	s.objects[key] = ct + "|" + string(b[:4])
	return nil
}

func (s *fakeStore) RemoveObject(_ context.Context, key string) error {
	s.removed = append(s.removed, key)
	if s.rmErr != nil {
		return s.rmErr
	}
	delete(s.objects, key)
	return nil
}

func (s *fakeStore) PresignedGetURLWithDisposition(_ context.Context, key string, _ time.Duration, name, disp string) (string, error) {
	return "https://s/" + key + "?" + disp + "&" + name, nil
}

// attFake holds attachments and one request with one variant.
type attFake struct {
	tqmsample.Repository
	rows      map[int64]*tqmsample.Attachment
	createErr error
	next      int64
	variantOf map[int64]int64 // variant id -> request id
}

func (f *attFake) GetByID(_ context.Context, id int64) (*tqmsample.Request, error) {
	if id != 1 && id != 2 {
		return nil, tqmsample.ErrNotFound
	}
	return &tqmsample.Request{ID: id}, nil
}

func (f *attFake) VariantByID(_ context.Context, id int64) (*tqmsample.LabVariant, int64, error) {
	rid, ok := f.variantOf[id]
	if !ok {
		return nil, 0, tqmsample.ErrLabNotFound
	}
	return &tqmsample.LabVariant{ID: id}, rid, nil
}

func (f *attFake) CreateAttachment(_ context.Context, a *tqmsample.Attachment) error {
	if f.createErr != nil {
		return f.createErr
	}
	f.next++
	a.ID = f.next
	f.rows[a.ID] = a
	return nil
}

func (f *attFake) GetAttachment(_ context.Context, id int64) (*tqmsample.Attachment, error) {
	if a, ok := f.rows[id]; ok {
		return a, nil
	}
	return nil, tqmsample.ErrAttachmentNotFound
}

func (f *attFake) ListAttachments(_ context.Context, requestID int64) ([]*tqmsample.Attachment, error) {
	var out []*tqmsample.Attachment
	for id := int64(1); id <= f.next; id++ {
		if a, ok := f.rows[id]; ok && a.RequestID == requestID {
			out = append(out, a)
		}
	}
	return out, nil
}

// TrialsByRequest: request 1 has an internal trial (variant 10) and an external one (variant 11).
func (f *attFake) TrialsByRequest(_ context.Context, requestID int64) ([]*tqmsample.LabTrial, error) {
	if requestID != 1 {
		return nil, nil
	}
	return []*tqmsample.LabTrial{
		{ID: 1, SupplierInternal: true, Variants: []tqmsample.LabVariant{{ID: 10}}},
		{ID: 2, SupplierInternal: false, Variants: []tqmsample.LabVariant{{ID: 11}}},
	}, nil
}

func (f *attFake) DeleteAttachment(_ context.Context, id int64) error {
	delete(f.rows, id)
	return nil
}

func newAttHandler() (*AttachmentHandler, *attFake, *fakeStore) {
	f := &attFake{rows: map[int64]*tqmsample.Attachment{}, variantOf: map[int64]int64{10: 1, 11: 1, 20: 2}}
	st := newFakeStore()
	return NewAttachmentHandler(f, f, st), f, st
}

func upload(h *AttachmentHandler, mime string, content string, variant int64) (*tqmsample.Attachment, error) {
	return h.Upload(context.Background(), UploadAttachmentCommand{RequestID: 1, VariantID: variant, Filename: "../a/b.png",
		MimeType: mime, Content: []byte(content), Actor: tqmsample.Actor{UserID: "u1"}})
}

func TestTqmSampleAttachment_Upload(t *testing.T) {
	h, f, st := newAttHandler()

	// Happy path: sniffed type stored, key sanitized, variant of the same request.
	a, err := upload(h, "image/png", pngHead, 10)
	require.NoError(t, err)
	assert.Equal(t, "image/png", a.MimeType)
	assert.Equal(t, int64(10), a.VariantID)
	assert.True(t, strings.HasPrefix(a.StorageKey, "tqm-sample/1/"), a.StorageKey)
	assert.True(t, strings.HasSuffix(a.StorageKey, "-.._a_b.png"), a.StorageKey)
	assert.Len(t, st.objects, 1)

	// Size: 10 MB passes, 10 MB + 1 is InvalidInput, empty too.
	big := pngHead + strings.Repeat("x", tqmsample.MaxAttachmentBytes-len(pngHead))
	_, err = upload(h, "image/png", big, 0)
	require.NoError(t, err)
	_, err = upload(h, "image/png", big+"x", 0)
	assert.ErrorIs(t, err, tqmsample.ErrInvalidInput)
	_, err = upload(h, "image/png", "", 0)
	assert.ErrorIs(t, err, tqmsample.ErrInvalidInput)

	// Mime: declared and sniffed must both be image/* or PDF, and agree.
	for name, c := range map[string][2]string{
		"declared html":       {"text/html", pngHead},
		"declared svg":        {"image/svg+xml", "<svg xmlns='http://www.w3.org/2000/svg'/>"},
		"sniffed html":        {"image/png", "<html><body>x</body></html>"},
		"image declared pdf":  {"application/pdf", pngHead},
		"pdf declared image":  {"image/png", "%PDF-1.4\n"},
		"garbage declaration": {"not a mime", pngHead},
	} {
		before := len(st.objects)
		_, err = upload(h, c[0], c[1], 0)
		assert.ErrorIs(t, err, tqmsample.ErrInvalidInput, name)
		assert.Len(t, st.objects, before, name+": nothing stored")
	}
	pdf, err := upload(h, "Application/PDF; charset=x", "%PDF-1.4\n", 0)
	require.NoError(t, err)
	assert.Equal(t, "application/pdf", pdf.MimeType)

	// Variant of another request, unknown variant, unknown request.
	_, err = upload(h, "image/png", pngHead, 20)
	assert.ErrorIs(t, err, tqmsample.ErrInvalidInput)
	_, err = upload(h, "image/png", pngHead, 99)
	assert.ErrorIs(t, err, tqmsample.ErrInvalidInput)
	_, err = h.Upload(context.Background(), UploadAttachmentCommand{RequestID: 9, Filename: "a.png", MimeType: "image/png", Content: []byte(pngHead)})
	assert.ErrorIs(t, err, tqmsample.ErrNotFound)

	// DB insert fails: the object is put first, then removed.
	n := len(st.objects)
	f.createErr = errors.New("boom")
	_, err = upload(h, "image/png", pngHead, 0)
	require.Error(t, err)
	assert.Len(t, st.objects, n, "object removed after failed insert")
	assert.Len(t, st.removed, 1)
}

func TestTqmSampleAttachment_Delete(t *testing.T) {
	h, f, st := newAttHandler()
	a, err := upload(h, "image/png", pngHead, 0)
	require.NoError(t, err)

	other := tqmsample.Actor{UserID: "u2", Roles: []string{tqmsample.RoleLab}}
	assert.ErrorIs(t, h.Delete(context.Background(), a.ID, other), tqmsample.ErrForbidden)
	assert.Len(t, f.rows, 1)

	assert.ErrorIs(t, h.Delete(context.Background(), 99, other), tqmsample.ErrAttachmentNotFound)

	// Officer deletes someone else's file; a failed object removal does not fail the delete.
	st.rmErr = errors.New("minio down")
	require.NoError(t, h.Delete(context.Background(), a.ID, tqmsample.Actor{UserID: "u3", Roles: []string{tqmsample.RoleOfficer}}))
	assert.Empty(t, f.rows)

	// The uploader deletes their own.
	st.rmErr = nil
	b, err := upload(h, "image/png", pngHead, 0)
	require.NoError(t, err)
	require.NoError(t, h.Delete(context.Background(), b.ID, tqmsample.Actor{UserID: "u1"}))
	assert.Len(t, st.objects, 1, "only the orphan from the failed removal is left")
}

func TestTqmSampleAttachment_DownloadURL(t *testing.T) {
	h, _, _ := newAttHandler()
	a, err := upload(h, "image/png", pngHead, 0)
	require.NoError(t, err)
	lab := tqmsample.Actor{UserID: "u-lab", Roles: []string{tqmsample.RoleLab}}
	url, secs, err := h.DownloadURL(context.Background(), a.ID, lab)
	require.NoError(t, err)
	assert.Contains(t, url, "inline")
	assert.Equal(t, int32(300), secs)
	_, _, err = h.DownloadURL(context.Background(), 99, lab)
	assert.ErrorIs(t, err, tqmsample.ErrAttachmentNotFound)
}

// LAB-only users are scoped to internal-supplier trials (Decision 1 / K4); an
// officer sees both; request-level files stay visible to everyone.
func TestTqmSampleAttachment_LabScoping(t *testing.T) {
	h, _, _ := newAttHandler()
	ctx := context.Background()
	lab := tqmsample.Actor{UserID: "u-lab", Roles: []string{tqmsample.RoleLab}}
	officer := tqmsample.Actor{UserID: "u-off", Roles: []string{tqmsample.RoleOfficer}}
	up := func(variant int64, actor tqmsample.Actor) (*tqmsample.Attachment, error) {
		return h.Upload(ctx, UploadAttachmentCommand{RequestID: 1, VariantID: variant, Filename: "a.png",
			MimeType: "image/png", Content: []byte(pngHead), Actor: actor})
	}

	_, err := up(11, lab)
	assert.ErrorIs(t, err, tqmsample.ErrForbidden, "LAB cannot upload to an external-supplier variant")
	internal, err := up(10, lab)
	require.NoError(t, err, "LAB may upload to an internal-supplier variant")
	external, err := up(11, officer)
	require.NoError(t, err, "officer may upload to either")
	reqLevel, err := up(0, lab)
	require.NoError(t, err)

	rows, err := h.List(ctx, 1, lab)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, []int64{internal.ID, reqLevel.ID}, []int64{rows[0].ID, rows[1].ID}, "external variant file hidden from LAB")
	rows, err = h.List(ctx, 1, officer)
	require.NoError(t, err)
	assert.Len(t, rows, 3)

	_, _, err = h.DownloadURL(ctx, external.ID, lab)
	assert.ErrorIs(t, err, tqmsample.ErrForbidden)
	_, _, err = h.DownloadURL(ctx, external.ID, officer)
	assert.NoError(t, err)
	_, _, err = h.DownloadURL(ctx, internal.ID, lab)
	assert.NoError(t, err)
	_, _, err = h.DownloadURL(ctx, reqLevel.ID, lab)
	assert.NoError(t, err)
}
