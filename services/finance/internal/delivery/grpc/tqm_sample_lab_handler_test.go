package grpc

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

func TestTqmTrialProto(t *testing.T) {
	sent := time.Date(2026, 12, 15, 1, 2, 3, 0, time.UTC)
	p := tqmTrialProto(&tqm.LabTrial{ID: 3, RequestID: 1, TrialNo: "TQM/001/XII/2026", Status: tqm.TrialAccepted,
		SupplierID: 9, SupplierCode: "MB", SupplierInternal: true, PoyKg: decimal.NewNullDecimal(decimal.RequireFromString("1.25")),
		SentAt: sent, SentBy: "u-off", AcceptedAt: &sent, AcceptedBy: "u-lab",
		Variants: []tqm.LabVariant{{ID: 7, DevNo: "D1", Result: tqm.ResultNotOK}, {ID: 8, DevNo: "D2"}}})
	assert.Equal(t, financev1.TqmSampleLabTrialStatus_TQM_SAMPLE_LAB_TRIAL_STATUS_ACCEPTED, p.GetStatus())
	assert.Equal(t, "2026-12-15T01:02:03Z", p.GetSentAt())
	assert.Equal(t, "u-off", p.GetSentBy())
	assert.Equal(t, "u-lab", p.GetAcceptedBy())
	assert.Empty(t, p.GetCompletedAt())
	assert.Equal(t, "1.25", p.GetPoyKg())
	assert.True(t, p.GetSupplier().GetIsInternal())
	require.Len(t, p.GetVariants(), 2)
	assert.Equal(t, financev1.TqmSampleLabResult_TQM_SAMPLE_LAB_RESULT_NOT_OK, p.GetVariants()[0].GetResult())
	assert.Equal(t, financev1.TqmSampleLabResult_TQM_SAMPLE_LAB_RESULT_UNSPECIFIED, p.GetVariants()[1].GetResult())

	in := tqmVariantsIn(p.GetVariants())
	assert.Equal(t, []tqm.LabResult{tqm.ResultNotOK, ""}, []tqm.LabResult{in[0].Result, in[1].Result})
	assert.Equal(t, int64(7), in[0].ID)
	assert.Equal(t, tqm.TrialDone, tqmTrialStatusIn(financev1.TqmSampleLabTrialStatus_TQM_SAMPLE_LAB_TRIAL_STATUS_DONE))
	assert.Empty(t, tqmTrialStatusIn(financev1.TqmSampleLabTrialStatus_TQM_SAMPLE_LAB_TRIAL_STATUS_UNSPECIFIED))
}

func TestTqmLabErrToBase(t *testing.T) {
	assert.Equal(t, "412", tqmReqErrToBase(fmt.Errorf("%w: D2", tqm.ErrLabIncomplete)).GetStatusCode())
	assert.Equal(t, "404", tqmReqErrToBase(tqm.ErrLabNotFound).GetStatusCode())
	assert.Equal(t, "403", tqmReqErrToBase(tqm.ErrForbidden).GetStatusCode())
}

// The proto rules reject a bad weight before any use case runs (lab is nil here).
func TestTqmSampleSendToLab_Validation(t *testing.T) {
	h, err := NewTqmSampleLabHandler(nil)
	require.NoError(t, err)
	for _, poy := range []string{"1.2.3", "-1", "1234567890123", "0.1234567"} {
		resp, err := h.SendTqmSampleToLab(context.Background(), &financev1.SendTqmSampleToLabRequest{RequestId: 1, SupplierId: 1, PoyKg: poy})
		require.NoError(t, err)
		assert.Equal(t, "400", resp.GetBase().GetStatusCode(), poy)
	}
}
