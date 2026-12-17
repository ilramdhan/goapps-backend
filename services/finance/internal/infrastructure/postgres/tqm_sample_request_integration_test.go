// TQM sample request integration tests (Q012). LOCAL PostgreSQL only, via
// internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	commonv1 "github.com/mutugading/goapps-backend/gen/common/v1"
	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	auditapp "github.com/mutugading/goapps-backend/services/finance/internal/application/costauditlog"
	app "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsample"
	grpcdelivery "github.com/mutugading/goapps-backend/services/finance/internal/delivery/grpc"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

type tqmReqFixture struct {
	db    *postgres.DB
	repo  *postgres.TqmSampleRequestRepository
	trans *app.TransitionHandler
	h     *grpcdelivery.TqmSampleRequestHandler
}

var (
	actorA     = tqm.Actor{UserID: "u-a", Name: "Alice", Roles: []string{tqm.RoleRequester}}
	actorB     = tqm.Actor{UserID: "u-b", Name: "Bob", Roles: []string{tqm.RoleRequester}}
	actorAppr  = tqm.Actor{UserID: "u-head", Name: "Head", Roles: []string{tqm.RoleApprover}}
	actorAppr2 = tqm.Actor{UserID: "u-head2", Name: "Deputy", Roles: []string{tqm.RoleApprover}}
	actorAdmin = tqm.Actor{UserID: "u-root", Name: "Root", Roles: []string{tqm.RoleSuperAdmin}}
)

func newTqmReqFixture(t *testing.T, name string) *tqmReqFixture {
	t.Helper()
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	raw := srv.CreateDatabase(t, name, "")
	mig, err := pgcontainer.NewMigrator(ctx, raw, "../../../migrations/postgres")
	require.NoError(t, err)
	require.NoError(t, mig.UpTo(ctx, 20261217031344)) // through create_tqm_sample_shipment (Q022)
	db := postgres.NewDBFromSQL(raw)
	_, err = db.ExecContext(ctx, `INSERT INTO mst_customer (customer_code, customer_name, customer_is_active) VALUES
		('C001', 'Master One', TRUE), ('C002', 'Frozen Two', FALSE),
		('C1234567890123456789012345678901234567890123456789', 'Fifty Char', TRUE)`)
	require.NoError(t, err)

	repo := postgres.NewTqmSampleRequestRepository(db)
	audit := auditapp.NewEmitter(postgres.NewCostAuditLogRepository(db))
	v := app.NewValidator(repo, postgres.NewCustomerRepository(db), postgres.NewTqmSampleLookupRepository(db))
	trans := app.NewTransitionHandler(repo, v, audit)
	h, err := grpcdelivery.NewTqmSampleRequestHandler(grpcdelivery.TqmSampleRequestDeps{
		Create: app.NewCreateHandler(repo, v, audit), Update: app.NewUpdateHandler(repo, v, audit),
		Query: app.NewQueryHandler(repo), Transition: trans, Duplicate: app.NewDuplicateHandler(repo, v, audit),
		FromColor: app.NewCreateFromColorHandler(repo, v, audit),
	})
	require.NoError(t, err)
	return &tqmReqFixture{db: db, repo: repo, trans: trans, h: h}
}

func asUser(a tqm.Actor) context.Context {
	ctx := context.WithValue(context.Background(), grpcdelivery.AuthUserIDKey, a.UserID)
	ctx = context.WithValue(ctx, grpcdelivery.AuthUsernameKey, a.Name)
	return context.WithValue(ctx, grpcdelivery.AuthRolesKey, a.Roles)
}

func colorReq(code, name string) *financev1.CreateTqmSampleRequestRequest {
	return &financev1.CreateTqmSampleRequestRequest{CustomerCode: code, CustomerName: name,
		Detail: &financev1.CreateTqmSampleRequestRequest_Color{Color: &financev1.TqmSampleColorDetail{Product: "yarn"}}}
}

