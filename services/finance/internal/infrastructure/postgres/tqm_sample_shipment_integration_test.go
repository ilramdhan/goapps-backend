// TQM sample shipment and despatch integration tests (Q022). LOCAL PostgreSQL only,
// via internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	auditapp "github.com/mutugading/goapps-backend/services/finance/internal/application/costauditlog"
	app "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsample"
	grpcdelivery "github.com/mutugading/goapps-backend/services/finance/internal/delivery/grpc"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

var actorDespatch = tqm.Actor{UserID: "u-desp", Name: "Despatch", Roles: []string{tqm.RoleDespatch}}

// fakeUserNames stands in for IAM: known ids resolve, "iam-down" fails, the rest are unknown.
type fakeUserNames map[string]string

func (f fakeUserNames) UserName(_ context.Context, id string) (string, error) {
	if id == "iam-down" {
		return "", errors.New("iam unavailable")
	}
	if n, ok := f[id]; ok {
		return n, nil
	}
	return "", tqm.ErrUserNotFound
}

type tqmShipFixture struct {
	*tqmLabFixture
	ship *app.ShipmentHandler
	sh   *grpcdelivery.TqmSampleShipmentHandler
}

func newTqmShipFixture(t *testing.T, name string) *tqmShipFixture {
	t.Helper()
	f := &tqmShipFixture{tqmLabFixture: newTqmLabFixture(t, name)}
	ctx := context.Background()
	for _, l := range []struct {
		cat, code string
		places    any
		active    bool
	}{{"SEND_SUBJECT", "SAMPLE", nil, true}, {"SEND_SUBJECT", "OLDSUBJ", nil, false}, {"COURIER", "DHL", nil, true},
		{"COURIER", "OLDCOURIER", nil, false}, {"CURRENCY", "IDR", 0, true}, {"CURRENCY", "USD", 2, true},
		{"CURRENCY", "OLDCUR", 2, false}} {
		_, err := f.db.ExecContext(ctx, `INSERT INTO tqm_sample_lookup (category, code, name, decimal_places, is_active)
			VALUES ($1, $2, $2, $3, $4) ON CONFLICT (category, code) DO UPDATE SET is_active = EXCLUDED.is_active`,
			l.cat, l.code, l.places, l.active)
		require.NoError(t, err)
	}
	f.ship = app.NewShipmentHandler(f.repo, postgres.NewTqmSampleLookupRepository(f.db),
		auditapp.NewEmitter(postgres.NewCostAuditLogRepository(f.db)))
	f.ship.Notifier = f.notes
	f.ship.Users = fakeUserNames{"u-mkt": "Marketing Mia"}
	f.ship.Clock = func() time.Time { return time.Date(2026, 6, 15, 3, 0, 0, 0, time.UTC) }
	var err error
	f.sh, err = grpcdelivery.NewTqmSampleShipmentHandler(f.ship)
	require.NoError(t, err)
	return f
}

// colorResult takes a COLOR request to RESULT with variants D1 (OK) and D2 (NOT_OK);
// it returns the request id and the variant ids.
func (f *tqmShipFixture) colorResult(t *testing.T) (reqID, okVar, badVar int64) {
	t.Helper()
	reqID = f.approved(t)
	tr := f.send(t, reqID, f.internal)
	require.Equal(t, "200", f.accept(t, tr.GetTrialId(), actorLab))
	vs := f.save(t, tr.GetTrialId(), &financev1.TqmSampleLabVariant{DevNo: "D1", ShadeCode: "S1", Result: okResult},
		&financev1.TqmSampleLabVariant{DevNo: "D2", Result: notOKResult}).GetVariants()
	require.Equal(t, "200", code(f.complete(t, tr.GetTrialId(), actorLab).GetBase()))
	return reqID, vs[0].GetVariantId(), vs[1].GetVariantId()
}

