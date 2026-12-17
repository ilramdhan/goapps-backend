package grpc

import (
	"context"
	"strings"
	"time"

	commonv1 "github.com/mutugading/goapps-backend/gen/common/v1"
	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	apptqm "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsample"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// TqmSampleShipmentHandler implements financev1.TqmSampleShipmentServiceServer.
type TqmSampleShipmentHandler struct {
	financev1.UnimplementedTqmSampleShipmentServiceServer
	ship     *apptqm.ShipmentHandler
	validate *ValidationHelper
}

// NewTqmSampleShipmentHandler constructs a TqmSampleShipmentHandler.
func NewTqmSampleShipmentHandler(ship *apptqm.ShipmentHandler) (*TqmSampleShipmentHandler, error) {
	v, err := NewValidationHelper()
	if err != nil {
		return nil, err
	}
	return &TqmSampleShipmentHandler{ship: ship, validate: v}, nil
}

// CreateTqmSampleShipment prepares the shipment and moves the request to READY_TO_SEND (officer).
func (h *TqmSampleShipmentHandler) CreateTqmSampleShipment(ctx context.Context, req *financev1.CreateTqmSampleShipmentRequest) (*financev1.CreateTqmSampleShipmentResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.CreateTqmSampleShipmentResponse{Base: b}, nil
	}
	sh, err := h.ship.Create(ctx, apptqm.CreateShipmentCommand{RequestID: req.GetRequestId(), Subject: req.GetSubject(),
		RecipientUserID: req.GetRecipientUserId(), Notes: req.GetNotes(), VariantIDs: req.GetVariantIds(),
		AdviceItemIDs: req.GetAdviceItemIds(), ExpectedStatus: tqmStatusIn(req.GetExpectedStatus()), Actor: tqmActor(ctx)})
	if err != nil {
		return &financev1.CreateTqmSampleShipmentResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.CreateTqmSampleShipmentResponse{Base: successResponse("Shipment created successfully"), Data: tqmShipmentProto(sh)}, nil
}

// UpdateTqmSampleShipment edits a READY shipment; a despatched one is FailedPrecondition.
func (h *TqmSampleShipmentHandler) UpdateTqmSampleShipment(ctx context.Context, req *financev1.UpdateTqmSampleShipmentRequest) (*financev1.UpdateTqmSampleShipmentResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.UpdateTqmSampleShipmentResponse{Base: b}, nil
	}
	sh, err := h.ship.Update(ctx, apptqm.UpdateShipmentCommand{ShipmentID: req.GetShipmentId(), Subject: req.GetSubject(),
		Notes: req.GetNotes(), VariantIDs: req.GetVariantIds(), AdviceItemIDs: req.GetAdviceItemIds(), Actor: tqmActor(ctx)})
	if err != nil {
		return &financev1.UpdateTqmSampleShipmentResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.UpdateTqmSampleShipmentResponse{Base: successResponse("Shipment updated successfully"), Data: tqmShipmentProto(sh)}, nil
}

// DespatchTqmSampleShipment despatches a READY shipment (despatch role or officer).
func (h *TqmSampleShipmentHandler) DespatchTqmSampleShipment(ctx context.Context, req *financev1.DespatchTqmSampleShipmentRequest) (*financev1.DespatchTqmSampleShipmentResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.DespatchTqmSampleShipmentResponse{Base: b}, nil
	}
	weight, err := tqmDec("gross_weight_kg", req.GetGrossWeightKg())
	if err != nil {
		return &financev1.DespatchTqmSampleShipmentResponse{Base: tqmReqErrToBase(err)}, nil
	}
	rate, err := tqmDec("rate_per_kg", req.GetRatePerKg())
	if err != nil {
		return &financev1.DespatchTqmSampleShipmentResponse{Base: tqmReqErrToBase(err)}, nil
	}
	sh, err := h.ship.Despatch(ctx, apptqm.DespatchCommand{ShipmentID: req.GetShipmentId(),
		DespatchInput: tqm.DespatchInput{Courier: req.GetCourier(), ShipAddress: req.GetShipAddress(),
			PackageCount: req.GetPackageCount(), Dimensions: req.GetDimensions(), GrossWeightKg: weight.Decimal,
			RatePerKg: rate.Decimal, CurrencyCode: req.GetCurrencyCode(), DespatchDate: req.GetDespatchDate()},
		Actor: tqmActor(ctx)})
	if err != nil {
		return &financev1.DespatchTqmSampleShipmentResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.DespatchTqmSampleShipmentResponse{Base: successResponse("Shipment despatched successfully"), Data: tqmShipmentProto(sh)}, nil
}

// GetTqmSampleShipmentByRequest returns the shipment of a request; NotFound when it has none yet.
func (h *TqmSampleShipmentHandler) GetTqmSampleShipmentByRequest(ctx context.Context, req *financev1.GetTqmSampleShipmentByRequestRequest) (*financev1.GetTqmSampleShipmentByRequestResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.GetTqmSampleShipmentByRequestResponse{Base: b}, nil
	}
	sh, err := h.ship.ByRequest(ctx, req.GetRequestId())
	if err != nil {
		return &financev1.GetTqmSampleShipmentByRequestResponse{Base: tqmReqErrToBase(err)}, nil
	}
	return &financev1.GetTqmSampleShipmentByRequestResponse{Base: successResponse("Shipment retrieved successfully"), Data: tqmShipmentProto(sh)}, nil
}

