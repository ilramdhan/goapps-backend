// Package mbspin provides application layer handlers for MB Spin operations.
//
// ⛔ ISOLATION: this file must never import or call the calc-engine v2
// (`internal/application/rmcost`). Duplicating a spin NEVER recalculates a yarn
// product (decision D24) — the chain stops at the child spin.
package mbspin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbcrosssection"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbdozing"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

// DuplicateCommand is the application-level payload of DuplicateMBSpin.
type DuplicateCommand struct {
	// RequireLiveHead rejects an inactive/superseded source head. Only the
	// interactive gRPC path sets it; batch syncs stay permissive.
	RequireLiveHead bool
	// SourceSpinID is the spin being cloned; it becomes the clone's
	// mbs_parent_spin_id.
	SourceSpinID uuid.UUID
	// HeadID, when non-nil, is the mbh_id the caller believes the source belongs
	// to. It is VERIFIED against the stored value rather than trusted: the
	// gRPC/BFF surface carries mbh_id alongside mbs_id, and a mismatch means the
	// client is acting on a stale tree.
	HeadID *uuid.UUID
	// MgtName overrides the clone's name. nil => source name + " (copy)".
	MgtName *string
	// Denier / Filament override the copied values. nil => copy the source.
	Denier   *float64
	Filament *int
	// OrionItemCode is a NEW ERP item code for the clone.
	//
	// ⚠ Today this is ALWAYS nil: decision D19 requires the clone's
	// mbs_orion_item_code to be NULL, so DuplicateMBSpinRequest deliberately has
	// no field for it and the delivery layer never sets this. It exists so the
	// uniqueness gate is wired on this path too, rather than being a hole that
	// only shows up the day the field is added.
	OrionItemCode *string
	// FgProductID optionally links the clone to an FG (POY) product (>0 = set).
	FgProductID *int64
	// RunLDRPct optionally gives the clone its own locked-actual LDR (> 0).
	// nil => the clone gets the source's calculated LDR scaled to its own
	// denier/filament (mbdozing.ScaleLDR), with run_ldr and adjustment NULL.
	RunLDRPct *float64
	// CrossSection optionally overrides the copied cross section. It is trimmed;
	// empty => keep the source value. Must be an active mst_mb_cross_section code.
	CrossSection *string
	// ActorUserID lands in created_by and mbs_duplicated_by.
	ActorUserID string
}

// DuplicateResult is the outcome of DuplicateMBSpin.
type DuplicateResult struct {
	// Clone is the freshly inserted spin, re-read so the response carries the
	// stored values (including the nulled ERP keys) rather than a guess.
	Clone *mbspin.Entity
	// Output is the persistence-level echo (ids, name, lineage depth).
	Output mbspin.DuplicateOutput
	// Recalc carries the A7 skip list and the D24 impact PREVIEW, both computed
	// against the SOURCE spin. ⛔ Nothing in it is a yarn-product recalculation.
	Recalc *RecalcResult
}

// DuplicateHandler orchestrates the duplicate-spin use case.
type DuplicateHandler struct {
	repo          mbspin.Repository
	recalc        *RecalcService
	crossSections CrossSectionLookup
	relinker      ShadeRelinker
}

// WithAutoRelink re-links the products of the clone's shade after a duplicate. nil disables it.
func (h *DuplicateHandler) WithAutoRelink(r ShadeRelinker) *DuplicateHandler {
	h.relinker = r
	return h
}

// CrossSectionLookup is the slice of mbcrosssection.Repository the duplicate
// path needs to validate a cross-section override.
type CrossSectionLookup interface {
	GetByCode(ctx context.Context, code string) (*mbcrosssection.Entity, error)
}

// NewDuplicateHandler creates a DuplicateHandler. recalc may be nil, in which
// case the response simply carries no skip list and no impact preview.
func NewDuplicateHandler(repo mbspin.Repository, recalc *RecalcService) *DuplicateHandler {
	return &DuplicateHandler{repo: repo, recalc: recalc}
}