// sampleApproved creates, submits and approves a SAMPLE request with two advice items.
func (f *tqmShipFixture) sampleApproved(t *testing.T) (reqID int64, items []int64) {
	t.Helper()
	in := sampleReq(0, 0)
	in.GetAdvice().ShipAddress = "Jl. Advice 1"
	in.GetAdvice().Items = append(in.GetAdvice().Items, &financev1.TqmSampleAdviceItem{ProductName: "p2", Qty: "1", Price: "1"})
	r := f.create(t, actorA, in)
	f.do(t, r.GetRequestId(), tqm.ActionSubmit, actorA, "")
	f.do(t, r.GetRequestId(), tqm.ActionApprove, actorAppr, "")
	got, err := f.repo.GetByID(context.Background(), r.GetRequestId())
	require.NoError(t, err)
	for _, it := range got.Advice.Items {
		items = append(items, it.ID)
	}
	return r.GetRequestId(), items
}

func (f *tqmShipFixture) createRPC(t *testing.T, in *financev1.CreateTqmSampleShipmentRequest, a tqm.Actor) *financev1.CreateTqmSampleShipmentResponse {
	t.Helper()
	resp, err := f.sh.CreateTqmSampleShipment(asUser(a), in)
	require.NoError(t, err)
	return resp
}

func (f *tqmShipFixture) createOK(t *testing.T, in *financev1.CreateTqmSampleShipmentRequest) *financev1.TqmSampleShipment {
	t.Helper()
	resp := f.createRPC(t, in, actorOfficer)
	require.Equal(t, "200", code(resp.GetBase()), resp.GetBase().GetMessage())
	return resp.GetData()
}

func (f *tqmShipFixture) despatchRPC(t *testing.T, in *financev1.DespatchTqmSampleShipmentRequest, a tqm.Actor) *financev1.DespatchTqmSampleShipmentResponse {
	t.Helper()
	resp, err := f.sh.DespatchTqmSampleShipment(asUser(a), in)
	require.NoError(t, err)
	return resp
}

func goodDespatchReq(shipID int64) *financev1.DespatchTqmSampleShipmentRequest {
	return &financev1.DespatchTqmSampleShipmentRequest{ShipmentId: shipID, Courier: "DHL", PackageCount: 2, Dimensions: "30x20x10",
		GrossWeightKg: "12.5", RatePerKg: "100.25", CurrencyCode: "USD", DespatchDate: "2026-06-15"}
}

