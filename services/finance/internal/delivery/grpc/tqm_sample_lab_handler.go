package grpc

import (
	"context"
	"strings"
	"time"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	apptqm "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsample"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// TqmSampleLabHandler implements financev1.TqmSampleLabServiceServer.
type TqmSampleLabHandler struct {
	financev1.UnimplementedTqmSampleLabServiceServer
	lab      *apptqm.LabHandler
	validate *ValidationHelper
}

// NewTqmSampleLabHandler constructs a TqmSampleLabHandler.
func NewTqmSampleLabHandler(lab *apptqm.LabHandler) (*TqmSampleLabHandler, error) {
	v, err := NewValidationHelper()
	if err != nil {
		return nil, err
	}
	return &TqmSampleLabHandler{lab: lab, validate: v}, nil
}

// SendTqmSampleToLab sends a COLOR request to a supplier and opens a trial (officer).
func (h *TqmSampleLabHandler) SendTqmSampleToLab(ctx context.Context, req *financev1.SendTqmSampleToLabRequest) (*financev1.SendTqmSampleToLabResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.SendTqmSampleToLabResponse{Base: b}, nil
	}
	poy, err := tqmDec("poy_kg", req.GetPoyKg())
	if err != nil {
		return &financev1.SendTqmSampleToLabResponse{Base: tqmReqErrToBase(err)}, nil
	}
	t, err := h.lab.Send(ctx, apptqm.SendToLabCommand{RequestID: req.GetRequestId(), SupplierID: req.GetSupplierId(),
		RefName: req.GetRefName(), RefCode: req.GetRefCode(), MatchingProduct: req.GetMatchingProduct(), PoyKg: poy,
		QtyBobbin: req.GetQtyBobbin(), ExpectedStatus: tqmStatusIn(req.GetExpectedStatus()), Actor: tqmActor(ctx)})
	if err != nil {
		return &financev1.SendTqmSampleToLabResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.SendTqmSampleToLabResponse{Base: successResponse("Sent to lab successfully"), Data: tqmTrialProto(t)}, nil
}

// AcceptTqmSampleLabTrial accepts a SENT trial (lab on internal suppliers, or officer).
func (h *TqmSampleLabHandler) AcceptTqmSampleLabTrial(ctx context.Context, req *financev1.AcceptTqmSampleLabTrialRequest) (*financev1.AcceptTqmSampleLabTrialResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.AcceptTqmSampleLabTrialResponse{Base: b}, nil
	}
	t, err := h.lab.Accept(ctx, req.GetTrialId(), tqmActor(ctx))
	if err != nil {
		return &financev1.AcceptTqmSampleLabTrialResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.AcceptTqmSampleLabTrialResponse{Base: successResponse("Lab trial accepted successfully"), Data: tqmTrialProto(t)}, nil
}

// SaveTqmSampleLabResults replaces the variants of an ACCEPTED trial.
func (h *TqmSampleLabHandler) SaveTqmSampleLabResults(ctx context.Context, req *financev1.SaveTqmSampleLabResultsRequest) (*financev1.SaveTqmSampleLabResultsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.SaveTqmSampleLabResultsResponse{Base: b}, nil
	}
	t, err := h.lab.SaveResults(ctx, req.GetTrialId(), tqmVariantsIn(req.GetVariants()), tqmActor(ctx))
	if err != nil {
		return &financev1.SaveTqmSampleLabResultsResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.SaveTqmSampleLabResultsResponse{Base: successResponse("Lab results saved successfully"), Data: tqmTrialProto(t)}, nil
}

// CompleteTqmSampleLabTrial completes an ACCEPTED trial; every variant needs a result.
func (h *TqmSampleLabHandler) CompleteTqmSampleLabTrial(ctx context.Context, req *financev1.CompleteTqmSampleLabTrialRequest) (*financev1.CompleteTqmSampleLabTrialResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.CompleteTqmSampleLabTrialResponse{Base: b}, nil
	}
	t, err := h.lab.Complete(ctx, req.GetTrialId(), req.GetNote(), tqmActor(ctx))
	if err != nil {
		return &financev1.CompleteTqmSampleLabTrialResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.CompleteTqmSampleLabTrialResponse{Base: successResponse("Lab trial completed successfully"), Data: tqmTrialProto(t)}, nil
}

// ListTqmSampleLabTrials lists trial headers; a LAB-only user sees internal-supplier trials only.
func (h *TqmSampleLabHandler) ListTqmSampleLabTrials(ctx context.Context, req *financev1.ListTqmSampleLabTrialsRequest) (*financev1.ListTqmSampleLabTrialsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ListTqmSampleLabTrialsResponse{Base: b}, nil
	}
	f := tqm.LabFilter{Page: int(req.GetPage()), PageSize: int(req.GetPageSize()), Status: tqmTrialStatusIn(req.GetStatus()),
		SupplierID: req.GetSupplierId(), Search: req.GetSearch()}
	f.Normalize()
	rows, total, err := h.lab.List(ctx, f, tqmActor(ctx))
	if err != nil {
		return &financev1.ListTqmSampleLabTrialsResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.ListTqmSampleLabTrialsResponse{Base: successResponse("Lab trials retrieved successfully"), Data: tqmTrialsProto(rows),
		Pagination: paginationResponse(int32(f.Page), int32(f.PageSize), total)}, nil //nolint:gosec // page comes from an int32; size <= 100
}

// ListTqmSampleLabTrialsByRequest lists every trial of one request, oldest first.
func (h *TqmSampleLabHandler) ListTqmSampleLabTrialsByRequest(ctx context.Context, req *financev1.ListTqmSampleLabTrialsByRequestRequest) (*financev1.ListTqmSampleLabTrialsByRequestResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ListTqmSampleLabTrialsByRequestResponse{Base: b}, nil
	}
	rows, err := h.lab.ByRequest(ctx, req.GetRequestId(), tqmActor(ctx))
	if err != nil {
		return &financev1.ListTqmSampleLabTrialsByRequestResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.ListTqmSampleLabTrialsByRequestResponse{Base: successResponse("Lab trials retrieved successfully"), Data: tqmTrialsProto(rows)}, nil
}

// --- mapping ---

const (
	tqmTrialStatusPrefix = "TQM_SAMPLE_LAB_TRIAL_STATUS_"
	tqmLabResultPrefix   = "TQM_SAMPLE_LAB_RESULT_"
)

// tqmTrialStatusIn maps UNSPECIFIED to "" (no filter).
func tqmTrialStatusIn(s financev1.TqmSampleLabTrialStatus) tqm.TrialStatus {
	if s == financev1.TqmSampleLabTrialStatus_TQM_SAMPLE_LAB_TRIAL_STATUS_UNSPECIFIED {
		return ""
	}
	return tqm.TrialStatus(strings.TrimPrefix(s.String(), tqmTrialStatusPrefix))
}

// tqmLabResultIn maps UNSPECIFIED to "" (not decided yet).
func tqmLabResultIn(r financev1.TqmSampleLabResult) tqm.LabResult {
	if r == financev1.TqmSampleLabResult_TQM_SAMPLE_LAB_RESULT_UNSPECIFIED {
		return ""
	}
	return tqm.LabResult(strings.TrimPrefix(r.String(), tqmLabResultPrefix))
}

func tqmVariantsIn(vs []*financev1.TqmSampleLabVariant) []tqm.LabVariant {
	out := make([]tqm.LabVariant, len(vs))
	for i, v := range vs {
		out[i] = tqm.LabVariant{ID: v.GetVariantId(), DevNo: v.GetDevNo(), DevName: v.GetDevName(), ShadeCode: v.GetShadeCode(),
			ShadeName: v.GetShadeName(), DosingRange: v.GetDosingRange(), MbLdr: v.GetMbLdr(), TrNo: v.GetTrNo(),
			Result: tqmLabResultIn(v.GetResult()), Notes: v.GetNotes()}
	}
	return out
}

func tqmTimeOut(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

// tqmTrialProto maps a trial. The supplier carries id, code, name, is_internal and is_active.
func tqmTrialProto(t *tqm.LabTrial) *financev1.TqmSampleLabTrial {
	vs := make([]*financev1.TqmSampleLabVariant, len(t.Variants))
	for i, v := range t.Variants {
		vs[i] = &financev1.TqmSampleLabVariant{VariantId: v.ID, DevNo: v.DevNo, DevName: v.DevName, ShadeCode: v.ShadeCode,
			ShadeName: v.ShadeName, DosingRange: v.DosingRange, MbLdr: v.MbLdr, TrNo: v.TrNo, Notes: v.Notes,
			Result: financev1.TqmSampleLabResult(financev1.TqmSampleLabResult_value[tqmLabResultPrefix+string(v.Result)])}
	}
	return &financev1.TqmSampleLabTrial{TrialId: t.ID, RequestId: t.RequestID, RequestNo: t.RequestNo, TrialNo: t.TrialNo,
		ReceiptNo: t.ReceiptNo,
		Status:    financev1.TqmSampleLabTrialStatus(financev1.TqmSampleLabTrialStatus_value[tqmTrialStatusPrefix+string(t.Status)]),
		Supplier: &financev1.TqmSampleSupplier{SupplierId: t.SupplierID, Code: t.SupplierCode, Name: t.SupplierName,
			IsInternal: t.SupplierInternal, IsActive: t.SupplierActive},
		RefName: t.RefName, RefCode: t.RefCode, MatchingProduct: t.MatchingProduct, PoyKg: tqmDecOut(t.PoyKg),
		QtyBobbin: t.QtyBobbin, SentAt: t.SentAt.Format(time.RFC3339), SentBy: t.SentBy, AcceptedAt: tqmTimeOut(t.AcceptedAt),
		AcceptedBy: t.AcceptedBy, CompletedAt: tqmTimeOut(t.CompletedAt), CompletedBy: t.CompletedBy, Note: t.Note, Variants: vs}
}

func tqmTrialsProto(ts []*tqm.LabTrial) []*financev1.TqmSampleLabTrial {
	out := make([]*financev1.TqmSampleLabTrial, len(ts))
	for i, t := range ts {
		out[i] = tqmTrialProto(t)
	}
	return out
}
