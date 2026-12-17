// TQM sample lab trial integration tests (Q020). LOCAL PostgreSQL only, via
// internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	auditapp "github.com/mutugading/goapps-backend/services/finance/internal/application/costauditlog"
	app "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsample"
	grpcdelivery "github.com/mutugading/goapps-backend/services/finance/internal/delivery/grpc"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

var (
	actorOfficer = tqm.Actor{UserID: "u-off", Name: "Officer", Roles: []string{tqm.RoleOfficer}}
	actorLab     = tqm.Actor{UserID: "u-lab", Name: "Lab", Roles: []string{tqm.RoleLab}}
)

type captureNotifier struct {
	mu   sync.Mutex
	acts []tqm.Action
}

func (n *captureNotifier) Notify(_ context.Context, _ *tqm.Request, a tqm.Action, _ tqm.Actor) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.acts = append(n.acts, a)
}

type tqmLabFixture struct {
	*tqmReqFixture
	lab           *app.LabHandler
	lh            *grpcdelivery.TqmSampleLabHandler
	notes         *captureNotifier
	internal, ext int64 // supplier ids
	inactive      int64
}

func newTqmLabFixture(t *testing.T, name string) *tqmLabFixture {
	t.Helper()
	f := &tqmLabFixture{tqmReqFixture: newTqmReqFixture(t, name), notes: &captureNotifier{}}
	ctx := context.Background()
	for _, s := range []struct {
		id                 *int64
		code               string
		internal, isActive bool
	}{{&f.internal, "MB", true, true}, {&f.ext, "EXT", false, true}, {&f.inactive, "OLD", true, false}} {
		require.NoError(t, f.db.QueryRowContext(ctx, `INSERT INTO tqm_sample_supplier (code, name, is_internal, is_active)
			VALUES ($1, $2, $3, $4) RETURNING supplier_id`, s.code, s.code+" supplier", s.internal, s.isActive).Scan(s.id))
	}
	f.lab = app.NewLabHandler(f.repo, postgres.NewTqmSampleSupplierRepository(f.db),
		auditapp.NewEmitter(postgres.NewCostAuditLogRepository(f.db)))
	f.lab.Notifier = f.notes
	f.lab.Clock = func() time.Time { return time.Date(2026, 6, 15, 3, 0, 0, 0, time.UTC) }
	var err error
	f.lh, err = grpcdelivery.NewTqmSampleLabHandler(f.lab)
	require.NoError(t, err)
	return f
}

// approved creates, submits and approves a COLOR request.
func (f *tqmLabFixture) approved(t *testing.T) int64 {
	t.Helper()
	id := f.create(t, actorA, colorReq("", "p")).GetRequestId()
	f.do(t, id, tqm.ActionSubmit, actorA, "")
	f.do(t, id, tqm.ActionApprove, actorAppr, "")
	return id
}

func (f *tqmLabFixture) sendRPC(reqID, supplier int64, a tqm.Actor) (*financev1.SendTqmSampleToLabResponse, error) {
	return f.lh.SendTqmSampleToLab(asUser(a), &financev1.SendTqmSampleToLabRequest{RequestId: reqID, SupplierId: supplier,
		RefName: "ref", PoyKg: "1.5", QtyBobbin: 2})
}

func (f *tqmLabFixture) send(t *testing.T, reqID, supplier int64) *financev1.TqmSampleLabTrial {
	t.Helper()
	resp, err := f.sendRPC(reqID, supplier, actorOfficer)
	require.NoError(t, err)
	require.Equal(t, "200", code(resp.GetBase()), resp.GetBase().GetMessage())
	return resp.GetData()
}

func (f *tqmLabFixture) accept(t *testing.T, trialID int64, a tqm.Actor) string {
	t.Helper()
	resp, err := f.lh.AcceptTqmSampleLabTrial(asUser(a), &financev1.AcceptTqmSampleLabTrialRequest{TrialId: trialID})
	require.NoError(t, err)
	return code(resp.GetBase())
}

