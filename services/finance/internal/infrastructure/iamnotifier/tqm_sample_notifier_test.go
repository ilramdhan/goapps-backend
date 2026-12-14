package iamnotifier_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	iamv1 "github.com/mutugading/goapps-backend/gen/iam/v1"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/iamnotifier"
)

func TestTqmSampleNotifier_ApproveShape(t *testing.T) {
	c := &captureClient{}
	n := iamnotifier.NewTqmSampleNotifier(c)
	n.Notify(context.Background(), &tqm.Request{ID: 7, Revision: 2, RequestNo: "TQ-1", RequesterUserID: "u1"}, tqm.ActionApprove, tqm.Actor{})

	require.Len(t, c.got, 1)
	p := c.got[0]
	assert.Equal(t, "TQM_SAMPLE_APPROVED", p.EventType)
	assert.Equal(t, "finance", p.SourceService)
	assert.Equal(t, "tqm_sample_request", p.SourceType)
	assert.Equal(t, "TQM_SAMPLE_APPROVED:7:2", p.IdempotencyKey)
	assert.JSONEq(t, `{"path":"/tqm/sample/requests/7"}`, p.ActionPayload)
	require.Len(t, p.Rules, 1)
	assert.Equal(t, iamv1.RecipientRuleType_RECIPIENT_RULE_TYPE_BY_USER_ID, p.Rules[0].RuleType)
	assert.Equal(t, "u1", p.Rules[0].Value)
}

func TestTqmSampleNotifier_RejectAndIgnored(t *testing.T) {
	c := &captureClient{err: errors.New("iam down")}
	n := iamnotifier.NewTqmSampleNotifier(c)
	r := &tqm.Request{ID: 3, RequesterUserID: "u1"}
	n.Notify(context.Background(), r, tqm.ActionReject, tqm.Actor{}) // error is swallowed
	n.Notify(context.Background(), r, tqm.ActionCancel, tqm.Actor{}) // not a decision
	require.Len(t, c.got, 1)
	assert.Equal(t, "TQM_SAMPLE_REJECTED:3:0", c.got[0].IdempotencyKey)
}