func sampleReq(source, parent int64) *financev1.CreateTqmSampleRequestRequest {
	return &financev1.CreateTqmSampleRequestRequest{CustomerName: "Prospect", SourceRequestId: source, ParentId: parent,
		Detail: &financev1.CreateTqmSampleRequestRequest_Advice{Advice: &financev1.TqmSampleAdviceDetail{
			Items: []*financev1.TqmSampleAdviceItem{{ProductName: "p1", Qty: "3", Price: "1.333333"}}}}}
}

// create makes a request through the RPC and fails the test on a non-200.
func (f *tqmReqFixture) create(t *testing.T, a tqm.Actor, in *financev1.CreateTqmSampleRequestRequest) *financev1.TqmSampleRequest {
	t.Helper()
	resp, err := f.h.CreateTqmSampleRequest(asUser(a), in)
	require.NoError(t, err)
	require.Equal(t, "200", resp.GetBase().GetStatusCode(), resp.GetBase().GetMessage())
	return resp.GetData()
}

func (f *tqmReqFixture) do(t *testing.T, id int64, act tqm.Action, a tqm.Actor, note string) *tqm.Request {
	t.Helper()
	r, err := f.trans.Handle(context.Background(), app.TransitionCommand{RequestID: id, Action: act, Actor: a, Note: note})
	require.NoError(t, err, "%s %d", act, id)
	return r
}

func (f *tqmReqFixture) scalar(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, f.db.QueryRowContext(context.Background(), q, args...).Scan(&n))
	return n
}

func code(b *commonv1.BaseResponse) string { return b.GetStatusCode() }

func TestTqmSampleNumbering_Concurrent(t *testing.T) {
	f := newTqmReqFixture(t, "tqm_req_numbering")
	f.trans.Clock = func() time.Time { return time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) }
	ids := make([]int64, 0, 50)
	for i := 0; i < 25; i++ {
		ids = append(ids, f.create(t, actorA, colorReq("", "p")).GetRequestId(), f.create(t, actorA, sampleReq(0, 0)).GetRequestId())
	}
	nos := make([]string, len(ids))
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id int64) {
			defer wg.Done()
			r, err := f.trans.Handle(context.Background(), app.TransitionCommand{RequestID: id, Action: tqm.ActionSubmit, Actor: actorA})
			errs[i] = err
			if err == nil {
				nos[i] = r.RequestNo
			}
		}(i, id)
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	want := make([]string, 0, 50)
	for i := 1; i <= 25; i++ {
		want = append(want, fmt.Sprintf("MGT-PD-%03d/2026", i), fmt.Sprintf("SMA-%03d/2026", i))
	}
	sort.Strings(want)
	sort.Strings(nos)
	assert.Equal(t, want, nos, "no gaps, no duplicates")

	// A submit whose tx fails after NextNo consumes no number: a valid draft
	// passes submit validation, then a test-only trigger makes Save fail.
	broken := f.create(t, actorA, colorReq("", "p")).GetRequestId()
	_, err := f.db.ExecContext(context.Background(), fmt.Sprintf(`
		CREATE FUNCTION tqm_test_fail_save() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced'; END $$;
		CREATE TRIGGER tqm_test_fail_save BEFORE UPDATE ON tqm_sample_request
			FOR EACH ROW WHEN (OLD.request_id = %d) EXECUTE FUNCTION tqm_test_fail_save();`, broken))
	require.NoError(t, err)
	_, err = f.trans.Handle(context.Background(), app.TransitionCommand{RequestID: broken, Action: tqm.ActionSubmit, Actor: actorA})
	require.ErrorContains(t, err, "forced")
	_, err = f.db.ExecContext(context.Background(), `DROP TRIGGER tqm_test_fail_save ON tqm_sample_request`)
	require.NoError(t, err)
	assert.Equal(t, 25, f.scalar(t, `SELECT last_no FROM tqm_sample_doc_counter WHERE doc_kind='MGT_PD' AND period_key=2026`))
	next := f.do(t, f.create(t, actorA, colorReq("", "p")).GetRequestId(), tqm.ActionSubmit, actorA, "")
	assert.Equal(t, "MGT-PD-026/2026", next.RequestNo)

	// 2026-12-31 23:30 UTC is 2027-01-01 06:30 WIB.
	f.trans.Clock = func() time.Time { return time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC) }
	ny := f.do(t, f.create(t, actorA, sampleReq(0, 0)).GetRequestId(), tqm.ActionSubmit, actorA, "")
	assert.Equal(t, "SMA-001/2027", ny.RequestNo)
	assert.Equal(t, 1, f.scalar(t, `SELECT last_no FROM tqm_sample_doc_counter WHERE doc_kind='SMA' AND period_key=2027`))
}