func (f *tqmLabFixture) save(t *testing.T, trialID int64, vs ...*financev1.TqmSampleLabVariant) *financev1.TqmSampleLabTrial {
	t.Helper()
	resp, err := f.lh.SaveTqmSampleLabResults(asUser(actorLab), &financev1.SaveTqmSampleLabResultsRequest{TrialId: trialID, Variants: vs})
	require.NoError(t, err)
	require.Equal(t, "200", code(resp.GetBase()), resp.GetBase().GetMessage())
	return resp.GetData()
}

func (f *tqmLabFixture) complete(t *testing.T, trialID int64, a tqm.Actor) *financev1.CompleteTqmSampleLabTrialResponse {
	t.Helper()
	resp, err := f.lh.CompleteTqmSampleLabTrial(asUser(a), &financev1.CompleteTqmSampleLabTrialRequest{TrialId: trialID, Note: "done"})
	require.NoError(t, err)
	return resp
}

// doneTrial sends, accepts, records one OK variant and completes a trial.
func (f *tqmLabFixture) doneTrial(t *testing.T, reqID int64) *financev1.TqmSampleLabTrial {
	t.Helper()
	tr := f.send(t, reqID, f.internal)
	require.Equal(t, "200", f.accept(t, tr.GetTrialId(), actorLab))
	f.save(t, tr.GetTrialId(), &financev1.TqmSampleLabVariant{DevNo: "D1", Result: financev1.TqmSampleLabResult_TQM_SAMPLE_LAB_RESULT_OK})
	resp := f.complete(t, tr.GetTrialId(), actorLab)
	require.Equal(t, "200", code(resp.GetBase()), resp.GetBase().GetMessage())
	return resp.GetData()
}

func (f *tqmLabFixture) status(t *testing.T, id int64) tqm.Status {
	t.Helper()
	r, err := f.repo.GetByID(context.Background(), id)
	require.NoError(t, err)
	return r.Status
}

const (
	okResult    = financev1.TqmSampleLabResult_TQM_SAMPLE_LAB_RESULT_OK
	notOKResult = financev1.TqmSampleLabResult_TQM_SAMPLE_LAB_RESULT_NOT_OK
	trialDone   = financev1.TqmSampleLabTrialStatus_TQM_SAMPLE_LAB_TRIAL_STATUS_DONE
	trialSent   = financev1.TqmSampleLabTrialStatus_TQM_SAMPLE_LAB_TRIAL_STATUS_SENT
)

