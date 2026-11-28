package lookupsync

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

// nameSpinRepo: no UUID / ORION hit, the name returns the given spins.
type nameSpinRepo struct {
	mbspin.Repository
	spins []*mbspin.Entity
}

func (nameSpinRepo) GetByOrionItemCode(context.Context, string) (*mbspin.Entity, error) {
	return nil, mbspin.ErrNotFound
}

func (r nameSpinRepo) ListLiveByMBCosting(context.Context, string) ([]*mbspin.Entity, error) {
	return r.spins, nil
}

func nameSpin(t *testing.T, fg *int64, active bool) *mbspin.Entity {
	t.Helper()
	e := mbspin.Reconstruct(uuid.New(), nil, nil, uuid.New(), "S", nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, active, time.Time{}, "u", nil, nil, nil, nil)
	e.HydrateFg(fg, nil, nil, mbspin.FgSupersede{})
	return e
}

func TestResolveMBSpin_NameFallbackChain(t *testing.T) {
	fg7, fg8 := int64(7), int64(8)
	a := nameSpin(t, nil, true)
	fgA, fgB := nameSpin(t, &fg7, true), nameSpin(t, &fg8, true)
	inact, act := nameSpin(t, nil, false), nameSpin(t, nil, true)
	tests := []struct {
		name    string
		spins   []*mbspin.Entity
		product int64
		want    *mbspin.Entity
		wantErr error
	}{
		{"unique name", []*mbspin.Entity{a}, 0, a, nil},
		{"FG of product picks", []*mbspin.Entity{fgA, fgB}, 8, fgB, nil},
		{"single active picks", []*mbspin.Entity{inact, act}, 0, act, nil},
		{"two actives ambiguous", []*mbspin.Entity{fgA, fgB}, 0, nil, mbspin.ErrMBCostingAmbiguous},
		{"FG no match, two actives ambiguous", []*mbspin.Entity{fgA, fgB}, 9, nil, mbspin.ErrMBCostingAmbiguous},
		{"none not found", nil, 0, nil, mbspin.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &Resolver{mbSpinRepo: nameSpinRepo{spins: tt.spins}}
			ctx := context.Background()
			if tt.product != 0 {
				ctx = WithProductSysID(ctx, tt.product)
			}
			got, err := r.ResolveMBSpin(ctx, "NAME")
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want.ID(), got.ID())
		})
	}
}
