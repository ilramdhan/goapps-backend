package grpc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/shopspring/decimal"

	commonv1 "github.com/mutugading/goapps-backend/gen/common/v1"
	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	apptqm "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsample"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// TqmSampleRequestHandler implements financev1.TqmSampleRequestServiceServer.
type TqmSampleRequestHandler struct {
	financev1.UnimplementedTqmSampleRequestServiceServer
	create     *apptqm.CreateHandler
	update     *apptqm.UpdateHandler
	query      *apptqm.QueryHandler
	transition *apptqm.TransitionHandler
	duplicate  *apptqm.DuplicateHandler
	fromColor  *apptqm.CreateFromColorHandler
	validate   *ValidationHelper
}

// TqmSampleRequestDeps are the use cases behind the handler.
type TqmSampleRequestDeps struct {
	Create     *apptqm.CreateHandler
	Update     *apptqm.UpdateHandler
	Query      *apptqm.QueryHandler
	Transition *apptqm.TransitionHandler
	Duplicate  *apptqm.DuplicateHandler
	FromColor  *apptqm.CreateFromColorHandler
}

// NewTqmSampleRequestHandler constructs a TqmSampleRequestHandler.
func NewTqmSampleRequestHandler(d TqmSampleRequestDeps) (*TqmSampleRequestHandler, error) {
	v, err := NewValidationHelper()
	if err != nil {
		return nil, err
	}
	return &TqmSampleRequestHandler{create: d.Create, update: d.Update, query: d.Query, transition: d.Transition,
		duplicate: d.Duplicate, fromColor: d.FromColor, validate: v}, nil
}

// tqmActor builds the domain actor from the auth context.
func tqmActor(ctx context.Context) tqm.Actor {
	id, _ := GetUserIDFromCtx(ctx)
	return tqm.Actor{UserID: id, Name: getUserFromContext(ctx), Roles: GetRolesFromCtx(ctx)}
}

// tqmReqErrToBase maps request and lab errors: NotFound 404, InvalidInput 400,
// Forbidden 403 (PermissionDenied), InvalidTransition / LabIncomplete 412 (FailedPrecondition),
// ShipmentExists 409 (AlreadyExists), plus lab and shipment NotFound.
func tqmReqErrToBase(err error) *commonv1.BaseResponse {
	switch {
	case errors.Is(err, tqm.ErrNotFound), errors.Is(err, tqm.ErrLabNotFound), errors.Is(err, tqm.ErrShipmentNotFound), errors.Is(err, tqm.ErrAttachmentNotFound):
		return NotFoundResponse(err.Error())
	case errors.Is(err, tqm.ErrShipmentExists):
		return ConflictResponse(err.Error())
	case errors.Is(err, tqm.ErrInvalidInput), errors.Is(err, tqm.ErrReasonRequired):
		return BadRequestResponse(err.Error())
	case errors.Is(err, tqm.ErrForbidden):
		return ErrorResponse("403", err.Error())
	case errors.Is(err, tqm.ErrInvalidTransition), errors.Is(err, tqm.ErrLabIncomplete):
		return ErrorResponse("412", err.Error())
	default:
		log.Error().Err(err).Msg("tqm sample request: internal error")
		return InternalErrorResponse("internal error")
	}
}

// --- CRUD ---

// CreateTqmSampleRequest creates a DRAFT request.
func (h *TqmSampleRequestHandler) CreateTqmSampleRequest(ctx context.Context, req *financev1.CreateTqmSampleRequestRequest) (*financev1.CreateTqmSampleRequestResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.CreateTqmSampleRequestResponse{Base: b}, nil
	}
	cmd := apptqm.CreateCommand{CustomerCode: req.GetCustomerCode(), CustomerName: req.GetCustomerName(),
		ParentID: req.GetParentId(), SourceRequestID: req.GetSourceRequestId(), Actor: tqmActor(ctx)}
	var err error
	if cmd.Color, cmd.Advice, err = tqmDetailIn(req.GetColor(), req.GetAdvice()); err != nil {
		return &financev1.CreateTqmSampleRequestResponse{Base: tqmReqErrToBase(err)}, nil
	}
	r, err := h.create.Handle(ctx, cmd)
	if err != nil {
		return &financev1.CreateTqmSampleRequestResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.CreateTqmSampleRequestResponse{Base: successResponse("Request created successfully"), Data: tqmRequestProto(r)}, nil
}