// ListTqmSampleShipments lists shipments (despatch queue).
func (h *TqmSampleShipmentHandler) ListTqmSampleShipments(ctx context.Context, req *financev1.ListTqmSampleShipmentsRequest) (*financev1.ListTqmSampleShipmentsResponse, error) {
	if b := h.validate.ValidateRequest(req); b != nil {
		return &financev1.ListTqmSampleShipmentsResponse{Base: b}, nil
	}
	f := tqm.ShipmentFilter{Page: int(req.GetPage()), PageSize: int(req.GetPageSize()), Search: req.GetSearch()}
	if st := req.GetStatus(); st != financev1.TqmSampleShipmentStatus_TQM_SAMPLE_SHIPMENT_STATUS_UNSPECIFIED {
		f.Status = tqm.ShipmentStatus(strings.TrimPrefix(st.String(), tqmShipmentStatusPrefix))
	}
	f.Normalize()
	rows, total, err := h.ship.List(ctx, f)
	if err != nil {
		return &financev1.ListTqmSampleShipmentsResponse{Base: tqmReqErrToBase(err)}, nil
	}
	out := make([]*financev1.TqmSampleShipment, len(rows))
	for i, sh := range rows {
		out[i] = tqmShipmentProto(sh)
	}
	return &financev1.ListTqmSampleShipmentsResponse{Base: successResponse("Shipments retrieved successfully"), Data: out,
		Pagination: paginationResponse(int32(f.Page), int32(f.PageSize), total)}, nil //nolint:gosec // page comes from an int32; size <= 100
}

// --- mapping ---

const tqmShipmentStatusPrefix = "TQM_SAMPLE_SHIPMENT_STATUS_"

// tqmShipmentProto maps a shipment; unset weight and rate map to "".
func tqmShipmentProto(s *tqm.Shipment) *financev1.TqmSampleShipment {
	audit := &commonv1.AuditInfo{CreatedAt: s.CreatedAt.Format(time.RFC3339), CreatedBy: s.CreatedBy}
	if s.UpdatedAt != nil {
		audit.UpdatedAt = s.UpdatedAt.Format(time.RFC3339)
	}
	if s.UpdatedBy != nil {
		audit.UpdatedBy = *s.UpdatedBy
	}
	items := make([]*financev1.TqmSampleShipmentItem, len(s.Items))
	for i, it := range s.Items {
		items[i] = &financev1.TqmSampleShipmentItem{ItemId: it.ID, VariantId: it.VariantID, AdviceItemId: it.AdviceItemID,
			Description: it.Description}
	}
	return &financev1.TqmSampleShipment{ShipmentId: s.ID, RequestId: s.RequestID, RequestNo: s.RequestNo,
		CustomerName: s.CustomerName, ShipmentNo: s.ShipmentNo,
		Status:  financev1.TqmSampleShipmentStatus(financev1.TqmSampleShipmentStatus_value[tqmShipmentStatusPrefix+string(s.Status)]),
		Subject: s.Subject, RecipientUserId: s.RecipientUserID, RecipientName: s.RecipientName, Notes: s.Notes,
		Courier: s.Courier, ShipAddress: s.ShipAddress, PackageCount: s.PackageCount, Dimensions: s.Dimensions,
		GrossWeightKg: tqmDecOut(s.GrossWeightKg), Audit: audit, RatePerKg: tqmDecOut(s.RatePerKg), CurrencyCode: s.CurrencyCode,
		DespatchDate: s.DespatchDate, DespatchedBy: s.DespatchedBy, Items: items}
}