func TestTqmSampleShipment_ColorFlow(t *testing.T) {
	f := newTqmShipFixture(t, "tqm_ship_color")
	ctx := context.Background()
	id, ok1, bad := f.colorResult(t)

	for name, c := range map[string]struct {
		in   *financev1.CreateTqmSampleShipmentRequest
		who  tqm.Actor
		want string
	}{
		"NOT_OK variant":            {&financev1.CreateTqmSampleShipmentRequest{RequestId: id, VariantIds: []int64{ok1, bad}}, actorOfficer, "400"},
		"unknown variant":           {&financev1.CreateTqmSampleShipmentRequest{RequestId: id, VariantIds: []int64{999999}}, actorOfficer, "400"},
		"no items":                  {&financev1.CreateTqmSampleShipmentRequest{RequestId: id}, actorOfficer, "400"},
		"advice items on COLOR":     {&financev1.CreateTqmSampleShipmentRequest{RequestId: id, AdviceItemIds: []int64{1}}, actorOfficer, "400"},
		"unknown subject":           {&financev1.CreateTqmSampleShipmentRequest{RequestId: id, Subject: "NOPE", VariantIds: []int64{ok1}}, actorOfficer, "400"},
		"inactive subject":          {&financev1.CreateTqmSampleShipmentRequest{RequestId: id, Subject: "OLDSUBJ", VariantIds: []int64{ok1}}, actorOfficer, "400"},
		"requester cannot ship":     {&financev1.CreateTqmSampleShipmentRequest{RequestId: id, VariantIds: []int64{ok1}}, actorA, "403"},
		"stale expected status":     {&financev1.CreateTqmSampleShipmentRequest{RequestId: id, VariantIds: []int64{ok1}, ExpectedStatus: financev1.TqmSampleRequestStatus_TQM_SAMPLE_REQUEST_STATUS_APPROVED}, actorOfficer, "412"},
		"unknown request":           {&financev1.CreateTqmSampleShipmentRequest{RequestId: 999999, VariantIds: []int64{ok1}}, actorOfficer, "404"},
		"despatch role cannot ship": {&financev1.CreateTqmSampleShipmentRequest{RequestId: id, VariantIds: []int64{ok1}}, actorDespatch, "403"},
		"unknown recipient":         {&financev1.CreateTqmSampleShipmentRequest{RequestId: id, RecipientUserId: "ghost", VariantIds: []int64{ok1}}, actorOfficer, "400"},
	} {
		resp := f.createRPC(t, c.in, c.who)
		assert.Equal(t, c.want, code(resp.GetBase()), "%s: %s", name, resp.GetBase().GetMessage())
	}
	assert.Equal(t, 0, f.scalar(t, `SELECT count(*) FROM tqm_sample_doc_counter WHERE doc_kind='TQM_MKT'`), "failed creates consumed no number")
	assert.Equal(t, tqm.StatusResult, f.status(t, id))

	sh := f.createOK(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: id, Subject: "SAMPLE", RecipientUserId: "u-mkt",
		Notes: "n", VariantIds: []int64{ok1}, ExpectedStatus: financev1.TqmSampleRequestStatus_TQM_SAMPLE_REQUEST_STATUS_RESULT})
	assert.Equal(t, "TQM/001/VI/2026", sh.GetShipmentNo())
	assert.Equal(t, financev1.TqmSampleShipmentStatus_TQM_SAMPLE_SHIPMENT_STATUS_READY, sh.GetStatus())
	require.Len(t, sh.GetItems(), 1)
	assert.Equal(t, ok1, sh.GetItems()[0].GetVariantId())
	assert.Equal(t, "D1 S1", sh.GetItems()[0].GetDescription())
	assert.NotEmpty(t, sh.GetRequestNo())
	assert.Equal(t, "u-mkt", sh.GetRecipientUserId())
	assert.Equal(t, "Marketing Mia", sh.GetRecipientName(), "name snapshot resolved from IAM on create")
	assert.Equal(t, tqm.StatusReadyToSend, f.status(t, id))

	// Edit while READY keeps the item id of a variant that stays.
	upd, err := f.sh.UpdateTqmSampleShipment(asUser(actorOfficer), &financev1.UpdateTqmSampleShipmentRequest{ShipmentId: sh.GetShipmentId(),
		Subject: "SAMPLE", Notes: "changed", VariantIds: []int64{ok1}})
	require.NoError(t, err)
	require.Equal(t, "200", code(upd.GetBase()), upd.GetBase().GetMessage())
	assert.Equal(t, sh.GetItems()[0].GetItemId(), upd.GetData().GetItems()[0].GetItemId(), "item id stays stable")
	assert.Equal(t, "changed", upd.GetData().GetNotes())
	assert.Equal(t, "Marketing Mia", upd.GetData().GetRecipientName(), "update keeps the recipient snapshot")
	upd, err = f.sh.UpdateTqmSampleShipment(asUser(actorOfficer), &financev1.UpdateTqmSampleShipmentRequest{ShipmentId: sh.GetShipmentId(), VariantIds: []int64{bad}})
	require.NoError(t, err)
	assert.Equal(t, "400", code(upd.GetBase()), "edit cannot add a NOT_OK variant")

	// Despatch by the despatch role; the requester is notified.
	assert.Equal(t, "403", code(f.despatchRPC(t, goodDespatchReq(sh.GetShipmentId()), actorA).GetBase()))
	blank := f.despatchRPC(t, goodDespatchReq(sh.GetShipmentId()), actorDespatch)
	assert.Equal(t, "400", code(blank.GetBase()), "COLOR has no advice address: a blank address is refused")
	assert.Equal(t, tqm.StatusReadyToSend, f.status(t, id))
	withAddr := goodDespatchReq(sh.GetShipmentId())
	withAddr.ShipAddress = "Jl. Color 1"
	d := f.despatchRPC(t, withAddr, actorDespatch)
	require.Equal(t, "200", code(d.GetBase()), d.GetBase().GetMessage())
	assert.Equal(t, "Jl. Color 1", d.GetData().GetShipAddress())
	assert.Equal(t, financev1.TqmSampleShipmentStatus_TQM_SAMPLE_SHIPMENT_STATUS_DESPATCHED, d.GetData().GetStatus())
	assert.Equal(t, "12.5", d.GetData().GetGrossWeightKg())
	assert.Equal(t, "100.25", d.GetData().GetRatePerKg())
	assert.Equal(t, "USD", d.GetData().GetCurrencyCode())
	assert.Equal(t, "2026-06-15", d.GetData().GetDespatchDate())
	assert.Equal(t, actorDespatch.UserID, d.GetData().GetDespatchedBy())
	assert.Equal(t, tqm.StatusDespatched, f.status(t, id))
	assert.Equal(t, []tqm.Action{tqm.ActionCompleteLab, tqm.ActionDespatch}, f.notes.acts, "requester notified on COMPLETE_LAB and DESPATCH")

	byReq, err := f.sh.GetTqmSampleShipmentByRequest(asUser(actorA), &financev1.GetTqmSampleShipmentByRequestRequest{RequestId: id})
	require.NoError(t, err)
	assert.Equal(t, sh.GetShipmentId(), byReq.GetData().GetShipmentId())
	assert.Equal(t, "Marketing Mia", byReq.GetData().GetRecipientName(), "Get returns the stored name")

	hist, err := f.repo.ListHistory(ctx, id)
	require.NoError(t, err)
	acts := make([]tqm.Action, 0, len(hist))
	for _, h := range hist {
		acts = append(acts, h.Action)
	}
	assert.Equal(t, []tqm.Action{tqm.ActionCreate, tqm.ActionSubmit, tqm.ActionApprove, tqm.ActionSendToLab, tqm.ActionAcceptLab,
		tqm.ActionSaveResults, tqm.ActionCompleteLab, tqm.ActionShip, tqm.ActionUpdateShipment, tqm.ActionDespatch}, acts)
	assert.Positive(t, f.scalar(t, `SELECT count(*) FROM cost_audit_log WHERE cal_entity_type='TQM_SAMPLE_REQUEST'
		AND cal_entity_id=$1 AND cal_after_data::text LIKE '%DESPATCH%'`, id))

	// Nothing leaves DESPATCHED.
	_, err = f.trans.Handle(ctx, app.TransitionCommand{RequestID: id, Action: tqm.ActionCancel, Actor: actorOfficer, Note: "x"})
	assert.ErrorIs(t, err, tqm.ErrInvalidTransition)
}