// GetTqmSampleRequest returns one request with its detail.
func (h *TqmSampleRequestHandler) GetTqmSampleRequest(ctx context.Context, req *financev1.GetTqmSampleRequestRequest) (*financev1.GetTqmSampleRequestResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.GetTqmSampleRequestResponse{Base: b}, nil
	}
	r, err := h.query.Get(ctx, req.GetRequestId())
	if err != nil {
		return &financev1.GetTqmSampleRequestResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.GetTqmSampleRequestResponse{Base: successResponse("Request retrieved successfully"), Data: tqmRequestProto(r)}, nil
}

// UpdateTqmSampleRequest updates a DRAFT request.
func (h *TqmSampleRequestHandler) UpdateTqmSampleRequest(ctx context.Context, req *financev1.UpdateTqmSampleRequestRequest) (*financev1.UpdateTqmSampleRequestResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.UpdateTqmSampleRequestResponse{Base: b}, nil
	}
	cmd := apptqm.UpdateCommand{RequestID: req.GetRequestId(), CustomerCode: req.CustomerCode, CustomerName: req.CustomerName,
		Actor: tqmActor(ctx)}
	var err error
	if cmd.Color, cmd.Advice, err = tqmDetailIn(req.GetColor(), req.GetAdvice()); err != nil {
		return &financev1.UpdateTqmSampleRequestResponse{Base: tqmReqErrToBase(err)}, nil
	}
	r, err := h.update.Handle(ctx, cmd)
	if err != nil {
		return &financev1.UpdateTqmSampleRequestResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.UpdateTqmSampleRequestResponse{Base: successResponse("Request updated successfully"), Data: tqmRequestProto(r)}, nil
}

// ListTqmSampleRequests lists request headers. Every caller sees every request (Decision 2).
func (h *TqmSampleRequestHandler) ListTqmSampleRequests(ctx context.Context, req *financev1.ListTqmSampleRequestsRequest) (*financev1.ListTqmSampleRequestsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ListTqmSampleRequestsResponse{Base: b}, nil
	}
	f := tqm.ListFilter{Page: int(req.GetPagination().GetPage()), PageSize: int(req.GetPagination().GetPageSize()),
		Search: req.GetSearch(), Type: tqmTypeIn(req.GetType()), Status: tqmStatusIn(req.GetStatus()),
		CustomerCode: req.GetCustomerCode(), DateFrom: req.GetDateFrom(), DateTo: req.GetDateTo(),
		SortBy: req.GetSortBy(), SortOrder: req.GetSortOrder()}
	f.Normalize() // page >= 1, page_size 1..100 (default 20)
	rows, total, err := h.query.List(ctx, f)
	if err != nil {
		return &financev1.ListTqmSampleRequestsResponse{Base: tqmReqErrToBase(err)}, nil
	}
	data := make([]*financev1.TqmSampleRequest, len(rows))
	for i, r := range rows {
		data[i] = tqmRequestProto(r)
	}
	return &financev1.ListTqmSampleRequestsResponse{Base: successResponse("Requests retrieved successfully"), Data: data,
		Pagination: paginationResponse(int32(f.Page), int32(f.PageSize), total)}, nil //nolint:gosec // page clamped by Normalize; size <= 100
}

// --- actions ---

func (h *TqmSampleRequestHandler) run(ctx context.Context, id int64, a tqm.Action, note string, expect tqm.Status) (*financev1.TqmSampleRequest, *commonv1.BaseResponse) {
	r, err := h.transition.Handle(ctx, apptqm.TransitionCommand{RequestID: id, Action: a, Actor: tqmActor(ctx), Note: note, ExpectedStatus: expect})
	if err != nil {
		return nil, tqmReqErrToBase(err)
	}
	return tqmRequestProto(r), nil
}

// ApproveTqmSampleRequest approves a SUBMITTED request (approver role, never the owner).
func (h *TqmSampleRequestHandler) ApproveTqmSampleRequest(ctx context.Context, req *financev1.ApproveTqmSampleRequestRequest) (*financev1.ApproveTqmSampleRequestResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ApproveTqmSampleRequestResponse{Base: b}, nil
	}
	data, b := h.run(ctx, req.GetRequestId(), tqm.ActionApprove, req.GetNote(), "")
	if b != nil {
		return &financev1.ApproveTqmSampleRequestResponse{Base: b}, nil
	}
	return &financev1.ApproveTqmSampleRequestResponse{Base: successResponse("Request approved successfully"), Data: data}, nil
}