func TestTqmSampleTransition_Race(t *testing.T) {
	f := newTqmReqFixture(t, "tqm_req_race")
	// Several rounds: one round alone does not always interleave the two txs.
	for range 10 {
		// approve vs reject both start only from SUBMITTED: exactly one may win.
		ok, lost := f.race(t, tqm.ActionApprove, actorAppr, tqm.ActionReject, actorAppr2, "no", "")
		assert.Equal(t, 1, ok, "approve vs reject: exactly one wins")
		assert.Equal(t, 1, lost)

		// Cancel and revise are also legal from APPROVED; expected_status=SUBMITTED
		// makes the loser fail instead of acting on the just-approved request.
		for _, a2 := range []tqm.Action{tqm.ActionCancel, tqm.ActionRevise} {
			ok, lost = f.race(t, tqm.ActionApprove, actorAppr, a2, actorA, "changed mind", tqm.StatusSubmitted)
			assert.Equal(t, 1, ok, "approve vs %s: exactly one wins", a2)
			assert.Equal(t, 1, lost, "approve vs %s", a2)
		}
	}
}

// race submits a fresh request, runs a1 and a2 concurrently, and returns how
// many succeeded and how many lost with ErrInvalidTransition. It asserts one
// history row per success and that the stored status matches the last success.
func (f *tqmReqFixture) race(t *testing.T, a1 tqm.Action, u1 tqm.Actor, a2 tqm.Action, u2 tqm.Actor, note string, expect2 tqm.Status) (int, int) {
	t.Helper()
	id := f.create(t, actorA, colorReq("", "p")).GetRequestId()
	f.do(t, id, tqm.ActionSubmit, actorA, "")
	before := f.scalar(t, `SELECT count(*) FROM tqm_sample_request_history WHERE request_id=$1`, id)

	cmds := []app.TransitionCommand{{RequestID: id, Action: a1, Actor: u1, Note: note}, {RequestID: id, Action: a2, Actor: u2, Note: note, ExpectedStatus: expect2}}
	errs := make([]error, len(cmds))
	var wg sync.WaitGroup
	for i, c := range cmds {
		wg.Add(1)
		go func(i int, c app.TransitionCommand) {
			defer wg.Done()
			_, errs[i] = f.trans.Handle(context.Background(), c)
		}(i, c)
	}
	wg.Wait()
	ok, lost := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, tqm.ErrInvalidTransition):
			lost++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	assert.Equal(t, before+ok, f.scalar(t, `SELECT count(*) FROM tqm_sample_request_history WHERE request_id=$1`, id))
	var last, stored string
	require.NoError(t, f.db.QueryRowContext(context.Background(), `SELECT h.to_status, r.status FROM tqm_sample_request r
		JOIN tqm_sample_request_history h ON h.request_id = r.request_id WHERE r.request_id=$1
		ORDER BY h.history_id DESC LIMIT 1`, id).Scan(&last, &stored))
	assert.Equal(t, last, stored, "stored status equals the last history row")
	return ok, lost
}

