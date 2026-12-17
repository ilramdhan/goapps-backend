package mbsourceautofill

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductparameter"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbsource"
)

// relinkShadesTimeout bounds one detached shade-wide re-link (hooks after spin/recipe events).
const relinkShadesTimeout = 5 * time.Minute

// relinkBatchSize caps the targets per ResolveTargets call.
const relinkBatchSize = 500

// ShadeRelinkStore is the persistence port of the shade-wide re-link (MBSourceAutoFillStore).
type ShadeRelinkStore interface {
	// ListTargetsByShades returns unlocked, non-MB products whose normalized shade is in
	// shades (normalized) and whose MB_SP_CODE row has a spin pointer (D1, 2026-12-16
	// revision), with the pointed spin's liveness.
	ListTargetsByShades(ctx context.Context, shades []string) ([]Target, error)
	// LockShades serializes relinks per shade across replicas: it takes a transaction-level
	// advisory lock per shade (sorted, deadlock-free) and holds it until release is called.
	LockShades(ctx context.Context, shades []string) (release func(), err error)
	// HeadSpinShades returns the distinct normalized shades of the live spins of one head.
	HeadSpinShades(ctx context.Context, headID uuid.UUID) ([]string, error)
	// ApplyForceTagged is ApplyForce with an explicit cpp_filled_by; changed reports
	// whether any row was written (identical rows are skipped).
	ApplyForceTagged(ctx context.Context, ps ParamSet, plan Plan, filledBy, actor string) (changed bool, err error)
}

// SpinSyncTrigger queues a lookup sync for the products referencing one spin.
type SpinSyncTrigger interface {
	TriggerSpinSync(ctx context.Context, spinID uuid.UUID, actor string) error
}

// RelinkOutcome counts one RelinkShades run.
type RelinkOutcome struct {
	Considered int
	Relinked   int
	Unchanged  int
	None       int // no spin / Superba for the product: value kept as is
	NotNeeded  int // current link already fine (D1 rule): untouched
	Skipped    int // locked between listing and write
	Failed     int
}

// WithShadeRelink enables RelinkShades / the async hooks. sync may be nil (no lookup sync).
func (l *LinkService) WithShadeRelink(store ShadeRelinkStore, sync SpinSyncTrigger) *LinkService {
	l.shadeStore, l.spinSync = store, sync
	return l
}

// RelinkShades re-resolves (resolver chain: shade+FG spin, shade-only spin, Superba) the
// unlocked, non-MB products of the given shades that need it (needsRelink) and force-writes
// their MB source group (cpp_filled_by = mbsource.FilledByAutoRelink). NONE keeps the
// stored value; products whose link is fine are never touched. Per-product
// failures are logged and counted, never returned. A lookup sync is queued afterwards for
// each distinct spin a product was moved onto.
func (l *LinkService) RelinkShades(ctx context.Context, shades []string, actor string) (RelinkOutcome, error) {
	var out RelinkOutcome
	if l.shadeStore == nil || l.resolver == nil || l.svc == nil {
		return out, ErrLinkNotConfigured
	}
	norm := normalizeShades(shades)
	if len(norm) == 0 {
		return out, nil
	}
	release, err := l.shadeStore.LockShades(ctx, norm)
	if err != nil {
		return out, fmt.Errorf("lock relink shades: %w", err)
	}
	defer release()
	targets, err := l.shadeStore.ListTargetsByShades(ctx, norm)
	if err != nil {
		return out, fmt.Errorf("list relink targets: %w", err)
	}
	out.Considered = len(targets)
	if len(targets) == 0 {
		return out, nil
	}
	ps, err := l.svc.paramSet(ctx)
	if err != nil {
		return out, err
	}
	spins := map[uuid.UUID]bool{}
	for start := 0; start < len(targets); start += relinkBatchSize {
		batch := targets[start:min(start+relinkBatchSize, len(targets))]
		if err := l.relinkBatch(ctx, ps, batch, actor, &out, spins); err != nil {
			return out, err
		}
	}
	l.syncSpins(ctx, spins, actor)
	return out, nil
}

func (l *LinkService) relinkBatch(ctx context.Context, ps ParamSet, batch []Target, actor string, out *RelinkOutcome, spins map[uuid.UUID]bool) error {
	mt := make([]mbsource.Target, 0, len(batch))
	for _, t := range batch {
		mt = append(mt, mbsource.Target{ProductSysID: t.ProductSysID, Shade: t.Shade})
	}
	resolved, err := l.resolver.ResolveTargets(ctx, mt)
	if err != nil {
		return fmt.Errorf("resolve relink targets: %w", err)
	}
	for _, t := range batch {
		res, ok := resolved[t.ProductSysID]
		switch ClassifyRelink(t, res, ok) {
		case RelinkNone:
			out.None++
			continue
		case RelinkNotNeeded:
			out.NotNeeded++
			continue
		case RelinkDo:
		}
		changed, err := l.shadeStore.ApplyForceTagged(ctx, ps, Plan{ProductSysID: t.ProductSysID, Resolution: res},
			mbsource.FilledByAutoRelink, actor)
		switch {
		case errors.Is(err, costproductparameter.ErrProductLocked):
			out.Skipped++
		case err != nil:
			out.Failed++
			log.Warn().Err(err).Int64("product_sys_id", t.ProductSysID).Msg("mb auto-relink: apply failed")
		case changed:
			out.Relinked++
			if res.SpinID != nil {
				spins[*res.SpinID] = true
			}
		default:
			out.Unchanged++
		}
	}
	return nil
}

