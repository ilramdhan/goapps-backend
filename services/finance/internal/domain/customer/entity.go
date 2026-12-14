package customer

import (
	"strings"
	"time"
)

const (
	maxCodeLen       = 60
	maxNameLen       = 300
	maxShortNameLen  = 60
	maxTaxNoLen      = 60
	maxParentCodeLen = 60
)

// Provenance values recorded on customer_source.
const (
	SourceOracle = "ORACLE"
	SourceManual = "MANUAL"
)

// Customer is the aggregate root for the finance customer master.
type Customer struct {
	id              int64
	code            string
	name            string
	shortName       *string
	taxNo           *string
	parentCode      *string
	isActive        bool
	source          string
	sourceCreatedAt *time.Time
	sourceUpdatedAt *time.Time
	syncedAt        *time.Time
	createdAt       time.Time
	createdBy       string
	updatedAt       *time.Time
	updatedBy       *string
}

// NewParams carries the inputs for creating a customer by hand.
type NewParams struct {
	Code       string
	Name       string
	ShortName  *string
	TaxNo      *string
	ParentCode *string
	CreatedBy  string
}

// New creates a hand-authored (MANUAL) customer with validation.
func New(p NewParams) (*Customer, error) {
	code := NormalizeCode(p.Code)
	if code == "" {
		return nil, ErrEmptyCode
	}
	if len(code) > maxCodeLen {
		return nil, ErrCodeTooLong
	}
	name := strings.TrimSpace(p.Name)
	if err := validateName(name); err != nil {
		return nil, err
	}
	for _, c := range []struct {
		v   *string
		max int
		err error
	}{
		{p.ShortName, maxShortNameLen, ErrShortNameTooLong},
		{p.TaxNo, maxTaxNoLen, ErrTaxNoTooLong},
		{p.ParentCode, maxParentCodeLen, ErrParentCodeTooLong},
	} {
		if err := validateOptional(c.v, c.max, c.err); err != nil {
			return nil, err
		}
	}
	createdBy := strings.TrimSpace(p.CreatedBy)
	if createdBy == "" {
		return nil, ErrEmptyCreatedBy
	}
	return &Customer{
		code: code, name: name,
		shortName: trimOptional(p.ShortName), taxNo: trimOptional(p.TaxNo),
		parentCode: trimOptional(p.ParentCode),
		isActive:   true, source: SourceManual,
		createdAt: time.Now(), createdBy: createdBy,
	}, nil
}

// ReconstructParams carries every persisted field for rebuilding an entity.
type ReconstructParams struct {
	ID              int64
	Code            string
	Name            string
	ShortName       *string
	TaxNo           *string
	ParentCode      *string
	IsActive        bool
	Source          string
	SourceCreatedAt *time.Time
	SourceUpdatedAt *time.Time
	SyncedAt        *time.Time
	CreatedAt       time.Time
	CreatedBy       string
	UpdatedAt       *time.Time
	UpdatedBy       *string
}

// Reconstruct rebuilds a Customer from persistence without validation.
func Reconstruct(p ReconstructParams) *Customer {
	return &Customer{
		id: p.ID, code: p.Code, name: p.Name, shortName: p.ShortName, taxNo: p.TaxNo,
		parentCode: p.ParentCode, isActive: p.IsActive, source: p.Source,
		sourceCreatedAt: p.SourceCreatedAt, sourceUpdatedAt: p.SourceUpdatedAt, syncedAt: p.SyncedAt,
		createdAt: p.CreatedAt, createdBy: p.CreatedBy, updatedAt: p.UpdatedAt, updatedBy: p.UpdatedBy,
	}
}

// ID returns the customer identifier.
func (c *Customer) ID() int64 { return c.id }

// SetID assigns the generated id (used by the repository after insert).
func (c *Customer) SetID(id int64) { c.id = id }

// Code returns the customer code (Oracle CUST_CODE).
func (c *Customer) Code() string { return c.code }

// Name returns the customer name.
func (c *Customer) Name() string { return c.name }

// ShortName returns the optional short name.
func (c *Customer) ShortName() *string { return c.shortName }

// TaxNo returns the optional tax registration number.
func (c *Customer) TaxNo() *string { return c.taxNo }

// ParentCode returns the optional group head code.
func (c *Customer) ParentCode() *string { return c.parentCode }

// IsActive returns whether the customer is active.
func (c *Customer) IsActive() bool { return c.isActive }

// Source returns the provenance: ORACLE or MANUAL.
func (c *Customer) Source() string { return c.source }

// SourceCreatedAt returns the Oracle-side creation timestamp, if known.
func (c *Customer) SourceCreatedAt() *time.Time { return c.sourceCreatedAt }

// SourceUpdatedAt returns the Oracle-side update timestamp, if known.
func (c *Customer) SourceUpdatedAt() *time.Time { return c.sourceUpdatedAt }

// SyncedAt returns the last successful sync timestamp.
func (c *Customer) SyncedAt() *time.Time { return c.syncedAt }

// CreatedAt returns the creation timestamp.
func (c *Customer) CreatedAt() time.Time { return c.createdAt }

// CreatedBy returns the creator.
func (c *Customer) CreatedBy() string { return c.createdBy }

// UpdatedAt returns the last update timestamp.
func (c *Customer) UpdatedAt() *time.Time { return c.updatedAt }

// UpdatedBy returns the last updater.
func (c *Customer) UpdatedBy() *string { return c.updatedBy }

// UpdateParams carries the optional field changes for an edit. The code is immutable.
type UpdateParams struct {
	Name       *string
	ShortName  *string
	TaxNo      *string
	ParentCode *string
	IsActive   *bool
	UpdatedBy  string
}

// Update applies optional field changes with validation.
func (c *Customer) Update(p UpdateParams) error {
	if p.Name != nil {
		name := strings.TrimSpace(*p.Name)
		if err := validateName(name); err != nil {
			return err
		}
		c.name = name
	}
	for _, f := range []struct {
		in  *string
		dst **string
		max int
		err error
	}{
		{p.ShortName, &c.shortName, maxShortNameLen, ErrShortNameTooLong},
		{p.TaxNo, &c.taxNo, maxTaxNoLen, ErrTaxNoTooLong},
		{p.ParentCode, &c.parentCode, maxParentCodeLen, ErrParentCodeTooLong},
	} {
		if f.in == nil {
			continue
		}
		if err := validateOptional(f.in, f.max, f.err); err != nil {
			return err
		}
		*f.dst = trimOptional(f.in)
	}
	if p.IsActive != nil {
		c.isActive = *p.IsActive
	}
	now := time.Now()
	c.updatedAt = &now
	c.updatedBy = &p.UpdatedBy
	return nil
}

// NormalizeCode trims and upper-cases a customer code.
func NormalizeCode(code string) string { return strings.ToUpper(strings.TrimSpace(code)) }

func validateName(name string) error {
	if name == "" {
		return ErrEmptyName
	}
	if len(name) > maxNameLen {
		return ErrNameTooLong
	}
	return nil
}

func validateOptional(v *string, maxLen int, tooLong error) error {
	if v != nil && len(strings.TrimSpace(*v)) > maxLen {
		return tooLong
	}
	return nil
}

func trimOptional(v *string) *string {
	if v == nil {
		return nil
	}
	t := strings.TrimSpace(*v)
	if t == "" {
		return nil
	}
	return &t
}