// RejectTqmSampleRequest rejects a SUBMITTED request; the reason is required.
func (h *TqmSampleRequestHandler) RejectTqmSampleRequest(ctx context.Context, req *financev1.RejectTqmSampleRequestRequest) (*financev1.RejectTqmSampleRequestResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.RejectTqmSampleRequestResponse{Base: b}, nil
	}
	data, b := h.run(ctx, req.GetRequestId(), tqm.ActionReject, req.GetReason(), "")
	if b != nil {
		return &financev1.RejectTqmSampleRequestResponse{Base: b}, nil
	}
	return &financev1.RejectTqmSampleRequestResponse{Base: successResponse("Request rejected successfully"), Data: data}, nil
}

// SubmitTqmSampleRequest submits a DRAFT; the first submit issues the number.
func (h *TqmSampleRequestHandler) SubmitTqmSampleRequest(ctx context.Context, req *financev1.SubmitTqmSampleRequestRequest) (*financev1.SubmitTqmSampleRequestResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.SubmitTqmSampleRequestResponse{Base: b}, nil
	}
	data, b := h.run(ctx, req.GetRequestId(), tqm.ActionSubmit, "", "")
	if b != nil {
		return &financev1.SubmitTqmSampleRequestResponse{Base: b}, nil
	}
	return &financev1.SubmitTqmSampleRequestResponse{Base: successResponse("Request submitted successfully"), Data: data}, nil
}

// ReviseTqmSampleRequest moves a request back to DRAFT with revision + 1.
func (h *TqmSampleRequestHandler) ReviseTqmSampleRequest(ctx context.Context, req *financev1.ReviseTqmSampleRequestRequest) (*financev1.ReviseTqmSampleRequestResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ReviseTqmSampleRequestResponse{Base: b}, nil
	}
	data, b := h.run(ctx, req.GetRequestId(), tqm.ActionRevise, req.GetNote(), tqmStatusIn(req.GetExpectedStatus()))
	if b != nil {
		return &financev1.ReviseTqmSampleRequestResponse{Base: b}, nil
	}
	return &financev1.ReviseTqmSampleRequestResponse{Base: successResponse("Request revised successfully"), Data: data}, nil
}

// CancelTqmSampleRequest cancels a request with a reason.
func (h *TqmSampleRequestHandler) CancelTqmSampleRequest(ctx context.Context, req *financev1.CancelTqmSampleRequestRequest) (*financev1.CancelTqmSampleRequestResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.CancelTqmSampleRequestResponse{Base: b}, nil
	}
	data, b := h.run(ctx, req.GetRequestId(), tqm.ActionCancel, req.GetReason(), tqmStatusIn(req.GetExpectedStatus()))
	if b != nil {
		return &financev1.CancelTqmSampleRequestResponse{Base: b}, nil
	}
	return &financev1.CancelTqmSampleRequestResponse{Base: successResponse("Request cancelled successfully"), Data: data}, nil
}

// DuplicateTqmSampleRequest copies a request into a new DRAFT.
func (h *TqmSampleRequestHandler) DuplicateTqmSampleRequest(ctx context.Context, req *financev1.DuplicateTqmSampleRequestRequest) (*financev1.DuplicateTqmSampleRequestResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.DuplicateTqmSampleRequestResponse{Base: b}, nil
	}
	r, err := h.duplicate.Handle(ctx, req.GetRequestId(), tqmActor(ctx))
	if err != nil {
		return &financev1.DuplicateTqmSampleRequestResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.DuplicateTqmSampleRequestResponse{Base: successResponse("Request duplicated successfully"), Data: tqmRequestProto(r)}, nil
}

// CreateTqmSampleFromColor creates a SAMPLE DRAFT from an OK lab variant of a COLOR request.
func (h *TqmSampleRequestHandler) CreateTqmSampleFromColor(ctx context.Context, req *financev1.CreateTqmSampleFromColorRequest) (*financev1.CreateTqmSampleFromColorResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.CreateTqmSampleFromColorResponse{Base: b}, nil
	}
	r, err := h.fromColor.Handle(ctx, req.GetColorRequestId(), req.GetVariantId(), tqmActor(ctx))
	if err != nil {
		return &financev1.CreateTqmSampleFromColorResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.CreateTqmSampleFromColorResponse{Base: successResponse("Sample request created successfully"), Data: tqmRequestProto(r)}, nil
}

