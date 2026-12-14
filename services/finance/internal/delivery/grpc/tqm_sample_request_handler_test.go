package grpc

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	apptqm "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsample"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costauditlog"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/iamclient"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/iamnotifier"
)

// fakeTqmRepo is an in-memory tqm.Repository/TxRepository holding one request.
type fakeTqmRepo struct {
	req     *tqm.Request
	history []tqm.HistoryEntry
	tqm.Repository
}

func (f *fakeTqmRepo) InTx(_ context.Context, fn func(tqm.TxRepository) error) error { return fn(f) }
func (f *fakeTqmRepo) GetForUpdate(_ context.Context, id int64) (*tqm.Request, error) {
	if f.req == nil || f.req.ID != id {
		return nil, tqm.ErrNotFound
	}
	c := *f.req
	return &c, nil
}
func (f *fakeTqmRepo) NextNo(context.Context, string, int) (int, error) { return 1, nil }
func (f *fakeTqmRepo) Save(_ context.Context, r *tqm.Request) error {
	c := *r
	f.req = &c
	return nil
}
func (f *fakeTqmRepo) AddHistory(_ context.Context, h tqm.HistoryEntry) error {
	f.history = append(f.history, h)
	return nil
}

type fakeTqmAudit struct{ got []costauditlog.NewInput }

func (a *fakeTqmAudit) Emit(_ context.Context, in costauditlog.NewInput) error {
	a.got = append(a.got, in)
	return nil
}

type fakeTqmNotifier struct{ keys []string }

func (n *fakeTqmNotifier) Notify(_ context.Context, r *tqm.Request, a tqm.Action, _ tqm.Actor) {
	n.keys = append(n.keys, string(a)+":"+r.RequestNo+":"+string(rune('0'+r.Revision)))
}

func tqmTestHandler(t *testing.T, status tqm.Status) (*TqmSampleRequestHandler, *fakeTqmRepo, *fakeTqmAudit, *fakeTqmNotifier) {
	t.Helper()
	repo := &fakeTqmRepo{req: &tqm.Request{ID: 1, Type: tqm.TypeColor, Status: status, RequestNo: "TQ-1", RequesterUserID: "req-1",
		CustomerName: "Prospect", Color: &tqm.ColorDetail{Product: "p"}}}
	audit, n := &fakeTqmAudit{}, &fakeTqmNotifier{}
	// Prospect + detail without lookups/shade: submit re-validation never hits the readers.
	tr := apptqm.NewTransitionHandler(repo, apptqm.NewValidator(repo, nil, nil), audit)
	tr.Notifier = n
	h, err := NewTqmSampleRequestHandler(TqmSampleRequestDeps{Transition: tr})
	require.NoError(t, err)
	return h, repo, audit, n
}

func tqmCtx(user string, roles ...string) context.Context {
	ctx := context.WithValue(context.Background(), AuthUserIDKey, user)
	ctx = context.WithValue(ctx, AuthUsernameKey, user)
	return context.WithValue(ctx, AuthRolesKey, roles)
}

func TestTqmSampleApprove(t *testing.T) {
	h, repo, audit, n := tqmTestHandler(t, tqm.StatusSubmitted)
	resp, err := h.ApproveTqmSampleRequest(tqmCtx("boss", tqm.RoleApprover), &financev1.ApproveTqmSampleRequestRequest{RequestId: 1})
	require.NoError(t, err)
	require.True(t, resp.GetBase().GetIsSuccess(), resp.GetBase().GetMessage())
	assert.Equal(t, tqm.StatusApproved, repo.req.Status)
	assert.Equal(t, "boss", repo.req.ApproverUserID)
	require.Len(t, repo.history, 1)
	assert.Equal(t, tqm.ActionApprove, repo.history[0].Action)
	require.Len(t, audit.got, 1)
	assert.Equal(t, costauditlog.OpStatusChange, audit.got[0].Operation)
	assert.Equal(t, []string{"APPROVE:TQ-1:0"}, n.keys)
}

func TestTqmSampleReject(t *testing.T) {
	h, repo, _, _ := tqmTestHandler(t, tqm.StatusSubmitted)
	ctx := tqmCtx("boss", tqm.RoleApprover)
	resp, err := h.RejectTqmSampleRequest(ctx, &financev1.RejectTqmSampleRequestRequest{RequestId: 1})
	require.NoError(t, err)
	assert.Equal(t, "400", resp.GetBase().GetStatusCode())
	assert.Equal(t, tqm.StatusSubmitted, repo.req.Status)

	resp, err = h.RejectTqmSampleRequest(ctx, &financev1.RejectTqmSampleRequestRequest{RequestId: 1, Reason: "bad shade"})
	require.NoError(t, err)
	require.True(t, resp.GetBase().GetIsSuccess(), resp.GetBase().GetMessage())
	assert.Equal(t, tqm.StatusRejected, repo.req.Status)
	assert.Equal(t, "bad shade", repo.history[0].Note)
}