func TestTqmSampleLab_Flow(t *testing.T) {
	f := newTqmLabFixture(t, "tqm_lab_flow")
	ctx := context.Background()
	id := f.approved(t)

	tr := f.send(t, id, f.internal)
	assert.Equal(t, "TQM/001/VI/2026", tr.GetTrialNo())
	assert.Equal(t, trialSent, tr.GetStatus())
	assert.Equal(t, actorOfficer.UserID, tr.GetSentBy())
	assert.NotEmpty(t, tr.GetSentAt())
	assert.NotEmpty(t, tr.GetRequestNo())
	assert.Equal(t, "1.5", tr.GetPoyKg())
	assert.True(t, tr.GetSupplier().GetIsInternal())
	assert.True(t, tr.GetSupplier().GetIsActive())
	assert.Equal(t, tqm.StatusLabTrial, f.status(t, id))

	require.Equal(t, "200", f.accept(t, tr.GetTrialId(), actorLab))
	first := f.save(t, tr.GetTrialId(), &financev1.TqmSampleLabVariant{DevNo: "D1", ShadeCode: "S-1", Result: okResult},
		&financev1.TqmSampleLabVariant{DevNo: "D2"})
	require.Len(t, first.GetVariants(), 2)
	assert.Equal(t, "412", code(f.complete(t, tr.GetTrialId(), actorLab).GetBase()), "D2 has no result")

	d1 := first.GetVariants()[0]
	saved := f.save(t, tr.GetTrialId(), d1, &financev1.TqmSampleLabVariant{DevNo: "D2", Result: notOKResult})
	assert.Equal(t, d1.GetVariantId(), saved.GetVariants()[0].GetVariantId(), "variant id stays stable")

	done := f.complete(t, tr.GetTrialId(), actorLab)
	require.Equal(t, "200", code(done.GetBase()), done.GetBase().GetMessage())
	assert.Equal(t, trialDone, done.GetData().GetStatus())
	assert.Equal(t, "TQM/001/VI/2026", done.GetData().GetReceiptNo())
	assert.Equal(t, actorLab.UserID, done.GetData().GetCompletedBy())
	assert.Equal(t, 1, f.scalar(t, `SELECT last_no FROM tqm_sample_doc_counter WHERE doc_kind='TQM_RECV' AND period_key=2026`))
	assert.Equal(t, tqm.StatusResult, f.status(t, id))
	assert.Equal(t, []tqm.Action{tqm.ActionCompleteLab}, f.notes.acts, "requester notified on COMPLETE_LAB")

	v, reqID, err := f.repo.VariantByID(ctx, d1.GetVariantId())
	require.NoError(t, err)
	assert.Equal(t, id, reqID)
	assert.Equal(t, "S-1", v.ShadeCode)
	_, _, err = f.repo.VariantByID(ctx, 999999)
	assert.ErrorIs(t, err, tqm.ErrLabNotFound)

	// Retry: a new trial from RESULT; the first stays DONE with its variants.
	retry := f.send(t, id, f.internal)
	assert.Equal(t, "TQM/002/VI/2026", retry.GetTrialNo())
	list, err := f.lh.ListTqmSampleLabTrialsByRequest(asUser(actorA), &financev1.ListTqmSampleLabTrialsByRequestRequest{RequestId: id})
	require.NoError(t, err)
	require.Len(t, list.GetData(), 2)
	assert.True(t, list.GetData()[0].GetSupplier().GetIsActive(), "supplier is_active comes from the read")
	assert.Equal(t, trialDone, list.GetData()[0].GetStatus())
	assert.Len(t, list.GetData()[0].GetVariants(), 2)
	assert.Equal(t, trialSent, list.GetData()[1].GetStatus())
	assert.Empty(t, list.GetData()[1].GetVariants())

	hist, err := f.repo.ListHistory(ctx, id)
	require.NoError(t, err)
	acts := make([]tqm.Action, 0, len(hist))
	for _, h := range hist {
		acts = append(acts, h.Action)
		if h.Action == tqm.ActionAcceptLab || h.Action == tqm.ActionSaveResults {
			assert.Equal(t, h.FromStatus, h.ToStatus, "trial-only action keeps the request status")
		}
	}
	assert.Equal(t, []tqm.Action{tqm.ActionCreate, tqm.ActionSubmit, tqm.ActionApprove, tqm.ActionSendToLab, tqm.ActionAcceptLab,
		tqm.ActionSaveResults, tqm.ActionSaveResults, tqm.ActionCompleteLab, tqm.ActionSendToLab}, acts)
	assert.Positive(t, f.scalar(t, `SELECT count(*) FROM cost_audit_log WHERE cal_entity_type='TQM_SAMPLE_REQUEST'
		AND cal_entity_id=$1 AND cal_after_data::text LIKE '%COMPLETE_LAB%'`, id))
}