// Items come from the latest DONE trial only; a retry replaces the choice.
func TestTqmSampleShipment_LatestTrialOnly(t *testing.T) {
	f := newTqmShipFixture(t, "tqm_ship_latest")
	id, first, _ := f.colorResult(t)
	retry := f.send(t, id, f.internal)
	require.Equal(t, "200", f.accept(t, retry.GetTrialId(), actorLab))
	vs := f.save(t, retry.GetTrialId(), &financev1.TqmSampleLabVariant{DevNo: "R1", Result: okResult}).GetVariants()
	require.Equal(t, "200", code(f.complete(t, retry.GetTrialId(), actorLab).GetBase()))

	resp := f.createRPC(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: id, VariantIds: []int64{first}}, actorOfficer)
	assert.Equal(t, "400", code(resp.GetBase()), "a variant of an older trial is not shippable")
	sh := f.createOK(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: id, VariantIds: []int64{vs[0].GetVariantId()}})
	assert.Equal(t, "R1", sh.GetItems()[0].GetDescription())
}

// An IAM outage on create degrades: the shipment is created with the recipient id and an empty name.
func TestTqmSampleShipment_IAMDownDegrades(t *testing.T) {
	f := newTqmShipFixture(t, "tqm_ship_iam_down")
	id, ok1, _ := f.colorResult(t)

	sh := f.createOK(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: id, RecipientUserId: "iam-down", VariantIds: []int64{ok1}})
	assert.Equal(t, "iam-down", sh.GetRecipientUserId())
	assert.Empty(t, sh.GetRecipientName(), "IAM down: the name snapshot stays empty")
	assert.Equal(t, tqm.StatusReadyToSend, f.status(t, id))
}

