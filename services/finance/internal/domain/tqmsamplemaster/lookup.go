package tqmsamplemaster

import (
	"fmt"
	"strings"
	"time"
)

// Category is a lookup category code.
type Category string

// Lookup categories (match chk_tqm_sample_lookup_category).
const (
	CategorySampleForm       Category = "SAMPLE_FORM"
	CategoryPolymer          Category = "POLYMER"
	CategoryLuster           Category = "LUSTER"
	CategoryCrossSection     Category = "CROSS_SECTION"
	CategoryFastness         Category = "FASTNESS"
	CategoryEndUse           Category = "END_USE"
	CategoryMatching         Category = "MATCHING"
	CategoryLightSource      Category = "LIGHT_SOURCE"
	CategorySendSubject      Category = "SEND_SUBJECT"
	CategoryFBStatus         Category = "FB_STATUS"
	CategoryCommercialStatus Category = "COMMERCIAL_STATUS"
	CategoryCourier          Category = "COURIER"
	CategorySendReason       Category = "SEND_REASON"
	CategoryCurrency         Category = "CURRENCY"
)

var validCategories = map[Category]bool{
	CategorySampleForm: true, CategoryPolymer: true, CategoryLuster: true, CategoryCrossSection: true,
	CategoryFastness: true, CategoryEndUse: true, CategoryMatching: true, CategoryLightSource: true,
	CategorySendSubject: true, CategoryFBStatus: true, CategoryCommercialStatus: true, CategoryCourier: true,
	CategorySendReason: true, CategoryCurrency: true,
}

// ParseCategory validates a category code (exact, upper-case).
func ParseCategory(s string) (Category, error) {
	c := Category(s)
	if !validCategories[c] {
		return "", fmt.Errorf("%w: %q", ErrInvalidCategory, s)
	}
	return c, nil
}

// Audit holds the audit columns shared by every master table.
type Audit struct {
	CreatedAt time.Time
	CreatedBy string
	UpdatedAt *time.Time
	UpdatedBy *string
}

// Lookup is one controlled value.
type Lookup struct {
	ID            int64
	Category      Category
	Code          string
	Name          string
	SortOrder     int32
	DecimalPlaces int32 // CURRENCY only; 0 otherwise
	IsActive      bool
	Audit
}

// NewLookup builds a manually created lookup. CURRENCY is rejected: currencies
// (with decimal_places) come only from the legacy import.
func NewLookup(category, code, name string, sortOrder int32, actor string) (*Lookup, error) {
	cat, err := ParseCategory(category)
	if err != nil {
		return nil, err
	}
	if cat == CategoryCurrency {
		return nil, ErrCurrencyReadOnly
	}
	l := &Lookup{Category: cat, Code: strings.ToUpper(strings.TrimSpace(code)), Name: strings.TrimSpace(name),
		SortOrder: sortOrder, IsActive: true, Audit: Audit{CreatedAt: time.Now(), CreatedBy: actor}}
	if l.Code == "" {
		return nil, ErrEmptyCode
	}
	if l.Name == "" {
		return nil, ErrEmptyName
	}
	return l, nil
}
