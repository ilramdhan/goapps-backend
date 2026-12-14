package mbspin

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbhead"
)

// Replace errors (mb-spin-replace). Client-correctable: HTTP 400, except ErrReplaceConflict (409).
var (
	// ErrReplaceSameSpin: old and new spin are the same spin.
	ErrReplaceSameSpin = errors.New("old and new spin must be different")
	// ErrReplaceOldNotLive: the spin to replace is not live (inactive, superseded or deleted).
	ErrReplaceOldNotLive = errors.New("the spin to replace is not live (inactive, superseded or deleted)")
	// ErrReplaceNewNotReady: the replacement spin is missing, not live, on a non-live head, or has no shade/FG.
	ErrReplaceNewNotReady = errors.New("the replacement spin is not ready")
	// ErrReplaceSameHead: both spins belong to the same recipe head.
	ErrReplaceSameHead = errors.New("old and new spin belong to the same recipe")
	// ErrReplaceShadeMismatch: the shades differ beyond formatting.
	ErrReplaceShadeMismatch = errors.New("old and new spin shades differ")
	// ErrReplaceConflict: the spin to replace was superseded meanwhile (concurrent Replace /
	// supersede), HTTP 409. Always wraps ErrReplaceOldNotLive too, so errors.Is on either matches.
	ErrReplaceConflict = errors.New("the spin to replace was superseded by another change")
)

// ReplaceSpinInfo identifies one side of a replace.
type ReplaceSpinInfo struct {
	SpinID    uuid.UUID
	SpinCode  string
	ShadeCode string
	HeadID    uuid.UUID
	HeadCode  string
}

// ReplaceAffectedProduct is one product whose MB_SP_CODE param would be repointed.
type ReplaceAffectedProduct struct {
	ProductSysID int64
	ProductCode  string
	ProductName  string
	ParamRows    int
	// Locked products are skipped by the repoint.
	Locked bool
}

// ReplacePreview is the read-only dry run of ReplaceSpin.
type ReplacePreview struct {
	OldSpin, NewSpin      ReplaceSpinInfo
	AffectedProducts      []ReplaceAffectedProduct
	TotalParamRows        int // rows that WOULD be repointed (locked excluded)
	WillDeactivateHead    bool
	WillDeactivateProduct bool
	Warnings              []string
}

// Replacer supersedes live spin oldID by existing live spin newID (same semantics as the
// MB active-sync existing-pair supersede; Un-supersede reverses it).
type Replacer interface {
	ReplaceSpin(ctx context.Context, oldID, newID uuid.UUID, actor string) (*mbhead.SupersedeOutcome, error)
	PreviewReplaceSpin(ctx context.Context, oldID, newID uuid.UUID) (*ReplacePreview, error)
}
