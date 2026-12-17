// Package tqmsample holds the TQM sample request use cases (Q012).
package tqmsample

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/customer"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	master "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
)

// DefaultCurrency is stored when the advice has no currency (K-03).
const DefaultCurrency = "USD"

// CustomerReader is the part of customer.Repository the validator needs.
type CustomerReader interface {
	GetByCode(ctx context.Context, code string) (*customer.Customer, error)
}

// LookupReader is the part of tqmsamplemaster.LookupRepository the validator needs.
type LookupReader interface {
	GetActive(ctx context.Context, c master.Category, code string) (*master.Lookup, error)
}

// Validator checks request input against the masters (customer, lookups, shade,
// parent/source links) and normalizes it in place.
type Validator struct {
	repo      tqm.Repository
	customers CustomerReader
	lookups   LookupReader
}

// NewValidator creates a Validator.
func NewValidator(repo tqm.Repository, customers CustomerReader, lookups LookupReader) *Validator {
	return &Validator{repo: repo, customers: customers, lookups: lookups}
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", tqm.ErrInvalidInput, fmt.Sprintf(format, args...))
}

// Customer resolves a master customer (must be active; name is overwritten with
// the master name) or accepts a prospect (no code, name required).
func (v *Validator) Customer(ctx context.Context, r *tqm.Request) error {
	r.CustomerCode, r.CustomerName = strings.TrimSpace(r.CustomerCode), strings.TrimSpace(r.CustomerName)
	if r.CustomerCode == "" {
		if r.CustomerName == "" {
			return invalid("customer_name is required for a prospect")
		}
		return nil
	}
	c, err := v.customers.GetByCode(ctx, r.CustomerCode)
	if errors.Is(err, customer.ErrNotFound) {
		return invalid("customer %q not found", r.CustomerCode)
	}
	if err != nil {
		return fmt.Errorf("get customer: %w", err)
	}
	if !c.IsActive() {
		return invalid("customer %q is inactive", r.CustomerCode)
	}
	r.CustomerCode, r.CustomerName = c.Code(), c.Name()
	return nil
}

// lookup checks a non-empty value is an active lookup of category c (Decision 3).
func (v *Validator) lookup(ctx context.Context, field string, c master.Category, code string) (*master.Lookup, error) {
	return activeLookup(ctx, v.lookups, field, c, code)
}

// activeLookup is lookup for any LookupReader (the shipment use cases share it).
func activeLookup(ctx context.Context, lr LookupReader, field string, c master.Category, code string) (*master.Lookup, error) {
	if code == "" {
		return nil, nil //nolint:nilnil // empty field: nothing to check
	}
	l, err := lr.GetActive(ctx, c, code)
	if errors.Is(err, master.ErrLookupNotFound) {
		return nil, invalid("%s: %q is not an active %s value", field, code, c)
	}
	if err != nil {
		return nil, fmt.Errorf("check lookup %s: %w", field, err)
	}
	return l, nil
}

func (v *Validator) shade(ctx context.Context, field string, id *int64) error {
	if id == nil {
		return nil
	}
	ok, err := v.repo.ShadeExists(ctx, *id)
	if err != nil {
		return err
	}
	if !ok {
		return invalid("%s: shade %d not found", field, *id)
	}
	return nil
}

type lookupField struct {
	name  string
	cat   master.Category
	value string
}

// Color validates the COLOR detail.
func (v *Validator) Color(ctx context.Context, c *tqm.ColorDetail) error {
	fields := []lookupField{
		{"sample_form", master.CategorySampleForm, c.SampleForm},
		{"customer_polymer", master.CategoryPolymer, c.CustomerPolymer},
		{"mgt_polymer", master.CategoryPolymer, c.MgtPolymer},
		{"customer_luster", master.CategoryLuster, c.CustomerLuster},
		{"mgt_luster", master.CategoryLuster, c.MgtLuster},
		{"customer_cross_section", master.CategoryCrossSection, c.CustomerCrossSection},
		{"mgt_cross_section", master.CategoryCrossSection, c.MgtCrossSection},
		{"customer_fastness", master.CategoryFastness, c.CustomerFastness},
		{"mgt_fastness", master.CategoryFastness, c.MgtFastness},
		{"customer_end_use", master.CategoryEndUse, c.CustomerEndUse},
		{"mgt_end_use", master.CategoryEndUse, c.MgtEndUse},
		{"customer_matching", master.CategoryMatching, c.CustomerMatching},
		{"mgt_matching", master.CategoryMatching, c.MgtMatching},
		{"customer_light_source", master.CategoryLightSource, c.CustomerLightSource},
		{"mgt_light_source", master.CategoryLightSource, c.MgtLightSource},
	}
	for _, f := range fields {
		if _, err := v.lookup(ctx, f.name, f.cat, f.value); err != nil {
			return err
		}
	}
	return v.shade(ctx, "shade_id", c.ShadeID)
}