// WithCrossSections wires the cross-section master used to validate
// DuplicateCommand.CrossSection. Without it any override is rejected.
func (h *DuplicateHandler) WithCrossSections(cs CrossSectionLookup) *DuplicateHandler {
	h.crossSections = cs
	return h
}

// Handle validates, clones, and previews.
//
// Order matters: the ORION uniqueness gate runs BEFORE DuplicateSpin so a
// rejected code costs no write, and the preview runs AFTER the commit so it
// reports the tree as it actually stands.
//
// ⛔ NO RECALCULATION HAPPENS HERE beyond the clone's own calculated LDR (the
// source's scaled to the clone's denier/filament). Nothing is recomputed on the
// child spins (they are only classified and reported), and above all not on yarn
// products (D24). The impact_* figures are counted with a SELECT.
func (h *DuplicateHandler) Handle(ctx context.Context, cmd DuplicateCommand) (*DuplicateResult, error) {
	if err := validateDuplicateCommand(cmd); err != nil {
		return nil, err
	}

	source, err := h.repo.GetByID(ctx, cmd.SourceSpinID)
	if err != nil {
		return nil, err
	}
	if source.IsDeleted() {
		return nil, mbspin.ErrAlreadyDeleted
	}
	// Only a root spin (mbs_parent_spin_id IS NULL) may be duplicated: this caps
	// lineage depth at one level and rejects re-duplicating an already-cloned
	// spin, regardless of what the new mbs_parent_spin_id would be. This is a
	// sibling check to AssertNoParentCycle (which guards the self-loop case
	// inside DuplicateSpin) — it inspects the SOURCE's own lineage instead, so it
	// must run before any write, not just before a cycle would form.
	if source.ParentSpinID() != nil {
		return nil, mbspin.ErrAlreadyDuplicated
	}
	if cmd.HeadID != nil && *cmd.HeadID != uuid.Nil && *cmd.HeadID != source.HeadID() {
		return nil, mbspin.ErrHeadNotFound
	}

	// Uniqueness is checked ONLY for a code the caller is actually supplying.
	// An absent or empty code is skipped: 177 legacy codes are shared by 466
	// rows and must keep saving (see ensureOrionItemCodeUnique).
	if err := ensureOrionItemCodeUnique(ctx, h.repo, cmd.OrionItemCode, source.OrionItemCode()); err != nil {
		return nil, err
	}

	csCode, err := h.resolveCrossSection(ctx, cmd.CrossSection)
	if err != nil {
		return nil, err
	}
	crossSection := optionalString(csCode)
	var ldrCalc *float64
	if cmd.RunLDRPct == nil {
		ldrCalc = scaledCloneLDR(source, cmd.Denier, cmd.Filament)
	}

	out, err := h.repo.DuplicateSpin(ctx, mbspin.DuplicateInput{
		SourceSpinID:     cmd.SourceSpinID,
		MgtName:          cmd.MgtName,
		Denier:           cmd.Denier,
		Filament:         cmd.Filament,
		FgProductID:      cmd.FgProductID,
		RunLDRPct:        cmd.RunLDRPct,
		LDRCalculatedPct: ldrCalc,
		CrossSection:     crossSection,
		RequireLiveHead:  cmd.RequireLiveHead,
		ActorUserID:      cmd.ActorUserID,
	})
	if err != nil {
		return nil, err
	}

	clone, err := h.repo.GetByID(ctx, out.NewSpinID)
	if err != nil {
		return nil, err
	}

	res := &DuplicateResult{Clone: clone, Output: out}
	// The clone may be the shade+FG match some products now resolve to (async, best-effort).
	relinkSpinShade(ctx, h.relinker, clone, cmd.ActorUserID)

	if h.recalc == nil {
		return res, nil
	}
	// Preview, not recalc: classify the SOURCE spin's direct children (the clone
	// has none yet) and count the products bound to the source. Read-only.
	preview, err := h.recalc.Preview(ctx, source)
	if err != nil {
		return nil, err
	}
	res.Recalc = preview
	return res, nil
}

