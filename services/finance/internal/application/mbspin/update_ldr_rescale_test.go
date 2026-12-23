package mbspin_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbspin"
	mbspindomain "github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

// Unlock and filament change in one request: the parent is rescaled and the child
// cascade starts from that NEW calculated LDR.
func TestUpdateHandler_RescalesLDRBeforeCascade(t *testing.T) {
	parentID, headID := uuid.New(), uuid.New()
	parent := newSpin(t, parentID, headID, "parent", ptrF(267), ptrI(6), nil, rnd())
	parent.HydrateShadeAndLDR(mbspindomain.ShadeAndLDR{LDRCalculatedPct: ptrF(2), LDRType: mbspindomain.LDRTypeActual, LDRIsActual: true})
	child := newSpin(t, uuid.New(), headID, "child", ptrF(270), ptrI(36), ptrF(0.5), rnd())
	h, _, rr := newUpdateFixture(t, parent, []*mbspindomain.Entity{child})

	unlock := false
	res, err := h.HandleWithRecalc(context.Background(), mbspin.UpdateCommand{
		ID: parentID, Denier: ptrF(270), Filament: ptrI(36), LDRLockActual: &unlock, UpdatedBy: "u",
	})
	require.NoError(t, err)
	assert.Equal(t, 4.8717, *res.Entity.LDRCalculatedPct())
	require.Len(t, rr.applied, 1)
	require.Len(t, rr.applied[0].LDRUpdates, 1)
	assert.InDelta(t, 4.8717, rr.applied[0].LDRUpdates[0].NewLDRCalculatedPct, 1e-9, "same d/f as parent")
}