func TestTqmSampleRevise_KeepsNumber(t *testing.T) {
	f := newTqmReqFixture(t, "tqm_req_revise")
	ctx := context.Background()
	id := f.create(t, actorA, colorReq("", "p")).GetRequestId()
	no := f.do(t, id, tqm.ActionSubmit, actorA, "").RequestNo
	// Approve through the domain transition (the Approve RPC lands in Q013).
	appr := f.do(t, id, tqm.ActionApprove, actorAppr, "ok")
	require.Equal(t, actorAppr.UserID, appr.ApproverUserID)
	lastNo := f.scalar(t, `SELECT last_no FROM tqm_sample_doc_counter WHERE doc_kind='MGT_PD'`)

	rev := f.do(t, id, tqm.ActionRevise, actorA, "customer changed spec")
	assert.Equal(t, int32(1), rev.Revision)
	assert.Equal(t, tqm.StatusDraft, rev.Status)
	assert.Empty(t, rev.ApproverUserID)

	var snap []byte
	require.NoError(t, f.db.QueryRowContext(ctx, `SELECT snapshot FROM tqm_sample_request_history
		WHERE request_id=$1 AND action='REVISE'`, id).Scan(&snap))
	var m map[string]any
	require.NoError(t, json.Unmarshal(snap, &m))
	assert.Equal(t, float64(0), m["revision"])
	assert.Equal(t, "APPROVED", m["status"])
	assert.Equal(t, actorAppr.UserID, m["approver_user_id"])

	re := f.do(t, id, tqm.ActionSubmit, actorA, "")
	assert.Equal(t, no, re.RequestNo)
	assert.Equal(t, lastNo, f.scalar(t, `SELECT last_no FROM tqm_sample_doc_counter WHERE doc_kind='MGT_PD'`))
	got, err := f.repo.GetByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, int32(1), got.Revision)
	assert.Positive(t, f.scalar(t, `SELECT count(*) FROM cost_audit_log WHERE cal_entity_type='TQM_SAMPLE_REQUEST'
		AND cal_entity_id=$1 AND cal_operation='STATUS_CHANGE'`, id))
}

func TestTqmSampleCreate_SourceRules(t *testing.T) {
	f := newTqmReqFixture(t, "tqm_req_source")
	draftColor := f.create(t, actorA, colorReq("", "p")).GetRequestId()
	cancelled := f.create(t, actorA, colorReq("", "p")).GetRequestId()
	f.do(t, cancelled, tqm.ActionCancel, actorA, "drop")
	approved := f.create(t, actorA, colorReq("", "p")).GetRequestId()
	f.do(t, approved, tqm.ActionSubmit, actorA, "")
	f.do(t, approved, tqm.ActionApprove, actorAppr, "")
	sample := f.create(t, actorA, sampleReq(0, 0)).GetRequestId()

	colorWithSource := colorReq("", "p")
	colorWithSource.SourceRequestId = approved
	cases := []struct {
		name string
		in   *financev1.CreateTqmSampleRequestRequest
		want string
	}{
		{"source is SAMPLE", sampleReq(sample, 0), "400"},
		{"source is DRAFT COLOR", sampleReq(draftColor, 0), "400"},
		{"source is CANCELLED COLOR", sampleReq(cancelled, 0), "400"},
		{"COLOR with a source", colorWithSource, "400"},
		{"nonexistent source", sampleReq(999999, 0), "404"},
		{"B uses A's APPROVED COLOR", sampleReq(approved, 0), "200"},
		{"SAMPLE with COLOR parent", sampleReq(0, approved), "400"},
	}
	for _, c := range cases {
		resp, err := f.h.CreateTqmSampleRequest(asUser(actorB), c.in)
		require.NoError(t, err)
		assert.Equal(t, c.want, code(resp.GetBase()), "%s: %s", c.name, resp.GetBase().GetMessage())
	}
}

