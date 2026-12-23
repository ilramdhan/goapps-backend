// Package mbspin provides application layer handlers for MB Spin operations.
package mbspin

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

// UpdateCommand represents the update MB Spin command.
type UpdateCommand struct {
	ID              uuid.UUID
	MgtName         *string
	MBCosting       *string
	Denier          *float64
	Filament        *int
	Dozing          *float64
	CC              *string
	CostRateMkt     *float64
	MBSStatus       *string
	MBSLdrPrsn      *float64
	MBSRunLdrPct    *float64
	MBSFinalProduct *string
	// LDRIsFixed / DozingIsFixed mark a value as human-entered actual (recalc rule #3).
	// nil leaves the stored marker untouched.
	LDRIsFixed    *bool
	DozingIsFixed *bool
	IsActive      *bool
	// LDRAdjustmentPct sets the manual LDR adjustment. nil leaves it unchanged.
	// Rejected by the domain (ErrLDRLockedActual) if the spin is locked as Actual.
	LDRAdjustmentPct *float64
	// LDRLockActual is a lock/unlock instruction: true locks as Actual, false
	// unlocks, nil is a no-op. Applied BEFORE LDRAdjustmentPct in the same call,
	// so a single request may unlock and then set a new adjustment together.
	LDRLockActual *bool
	// OrionItemCode is a NEW ERP item code for this spin.
	//
	// ⚠ Today it is always nil: UpdateMBSpinRequest carries no such field, so the
	// delivery layer never sets it. It is wired anyway so the uniqueness gate
	// exists on this path from the start rather than being retrofitted the day
	// the proto field appears.
	OrionItemCode *string
	// VSNumber sets the VS reference number. nil leaves it unchanged.
	VSNumber *string
	// FgProductID is the manual FG (POY) link edit (mb-spin-fg-poy-link P8):
	// nil = leave unchanged, 0 = clear the link, >0 = link to this POY (source MANUAL).
	FgProductID *int64
	UpdatedBy   string
}

// UpdateHandler handles the UpdateMBSpin command.
type UpdateHandler struct {
	repo   mbspin.Repository
	recalc *RecalcService
	fgRepo mbspin.ManualFgRepository
	// relinker re-links the spin's shade after an is_active / FG change; nil disables it.
	relinker ShadeRelinker
	// lookupSync refreshes the product copies of this spin's fill values; nil disables it.
	lookupSync LookupSyncTrigger
}

// WithLookupSyncTrigger queues, after a save that changed a fill-source value (e.g. run LDR,
// adjustment, cc, rate) of the spin or of recalculated children, a lookup sync so products
// holding copies (MB_SP_DOZING, ...) follow. nil disables it.
func (h *UpdateHandler) WithLookupSyncTrigger(t LookupSyncTrigger) *UpdateHandler {
	h.lookupSync = t
	return h
}

// WithAutoRelink enables the post-save shade re-link on is_active / FG changes. nil disables it.
func (h *UpdateHandler) WithAutoRelink(r ShadeRelinker) *UpdateHandler {
	h.relinker = r
	return h
}

// WithManualFg enables the manual FG edit (UpdateCommand.FgProductID). Without it a
// non-nil FgProductID is rejected. Returns the handler for chaining.
func (h *UpdateHandler) WithManualFg(r mbspin.ManualFgRepository) *UpdateHandler {
	h.fgRepo = r
	return h
}

// prepareManualFg is a no-op (false, nil) when the command carries no FG edit.
func (h *UpdateHandler) prepareManualFg(entity *mbspin.Entity, cmd UpdateCommand) (bool, error) {
	// A superseded spin is only restored through Un-supersede (P8-R backend BE-2).
	if cmd.IsActive != nil && *cmd.IsActive && entity.IsSuperseded() {
		return false, mbspin.ErrSpinSuperseded
	}
	if cmd.FgProductID == nil {
		return false, nil
	}
	return h.checkManualFg(entity, cmd)
}

// checkManualFg validates the cheap preconditions on the freshly loaded entity (no write)
// and reports whether the repository write is needed. A value equal to the current link is a no-op.
func (h *UpdateHandler) checkManualFg(entity *mbspin.Entity, cmd UpdateCommand) (needWrite bool, err error) {
	if h.fgRepo == nil {
		return false, errors.New("manual fg edit is not available")
	}
	want := *cmd.FgProductID
	if want < 0 {
		return false, mbspin.ErrFgNotPoy
	}
	if entity.IsSuperseded() || !entity.IsActive() {
		return false, mbspin.ErrFgSpinNotLive
	}
	cur := entity.FgProductID()
	if (want == 0 && cur == nil) || (cur != nil && *cur == want) {
		return false, nil
	}
	return true, nil
}

// NewUpdateHandler creates a new UpdateHandler with no child-recalc wiring.
// Updates behave exactly as before: the parent is saved, children are untouched.
func NewUpdateHandler(repo mbspin.Repository) *UpdateHandler {
	return &UpdateHandler{repo: repo}
}

