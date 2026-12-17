package grpc

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	apptqm "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsample"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

func TestTqmAttErrToBase(t *testing.T) {
	assert.Equal(t, "503", tqmAttErrToBase(apptqm.ErrStorageRequired).GetStatusCode())
	assert.Equal(t, "404", tqmAttErrToBase(tqm.ErrAttachmentNotFound).GetStatusCode())
	assert.Equal(t, "403", tqmAttErrToBase(fmt.Errorf("%w: x", tqm.ErrForbidden)).GetStatusCode())
	assert.Equal(t, "400", tqmAttErrToBase(fmt.Errorf("%w: x", tqm.ErrInvalidInput)).GetStatusCode())
}

func TestTqmAttachmentProto(t *testing.T) {
	at := time.Date(2026, 12, 16, 1, 2, 3, 0, time.UTC)
	p := tqmAttachmentProto(&tqm.Attachment{ID: 4, RequestID: 1, VariantID: 7, Filename: "a.png", MimeType: "image/png", CreatedAt: at})
	assert.Equal(t, int64(7), p.GetVariantId())
	assert.Equal(t, "2026-12-16T01:02:03Z", p.GetUploadedAt())
}

// The proto rules reject a bad request before any use case runs (att is nil here).
func TestTqmSampleAttachment_Validation(t *testing.T) {
	h, err := NewTqmSampleAttachmentHandler(nil)
	require.NoError(t, err)
	resp, err := h.UploadTqmSampleAttachment(context.Background(), &financev1.UploadTqmSampleAttachmentRequest{RequestId: 1, Filename: "a.png", MimeType: "image/png"})
	require.NoError(t, err)
	assert.Equal(t, "400", resp.GetBase().GetStatusCode(), "empty file_content")
	del, err := h.DeleteTqmSampleAttachment(context.Background(), &financev1.DeleteTqmSampleAttachmentRequest{})
	require.NoError(t, err)
	assert.Equal(t, "400", del.GetBase().GetStatusCode())
}