func TestTqmSampleCreate_Customer(t *testing.T) {
	f := newTqmReqFixture(t, "tqm_req_customer")
	r := f.create(t, actorA, colorReq("C001", "client typed name"))
	assert.Equal(t, "Master One", r.GetCustomerName())
	assert.False(t, r.GetIsProspect())

	resp, err := f.h.CreateTqmSampleRequest(asUser(actorA), colorReq("C002", "x"))
	require.NoError(t, err)
	assert.Equal(t, "400", code(resp.GetBase()), "inactive customer")

	p := f.create(t, actorA, colorReq("", "New Prospect Ltd"))
	assert.True(t, p.GetIsProspect())
	assert.Equal(t, "New Prospect Ltd", p.GetCustomerName())

	long := f.create(t, actorA, colorReq("C1234567890123456789012345678901234567890123456789", "x"))
	assert.Equal(t, "Fifty Char", long.GetCustomerName())

	// Money: empty currency stored as USD, total server-computed (Decision 4).
	s := f.create(t, actorA, sampleReq(0, 0))
	assert.Equal(t, "USD", s.GetAdvice().GetCurrencyCode())
	assert.Equal(t, "4.00", s.GetAdvice().GetTotalInvoice(), "USD: 2 decimals")
	got, err := f.h.GetTqmSampleRequest(asUser(actorA), &financev1.GetTqmSampleRequestRequest{RequestId: s.GetRequestId()})
	require.NoError(t, err)
	assert.Equal(t, "4.00", got.GetData().GetAdvice().GetTotalInvoice(), "scale survives the DB read")

	// Duplicate re-validates the copy: the customer went inactive since.
	_, err = f.db.ExecContext(context.Background(), `UPDATE mst_customer SET customer_is_active=FALSE WHERE customer_code='C001'`)
	require.NoError(t, err)
	dup, err := f.h.DuplicateTqmSampleRequest(asUser(actorA), &financev1.DuplicateTqmSampleRequestRequest{RequestId: r.GetRequestId()})
	require.NoError(t, err)
	assert.Equal(t, "400", code(dup.GetBase()), "duplicate of inactive customer")
	assert.Equal(t, "3", s.GetAdvice().GetItems()[0].GetQty())
}

