package tqmsample

import (
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// ShipmentStatus is a shipment state (matches chk_tqm_sample_shipment_status).
type ShipmentStatus string

// Shipment statuses. DESPATCHED is terminal and read-only.
const (
	ShipmentReady      ShipmentStatus = "READY"
	ShipmentDespatched ShipmentStatus = "DESPATCHED"
)

// DefaultShipmentCurrency is stored when a despatch names no currency (Decision 8).
const DefaultShipmentCurrency = "IDR"

// dateLayout is the despatch date format.
const dateLayout = "2006-01-02"

// ShipmentItem is one shipped item: a lab variant (COLOR) or an advice item
// (SAMPLE); exactly one id is set. Description is read-only.
type ShipmentItem struct {
	ID           int64
	VariantID    int64
	AdviceItemID int64
	Description  string
}

// Shipment is the one shipment of a request. Courier, package and weight data
// are empty until despatch.
type Shipment struct {
	ID              int64
	RequestID       int64
	RequestNo       string // read-only, joined
	CustomerName    string // read-only, joined
	ShipmentNo      string // TQM_MKT, COLOR only
	Status          ShipmentStatus
	Subject         string
	RecipientUserID string
	RecipientName   string
	Notes           string
	Courier         string
	ShipAddress     string
	PackageCount    int32
	Dimensions      string
	GrossWeightKg   decimal.NullDecimal
	RatePerKg       decimal.NullDecimal
	CurrencyCode    string
	DespatchDate    string // YYYY-MM-DD
	DespatchedBy    string
	CreatedAt       time.Time
	CreatedBy       string
	UpdatedAt       *time.Time
	UpdatedBy       *string
	Items           []ShipmentItem
}

// DespatchInput is what the despatcher fills in. Lookup codes (courier,
// currency) are checked against the masters by the caller.
type DespatchInput struct {
	Courier       string
	ShipAddress   string
	PackageCount  int32
	Dimensions    string
	GrossWeightKg decimal.Decimal
	RatePerKg     decimal.Decimal
	CurrencyCode  string
	DespatchDate  string
}

// editable gates a change to a READY shipment.
func (s *Shipment) editable() error {
	if s.Status != ShipmentReady {
		return fmt.Errorf("%w: shipment is %s, only a READY shipment can change", ErrInvalidTransition, s.Status)
	}
	return nil
}

// CheckEditable reports whether the actor may edit the shipment now: officer
// only, and only while READY.
func (s *Shipment) CheckEditable(actor Actor) error {
	if !actor.Has(RoleOfficer) {
		return ErrForbidden
	}
	return s.editable()
}

// Edit replaces subject, notes and items of a READY shipment (officer only).
func (s *Shipment) Edit(subject, notes string, items []ShipmentItem, actor Actor, now time.Time) error {
	if err := s.CheckEditable(actor); err != nil {
		return err
	}
	if len(items) == 0 {
		return fmt.Errorf("%w: a shipment needs at least one item", ErrInvalidInput)
	}
	s.Subject, s.Notes, s.Items = strings.TrimSpace(subject), strings.TrimSpace(notes), items
	s.touch(actor, now)
	return nil
}

// Despatch validates the input and marks a READY shipment DESPATCHED. Weight
// must be > 0 and the rate >= 0, both within NUMERIC(18,6); the date must be
// a real calendar date. The caller authorizes the actor (request transition).
func (s *Shipment) Despatch(in DespatchInput, actor Actor, now time.Time) error {
	if err := s.editable(); err != nil {
		return err
	}
	in.Courier = strings.TrimSpace(in.Courier)
	in.CurrencyCode = strings.TrimSpace(in.CurrencyCode)
	if in.CurrencyCode == "" {
		in.CurrencyCode = DefaultShipmentCurrency
	}
	switch {
	case in.Courier == "":
		return fmt.Errorf("%w: courier is required", ErrInvalidInput)
	case in.PackageCount <= 0:
		return fmt.Errorf("%w: package_count must be > 0", ErrInvalidInput)
	case !in.GrossWeightKg.IsPositive() || in.GrossWeightKg.GreaterThan(MaxMoney):
		return fmt.Errorf("%w: gross_weight_kg must be > 0 and fit NUMERIC(18,6)", ErrInvalidInput)
	case in.RatePerKg.IsNegative() || in.RatePerKg.GreaterThan(MaxMoney):
		return fmt.Errorf("%w: rate_per_kg must be >= 0 and fit NUMERIC(18,6)", ErrInvalidInput)
	}
	if _, err := time.Parse(dateLayout, in.DespatchDate); err != nil {
		return fmt.Errorf("%w: despatch_date %q is not a calendar date (YYYY-MM-DD)", ErrInvalidInput, in.DespatchDate)
	}
	addr := strings.TrimSpace(in.ShipAddress)
	if addr == "" {
		addr = strings.TrimSpace(s.ShipAddress)
	}
	if addr == "" {
		return fmt.Errorf("%w: ship address is required", ErrInvalidInput)
	}
	s.ShipAddress = addr
	s.Courier, s.PackageCount, s.Dimensions = in.Courier, in.PackageCount, strings.TrimSpace(in.Dimensions)
	s.GrossWeightKg, s.RatePerKg = decimal.NewNullDecimal(in.GrossWeightKg), decimal.NewNullDecimal(in.RatePerKg)
	s.CurrencyCode, s.DespatchDate, s.DespatchedBy = in.CurrencyCode, in.DespatchDate, actor.UserID
	s.Status = ShipmentDespatched
	s.touch(actor, now)
	return nil
}

func (s *Shipment) touch(actor Actor, now time.Time) {
	s.UpdatedAt, s.UpdatedBy = &now, &actor.Name
}