func TestTqmSampleShipment_SampleFlow(t *testing.T) {
	f := newTqmShipFixture(t, "tqm_ship_sample")
	id, items := f.sampleApproved(t)
	other, otherItems := f.sampleApproved(t)

	for name, in := range map[string]*financev1.CreateTqmSampleShipmentRequest{
		"item of another request": {RequestId: id, AdviceItemIds: []int64{otherItems[0]}},
		"variants on SAMPLE":      {RequestId: id, VariantIds: []int64{1}},
		"no items":                {RequestId: id},
	} {
		assert.Equal(t, "400", code(f.createRPC(t, in, actorOfficer).GetBase()), name)
	}
	sh := f.createOK(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: id, AdviceItemIds: items})
	assert.Empty(t, sh.GetShipmentNo(), "a SAMPLE shipment has no number")
	assert.Len(t, sh.GetItems(), 2)
	assert.Equal(t, "p1", sh.GetItems()[0].GetDescription())
	assert.Equal(t, 0, f.scalar(t, `SELECT count(*) FROM tqm_sample_doc_counter WHERE doc_kind='TQM_MKT'`))
	assert.Equal(t, tqm.StatusReadyToSend, f.status(t, id))
	assert.Equal(t, tqm.StatusApproved, f.status(t, other))

	in := goodDespatchReq(sh.GetShipmentId())
	d := f.despatchRPC(t, in, actorOfficer)
	require.Equal(t, "200", code(d.GetBase()), d.GetBase().GetMessage())
	assert.Equal(t, "Jl. Advice 1", d.GetData().GetShipAddress(), "empty address defaults to the advice address")
}

func TestTqmSampleShipment_DespatchValidation(t *testing.T) {
	f := newTqmShipFixture(t, "tqm_ship_validation")
	id, items := f.sampleApproved(t)
	sh := f.createOK(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: id, AdviceItemIds: items})

	for name, mut := range map[string]func(r *financev1.DespatchTqmSampleShipmentRequest){
		"weight 0":          func(r *financev1.DespatchTqmSampleShipmentRequest) { r.GrossWeightKg = "0" },
		"weight 0.000000":   func(r *financev1.DespatchTqmSampleShipmentRequest) { r.GrossWeightKg = "0.000000" },
		"negative rate":     func(r *financev1.DespatchTqmSampleShipmentRequest) { r.RatePerKg = "-1" },
		"13-digit weight":   func(r *financev1.DespatchTqmSampleShipmentRequest) { r.GrossWeightKg = "1234567890123" },
		"13-digit rate":     func(r *financev1.DespatchTqmSampleShipmentRequest) { r.RatePerKg = "1234567890123" },
		"unknown courier":   func(r *financev1.DespatchTqmSampleShipmentRequest) { r.Courier = "NOPE" },
		"inactive courier":  func(r *financev1.DespatchTqmSampleShipmentRequest) { r.Courier = "OLDCOURIER" },
		"unknown currency":  func(r *financev1.DespatchTqmSampleShipmentRequest) { r.CurrencyCode = "ZZZ" },
		"inactive currency": func(r *financev1.DespatchTqmSampleShipmentRequest) { r.CurrencyCode = "OLDCUR" },
		"impossible date":   func(r *financev1.DespatchTqmSampleShipmentRequest) { r.DespatchDate = "2026-02-30" },
		"zero packages":     func(r *financev1.DespatchTqmSampleShipmentRequest) { r.PackageCount = 0 },
		"unknown shipment":  func(r *financev1.DespatchTqmSampleShipmentRequest) { r.ShipmentId = 999999 },
	} {
		in := goodDespatchReq(sh.GetShipmentId())
		mut(in)
		resp := f.despatchRPC(t, in, actorOfficer)
		want := "400"
		if name == "unknown shipment" {
			want = "404"
		}
		assert.Equal(t, want, code(resp.GetBase()), "%s: %s", name, resp.GetBase().GetMessage())
	}
	got, err := f.repo.ShipmentByRequest(context.Background(), id)
	require.NoError(t, err)
	assert.Equal(t, tqm.ShipmentReady, got.Status, "rejected despatches changed nothing")
	assert.Equal(t, tqm.StatusReadyToSend, f.status(t, id))

	// Past the proto regex: the domain still refuses a 13-digit weight, so it never reaches NUMERIC(18,6).
	_, err = f.ship.Despatch(context.Background(), app.DespatchCommand{ShipmentID: sh.GetShipmentId(), Actor: actorOfficer,
		DespatchInput: tqm.DespatchInput{Courier: "DHL", PackageCount: 1, GrossWeightKg: decimal.RequireFromString("1234567890123"),
			DespatchDate: "2026-06-15"}})
	assert.ErrorIs(t, err, tqm.ErrInvalidInput)

	// Defaults: no currency = IDR, zero rate is allowed.
	in := goodDespatchReq(sh.GetShipmentId())
	in.CurrencyCode, in.RatePerKg = "", "0"
	d := f.despatchRPC(t, in, actorOfficer)
	require.Equal(t, "200", code(d.GetBase()), d.GetBase().GetMessage())
	assert.Equal(t, "IDR", d.GetData().GetCurrencyCode())
	assert.Equal(t, "0", d.GetData().GetRatePerKg())
}

