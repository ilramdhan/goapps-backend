package tqmsample

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/customer"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	master "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
)

// fakeRepo serves GetByID / ShadeExists from maps; the rest is unused here.
type fakeRepo struct {
	tqm.Repository
	reqs   map[int64]*tqm.Request
	shades map[int64]bool
}

func (f fakeRepo) GetByID(_ context.Context, id int64) (*tqm.Request, error) {
	if r, ok := f.reqs[id]; ok {
		return r, nil
	}
	return nil, tqm.ErrNotFound
}

func (f fakeRepo) ShadeExists(_ context.Context, id int64) (bool, error) { return f.shades[id], nil }

type fakeCustomers map[string]*customer.Customer

func (f fakeCustomers) GetByCode(_ context.Context, code string) (*customer.Customer, error) {
	if c, ok := f[code]; ok {
		return c, nil
	}
	return nil, customer.ErrNotFound
}

// fakeLookups holds active lookups only, keyed category/code.
type fakeLookups map[string]*master.Lookup

func (f fakeLookups) GetActive(_ context.Context, c master.Category, code string) (*master.Lookup, error) {
	if l, ok := f[string(c)+"/"+code]; ok {
		return l, nil
	}
	return nil, master.ErrLookupNotFound
}

func newTestValidator() *Validator {
	repo := fakeRepo{
		reqs: map[int64]*tqm.Request{
			1: {ID: 1, Type: tqm.TypeColor, Status: tqm.StatusApproved},
			2: {ID: 2, Type: tqm.TypeColor, Status: tqm.StatusDraft},
			3: {ID: 3, Type: tqm.TypeSample, Status: tqm.StatusApproved},
			4: {ID: 4, Type: tqm.TypeColor, Status: tqm.StatusRejected},
		},
		shades: map[int64]bool{7: true},
	}
	customers := fakeCustomers{
		"C001": customer.Reconstruct(customer.ReconstructParams{Code: "C001", Name: "Master Name", IsActive: true}),
		"C002": customer.Reconstruct(customer.ReconstructParams{Code: "C002", Name: "Frozen", IsActive: false}),
	}
	lookups := fakeLookups{
		"CURRENCY/USD":        {Code: "USD", DecimalPlaces: 2},
		"CURRENCY/JPY":        {Code: "JPY", DecimalPlaces: 0},
		"POLYMER/PET":         {Code: "PET"},
		"SEND_REASON/TRIAL":   {Code: "TRIAL"},
		"SAMPLE_FORM/POM_POM": {Code: "POM_POM"},
	}
	return NewValidator(repo, customers, lookups)
}

func TestValidator_Customer(t *testing.T) {
	v, ctx := newTestValidator(), context.Background()
	r := &tqm.Request{CustomerCode: "C001", CustomerName: "client typed"}
	if err := v.Customer(ctx, r); err != nil || r.CustomerName != "Master Name" {
		t.Fatalf("master customer: err=%v name=%q", err, r.CustomerName)
	}
	for name, r := range map[string]*tqm.Request{
		"inactive":              {CustomerCode: "C002", CustomerName: "x"},
		"unknown":               {CustomerCode: "NOPE", CustomerName: "x"},
		"prospect without name": {CustomerName: "  "},
	} {
		if err := v.Customer(ctx, r); !errors.Is(err, tqm.ErrInvalidInput) {
			t.Errorf("%s: err=%v, want ErrInvalidInput", name, err)
		}
	}
	p := &tqm.Request{CustomerName: "New Prospect"}
	if err := v.Customer(ctx, p); err != nil || !p.IsProspect() {
		t.Errorf("prospect: err=%v prospect=%v", err, p.IsProspect())
	}
}

