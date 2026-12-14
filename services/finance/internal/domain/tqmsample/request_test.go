package tqmsample

import (
	"encoding/json"
	"testing"

	"github.com/shopspring/decimal"
)

func TestTotalInvoice(t *testing.T) {
	d := func(s string) decimal.NullDecimal { return decimal.NewNullDecimal(decimal.RequireFromString(s)) }
	items := []AdviceItem{{Qty: d("3"), Price: d("1.333333")}}
	if got := TotalInvoice(items, 2).StringFixed(2); got != "4.00" {
		t.Errorf("USD total = %q, want 4.00", got)
	}
	if got := TotalInvoice(items, 0).StringFixed(0); got != "4" {
		t.Errorf("JPY total = %q, want 4", got)
	}
	// Empty qty or price contributes nothing.
	if got := TotalInvoice([]AdviceItem{{Qty: d("5")}}, 2); !got.IsZero() {
		t.Errorf("missing price total = %s, want 0", got)
	}
	big := make([]AdviceItem, 200)
	for i := range big {
		big[i] = AdviceItem{Qty: d("999999999999"), Price: d("0.000001")}
	}
	if got := TotalInvoice(big, 6).String(); got != "199999999.9998" {
		t.Errorf("200-item total = %s, want 199999999.9998", got)
	}
}

func TestRequestSnapshotJSON(t *testing.T) {
	r := &Request{ID: 1, Type: TypeColor, Status: StatusApproved, Revision: 0, Color: &ColorDetail{Product: "p"}}
	b, err := r.SnapshotJSON()
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["status"] != "APPROVED" || m["revision"] != float64(0) {
		t.Errorf("snapshot = %s", b)
	}
}

func TestRequestIsProspect(t *testing.T) {
	if !(&Request{}).IsProspect() || (&Request{CustomerCode: "C1"}).IsProspect() {
		t.Error("IsProspect must equal customer_code empty")
	}
}