func TestTqmSampleLab_InternalScope(t *testing.T) {
	f := newTqmLabFixture(t, "tqm_lab_scope")
	inReq, extReq := f.approved(t), f.approved(t)
	in, ext := f.send(t, inReq, f.internal), f.send(t, extReq, f.ext)

	assert.Equal(t, "403", f.accept(t, ext.GetTrialId(), actorLab), "LAB on an external supplier")
	assert.Equal(t, "200", f.accept(t, in.GetTrialId(), actorLab))
	assert.Equal(t, "200", f.accept(t, ext.GetTrialId(), actorOfficer), "OFFICER works external trials")
	assert.Equal(t, "403", code(f.complete(t, ext.GetTrialId(), actorLab).GetBase()))

	listAs := func(a tqm.Actor) *financev1.ListTqmSampleLabTrialsResponse {
		resp, err := f.lh.ListTqmSampleLabTrials(asUser(a), &financev1.ListTqmSampleLabTrialsRequest{Page: 1, PageSize: 20})
		require.NoError(t, err)
		require.Equal(t, "200", code(resp.GetBase()), resp.GetBase().GetMessage())
		return resp
	}
	labList := listAs(actorLab)
	require.Len(t, labList.GetData(), 1)
	assert.Equal(t, in.GetTrialId(), labList.GetData()[0].GetTrialId())
	assert.Equal(t, int64(1), labList.GetPagination().GetTotalItems())
	assert.Len(t, listAs(actorOfficer).GetData(), 2)
	assert.Len(t, listAs(actorA).GetData(), 2, "a requester sees every trial")
	assert.Len(t, listAs(tqm.Actor{UserID: "u-desp", Roles: []string{tqm.RoleDespatch}}).GetData(), 1, "DESPATCH-only fails closed")
	assert.Len(t, listAs(tqm.Actor{UserID: "u-none"}).GetData(), 1, "no TQM role fails closed")

	byReq, err := f.lh.ListTqmSampleLabTrialsByRequest(asUser(actorLab), &financev1.ListTqmSampleLabTrialsByRequestRequest{RequestId: extReq})
	require.NoError(t, err)
	assert.Empty(t, byReq.GetData(), "LAB does not see external trials by request either")
}

func TestTqmSampleLab_CompleteVsCancelRace(t *testing.T) {
	f := newTqmLabFixture(t, "tqm_lab_race")
	ctx := context.Background()

	// Deterministic: cancelling a LAB_TRIAL request cancels its open trial.
	id := f.approved(t)
	tr := f.send(t, id, f.internal)
	f.do(t, id, tqm.ActionCancel, actorA, "customer withdrew")
	assert.Equal(t, "CANCELLED", f.trialStatus(t, tr.GetTrialId()))

	completeWins := 0
	defer func() { t.Logf("complete won %d of 10 rounds", completeWins) }()
	for range 10 {
		id := f.approved(t)
		tr := f.send(t, id, f.internal)
		require.Equal(t, "200", f.accept(t, tr.GetTrialId(), actorLab))
		f.save(t, tr.GetTrialId(), &financev1.TqmSampleLabVariant{DevNo: "D1", Result: okResult})

		errs := make([]error, 2)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, errs[0] = f.lab.Complete(ctx, tr.GetTrialId(), "", actorLab)
		}()
		go func() {
			defer wg.Done()
			_, errs[1] = f.trans.Handle(ctx, app.TransitionCommand{RequestID: id, Action: tqm.ActionCancel, Actor: actorA,
				Note: "stop", ExpectedStatus: tqm.StatusLabTrial})
		}()
		wg.Wait()
		ok := 0
		for _, err := range errs {
			if err == nil {
				ok++
				continue
			}
			assert.True(t, errors.Is(err, tqm.ErrInvalidTransition), "loser error: %v", err)
		}
		require.Equal(t, 1, ok, "complete vs cancel: exactly one wins (%v)", errs)

		reqSt, trSt := f.status(t, id), f.trialStatus(t, tr.GetTrialId())
		receipts := f.scalar(t, `SELECT count(receipt_no) FROM tqm_sample_lab_trial WHERE trial_id=$1`, tr.GetTrialId())
		if errs[0] == nil {
			completeWins++
			assert.Equal(t, []any{tqm.StatusResult, "DONE", 1}, []any{reqSt, trSt, receipts})
		} else {
			assert.Equal(t, []any{tqm.StatusCancelled, "CANCELLED", 0}, []any{reqSt, trSt, receipts})
		}
	}
}

