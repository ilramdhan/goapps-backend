// Package tqmsamplemaster holds the TQM sample master data domain: lookups, base
// colors, the color master and suppliers.
package tqmsamplemaster

import "errors"

// Domain errors.
var (
	ErrLookupNotFound    = errors.New("lookup not found")
	ErrBaseColorNotFound = errors.New("base color not found")
	ErrColorNotFound     = errors.New("color not found")
	ErrSupplierNotFound  = errors.New("supplier not found")
	ErrAlreadyExists     = errors.New("record already exists")
	// ErrBaseColorInactive means a color cannot be created under an inactive or missing base color.
	ErrBaseColorInactive = errors.New("base color is inactive or not found")
	ErrColorSeqExhausted = errors.New("color sequence exhausted (max 999 per base color)")
	ErrInvalidCategory   = errors.New("invalid lookup category")
	ErrCurrencyReadOnly  = errors.New("CURRENCY lookups are managed by the legacy import")
	ErrEmptyCode         = errors.New("code cannot be empty")
	ErrEmptyName         = errors.New("name cannot be empty")
)