func TestValidator_Advice(t *testing.T) {
	v, ctx := newTestValidator(), context.Background()
	d := func(s string) decimal.NullDecimal { return decimal.NewNullDecimal(decimal.RequireFromString(s)) }
	items := func() []tqm.AdviceItem { return []tqm.AdviceItem{{Qty: d("3"), Price: d("1.333333")}} }

	a := &tqm.AdviceDetail{Items: items(), TotalInvoice: decimal.RequireFromString("999")}
	if err := v.Advice(ctx, a); err != nil {
		t.Fatal(err)
	}
	if a.CurrencyCode != "USD" || a.TotalInvoice.StringFixed(2) != "4.00" || a.Items[0].LineNo != 1 {
		t.Errorf("empty currency: got %s %s line %d, want USD 4.00 line 1", a.CurrencyCode, a.TotalInvoice, a.Items[0].LineNo)
	}
	j := &tqm.AdviceDetail{CurrencyCode: "JPY", Items: items()}
	if err := v.Advice(ctx, j); err != nil || j.TotalInvoice.String() != "4" {
		t.Errorf("JPY: err=%v total=%s, want 4", err, j.TotalInvoice)
	}
	for name, a := range map[string]*tqm.AdviceDetail{
		"unknown currency": {CurrencyCode: "XXX"},
		"bad send reason":  {SendReason: "NOPE"},
		"unknown shade":    {Items: []tqm.AdviceItem{{ShadeID: new(int64(99))}}},
	} {
		if err := v.Advice(ctx, a); !errors.Is(err, tqm.ErrInvalidInput) {
			t.Errorf("%s: err=%v, want ErrInvalidInput", name, err)
		}
	}
}

func TestValidator_Color(t *testing.T) {
	v, ctx := newTestValidator(), context.Background()
	ok := &tqm.ColorDetail{SampleForm: "POM_POM", MgtPolymer: "PET", ShadeID: new(int64(7))}
	if err := v.Color(ctx, ok); err != nil {
		t.Fatal(err)
	}
	if err := v.Color(ctx, &tqm.ColorDetail{CustomerPolymer: "NYLON"}); !errors.Is(err, tqm.ErrInvalidInput) {
		t.Errorf("inactive polymer: err=%v", err)
	}
	if err := v.Color(ctx, &tqm.ColorDetail{ShadeID: new(int64(8))}); !errors.Is(err, tqm.ErrInvalidInput) {
		t.Errorf("unknown shade: err=%v", err)
	}
}

func TestValidator_Links(t *testing.T) {
	v, ctx := newTestValidator(), context.Background()
	cases := []struct {
		name string
		r    tqm.Request
		want error
	}{
		{"sample from approved color", tqm.Request{Type: tqm.TypeSample, SourceRequestID: 1}, nil},
		{"source is sample", tqm.Request{Type: tqm.TypeSample, SourceRequestID: 3}, tqm.ErrInvalidInput},
		{"source is draft color", tqm.Request{Type: tqm.TypeSample, SourceRequestID: 2}, tqm.ErrInvalidInput},
		{"source is rejected color", tqm.Request{Type: tqm.TypeSample, SourceRequestID: 4}, tqm.ErrInvalidInput},
		{"color with source", tqm.Request{Type: tqm.TypeColor, SourceRequestID: 1}, tqm.ErrInvalidInput},
		{"missing source", tqm.Request{Type: tqm.TypeSample, SourceRequestID: 404}, tqm.ErrNotFound},
		{"variant set", tqm.Request{Type: tqm.TypeSample, SourceVariantID: 1}, tqm.ErrInvalidInput},
		{"parent same type", tqm.Request{Type: tqm.TypeColor, ParentID: 2}, nil},
		{"parent other type", tqm.Request{Type: tqm.TypeSample, ParentID: 1}, tqm.ErrInvalidInput},
		{"missing parent", tqm.Request{Type: tqm.TypeColor, ParentID: 404}, tqm.ErrNotFound},
	}
	for _, c := range cases {
		err := v.Links(ctx, &c.r)
		if (c.want == nil && err != nil) || (c.want != nil && !errors.Is(err, c.want)) {
			t.Errorf("%s: err=%v, want %v", c.name, err, c.want)
		}
	}
}