// captureIAM records what the real notifier sends to IAM.
type captureIAM struct {
	iamclient.NotificationClient
	keys []string
}

func (c *captureIAM) RequestNotification(_ context.Context, p iamclient.RequestNotificationParams) error {
	c.keys = append(c.keys, p.IdempotencyKey)
	return nil
}

// Real notifier over a capture client: the production idempotency key carries
// the revision, so the re-approval after a revise is a new notification.
func TestTqmSampleApproveReviseApproveAgain(t *testing.T) {
	h, repo, _, _ := tqmTestHandler(t, tqm.StatusSubmitted)
	iam := &captureIAM{}
	h.transition.Notifier = iamnotifier.NewTqmSampleNotifier(iam)
	boss, owner := tqmCtx("boss", tqm.RoleApprover), tqmCtx("req-1", tqm.RoleRequester)
	_, err := h.ApproveTqmSampleRequest(boss, &financev1.ApproveTqmSampleRequestRequest{RequestId: 1})
	require.NoError(t, err)
	_, err = h.ReviseTqmSampleRequest(owner, &financev1.ReviseTqmSampleRequestRequest{RequestId: 1})
	require.NoError(t, err)
	_, err = h.SubmitTqmSampleRequest(owner, &financev1.SubmitTqmSampleRequestRequest{RequestId: 1})
	require.NoError(t, err)
	resp, err := h.ApproveTqmSampleRequest(boss, &financev1.ApproveTqmSampleRequestRequest{RequestId: 1})
	require.NoError(t, err)
	require.True(t, resp.GetBase().GetIsSuccess(), resp.GetBase().GetMessage())
	assert.Equal(t, tqm.StatusApproved, repo.req.Status)
	assert.Equal(t, []string{"TQM_SAMPLE_APPROVED:1:0", "TQM_SAMPLE_APPROVED:1:1"}, iam.keys)
}

// expected_status mismatch: 412, nothing saved, no history row.
func TestTqmSampleCancelExpectedStatusMismatch(t *testing.T) {
	h, repo, _, _ := tqmTestHandler(t, tqm.StatusApproved)
	resp, err := h.CancelTqmSampleRequest(tqmCtx("req-1", tqm.RoleRequester), &financev1.CancelTqmSampleRequestRequest{RequestId: 1,
		Reason: "x", ExpectedStatus: financev1.TqmSampleRequestStatus_TQM_SAMPLE_REQUEST_STATUS_SUBMITTED})
	require.NoError(t, err)
	assert.Equal(t, "412", resp.GetBase().GetStatusCode())
	assert.Equal(t, tqm.StatusApproved, repo.req.Status)
	assert.Empty(t, repo.history)
}

func TestTqmSampleApproveOwnRequestForbidden(t *testing.T) {
	h, repo, _, n := tqmTestHandler(t, tqm.StatusSubmitted)
	resp, err := h.ApproveTqmSampleRequest(tqmCtx("req-1", tqm.RoleApprover), &financev1.ApproveTqmSampleRequestRequest{RequestId: 1})
	require.NoError(t, err)
	assert.Equal(t, "403", resp.GetBase().GetStatusCode()) // wrapErrorInResponse maps 403 <-> PermissionDenied
	assert.Equal(t, tqm.StatusSubmitted, repo.req.Status)
	assert.Empty(t, n.keys)
}

func TestTqmSampleApproveNeedsPermission(t *testing.T) {
	ctx := context.WithValue(context.Background(), AuthPermissionsKey, []string{"finance.tqmsample.request.view", "finance.tqmsample.request.submit"})
	info := &grpc.UnaryServerInfo{FullMethod: "/finance.v1.TqmSampleRequestService/ApproveTqmSampleRequest"}
	_, err := PermissionInterceptor()(ctx, nil, info, func(context.Context, any) (any, error) { return "ok", nil })
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
}

type failingIAM struct{ iamclient.NotificationClient }

func (failingIAM) RequestNotification(context.Context, iamclient.RequestNotificationParams) error {
	return errors.New("iam down")
}

// The real notifier over a failing IAM client: the RPC still succeeds and the status is committed.
func TestTqmSampleNotifierErrorDoesNotFailRPC(t *testing.T) {
	h, repo, _, _ := tqmTestHandler(t, tqm.StatusSubmitted)
	h.transition.Notifier = iamnotifier.NewTqmSampleNotifier(failingIAM{})
	resp, err := h.ApproveTqmSampleRequest(tqmCtx("boss", tqm.RoleApprover), &financev1.ApproveTqmSampleRequestRequest{RequestId: 1})
	require.NoError(t, err)
	assert.True(t, resp.GetBase().GetIsSuccess())
	assert.Equal(t, tqm.StatusApproved, repo.req.Status)
}