func (f *tqmLabFixture) trialStatus(t *testing.T, trialID int64) string {
	t.Helper()
	var s string
	require.NoError(t, f.db.QueryRowContext(context.Background(), `SELECT status FROM tqm_sample_lab_trial WHERE trial_id=$1`, trialID).Scan(&s))
	return s
}

func TestTqmSampleLab_NumberingWIB(t *testing.T) {
	f := newTqmLabFixture(t, "tqm_lab_wib")
	id := f.approved(t)
	// 2026-12-31 23:30 UTC is 2027-01-01 06:30 WIB.
	f.lab.Clock = func() time.Time { return time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC) }

	// SUPP and RECV interleave on their own sequences.
	first := f.doneTrial(t, id)
	second := f.doneTrial(t, id)
	assert.Equal(t, "TQM/001/I/2027", first.GetTrialNo())
	assert.Equal(t, "TQM/001/I/2027", first.GetReceiptNo())
	assert.Equal(t, "TQM/002/I/2027", second.GetTrialNo())
	assert.Equal(t, "TQM/002/I/2027", second.GetReceiptNo())
	assert.Equal(t, 2, f.scalar(t, `SELECT last_no FROM tqm_sample_doc_counter WHERE doc_kind='TQM_SUPP' AND period_key=2027`))
	assert.Equal(t, 2, f.scalar(t, `SELECT last_no FROM tqm_sample_doc_counter WHERE doc_kind='TQM_RECV' AND period_key=2027`))
	assert.Equal(t, 0, f.scalar(t, `SELECT count(*) FROM tqm_sample_doc_counter WHERE doc_kind LIKE 'TQM_%' AND period_key=2026`))
}

func TestTqmSampleLab_SecondOpenTrial(t *testing.T) {
	f := newTqmLabFixture(t, "tqm_lab_second_open")
	id := f.approved(t)
	tr := f.send(t, id, f.internal)

	resp, err := f.sendRPC(id, f.internal, actorOfficer)
	require.NoError(t, err)
	assert.Equal(t, "412", code(resp.GetBase()), "second send while a trial is open")
	assert.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM tqm_sample_lab_trial WHERE request_id=$1`, id))

	// The partial unique index guards it even past the state machine.
	_, err = f.db.ExecContext(context.Background(), `INSERT INTO tqm_sample_lab_trial (request_id, trial_no, supplier_id, sent_at, sent_by)
		VALUES ($1, 'X/1', $2, NOW(), 'u')`, id, f.internal)
	require.ErrorContains(t, err, "uix_tqm_sample_lab_trial_open")
	assert.Equal(t, 1, f.scalar(t, `SELECT last_no FROM tqm_sample_doc_counter WHERE doc_kind='TQM_SUPP'`), "the failed send consumed no number")

	other := f.approved(t)
	for name, c := range map[string]struct {
		supplier int64
		actor    tqm.Actor
		want     string
	}{
		"requester cannot send": {f.internal, actorA, "403"},
		"lab cannot send":       {f.internal, actorLab, "403"},
		"inactive supplier":     {f.inactive, actorOfficer, "400"},
		"unknown supplier":      {999999, actorOfficer, "400"},
	} {
		resp, err := f.sendRPC(other, c.supplier, c.actor)
		require.NoError(t, err)
		assert.Equal(t, c.want, code(resp.GetBase()), "%s: %s", name, resp.GetBase().GetMessage())
	}
	sample := f.create(t, actorA, sampleReq(0, 0)).GetRequestId()
	f.do(t, sample, tqm.ActionSubmit, actorA, "")
	f.do(t, sample, tqm.ActionApprove, actorAppr, "")
	resp, err = f.sendRPC(sample, f.internal, actorOfficer)
	require.NoError(t, err)
	assert.Equal(t, "412", code(resp.GetBase()), "SAMPLE requests do not go to the lab")
	assert.Equal(t, "404", f.accept(t, 999999, actorLab))
	assert.Equal(t, trialSent, tr.GetStatus())
}
