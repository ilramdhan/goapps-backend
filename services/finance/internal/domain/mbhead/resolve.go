package mbhead

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Cand is the minimal view of a live row (head or spin) that Pick needs.
type Cand struct {
	FGProductID *int64
	ShadeCode   string
	ShadeName   string
	Active      bool
}

// PickCtx is what the caller knows about the wanted row. Zero values are skipped.
type PickCtx struct {
	FGProductID *int64 // product sys id being filled (step 3)
	ShadeCode   string // step 4 (needs ShadeCode or ShadeName)
	ShadeName   string
}

func sameFold(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }

// Pick implements steps 3-6 of the resolution chain over rows already filtered by NAME.
// Each step wins only when it leaves exactly one row; it returns the chosen index,
// ErrNotFound for no rows, or ErrMBCostingAmbiguous. It never guesses ("oldest" is gone).
// Reusable for spins: fill Cand from the mbs_* columns.
func Pick(cands []Cand, pc PickCtx) (int, error) {
	switch len(cands) {
	case 0:
		return -1, ErrNotFound
	case 1:
		return 0, nil
	}
	only := func(keep func(Cand) bool) (int, bool) {
		idx, n := -1, 0
		for i, c := range cands {
			if keep(c) {
				idx, n = i, n+1
			}
		}
		return idx, n == 1
	}
	if pc.FGProductID != nil {
		if i, ok := only(func(c Cand) bool { return c.FGProductID != nil && *c.FGProductID == *pc.FGProductID }); ok {
			return i, nil
		}
	}
	if pc.ShadeCode != "" || pc.ShadeName != "" {
		if i, ok := only(func(c Cand) bool { return sameFold(c.ShadeCode, pc.ShadeCode) && sameFold(c.ShadeName, pc.ShadeName) }); ok {
			return i, nil
		}
	}
	if i, ok := only(func(c Cand) bool { return c.Active }); ok {
		return i, nil
	}
	return -1, fmt.Errorf("%w: %d live heads share the name", ErrMBCostingAmbiguous, len(cands))
}

// ResolveHead resolves a stored/selected key to one live head: UUID (mbh_id), then
// oracle sys id, then name via Pick (steps 1-6). A key that is a UUID or sys id but
// matches nothing falls through to the name step.
func ResolveHead(ctx context.Context, repo Repository, key string, pc PickCtx) (*Entity, error) {
	if id, err := uuid.Parse(key); err == nil {
		e, gErr := repo.GetByID(ctx, id)
		if gErr == nil {
			return e, nil
		}
		if gErr != ErrNotFound { //nolint:errorlint // repo returns the sentinel unwrapped
			return nil, gErr
		}
	}
	if e, err := repo.GetByOracleSysID(ctx, key); err == nil {
		return e, nil
	} else if err != ErrNotFound { //nolint:errorlint // sentinel
		return nil, err
	}
	heads, err := repo.ListLiveByMBCosting(ctx, key)
	if err != nil {
		return nil, err
	}
	cands := make([]Cand, len(heads))
	for i, h := range heads {
		cands[i] = Cand{FGProductID: h.FgProductID(), ShadeCode: h.ShadeCode(), ShadeName: h.ShadeName(), Active: h.IsActive()}
	}
	i, err := Pick(cands, pc)
	if err != nil {
		if err == ErrNotFound { //nolint:errorlint // sentinel
			return nil, err
		}
		return nil, fmt.Errorf("%w: %q", err, key)
	}
	return heads[i], nil
}