func TestTqmSampleList_Visibility(t *testing.T) {
	f := newTqmReqFixture(t, "tqm_req_visibility")
	ctxA := asUser(actorA)
	bID := f.create(t, actorB, colorReq("", "Bob's customer")).GetRequestId()
	for i := 0; i < 104; i++ {
		f.create(t, actorB, colorReq("", "filler"))
	}

	list, err := f.h.ListTqmSampleRequests(ctxA, &financev1.ListTqmSampleRequestsRequest{
		Pagination: &commonv1.PaginationRequest{Page: 1, PageSize: 1000}})
	require.NoError(t, err)
	require.Equal(t, "200", code(list.GetBase()), list.GetBase().GetMessage())
	assert.Len(t, list.GetData(), 100, "page_size clamped to 100")
	assert.Equal(t, int64(105), list.GetPagination().GetTotalItems(), "A sees B's requests")

	get, err := f.h.GetTqmSampleRequest(ctxA, &financev1.GetTqmSampleRequestRequest{RequestId: bID})
	require.NoError(t, err)
	assert.Equal(t, "200", code(get.GetBase()))

	name := "hijack"
	upd, err := f.h.UpdateTqmSampleRequest(ctxA, &financev1.UpdateTqmSampleRequestRequest{RequestId: bID, CustomerName: &name})
	require.NoError(t, err)
	assert.Equal(t, "403", code(upd.GetBase()))
	sub, err := f.h.SubmitTqmSampleRequest(ctxA, &financev1.SubmitTqmSampleRequestRequest{RequestId: bID})
	require.NoError(t, err)
	assert.Equal(t, "403", code(sub.GetBase()))
	can, err := f.h.CancelTqmSampleRequest(ctxA, &financev1.CancelTqmSampleRequestRequest{RequestId: bID, Reason: "x"})
	require.NoError(t, err)
	assert.Equal(t, "403", code(can.GetBase()))

	// Wrong-state action maps to 412 (FailedPrecondition): revise a DRAFT.
	rev, err := f.h.ReviseTqmSampleRequest(asUser(actorB), &financev1.ReviseTqmSampleRequestRequest{RequestId: bID})
	require.NoError(t, err)
	assert.Equal(t, "412", code(rev.GetBase()))

	// Duplicate: A copies B's request into A's own DRAFT, then history lists it.
	dup, err := f.h.DuplicateTqmSampleRequest(ctxA, &financev1.DuplicateTqmSampleRequestRequest{RequestId: bID})
	require.NoError(t, err)
	require.Equal(t, "200", code(dup.GetBase()), dup.GetBase().GetMessage())
	assert.Equal(t, actorA.UserID, dup.GetData().GetRequester())
	assert.Empty(t, dup.GetData().GetRequestNo())
	hist, err := f.h.ListTqmSampleRequestHistory(ctxA, &financev1.ListTqmSampleRequestHistoryRequest{RequestId: dup.GetData().GetRequestId()})
	require.NoError(t, err)
	require.Len(t, hist.GetData(), 1)
	assert.Equal(t, "DUPLICATE", hist.GetData()[0].GetAction())

	// Super admin passes role checks.
	adm, err := f.h.SubmitTqmSampleRequest(asUser(actorAdmin), &financev1.SubmitTqmSampleRequestRequest{RequestId: bID})
	require.NoError(t, err)
	assert.Equal(t, "200", code(adm.GetBase()), adm.GetBase().GetMessage())
}

func TestTqmSampleAdvice_UpdateItems(t *testing.T) {
	f := newTqmReqFixture(t, "tqm_req_items")
	s := f.create(t, actorA, sampleReq(0, 0))
	kept := s.GetAdvice().GetItems()[0]
	kept.Price = "2"
	upd, err := f.h.UpdateTqmSampleRequest(asUser(actorA), &financev1.UpdateTqmSampleRequestRequest{RequestId: s.GetRequestId(),
		Detail: &financev1.UpdateTqmSampleRequestRequest_Advice{Advice: &financev1.TqmSampleAdviceDetail{CurrencyCode: "USD",
			Items: []*financev1.TqmSampleAdviceItem{{ProductName: "new"}, kept}}}})
	require.NoError(t, err)
	require.Equal(t, "200", code(upd.GetBase()), upd.GetBase().GetMessage())
	items := upd.GetData().GetAdvice().GetItems()
	require.Len(t, items, 2)
	assert.Equal(t, kept.GetItemId(), items[1].GetItemId(), "item id stays stable")
	assert.Equal(t, int32(2), items[1].GetLineNo())
	assert.Equal(t, "6.00", upd.GetData().GetAdvice().GetTotalInvoice())
}