func TestTqmSampleShipment_UpdateAfterDespatch(t *testing.T) {
	f := newTqmShipFixture(t, "tqm_ship_update_after")
	id, items := f.sampleApproved(t)
	sh := f.createOK(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: id, AdviceItemIds: items})
	require.Equal(t, "200", code(f.despatchRPC(t, goodDespatchReq(sh.GetShipmentId()), actorOfficer).GetBase()))

	upd, err := f.sh.UpdateTqmSampleShipment(asUser(actorOfficer), &financev1.UpdateTqmSampleShipmentRequest{ShipmentId: sh.GetShipmentId(),
		Notes: "late", AdviceItemIds: items[:1]})
	require.NoError(t, err)
	assert.Equal(t, "412", code(upd.GetBase()), "a despatched shipment cannot be edited: FailedPrecondition")
	again := f.despatchRPC(t, goodDespatchReq(sh.GetShipmentId()), actorOfficer)
	assert.Equal(t, "412", code(again.GetBase()), "no second despatch")
	got, err := f.repo.ShipmentByRequest(context.Background(), id)
	require.NoError(t, err)
	assert.Len(t, got.Items, 2)
	assert.Empty(t, got.Notes)
}

func TestTqmSampleShipment_Duplicate(t *testing.T) {
	f := newTqmShipFixture(t, "tqm_ship_dup")
	id, items := f.sampleApproved(t)
	f.createOK(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: id, AdviceItemIds: items})
	resp := f.createRPC(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: id, AdviceItemIds: items}, actorOfficer)
	assert.Equal(t, "409", code(resp.GetBase()), "second create: AlreadyExists")
	assert.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM tqm_sample_shipment WHERE request_id=$1`, id))

	// The UNIQUE request_id guards it even past the use case.
	err := f.repo.InShipmentTx(context.Background(), func(tx tqm.ShipmentTx) error {
		return tx.SaveShipment(context.Background(), &tqm.Shipment{RequestID: id, Status: tqm.ShipmentReady, CreatedAt: time.Now(),
			CreatedBy: "x", Items: []tqm.ShipmentItem{{AdviceItemID: items[0]}}})
	})
	assert.ErrorIs(t, err, tqm.ErrShipmentExists)
}

func TestTqmSampleShipment_CancelAndQueue(t *testing.T) {
	f := newTqmShipFixture(t, "tqm_ship_cancel")
	id, items := f.sampleApproved(t)
	sh := f.createOK(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: id, AdviceItemIds: items})
	other, otherItems := f.sampleApproved(t)
	f.createOK(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: other, AdviceItemIds: otherItems, RecipientUserId: "u-mkt"})

	list := func(st financev1.TqmSampleShipmentStatus) []*financev1.TqmSampleShipment {
		resp, err := f.sh.ListTqmSampleShipments(asUser(actorDespatch), &financev1.ListTqmSampleShipmentsRequest{Page: 1, PageSize: 20, Status: st})
		require.NoError(t, err)
		require.Equal(t, "200", code(resp.GetBase()), resp.GetBase().GetMessage())
		return resp.GetData()
	}
	assert.Len(t, list(0), 2)

	f.do(t, id, tqm.ActionCancel, actorOfficer, "customer withdrew")
	queue := list(0)
	require.Len(t, queue, 1, "a cancelled request leaves the despatch queue")
	assert.Equal(t, "Marketing Mia", queue[0].GetRecipientName(), "the list returns the stored name snapshot")
	d := f.despatchRPC(t, goodDespatchReq(sh.GetShipmentId()), actorOfficer)
	assert.Equal(t, "412", code(d.GetBase()), "cannot despatch a cancelled request")
	upd, err := f.sh.UpdateTqmSampleShipment(asUser(actorOfficer), &financev1.UpdateTqmSampleShipmentRequest{ShipmentId: sh.GetShipmentId(),
		Notes: "late", AdviceItemIds: items[:1]})
	require.NoError(t, err)
	assert.Equal(t, "412", code(upd.GetBase()), "cannot edit the shipment of a cancelled request")
	assert.Equal(t, 0, f.scalar(t, `SELECT count(*) FROM tqm_sample_request_history WHERE request_id=$1 AND action='UPDATE_SHIPMENT'`, id))
	assert.Len(t, list(financev1.TqmSampleShipmentStatus_TQM_SAMPLE_SHIPMENT_STATUS_DESPATCHED), 0)
}

// Review Focus 3: the three TQM/NNN/<month>/YYYY kinds interleave without sharing a sequence,
// and a WIB-boundary send lands in the next year's sequences.
func TestTqmSampleShipment_NumberKindsInterleave(t *testing.T) {
	f := newTqmShipFixture(t, "tqm_ship_kinds")
	ctx := context.Background()
	a, b := f.approved(t), f.approved(t)

	// Interleave SUPP, RECV and MKT across two requests.
	trA := f.send(t, a, f.internal)
	trB := f.send(t, b, f.internal)
	finish := func(tr *financev1.TqmSampleLabTrial) *financev1.TqmSampleLabVariant {
		require.Equal(t, "200", f.accept(t, tr.GetTrialId(), actorLab))
		v := f.save(t, tr.GetTrialId(), &financev1.TqmSampleLabVariant{DevNo: "D1", Result: okResult}).GetVariants()[0]
		return v
	}
	vA, vB := finish(trA), finish(trB)
	recvA := f.complete(t, trA.GetTrialId(), actorLab).GetData()
	shA := f.createOK(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: a, VariantIds: []int64{vA.GetVariantId()}})
	recvB := f.complete(t, trB.GetTrialId(), actorLab).GetData()
	shB := f.createOK(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: b, VariantIds: []int64{vB.GetVariantId()}})

	assert.Equal(t, []string{"TQM/001/VI/2026", "TQM/002/VI/2026"}, []string{trA.GetTrialNo(), trB.GetTrialNo()}, "SUPP")
	assert.Equal(t, []string{"TQM/001/VI/2026", "TQM/002/VI/2026"}, []string{recvA.GetReceiptNo(), recvB.GetReceiptNo()}, "RECV")
	assert.Equal(t, []string{"TQM/001/VI/2026", "TQM/002/VI/2026"}, []string{shA.GetShipmentNo(), shB.GetShipmentNo()}, "MKT")
	for _, kind := range []string{"TQM_SUPP", "TQM_RECV", "TQM_MKT"} {
		assert.Equal(t, 2, f.scalar(t, `SELECT last_no FROM tqm_sample_doc_counter WHERE doc_kind=$1 AND period_key=2026`, kind), kind)
	}
	assert.Equal(t, 3, f.scalar(t, `SELECT count(*) FROM tqm_sample_doc_counter WHERE doc_kind LIKE 'TQM_%'`), "one counter row per kind")

	// 2026-12-31 23:30 UTC is 2027-01-01 WIB: every kind restarts at 001/I/2027.
	boundary := func() time.Time { return time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC) }
	f.lab.Clock, f.ship.Clock = boundary, boundary
	c := f.approved(t)
	trC := f.send(t, c, f.internal)
	vC := finish(trC)
	recvC := f.complete(t, trC.GetTrialId(), actorLab).GetData()
	shC := f.createOK(t, &financev1.CreateTqmSampleShipmentRequest{RequestId: c, VariantIds: []int64{vC.GetVariantId()}})
	for kind, got := range map[string]string{"SUPP": trC.GetTrialNo(), "RECV": recvC.GetReceiptNo(), "MKT": shC.GetShipmentNo()} {
		assert.Equal(t, "TQM/001/I/2027", got, kind)
	}
	assert.Equal(t, 3, f.scalar(t, `SELECT count(*) FROM tqm_sample_doc_counter WHERE doc_kind LIKE 'TQM_%' AND period_key=2027`))

	// The numbers are also UNIQUE per column.
	_, err := f.db.ExecContext(ctx, `UPDATE tqm_sample_shipment SET shipment_no=$1 WHERE request_id=$2`, shA.GetShipmentNo(), c)
	assert.ErrorContains(t, err, "uq_tqm_sample_shipment_no")
}