// NewUpdateHandlerWithRecalc creates an UpdateHandler that cascades a dozing
// change to the parent's DIRECT children (A6/A7, one level only — R13).
func NewUpdateHandlerWithRecalc(repo mbspin.Repository, recalc *RecalcService) *UpdateHandler {
	return &UpdateHandler{repo: repo, recalc: recalc}
}

// UpdateResult is the outcome of an update that may have cascaded.
type UpdateResult struct {
	// Entity is the saved parent spin.
	Entity *mbspin.Entity
	// Recalc is the child-recalc outcome, nil when no recalc ran — either
	// because no recalc-triggering field changed, or because this handler was
	// built without recalc wiring.
	Recalc *RecalcResult
}

// Handle executes the update MB Spin command and returns the saved entity.
// Kept for callers that do not care about the cascade.
func (h *UpdateHandler) Handle(ctx context.Context, cmd UpdateCommand) (*mbspin.Entity, error) {
	res, err := h.HandleWithRecalc(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return res.Entity, nil
}

// HandleWithRecalc executes the update and, when a recalc-triggering field
// actually CHANGED, cascades the new dozing to the parent's direct children.
//
// ⛔ The trigger is narrow ON PURPOSE: only mbs_denier, mbs_filament and
// mbs_dozing arm it, and only when the incoming value DIFFERS from the stored
// one. Renaming a spin, flipping is_active, editing cc / cost_rate_mkt /
// status / final_product — none of those recalculate anything.
//
// ⛔ ONE LEVEL (R13): the cascade calls RecalcService.Apply exactly once, for
// this parent. It never walks into grandchildren.
//
// ⛔ ZERO yarn products (D24): the cascade stops at the child spin.
func (h *UpdateHandler) HandleWithRecalc(ctx context.Context, cmd UpdateCommand) (*UpdateResult, error) {
	entity, err := h.repo.GetByID(ctx, cmd.ID)
	if err != nil {
		return nil, err
	}

	if err := ensureOrionItemCodeUnique(ctx, h.repo, cmd.OrionItemCode, entity.OrionItemCode()); err != nil {
		return nil, err
	}

	// Manual FG edit: cheap pre-check here (before any mutation); the locked write runs
	// just before the main save. It never triggers a recalc.
	fgWrite, err := h.prepareManualFg(entity, cmd)
	if err != nil {
		return nil, err
	}

	// Snapshot BEFORE the mutation: the decision "did a recalc-triggering field
	// change" cannot be made after entity.Update has overwritten the values.
	triggers := recalcTriggered(entity, cmd)
	oldDozing := copyFloat(entity.Dozing())
	relink := relinkNeeded(entity, cmd, fgWrite)
	oldFill := fillSnapshot(entity)
	oldLDR := entity.LDRState()

	if err := entity.Update(mbspin.UpdateInput{
		MgtName:         cmd.MgtName,
		MBCosting:       cmd.MBCosting,
		Denier:          cmd.Denier,
		Filament:        cmd.Filament,
		Dozing:          cmd.Dozing,
		CC:              cmd.CC,
		CostRateMkt:     cmd.CostRateMkt,
		MBSStatus:       cmd.MBSStatus,
		MBSLdrPrsn:      cmd.MBSLdrPrsn,
		MBSRunLdrPct:    cmd.MBSRunLdrPct,
		MBSFinalProduct: cmd.MBSFinalProduct,
		LDRIsFixed:      cmd.LDRIsFixed,
		DozingIsFixed:   cmd.DozingIsFixed,
		IsActive:        cmd.IsActive,
		VSNumber:        cmd.VSNumber,
	}, cmd.UpdatedBy); err != nil {
		return nil, err
	}

	// Lock/unlock is applied BEFORE the adjustment value on purpose: a single
	// request may carry both an unlock instruction and a new adjustment, and
	// unlocking first is what makes SetLDRAdjustment accept the new value in
	// the same call instead of rejecting it with ErrLDRLockedActual.
	if cmd.LDRLockActual != nil {
		if *cmd.LDRLockActual {
			entity.LockLDRActual()
		} else {
			entity.UnlockLDRActual()
		}
	}
	// After lock/unlock so the lock state of THIS request decides; before the save so
	// the child cascade and the fill comparison see the new LDR.
	entity.RescaleLDR(oldLDR, cmd.MBSRunLdrPct)
	if cmd.LDRAdjustmentPct != nil {
		if err := entity.SetLDRAdjustment(cmd.LDRAdjustmentPct); err != nil {
			return nil, err
		}
	}

	entity, err = h.saveWithManualFg(ctx, entity, cmd, fgWrite)
	if err != nil {
		return nil, err
	}

	if relink {
		relinkSpinShade(ctx, h.relinker, entity, cmd.UpdatedBy)
	}

	fillChanged := !maps.Equal(oldFill, fillSnapshot(entity))
	res, err := h.cascade(ctx, entity, triggers, oldDozing, cmd.UpdatedBy)
	h.triggerLookupSync(ctx, syncTargets(entity, fillChanged, res), cmd.UpdatedBy) // parent save is committed
	return res, err
}

// cascade runs the child recalc when armed; res is nil only on error.
func (h *UpdateHandler) cascade(ctx context.Context, entity *mbspin.Entity, triggers bool, oldDozing *float64, actor string) (*UpdateResult, error) {
	res := &UpdateResult{Entity: entity}
	if !triggers || h.recalc == nil {
		return res, nil
	}
	recalcRes, err := h.recalc.Apply(ctx, ApplyInput{Parent: entity, OldDozing: oldDozing, Actor: actor})
	if err != nil {
		return nil, err
	}
	res.Recalc = recalcRes
	return res, nil
}

// syncTargets: the parent when a fill value changed, plus children the cascade rewrote.
func syncTargets(parent *mbspin.Entity, fillChanged bool, res *UpdateResult) []uuid.UUID {
	ids := make([]uuid.UUID, 0, 1)
	if fillChanged {
		ids = append(ids, parent.ID())
	}
	if res == nil || res.Recalc == nil {
		return ids
	}
	for _, u := range res.Recalc.Recalculated {
		ids = append(ids, u.SpinID)
	}
	for _, u := range res.Recalc.LDRRecalculated {
		ids = append(ids, u.SpinID)
	}
	return ids
}

const updateSyncTimeout = 2 * time.Minute

// fillSnapshot renders every value the lookup sync copies from a spin into products
// (mbspin.NumericFillReaders / TextFillReaders), so a before/after compare detects stale copies.
func fillSnapshot(e *mbspin.Entity) map[string]string {
	out := make(map[string]string, len(mbspin.NumericFillReaders)+len(mbspin.TextFillReaders))
	for col, rd := range mbspin.NumericFillReaders {
		if v, ok := rd(e); ok {
			out[col] = fmt.Sprint(v)
		}
	}
	for col, rd := range mbspin.TextFillReaders {
		if v, ok := rd(e); ok {
			out[col] = v
		}
	}
	return out
}

// triggerLookupSync queues, after commit and detached (best-effort, deduped), a lookup sync
// per spin. Failures are only logged. A sync of an unchanged spin is a no-op (idempotent).
func (h *UpdateHandler) triggerLookupSync(ctx context.Context, spinIDs []uuid.UUID, actor string) {
	if h.lookupSync == nil || len(spinIDs) == 0 {
		return
	}
	trigger := h.lookupSync
	bg := context.WithoutCancel(ctx)
	go func() {
		bgCtx, cancel := context.WithTimeout(bg, updateSyncTimeout)
		defer cancel()
		seen := make(map[uuid.UUID]bool, len(spinIDs))
		for _, id := range spinIDs {
			if seen[id] {
				continue
			}
			seen[id] = true
			if err := trigger.TriggerSpinSync(bgCtx, id, actor); err != nil {
				log.Warn().Err(err).Str("mbs_id", id.String()).Msg("MB spin update: lookup sync not queued")
			}
		}
	}()
}

// relinkNeeded: an is_active flip or an FG write changes what the spin's shade resolves to.
func relinkNeeded(current *mbspin.Entity, cmd UpdateCommand, fgWrite bool) bool {
	return fgWrite || (cmd.IsActive != nil && *cmd.IsActive != current.IsActive())
}

// recalcTriggered reports whether this command CHANGES one of the three fields
// that feed formula C-1 on the children: mbs_denier, mbs_filament, mbs_dozing.
//
// A nil field means "leave unchanged" and never triggers. An identical value
// never triggers either — resubmitting an unchanged form must not rewrite the
// children's dozing or burn an audit row.
func recalcTriggered(current *mbspin.Entity, cmd UpdateCommand) bool {
	if cmd.Denier != nil && !sameFloat(current.Denier(), cmd.Denier) {
		return true
	}
	if cmd.Filament != nil && !sameInt(current.Filament(), cmd.Filament) {
		return true
	}
	if cmd.Dozing != nil && !sameFloat(current.Dozing(), cmd.Dozing) {
		return true
	}
	return false
}

// sameFloat compares two optional floats; a nil stored value differs from any
// supplied value (filling in a blank IS a change).
func sameFloat(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// copyFloat detaches an optional float from the entity so the "old" value
// survives the in-place mutation that follows.
func copyFloat(v *float64) *float64 {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

// saveWithManualFg applies the locked manual FG write (when needed), saves the entity and
// reloads it so the result carries the new FG columns and joined read model.
func (h *UpdateHandler) saveWithManualFg(ctx context.Context, entity *mbspin.Entity, cmd UpdateCommand, fgWrite bool) (*mbspin.Entity, error) {
	if fgWrite {
		if err := h.fgRepo.UpdateWithManualFg(ctx, entity, *cmd.FgProductID, cmd.UpdatedBy); err != nil {
			return nil, err
		}
	} else if err := h.repo.Update(ctx, entity); err != nil {
		return nil, err
	}
	if fgWrite {
		if fresh, err := h.repo.GetByID(ctx, cmd.ID); err == nil {
			return fresh, nil
		}
	}
	return entity, nil
}