// resolveCrossSection trims the override; "" means keep the source value.
// A non-empty code must be a live, active mst_mb_cross_section row.
func (h *DuplicateHandler) resolveCrossSection(ctx context.Context, in *string) (string, error) {
	if in == nil {
		return "", nil
	}
	code := strings.TrimSpace(*in)
	if code == "" {
		return "", nil
	}
	if h.crossSections == nil {
		return "", fmt.Errorf("%w: %q", mbspin.ErrInvalidCrossSection, code)
	}
	cs, err := h.crossSections.GetByCode(ctx, code)
	if errors.Is(err, mbcrosssection.ErrNotFound) {
		return "", fmt.Errorf("%w: %q", mbspin.ErrInvalidCrossSection, code)
	}
	if err != nil {
		return "", err
	}
	if !cs.IsActive() {
		return "", fmt.Errorf("%w: %q", mbspin.ErrInvalidCrossSection, code)
	}
	return code, nil
}

// scaledCloneLDR returns the source's calculated LDR scaled from the source
// denier/filament to the clone's (override or source), or nil when any operand
// is missing/non-positive — the repository then copies the source value.
func scaledCloneLDR(src *mbspin.Entity, denier *float64, filament *int) *float64 {
	calc, srcDen, srcFil := src.LDRCalculatedPct(), src.Denier(), src.Filament()
	if calc == nil || srcDen == nil || srcFil == nil {
		return nil
	}
	if denier == nil {
		denier = srcDen
	}
	if filament == nil {
		filament = srcFil
	}
	if *srcDen <= 0 || *denier <= 0 {
		return nil
	}
	v, err := mbdozing.ScaleLDR(mbdozing.ScaleInput{
		LDRRef: *calc, DenierRef: *srcDen, FilamentRef: float64(*srcFil),
		DenierTarget: *denier, FilamentTarget: float64(*filament),
	})
	if err != nil { // non-positive filament
		return nil
	}
	return &v
}

// ensureOrionItemCodeUnique is the SOLE enforcer of ORION item-code uniqueness:
// migration 000486's unique index was permanently abandoned.
//
// ⚠ It runs ONLY for a value that is genuinely NEW:
//   - candidate == nil  => the caller is not touching the code  => skip
//   - *candidate == ""  => clearing / absent code               => skip
//   - equal to current  => the code did not change              => skip
//
// Those three skips are load-bearing, not defensive noise. 177 legacy codes are
// shared by 466 rows; running the check on an unchanged code would make every
// one of those rows unsavable. Because the check only ever runs on a CHANGED
// code, the row being saved can never be its own match, so no self-exclusion is
// needed.
func ensureOrionItemCodeUnique(ctx context.Context, repo mbspin.Repository, candidate, current *string) error {
	if candidate == nil || *candidate == "" {
		return nil
	}
	if current != nil && *current == *candidate {
		return nil
	}
	exists, err := repo.ExistsByOrionItemCode(ctx, *candidate)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("%w: %q", mbspin.ErrDuplicateOrionItemCode, *candidate)
	}
	return nil
}

// validateDuplicateCommand checks the command fields that need no DB read.
func validateDuplicateCommand(cmd DuplicateCommand) error {
	if cmd.SourceSpinID == uuid.Nil {
		return mbspin.ErrNotFound
	}
	if cmd.ActorUserID == "" {
		return mbspin.ErrEmptyCreatedBy
	}
	if cmd.RunLDRPct != nil && *cmd.RunLDRPct <= 0 {
		return mbspin.ErrInvalidDuplicateLDR
	}
	return nil
}

// optionalString maps "" to nil (keep the source value).
func optionalString(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
