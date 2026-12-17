package tqmsample

import (
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

var shipNow = time.Date(2026, 6, 15, 3, 0, 0, 0, time.UTC)

func readyShipment() *Shipment {
	return &Shipment{Status: ShipmentReady, ShipAddress: "advice address", Items: []ShipmentItem{{VariantID: 1}}}
}

func goodDespatch() DespatchInput {
	return DespatchInput{Courier: "DHL", PackageCount: 2, GrossWeightKg: decimal.RequireFromString("1.5"),
		RatePerKg: decimal.RequireFromString("100"), DespatchDate: "2026-06-15"}
}

func TestShipment_DespatchValidation(t *testing.T) {
	cases := map[string]func(in *DespatchInput){
		"weight zero":       func(in *DespatchInput) { in.GrossWeightKg = decimal.Zero },
		"weight negative":   func(in *DespatchInput) { in.GrossWeightKg = decimal.RequireFromString("-1") },
		"weight 13 digits":  func(in *DespatchInput) { in.GrossWeightKg = decimal.RequireFromString("1234567890123") },
		"rate negative":     func(in *DespatchInput) { in.RatePerKg = decimal.RequireFromString("-0.01") },
		"rate 13 digits":    func(in *DespatchInput) { in.RatePerKg = decimal.RequireFromString("1234567890123") },
		"no packages":       func(in *DespatchInput) { in.PackageCount = 0 },
		"no courier":        func(in *DespatchInput) { in.Courier = "  " },
		"not a real date":   func(in *DespatchInput) { in.DespatchDate = "2026-02-30" },
		"month 13":          func(in *DespatchInput) { in.DespatchDate = "2026-13-01" },
		"not a date at all": func(in *DespatchInput) { in.DespatchDate = "" },
	}
	for name, mut := range cases {
		in := goodDespatch()
		mut(&in)
		s := readyShipment()
		if err := s.Despatch(in, officer, shipNow); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: err=%v, want ErrInvalidInput", name, err)
		}
		if s.Status != ShipmentReady {
			t.Errorf("%s: a rejected despatch must not change the shipment", name)
		}
	}
}

func TestShipment_DespatchOK(t *testing.T) {
	s := readyShipment()
	in := goodDespatch()
	in.RatePerKg = decimal.Zero // free rate is allowed
	if err := s.Despatch(in, despatch, shipNow); err != nil {
		t.Fatal(err)
	}
	if s.Status != ShipmentDespatched || s.CurrencyCode != "IDR" || s.DespatchedBy != "u-despatch" || s.DespatchDate != "2026-06-15" {
		t.Errorf("unexpected shipment %+v", s)
	}
	if s.ShipAddress != "advice address" {
		t.Errorf("empty address keeps the default, got %q", s.ShipAddress)
	}
	big := goodDespatch()
	big.GrossWeightKg = MaxMoney
	if err := readyShipment().Despatch(big, officer, shipNow); err != nil {
		t.Errorf("the NUMERIC(18,6) maximum must pass: %v", err)
	}
}

func TestShipment_DespatchShipAddress(t *testing.T) {
	blank := func() *Shipment { return &Shipment{Status: ShipmentReady, Items: []ShipmentItem{{VariantID: 1}}} }
	for name, addr := range map[string]string{"empty": "", "spaces": "  \t"} {
		s := blank()
		in := goodDespatch()
		in.ShipAddress = addr
		if err := s.Despatch(in, officer, shipNow); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: err=%v, want ErrInvalidInput", name, err)
		}
		if s.Status != ShipmentReady || s.Courier != "" {
			t.Errorf("%s: a rejected despatch must not change the shipment: %+v", name, s)
		}
	}
	s := blank()
	in := goodDespatch()
	in.ShipAddress = " Jl. Color 1 "
	if err := s.Despatch(in, officer, shipNow); err != nil || s.ShipAddress != "Jl. Color 1" {
		t.Errorf("address given: err=%v addr=%q", err, s.ShipAddress)
	}
}

func TestShipment_DespatchedIsReadOnly(t *testing.T) {
	s := readyShipment()
	if err := s.Despatch(goodDespatch(), officer, shipNow); err != nil {
		t.Fatal(err)
	}
	if err := s.Edit("S", "n", []ShipmentItem{{VariantID: 2}}, officer, shipNow); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("edit after despatch: err=%v, want ErrInvalidTransition (FailedPrecondition)", err)
	}
	if err := s.Despatch(goodDespatch(), officer, shipNow); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("second despatch: err=%v", err)
	}
}

func TestShipment_Edit(t *testing.T) {
	s := readyShipment()
	if err := s.Edit("S", "n", []ShipmentItem{{VariantID: 2}}, ownerRequester, shipNow); !errors.Is(err, ErrForbidden) {
		t.Errorf("requester edit: err=%v", err)
	}
	if err := s.Edit("S", "n", nil, officer, shipNow); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("no items: err=%v", err)
	}
	if err := s.Edit(" S ", "n", []ShipmentItem{{VariantID: 2}}, officer, shipNow); err != nil || s.Subject != "S" || s.Items[0].VariantID != 2 {
		t.Errorf("edit: err=%v shipment=%+v", err, s)
	}
}
