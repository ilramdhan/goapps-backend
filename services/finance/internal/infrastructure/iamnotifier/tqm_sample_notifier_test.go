package iamnotifier_test

import (
	"context"
	"errors"
	"testing"
	"time"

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

func TestTqmSampleNotifier_Despatch(t *testing.T) {
	c := &captureClient{}
	n := iamnotifier.NewTqmSampleNotifier(c)
	n.Notify(context.Background(), &tqm.Request{ID: 9, Revision: 1, RequestNo: "SMA-001/2026", RequesterUserID: "u1"}, tqm.ActionDespatch, tqm.Actor{})
	n.Notify(context.Background(), &tqm.Request{ID: 9}, tqm.ActionShip, tqm.Actor{}) // not notified
	require.Len(t, c.got, 1)
	assert.Equal(t, "TQM_SAMPLE_DESPATCHED", c.got[0].EventType)
	assert.Equal(t, "TQM_SAMPLE_DESPATCHED:9:1", c.got[0].IdempotencyKey)
	assert.Equal(t, "u1", c.got[0].Rules[0].Value)
}

// Each completed trial (a retry has the same revision) is its own notification.
func TestTqmSampleNotifier_CompleteLab(t *testing.T) {
	c := &captureClient{}
	n := iamnotifier.NewTqmSampleNotifier(c)
	t1, t2 := time.Unix(100, 0), time.Unix(200, 0)
	n.Notify(context.Background(), &tqm.Request{ID: 5, RequesterUserID: "u1", UpdatedAt: &t1}, tqm.ActionCompleteLab, tqm.Actor{})
	n.Notify(context.Background(), &tqm.Request{ID: 5, RequesterUserID: "u1", UpdatedAt: &t2}, tqm.ActionCompleteLab, tqm.Actor{})
	n.Notify(context.Background(), &tqm.Request{ID: 5}, tqm.ActionSendToLab, tqm.Actor{}) // not notified
	require.Len(t, c.got, 2)
	assert.Equal(t, "TQM_SAMPLE_LAB_RESULT", c.got[0].EventType)
	assert.Equal(t, "u1", c.got[0].Rules[0].Value)
	assert.NotEqual(t, c.got[0].IdempotencyKey, c.got[1].IdempotencyKey)
}
