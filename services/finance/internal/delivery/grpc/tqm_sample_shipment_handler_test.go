package grpc

import (
	"fmt"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

func TestTqmReqErrToBase_Shipment(t *testing.T) {
	cases := map[string]struct {
		err  error
		want string
	}{
		"exists":                           {fmt.Errorf("x: %w", tqm.ErrShipmentExists), "409"},
		"not found":                        {tqm.ErrShipmentNotFound, "404"},
		"despatched is FailedPrecondition": {fmt.Errorf("%w: shipment is DESPATCHED", tqm.ErrInvalidTransition), "412"},
		"bad weight":                       {fmt.Errorf("%w: gross_weight_kg", tqm.ErrInvalidInput), "400"},
	}
	for name, c := range cases {
		assert.Equal(t, c.want, tqmReqErrToBase(c.err).GetStatusCode(), name)
	}
}

func TestTqmShipmentProto(t *testing.T) {
	now := time.Date(2026, 6, 15, 3, 0, 0, 0, time.UTC)
	p := tqmShipmentProto(&tqm.Shipment{ID: 1, Status: tqm.ShipmentDespatched, CreatedAt: now, GrossWeightKg: decimal.NewNullDecimal(decimal.RequireFromString("12.50")),
		Items: []tqm.ShipmentItem{{ID: 5, VariantID: 9, Description: "D1"}}})
	assert.Equal(t, financev1.TqmSampleShipmentStatus_TQM_SAMPLE_SHIPMENT_STATUS_DESPATCHED, p.GetStatus())
	assert.Equal(t, "12.5", p.GetGrossWeightKg())
	assert.Empty(t, p.GetRatePerKg(), "unset rate maps to empty, not 0")
	assert.Equal(t, int64(9), p.GetItems()[0].GetVariantId())
}