func TestTqmSampleCreateFromColor_Integration(t *testing.T) {
	f := newTqmLabFixture(t, "tqm_req_from_color")
	fromColor := func(a tqm.Actor, reqID, variantID int64) *financev1.CreateTqmSampleFromColorResponse {
		resp, err := f.h.CreateTqmSampleFromColor(asUser(a), &financev1.CreateTqmSampleFromColorRequest{ColorRequestId: reqID, VariantId: variantID})
		require.NoError(t, err)
		return resp
	}
	variants := func(tr *financev1.TqmSampleLabTrial) []int64 {
		var ids []int64
		for _, v := range tr.GetVariants() {
			ids = append(ids, v.GetVariantId())
		}
		return ids
	}
	// request A: trial DONE with D1 OK + D2 NOT_OK.
	a := f.approved(t)
	trA := f.send(t, a, f.internal)
	require.Equal(t, "200", f.accept(t, trA.GetTrialId(), actorLab))
	saved := f.save(t, trA.GetTrialId(),
		&financev1.TqmSampleLabVariant{DevNo: "D1", ShadeCode: "S-1", ShadeName: "Red", Result: okResult},
		&financev1.TqmSampleLabVariant{DevNo: "D2", Result: notOKResult})
	vA := variants(saved)
	require.Len(t, vA, 2)
	require.Equal(t, "200", code(f.complete(t, trA.GetTrialId(), actorLab).GetBase()))

	first := fromColor(actorB, a, vA[0])
	require.Equal(t, "200", code(first.GetBase()), first.GetBase().GetMessage())
	d := first.GetData()
	assert.Equal(t, a, d.GetSourceRequestId())
	assert.Equal(t, vA[0], d.GetSourceVariantId())
	require.Len(t, d.GetAdvice().GetItems(), 1)
	assert.Equal(t, "yarn", d.GetAdvice().GetItems()[0].GetProductName())
	assert.Equal(t, "S-1", d.GetAdvice().GetItems()[0].GetShadeCode())
	assert.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM tqm_sample_request_history WHERE request_id = $1 AND action = 'CREATE'`, d.GetRequestId()))
	second := fromColor(actorB, a, vA[0]) // two clicks, two drafts
	require.Equal(t, "200", code(second.GetBase()))
	assert.NotEqual(t, d.GetRequestId(), second.GetData().GetRequestId())
	assert.Equal(t, 2, f.scalar(t, `SELECT count(*) FROM tqm_sample_request WHERE source_variant_id = $1`, vA[0]))

	// request B: variant result unset (trial still ACCEPTED).
	b := f.approved(t)
	trB := f.send(t, b, f.internal)
	require.Equal(t, "200", f.accept(t, trB.GetTrialId(), actorLab))
	vB := variants(f.save(t, trB.GetTrialId(), &financev1.TqmSampleLabVariant{DevNo: "D1"}))
	// request C: OK variant, then the COLOR is cancelled with its open trial.
	c := f.approved(t)
	trC := f.send(t, c, f.internal)
	require.Equal(t, "200", f.accept(t, trC.GetTrialId(), actorLab))
	vC := variants(f.save(t, trC.GetTrialId(), &financev1.TqmSampleLabVariant{DevNo: "D1", Result: okResult}))
	f.do(t, c, tqm.ActionCancel, actorA, "withdrawn")
	require.Equal(t, tqm.StatusCancelled, f.status(t, c))

	// request D: OK result stored as a draft on a trial that is still ACCEPTED (not DONE).
	dReq := f.approved(t)
	trD := f.send(t, dReq, f.internal)
	require.Equal(t, "200", f.accept(t, trD.GetTrialId(), actorLab))
	vD := variants(f.save(t, trD.GetTrialId(), &financev1.TqmSampleLabVariant{DevNo: "D1", Result: okResult}))

	cases := []struct {
		name         string
		req, variant int64
		want         string
	}{
		{"variant NOT_OK", a, vA[1], "400"},
		{"OK variant of an ACCEPTED trial", dReq, vD[0], "400"},
		{"result unset", b, vB[0], "400"},
		{"variant of another request", b, vA[0], "400"},
		{"COLOR cancelled", c, vC[0], "400"},
		{"missing variant", a, 999999, "404"},
	}
	for _, tc := range cases {
		resp := fromColor(actorB, tc.req, tc.variant)
		assert.Equal(t, tc.want, code(resp.GetBase()), "%s: %s", tc.name, resp.GetBase().GetMessage())
	}
	assert.Equal(t, "403", code(fromColor(actorAppr, a, vA[0]).GetBase()))
	assert.Equal(t, 2, f.scalar(t, `SELECT count(*) FROM tqm_sample_request WHERE source_variant_id IS NOT NULL`), "rejects create nothing")
}
