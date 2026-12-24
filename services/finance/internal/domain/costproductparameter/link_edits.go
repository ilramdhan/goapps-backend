package costproductparameter

import (
	"strings"

	"github.com/google/uuid"
)

// Item Code param and the link params whose text starts with "<item code>-".
const (
	OrionItemParamCode   = "ORION_ITEM"
	CostingLinkParamCode = "COSTING_LINK"
	OrionLinkParamCode   = "ORION_LINK"
)

type linkKey struct {
	productSysID int64
	paramID      uuid.UUID
}

// LinkEdits remembers, across the single-value writes of one user operation
// (form save, override, import file), which links the operation itself set. A
// link sent with a new value wins over the automatic prefix replacement; a link
// re-sent with its stored value does not. Not safe for concurrent use.
type LinkEdits struct {
	edited   map[linkKey]bool
	replaced map[linkKey]string // link text before the automatic replacement
}

// NewLinkEdits returns an empty tracker for one operation.
func NewLinkEdits() *LinkEdits {
	return &LinkEdits{edited: map[linkKey]bool{}, replaced: map[linkKey]string{}}
}

// MarkEdited records that the operation gave this link a value of its own.
func (e *LinkEdits) MarkEdited(productSysID int64, paramID uuid.UUID) {
	if e == nil {
		return
	}
	k := linkKey{productSysID, paramID}
	e.edited[k] = true
	delete(e.replaced, k)
}

// Edited reports whether the operation gave this link a value of its own.
func (e *LinkEdits) Edited(productSysID int64, paramID uuid.UUID) bool {
	return e != nil && e.edited[linkKey{productSysID, paramID}]
}

// MarkReplaced records the link text before its first automatic replacement.
func (e *LinkEdits) MarkReplaced(productSysID int64, paramID uuid.UUID, old string) {
	if e == nil {
		return
	}
	k := linkKey{productSysID, paramID}
	if _, ok := e.replaced[k]; !ok {
		e.replaced[k] = old
	}
}

// IsStaleResend reports whether text is just the link as it was before this
// operation replaced it, so writing it would undo the replacement.
func (e *LinkEdits) IsStaleResend(productSysID int64, paramID uuid.UUID, text *string) bool {
	if e == nil || text == nil {
		return false
	}
	old, ok := e.replaced[linkKey{productSysID, paramID}]
	return ok && strings.TrimSpace(*text) == strings.TrimSpace(old)
}
