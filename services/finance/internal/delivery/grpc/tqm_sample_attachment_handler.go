package grpc

import (
	"context"
	"errors"
	"time"

	commonv1 "github.com/mutugading/goapps-backend/gen/common/v1"
	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	apptqm "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsample"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// TqmSampleAttachmentHandler implements financev1.TqmSampleAttachmentServiceServer.
type TqmSampleAttachmentHandler struct {
	financev1.UnimplementedTqmSampleAttachmentServiceServer
	att      *apptqm.AttachmentHandler
	validate *ValidationHelper
}

// NewTqmSampleAttachmentHandler constructs the handler.
func NewTqmSampleAttachmentHandler(att *apptqm.AttachmentHandler) (*TqmSampleAttachmentHandler, error) {
	v, err := NewValidationHelper()
	if err != nil {
		return nil, err
	}
	return &TqmSampleAttachmentHandler{att: att, validate: v}, nil
}

// tqmAttErrToBase is tqmReqErrToBase plus 503 when no object storage is configured.
func tqmAttErrToBase(err error) *commonv1.BaseResponse {
	if errors.Is(err, apptqm.ErrStorageRequired) {
		return ErrorResponse("503", "storage unavailable")
	}
	return tqmReqErrToBase(err)
}

// UploadTqmSampleAttachment uploads one file (image or PDF, max 10 MB).
func (h *TqmSampleAttachmentHandler) UploadTqmSampleAttachment(ctx context.Context, req *financev1.UploadTqmSampleAttachmentRequest) (*financev1.UploadTqmSampleAttachmentResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.UploadTqmSampleAttachmentResponse{Base: b}, nil
	}
	a, err := h.att.Upload(ctx, apptqm.UploadAttachmentCommand{RequestID: req.GetRequestId(), VariantID: req.GetVariantId(),
		Filename: req.GetFilename(), MimeType: req.GetMimeType(), Content: req.GetFileContent(), Actor: tqmActor(ctx)})
	if err != nil {
		return &financev1.UploadTqmSampleAttachmentResponse{Base: tqmAttErrToBase(err)}, nil
	}
	return &financev1.UploadTqmSampleAttachmentResponse{Base: successResponse("Attachment uploaded successfully"), Data: tqmAttachmentProto(a)}, nil
}

// ListTqmSampleAttachments lists the files of a request.
func (h *TqmSampleAttachmentHandler) ListTqmSampleAttachments(ctx context.Context, req *financev1.ListTqmSampleAttachmentsRequest) (*financev1.ListTqmSampleAttachmentsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ListTqmSampleAttachmentsResponse{Base: b}, nil
	}
	rows, err := h.att.List(ctx, req.GetRequestId(), tqmActor(ctx))
	if err != nil {
		return &financev1.ListTqmSampleAttachmentsResponse{Base: tqmAttErrToBase(err)}, nil
	}
	data := make([]*financev1.TqmSampleAttachment, 0, len(rows))
	for _, a := range rows {
		data = append(data, tqmAttachmentProto(a))
	}
	return &financev1.ListTqmSampleAttachmentsResponse{Base: successResponse("Attachments retrieved successfully"), Data: data}, nil
}

// GetTqmSampleAttachmentDownloadURL returns a presigned download URL.
func (h *TqmSampleAttachmentHandler) GetTqmSampleAttachmentDownloadURL(ctx context.Context, req *financev1.GetTqmSampleAttachmentDownloadURLRequest) (*financev1.GetTqmSampleAttachmentDownloadURLResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.GetTqmSampleAttachmentDownloadURLResponse{Base: b}, nil
	}
	url, secs, err := h.att.DownloadURL(ctx, req.GetAttachmentId(), tqmActor(ctx))
	if err != nil {
		return &financev1.GetTqmSampleAttachmentDownloadURLResponse{Base: tqmAttErrToBase(err)}, nil
	}
	return &financev1.GetTqmSampleAttachmentDownloadURLResponse{Base: successResponse("OK"), Url: url, ValidSeconds: secs}, nil
}

// DeleteTqmSampleAttachment deletes a file (uploader or officer).
func (h *TqmSampleAttachmentHandler) DeleteTqmSampleAttachment(ctx context.Context, req *financev1.DeleteTqmSampleAttachmentRequest) (*financev1.DeleteTqmSampleAttachmentResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.DeleteTqmSampleAttachmentResponse{Base: b}, nil
	}
	if err := h.att.Delete(ctx, req.GetAttachmentId(), tqmActor(ctx)); err != nil {
		return &financev1.DeleteTqmSampleAttachmentResponse{Base: tqmAttErrToBase(err)}, nil
	}
	return &financev1.DeleteTqmSampleAttachmentResponse{Base: successResponse("Attachment deleted successfully")}, nil
}

func tqmAttachmentProto(a *tqm.Attachment) *financev1.TqmSampleAttachment {
	return &financev1.TqmSampleAttachment{AttachmentId: a.ID, RequestId: a.RequestID, VariantId: a.VariantID, Filename: a.Filename,
		MimeType: a.MimeType, SizeBytes: a.SizeBytes, StorageKey: a.StorageKey, UploadedBy: a.UploadedBy,
		UploadedAt: a.CreatedAt.Format(time.RFC3339)}
}