// RelinkAction is the planning verdict for one target (shared by RelinkShades and the
// mb-relink-shades CLI so both apply the exact same rule).
type RelinkAction string

// Relink verdicts.
const (
	RelinkNone      RelinkAction = "NONE"       // resolver found no spin / Superba: value kept
	RelinkNotNeeded RelinkAction = "NOT_NEEDED" // current link already fine (D1)
	RelinkDo        RelinkAction = "RELINK"
)

// ClassifyRelink maps a target and its resolution (ok=false: resolver returned none) to a verdict.
func ClassifyRelink(t Target, res mbsource.Resolution, ok bool) RelinkAction {
	switch {
	case !ok:
		return RelinkNone
	case !needsRelink(t, res):
		return RelinkNotNeeded
	}
	return RelinkDo
}

// needsRelink is decision D1 (2026-12-17 revision, 1 spin = 1 product): relink when the
// pointer spin is no longer live, when the same spin carries a non-canonical display text,
// or when a shade+FG match exists on another spin -- but never move a product off a live
// spin whose FG is that product. A pointer-less product links only to its OWN FG spin
// (never via the PTY/TTS route).
func needsRelink(t Target, res mbsource.Resolution) bool {
	fg := res.Source == mbsource.SourceMBSpinFg && res.SpinID != nil
	switch {
	case t.CurrentSpinID == nil:
		return fg && res.FgProductID != nil && *res.FgProductID == t.ProductSysID
	case !t.CurrentLive:
		return true
	case res.SpinID != nil && *res.SpinID == *t.CurrentSpinID:
		return t.CurrentText != res.SPCode // same spin: normalize the display text only
	case t.CurrentFgProductID != nil && *t.CurrentFgProductID == t.ProductSysID:
		return false
	}
	return fg
}

func (l *LinkService) syncSpins(ctx context.Context, spins map[uuid.UUID]bool, actor string) {
	if l.spinSync == nil {
		return
	}
	for id := range spins {
		if err := l.spinSync.TriggerSpinSync(ctx, id, actor); err != nil {
			log.Warn().Err(err).Str("mbs_id", id.String()).Msg("mb auto-relink: lookup sync not queued")
		}
	}
}

// RelinkShadesAsync runs RelinkShades after the caller's commit, detached from the request
// (own timeout). Best-effort: errors and panics are only logged. No-op when not configured.
func (l *LinkService) RelinkShadesAsync(ctx context.Context, shades []string, actor string) {
	if l == nil || l.shadeStore == nil || len(normalizeShades(shades)) == 0 {
		return
	}
	l.async(ctx, actor, func(context.Context) ([]string, error) { return shades, nil })
}

// RelinkHeadAsync is RelinkShadesAsync for the shades of every live spin of one MB head.
func (l *LinkService) RelinkHeadAsync(ctx context.Context, headID uuid.UUID, actor string) {
	if l == nil || l.shadeStore == nil || headID == uuid.Nil {
		return
	}
	l.async(ctx, actor, func(c context.Context) ([]string, error) { return l.shadeStore.HeadSpinShades(c, headID) })
}

func (l *LinkService) async(ctx context.Context, actor string, shadesOf func(context.Context) ([]string, error)) {
	bg := context.WithoutCancel(ctx)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Error().Interface("panic", r).Msg("mb auto-relink: recovered panic")
			}
		}()
		c, cancel := context.WithTimeout(bg, relinkShadesTimeout)
		defer cancel()
		shades, err := shadesOf(c)
		if err != nil {
			log.Warn().Err(err).Msg("mb auto-relink: shades not loaded (ignored)")
			return
		}
		o, err := l.RelinkShades(c, shades, actor)
		if err != nil {
			log.Warn().Err(err).Strs("shades", shades).Msg("mb auto-relink failed (ignored)")
			return
		}
		log.Info().Strs("shades", shades).Interface("outcome", o).Msg("mb auto-relink")
	}()
}

// normalizeShades returns the unique non-empty normalized shades.
func normalizeShades(shades []string) []string {
	seen := make(map[string]bool, len(shades))
	out := make([]string, 0, len(shades))
	for _, s := range shades {
		n := mbsource.NormalizeShade(s)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}