// ListTqmSampleRequestHistory lists the status history, oldest first.
func (h *TqmSampleRequestHandler) ListTqmSampleRequestHistory(ctx context.Context, req *financev1.ListTqmSampleRequestHistoryRequest) (*financev1.ListTqmSampleRequestHistoryResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ListTqmSampleRequestHistoryResponse{Base: b}, nil
	}
	hist, err := h.query.History(ctx, req.GetRequestId())
	if err != nil {
		return &financev1.ListTqmSampleRequestHistoryResponse{Base: tqmReqErrToBase(err)}, nil
	}
	data := make([]*financev1.TqmSampleRequestHistoryEntry, len(hist))
	for i, e := range hist {
		data[i] = &financev1.TqmSampleRequestHistoryEntry{HistoryId: e.ID, RequestId: e.RequestID, Action: string(e.Action),
			FromStatus: tqmStatusOut(e.FromStatus), ToStatus: tqmStatusOut(e.ToStatus), Revision: e.Revision,
			ActorUserId: e.ActorUserID, ActorName: e.ActorName, Note: e.Note, CreatedAt: e.CreatedAt.Format(time.RFC3339)}
	}
	return &financev1.ListTqmSampleRequestHistoryResponse{Base: successResponse("History retrieved successfully"), Data: data}, nil
}

// --- mapping ---

const (
	tqmTypePrefix   = "TQM_SAMPLE_REQUEST_TYPE_"
	tqmStatusPrefix = "TQM_SAMPLE_REQUEST_STATUS_"
)

// tqmTypeIn maps the proto enum to the domain value; UNSPECIFIED = "" (no filter).
func tqmTypeIn(t financev1.TqmSampleRequestType) tqm.Type {
	if t == financev1.TqmSampleRequestType_TQM_SAMPLE_REQUEST_TYPE_UNSPECIFIED {
		return ""
	}
	return tqm.Type(strings.TrimPrefix(t.String(), tqmTypePrefix))
}

func tqmStatusIn(s financev1.TqmSampleRequestStatus) tqm.Status {
	if s == financev1.TqmSampleRequestStatus_TQM_SAMPLE_REQUEST_STATUS_UNSPECIFIED {
		return ""
	}
	return tqm.Status(strings.TrimPrefix(s.String(), tqmStatusPrefix))
}

func tqmTypeOut(t tqm.Type) financev1.TqmSampleRequestType {
	return financev1.TqmSampleRequestType(financev1.TqmSampleRequestType_value[tqmTypePrefix+string(t)])
}

// tqmStatusOut maps "" (creation history row) to UNSPECIFIED.
func tqmStatusOut(s tqm.Status) financev1.TqmSampleRequestStatus {
	return financev1.TqmSampleRequestStatus(financev1.TqmSampleRequestStatus_value[tqmStatusPrefix+string(s)])
}

func tqmRequestProto(r *tqm.Request) *financev1.TqmSampleRequest {
	audit := &commonv1.AuditInfo{CreatedAt: r.CreatedAt.Format(time.RFC3339), CreatedBy: r.CreatedBy}
	if r.UpdatedAt != nil {
		audit.UpdatedAt = r.UpdatedAt.Format(time.RFC3339)
	}
	if r.UpdatedBy != nil {
		audit.UpdatedBy = *r.UpdatedBy
	}
	p := &financev1.TqmSampleRequest{RequestId: r.ID, Type: tqmTypeOut(r.Type), RequestNo: r.RequestNo,
		Status: tqmStatusOut(r.Status), Revision: r.Revision, CustomerCode: r.CustomerCode, CustomerName: r.CustomerName,
		IsProspect: r.IsProspect(), ParentId: r.ParentID, SourceRequestId: r.SourceRequestID, SourceVariantId: r.SourceVariantID,
		Requester: r.RequesterUserID, RequesterName: r.RequesterName, Approver: r.ApproverUserID, ApproverName: r.ApproverName,
		Audit: audit}
	switch {
	case r.Color != nil:
		p.Detail = &financev1.TqmSampleRequest_Color{Color: tqmColorOut(r.Color)}
	case r.Advice != nil:
		p.Detail = &financev1.TqmSampleRequest_Advice{Advice: tqmAdviceOut(r.Advice)}
	}
	return p
}

