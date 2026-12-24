package costroute

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// now returns the current UTC time. Extracted for testability.
var now = func() time.Time { return time.Now().UTC() }

// Sentinel errors for graph validation.
var (
	ErrLevelOneMismatch       = errors.New("level-1 seq must produce the head's product")
	ErrLevelOneMissing        = errors.New("graph must contain a level-1 seq")
	ErrUpstreamMissing        = errors.New("PRODUCT-type input has no upstream seq producing it")
	ErrUpstreamNotHigherLevel = errors.New("PRODUCT-type input must reference a seq at higher level")
	ErrInvalidRmType          = errors.New("rm_type must be PRODUCT, ITEM, or GROUP")
	ErrMultipleRmRefs         = errors.New("exactly one of rm_product_sys_id/rm_item_code/rm_group_code must be set")
	ErrRmRefTypeMismatch      = errors.New("rm_type does not match the populated ref column")
	ErrNonPositiveRatio       = errors.New("route_rm_ratio must be positive")
	// ErrSelfReferencingRoute is returned when a seq at level > 1 produces the
	// same product as the head itself -- a self-consuming cycle (the route
	// would indirectly require its own finished good as an upstream input).
	ErrSelfReferencingRoute = errors.New("a level>1 seq cannot produce the head's own product")
	// ErrStaleGraph is returned when a save payload carries seq or rm ids that are
	// not persisted under the route (or stage) being saved.
	ErrStaleGraph = errors.New("route changed since it was loaded; reload the page and try again")
)

// ValidateLevels enforces the routing's level discipline:
//   - exactly one SEQ at level 1, producing head.ProductSysID;
//   - every PRODUCT-type RM references a product produced by some SEQ at a
//     STRICTLY HIGHER level (level > current SEQ level);
//   - ratio > 0 on every RM;
//   - rm_type matches the populated ref column.
//
// Returns the first violation found. Topology is naturally acyclic because
// upstream level is strictly greater than downstream level.
func (g *Graph) ValidateLevels() error { //nolint:gocognit,gocyclo // graph level-invariant validation, cohesive
	if g == nil || g.Head == nil {
		return ErrNotFound
	}
	if len(g.Seqs) == 0 {
		return ErrLevelOneMissing
	}

	// 1. Build (productSysID -> highest level it's produced at) index for
	//    upstream lookup.
	producedAt := make(map[int64]int32, len(g.Seqs))
	var levelOne *Seq
	for _, s := range g.Seqs {
		if s == nil {
			continue
		}
		if s.RouteLevel == 1 {
			if levelOne != nil {
				// Multiple level-1 seqs allowed only if they produce the same FG?
				// For now, we keep the rule strict: exactly one level-1 seq.
				return fmt.Errorf("multiple level-1 stages: %q and %q", stageLabel(levelOne), stageLabel(s))
			}
			levelOne = s
		} else if s.RouteLevel > 1 && s.ProductSysID == g.Head.ProductSysID {
			return fmt.Errorf("stage %q (level %d): %w", stageLabel(s), s.RouteLevel, ErrSelfReferencingRoute)
		}
		// Record producedAt with the deepest level (= highest number).
		if cur, ok := producedAt[s.ProductSysID]; !ok || s.RouteLevel > cur {
			producedAt[s.ProductSysID] = s.RouteLevel
		}
	}
	if levelOne == nil {
		return ErrLevelOneMissing
	}
	if levelOne.ProductSysID != g.Head.ProductSysID {
		return fmt.Errorf("stage %q (level 1): %w", stageLabel(levelOne), ErrLevelOneMismatch)
	}

	// 2. Validate every RM.
	for _, s := range g.Seqs {
		if s == nil {
			continue
		}
		for _, rm := range s.Rms {
			if rm == nil {
				continue
			}
			if err := validateRm(rm); err != nil {
				return inputError(s, rm, err)
			}
			if rm.RmType != RmTypeProduct {
				continue
			}
			upstreamLevel, ok := producedAt[rm.RmProductSysID]
			if !ok {
				return inputError(s, rm, ErrUpstreamMissing)
			}
			if upstreamLevel <= s.RouteLevel {
				return inputError(s, rm, fmt.Errorf("produced at level %d: %w", upstreamLevel, ErrUpstreamNotHigherLevel))
			}
		}
	}
	return nil
}

func inputError(s *Seq, rm *Rm, err error) error {
	return fmt.Errorf("stage %q (level %d), input %q: %w", stageLabel(s), s.RouteLevel, inputLabel(rm), err)
}

// stageLabel names a stage for error messages: product, route name, then id.
func stageLabel(s *Seq) string {
	// Product id, not SeqID: unsaved stages all have SeqID 0.
	return firstLabel(s.ProductCode+" "+s.ProductName, s.RouteName, fmt.Sprintf("product #%d", s.ProductSysID))
}

// inputLabel names a stage input for error messages: product, route name, item/group, then id.
func inputLabel(rm *Rm) string {
	id := fmt.Sprintf("#%d", rm.RmID)
	if rm.RmProductSysID != 0 {
		id = fmt.Sprintf("product #%d", rm.RmProductSysID)
	}
	return firstLabel(rm.RmProductCode+" "+rm.RmProductName, rm.RouteRmName,
		rm.RmItemCode, rm.RmGroupName, rm.RmGroupCode, id)
}

// firstLabel returns the first non-blank candidate, trimmed.
func firstLabel(candidates ...string) string {
	for _, c := range candidates {
		if c = strings.TrimSpace(c); c != "" {
			return c
		}
	}
	return ""
}

func validateRm(rm *Rm) error {
	if rm.RouteRmRatio <= 0 {
		return ErrNonPositiveRatio
	}
	switch rm.RmType {
	case RmTypeProduct:
		if rm.RmProductSysID == 0 || rm.RmItemCode != "" || rm.RmGroupCode != "" {
			return ErrRmRefTypeMismatch
		}
	case RmTypeItem:
		if rm.RmItemCode == "" || rm.RmProductSysID != 0 || rm.RmGroupCode != "" {
			return ErrRmRefTypeMismatch
		}
	case RmTypeGroup:
		if rm.RmGroupCode == "" || rm.RmProductSysID != 0 || rm.RmItemCode != "" {
			return ErrRmRefTypeMismatch
		}
	default:
		return ErrInvalidRmType
	}
	return nil
}

// Head behavior methods.

// MarkComplete transitions DRAFT -> COMPLETE.
func (h *Head) MarkComplete() error {
	if h.RoutingStatus != StatusDraft {
		return ErrInvalidStatusTransition
	}
	h.RoutingStatus = StatusComplete
	return nil
}

// Lock transitions COMPLETE -> LOCKED and records the actor and timestamp.
func (h *Head) Lock(actor string) error {
	if h.RoutingStatus != StatusComplete {
		return ErrInvalidStatusTransition
	}
	h.RoutingStatus = StatusLocked
	h.LockedBy = actor
	h.LockedAt = now()
	return nil
}

// Unlock transitions LOCKED -> COMPLETE and records the actor and timestamp.
func (h *Head) Unlock(actor string) error {
	if h.RoutingStatus != StatusLocked {
		return ErrInvalidStatusTransition
	}
	h.RoutingStatus = StatusComplete
	h.UnlockedBy = actor
	h.UnlockedAt = now()
	return nil
}

// IsLocked reports whether the head is in LOCKED status (edits forbidden).
func (h *Head) IsLocked() bool { return h.RoutingStatus == StatusLocked }
