package tqmsample

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
)

// trialsTx serves TrialsByRequest only; the other ShipmentTx methods panic if reached.
type trialsTx struct {
	tqm.ShipmentTx
	trials []*tqm.LabTrial
}

func (f trialsTx) TrialsByRequest(context.Context, int64) ([]*tqm.LabTrial, error) {
	return f.trials, nil
}

func TestShipmentItems_Color(t *testing.T) {
	old := &tqm.LabTrial{Status: tqm.TrialDone, Variants: []tqm.LabVariant{{ID: 1, Result: tqm.ResultOK}}}
	latest := &tqm.LabTrial{Status: tqm.TrialDone, TrialNo: "T2", Variants: []tqm.LabVariant{
		{ID: 2, DevNo: "A", Result: tqm.ResultOK}, {ID: 3, DevNo: "B", Result: tqm.ResultNotOK}}}
	open := &tqm.LabTrial{Status: tqm.TrialSent, Variants: []tqm.LabVariant{{ID: 4, Result: tqm.ResultOK}}}
	req := &tqm.Request{ID: 7, Type: tqm.TypeColor}
	tx := trialsTx{trials: []*tqm.LabTrial{old, latest, open}}

	items, err := shipmentItems(context.Background(), tx, req, []int64{2}, nil)
	require.NoError(t, err)
	assert.Equal(t, []tqm.ShipmentItem{{VariantID: 2}}, items)

	for name, c := range map[string]struct{ variants, advice []int64 }{
		"NOT_OK variant":  {variants: []int64{3}},
		"older trial":     {variants: []int64{1}},
		"open trial":      {variants: []int64{4}},
		"no items":        {},
		"advice item ids": {variants: []int64{2}, advice: []int64{9}},
	} {
		_, err := shipmentItems(context.Background(), tx, req, c.variants, c.advice)
		assert.True(t, errors.Is(err, tqm.ErrInvalidInput), "%s: %v", name, err)
	}
	_, err = shipmentItems(context.Background(), trialsTx{trials: []*tqm.LabTrial{open}}, req, []int64{4}, nil)
	assert.ErrorIs(t, err, tqm.ErrInvalidInput, "no DONE trial yet")
}

type fakeNames struct {
	names    map[string]string
	err      error
	calls    int
	deadline time.Duration // time left on the ctx of the last call (0 = no deadline)
}

func (f *fakeNames) UserName(ctx context.Context, id string) (string, error) {
	f.calls++
	if d, ok := ctx.Deadline(); ok {
		f.deadline = time.Until(d)
	}
	if f.err != nil {
		return "", f.err
	}
	if n, ok := f.names[id]; ok {
		return n, nil
	}
	return "", tqm.ErrUserNotFound
}

func TestResolveRecipient(t *testing.T) {
	ctx := context.Background()
	names := &fakeNames{names: map[string]string{"u1": "Alice Marketing"}}
	h := &ShipmentHandler{Users: names}

	got, err := h.resolveRecipient(ctx, "u1")
	require.NoError(t, err)
	assert.Equal(t, "Alice Marketing", got)

	got, err = h.resolveRecipient(ctx, "")
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Equal(t, 1, names.calls, "an empty id asks IAM nothing")

	_, err = h.resolveRecipient(ctx, "ghost")
	assert.ErrorIs(t, err, tqm.ErrInvalidInput, "unknown user is a 400")

	assert.Positive(t, names.deadline, "the IAM lookup runs under its own timeout")
	assert.LessOrEqual(t, names.deadline, recipientLookupTimeout)

	got, err = (&ShipmentHandler{Users: &fakeNames{err: errors.New("iam down")}}).resolveRecipient(ctx, "u1")
	require.NoError(t, err, "an IAM outage degrades: the shipment is still created")
	assert.Empty(t, got, "an IAM outage leaves the name empty")

	got, err = (&ShipmentHandler{}).resolveRecipient(ctx, "u1")
	require.NoError(t, err)
	assert.Empty(t, got, "no resolver: the name stays empty")
}

func TestShipmentItems_Sample(t *testing.T) {
	req := &tqm.Request{ID: 8, Type: tqm.TypeSample, Advice: &tqm.AdviceDetail{Items: []tqm.AdviceItem{{ID: 10}, {ID: 11}}}}
	items, err := shipmentItems(context.Background(), trialsTx{}, req, nil, []int64{11, 10})
	require.NoError(t, err)
	assert.Equal(t, []tqm.ShipmentItem{{AdviceItemID: 11}, {AdviceItemID: 10}}, items)

	for name, c := range map[string]struct{ variants, advice []int64 }{
		"foreign advice item": {advice: []int64{99}},
		"variant ids":         {variants: []int64{1}, advice: []int64{10}},
		"no items":            {},
	} {
		_, err := shipmentItems(context.Background(), trialsTx{}, req, c.variants, c.advice)
		assert.True(t, errors.Is(err, tqm.ErrInvalidInput), "%s: %v", name, err)
	}
}