// tqmDetailIn converts whichever input detail is set (at most one; the oneof guarantees it).
func tqmDetailIn(c *financev1.TqmSampleColorDetail, a *financev1.TqmSampleAdviceDetail) (*tqm.ColorDetail, *tqm.AdviceDetail, error) {
	if c != nil {
		return tqmColorIn(c), nil, nil
	}
	if a != nil {
		adv, err := tqmAdviceIn(a)
		return nil, adv, err
	}
	return nil, nil, nil
}

func tqmColorIn(c *financev1.TqmSampleColorDetail) *tqm.ColorDetail {
	return &tqm.ColorDetail{Product: c.GetProduct(), SampleForm: c.GetSampleForm(), CustomerPolymer: c.GetCustomerPolymer(),
		MgtPolymer: c.GetMgtPolymer(), CustomerLuster: c.GetCustomerLuster(), MgtLuster: c.GetMgtLuster(),
		CustomerCrossSection: c.GetCustomerCrossSection(), MgtCrossSection: c.GetMgtCrossSection(),
		CustomerDenier: c.GetCustomerDenier(), MgtDenier: c.GetMgtDenier(), CustomerFastness: c.GetCustomerFastness(),
		MgtFastness: c.GetMgtFastness(), CustomerEndUse: c.GetCustomerEndUse(), MgtEndUse: c.GetMgtEndUse(),
		CustomerMatching: c.GetCustomerMatching(), MgtMatching: c.GetMgtMatching(),
		CustomerLightSource: c.GetCustomerLightSource(), MgtLightSource: c.GetMgtLightSource(),
		CustomerDosing: c.GetCustomerDosing(), MgtDosing: c.GetMgtDosing(), Priority: c.GetPriority(),
		Reference: c.GetReference(), Potential: c.GetPotential(), Notes: c.GetNotes(), ShadeID: c.ShadeId,
		ShadeCode: c.GetShadeCode(), ShadeName: c.GetShadeName()}
}

func tqmColorOut(c *tqm.ColorDetail) *financev1.TqmSampleColorDetail {
	return &financev1.TqmSampleColorDetail{Product: c.Product, SampleForm: c.SampleForm, CustomerPolymer: c.CustomerPolymer,
		MgtPolymer: c.MgtPolymer, CustomerLuster: c.CustomerLuster, MgtLuster: c.MgtLuster,
		CustomerCrossSection: c.CustomerCrossSection, MgtCrossSection: c.MgtCrossSection, CustomerDenier: c.CustomerDenier,
		MgtDenier: c.MgtDenier, CustomerFastness: c.CustomerFastness, MgtFastness: c.MgtFastness,
		CustomerEndUse: c.CustomerEndUse, MgtEndUse: c.MgtEndUse, CustomerMatching: c.CustomerMatching,
		MgtMatching: c.MgtMatching, CustomerLightSource: c.CustomerLightSource, MgtLightSource: c.MgtLightSource,
		CustomerDosing: c.CustomerDosing, MgtDosing: c.MgtDosing, Priority: c.Priority, Reference: c.Reference,
		Potential: c.Potential, Notes: c.Notes, ShadeId: c.ShadeID, ShadeCode: c.ShadeCode, ShadeName: c.ShadeName}
}

// tqmDec parses an optional decimal string ("" = NULL). The proto pattern already
// bounds it to 12.6 digits, so this only fails on a bypassed validator.
func tqmDec(field, s string) (decimal.NullDecimal, error) {
	if s == "" {
		return decimal.NullDecimal{}, nil
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return decimal.NullDecimal{}, fmt.Errorf("%w: %s is not a decimal", tqm.ErrInvalidInput, field)
	}
	return decimal.NewNullDecimal(d), nil
}

func tqmDecOut(d decimal.NullDecimal) string {
	if !d.Valid {
		return ""
	}
	return d.Decimal.String()
}