// Advice validates the SAMPLE detail: send reason, currency (empty = USD),
// item shades and line numbers, and recomputes total_invoice (Decision 4).
func (v *Validator) Advice(ctx context.Context, a *tqm.AdviceDetail) error {
	if _, err := v.lookup(ctx, "send_reason", master.CategorySendReason, a.SendReason); err != nil {
		return err
	}
	if a.CurrencyCode == "" {
		a.CurrencyCode = DefaultCurrency
	}
	cur, err := v.lookup(ctx, "currency_code", master.CategoryCurrency, a.CurrencyCode)
	if err != nil {
		return err
	}
	for i := range a.Items {
		// ponytail: line_no follows list order; honor client line_no if reordering UI needs gaps.
		a.Items[i].LineNo = int32(i + 1) //nolint:gosec // proto caps items at 200
		if err := v.shade(ctx, fmt.Sprintf("items[%d].shade_id", i), a.Items[i].ShadeID); err != nil {
			return err
		}
	}
	a.CurrencyDecimals = cur.DecimalPlaces
	a.TotalInvoice = tqm.TotalInvoice(a.Items, cur.DecimalPlaces)
	if a.TotalInvoice.GreaterThan(tqm.MaxMoney) {
		return invalid("total_invoice exceeds NUMERIC(18,6)")
	}
	return nil
}

// Detail validates whichever detail matches r.Type.
func (v *Validator) Detail(ctx context.Context, r *tqm.Request) error {
	switch {
	case r.Type == tqm.TypeColor && r.Color != nil && r.Advice == nil:
		return v.Color(ctx, r.Color)
	case r.Type == tqm.TypeSample && r.Advice != nil && r.Color == nil:
		return v.Advice(ctx, r.Advice)
	}
	return invalid("detail must match type %s", r.Type)
}

// Links checks parent_id (same type) and the K1 source rules: only on SAMPLE,
// source must be an APPROVED COLOR; source_variant_id must be 0 in phase 1.
func (v *Validator) Links(ctx context.Context, r *tqm.Request) error {
	if r.SourceVariantID != 0 {
		return invalid("source_variant_id is not supported yet")
	}
	if r.ParentID != 0 {
		p, err := v.repo.GetByID(ctx, r.ParentID)
		if err != nil {
			return wrapLinkErr("parent", r.ParentID, err)
		}
		if p.Type != r.Type {
			return invalid("parent %d is %s, request is %s", r.ParentID, p.Type, r.Type)
		}
	}
	if r.SourceRequestID == 0 {
		return nil
	}
	if r.Type != tqm.TypeSample {
		return invalid("source_request_id is only allowed on SAMPLE")
	}
	s, err := v.repo.GetByID(ctx, r.SourceRequestID)
	if err != nil {
		return wrapLinkErr("source", r.SourceRequestID, err)
	}
	// ponytail: phase 2 tightens this to "source variant OK".
	if s.Type != tqm.TypeColor || s.Status != tqm.StatusApproved {
		return invalid("source %d must be an APPROVED COLOR request (is %s %s)", s.ID, s.Type, s.Status)
	}
	return nil
}

func wrapLinkErr(what string, id int64, err error) error {
	if errors.Is(err, tqm.ErrNotFound) {
		return fmt.Errorf("%w: %s request %d", tqm.ErrNotFound, what, id)
	}
	return fmt.Errorf("get %s request: %w", what, err)
}