// tqmAdviceIn converts the advice; total_invoice is ignored (server-computed, Decision 4).
func tqmAdviceIn(a *financev1.TqmSampleAdviceDetail) (*tqm.AdviceDetail, error) {
	out := &tqm.AdviceDetail{Dept: a.GetDept(), Agent: a.GetAgent(), ContactPerson: a.GetContactPerson(),
		Country: a.GetCountry(), ShipAddress: a.GetShipAddress(), SendReason: a.GetSendReason(), Remarks: a.GetRemarks(),
		CurrencyCode: a.GetCurrencyCode(), Items: make([]tqm.AdviceItem, len(a.GetItems()))}
	var err error
	if out.InsuranceCost, err = tqmDec("insurance_cost", a.GetInsuranceCost()); err != nil {
		return nil, err
	}
	if out.DomesticCost, err = tqmDec("domestic_cost", a.GetDomesticCost()); err != nil {
		return nil, err
	}
	if out.EstimatedSellingPrice, err = tqmDec("estimated_selling_price", a.GetEstimatedSellingPrice()); err != nil {
		return nil, err
	}
	for i, it := range a.GetItems() {
		if out.Items[i], err = tqmItemIn(it); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func tqmItemIn(it *financev1.TqmSampleAdviceItem) (tqm.AdviceItem, error) {
	out := tqm.AdviceItem{ID: it.GetItemId(), LineNo: it.GetLineNo(), ProductName: it.GetProductName(),
		Denier: it.GetDenier(), Filament: it.GetFilament(), QtyUOM: it.GetQtyUom(), HSCode: it.GetHsCode(),
		ShadeID: it.ShadeId, ShadeCode: it.GetShadeCode(), ShadeName: it.GetShadeName(), Notes: it.GetNotes(),
		BWS: it.GetBws(), Contraction: it.GetContraction(), Elongation: it.GetElongation(), Entanglement: it.GetEntanglement(),
		FiberShrinkage: it.GetFiberShrinkage(), KnotRetention1st: it.GetKnotRetention_1St(),
		KnotRetention2nd: it.GetKnotRetention_2Nd(), Modulus: it.GetModulus(), OPU: it.GetOpu(), PaperTube: it.GetPaperTube(),
		Stability: it.GetStability(), Tenacity: it.GetTenacity(), Torque: it.GetTorque(), TotalRecovery: it.GetTotalRecovery(),
		TwistDirection: it.GetTwistDirection(), TwistPerM: it.GetTwistPerM()}
	var err error
	if out.Qty, err = tqmDec("qty", it.GetQty()); err != nil {
		return out, err
	}
	if out.Price, err = tqmDec("price", it.GetPrice()); err != nil {
		return out, err
	}
	out.NetWeightKg, err = tqmDec("net_weight_kg", it.GetNetWeightKg())
	return out, err
}

func tqmAdviceOut(a *tqm.AdviceDetail) *financev1.TqmSampleAdviceDetail {
	items := make([]*financev1.TqmSampleAdviceItem, len(a.Items))
	for i := range a.Items {
		it := &a.Items[i]
		items[i] = &financev1.TqmSampleAdviceItem{ItemId: it.ID, LineNo: it.LineNo, ProductName: it.ProductName,
			Denier: it.Denier, Filament: it.Filament, Qty: tqmDecOut(it.Qty), QtyUom: it.QtyUOM, Price: tqmDecOut(it.Price),
			HsCode: it.HSCode, NetWeightKg: tqmDecOut(it.NetWeightKg), ShadeId: it.ShadeID, ShadeCode: it.ShadeCode,
			ShadeName: it.ShadeName, Notes: it.Notes, Bws: it.BWS, Contraction: it.Contraction, Elongation: it.Elongation,
			Entanglement: it.Entanglement, FiberShrinkage: it.FiberShrinkage, KnotRetention_1St: it.KnotRetention1st,
			KnotRetention_2Nd: it.KnotRetention2nd, Modulus: it.Modulus, Opu: it.OPU, PaperTube: it.PaperTube,
			Stability: it.Stability, Tenacity: it.Tenacity, Torque: it.Torque, TotalRecovery: it.TotalRecovery,
			TwistDirection: it.TwistDirection, TwistPerM: it.TwistPerM}
	}
	return &financev1.TqmSampleAdviceDetail{Dept: a.Dept, Agent: a.Agent, ContactPerson: a.ContactPerson, Country: a.Country,
		ShipAddress: a.ShipAddress, SendReason: a.SendReason, InsuranceCost: tqmDecOut(a.InsuranceCost),
		DomesticCost: tqmDecOut(a.DomesticCost), EstimatedSellingPrice: tqmDecOut(a.EstimatedSellingPrice),
		TotalInvoice: a.TotalInvoice.StringFixed(a.CurrencyDecimals), Remarks: a.Remarks, CurrencyCode: a.CurrencyCode, Items: items}
}
