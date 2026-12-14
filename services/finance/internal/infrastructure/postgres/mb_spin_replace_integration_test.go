package postgres_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

// Gated by INTEGRATION_TEST=true (newMBASFixture). Fixture codes use the ITEST-MBSPINREPL- prefix.
func TestMBSpinReplace(t *testing.T) {
	f := newMBASFixture(t, "mb_spin_replace")
	db := postgres.NewDBFromSQL(f.raw)
	repo := postgres.NewMBSpinReplaceRepository(db)
	unsup := postgres.NewMBUnsupersedeRepository(db)
	const p = "ITEST-MBSPINREPL-"

	// A (old, FG F1) and A1 (new, FG F2): same shade, different heads.
	// (cpm_product_code is varchar(20): codes are prefix + 1-2 chars.)
	newHead, a1 := f.target(p+"2", "SR1")
	oldHead := f.head(true, "SR1")
	f1 := f.poy(p+"1", "SR1")
	a := f.spin(oldHead, "SR1", 5, true, &f1)
	f.setOrion(a, "ORI-SR-A")
	f.setOrion(a1, "ORI-SR-A1")
	prod := f.refRow("SPR3", "ORI-SR-A", &a) // product whose MB_SP_CODE points at A
	lockedProd := f.refRow("SPR4", "ORI-SR-A", &a)
	f.exec(`UPDATE cost_product_master SET cpm_is_locked = TRUE WHERE cpm_product_sys_id = $1`, lockedProd)

	t.Run("guards", func(t *testing.T) {
		_, err := repo.ReplaceSpin(f.ctx, a, a, "u")
		require.ErrorIs(t, err, mbspin.ErrReplaceSameSpin)
		_, err = repo.PreviewReplaceSpin(f.ctx, a, a)
		require.ErrorIs(t, err, mbspin.ErrReplaceSameSpin)

		sibFG := f.poy(p+"5", "SR1")
		sib := f.spin(oldHead, "SR1", 5, true, &sibFG) // same head as A, ready
		_, err = repo.ReplaceSpin(f.ctx, a, sib, "u")
		require.ErrorIs(t, err, mbspin.ErrReplaceSameHead)

		_, zz := f.target(p+"6", "ZZ9")
		_, err = repo.ReplaceSpin(f.ctx, a, zz, "u")
		require.ErrorIs(t, err, mbspin.ErrReplaceShadeMismatch)

		nh := f.head(true, "SR1")
		dead := f.spin(nh, "SR1", 6, false, nil)
		_, err = repo.ReplaceSpin(f.ctx, a, dead, "u")
		require.ErrorIs(t, err, mbspin.ErrReplaceNewNotReady, "new spin not live")
		_, err = repo.PreviewReplaceSpin(f.ctx, a, dead)
		require.ErrorIs(t, err, mbspin.ErrReplaceNewNotReady)
		_, err = repo.ReplaceSpin(f.ctx, dead, a1, "u")
		require.ErrorIs(t, err, mbspin.ErrReplaceOldNotLive)
		require.NotErrorIs(t, err, mbspin.ErrReplaceConflict, "inactive, not superseded = 400")
		_, err = repo.ReplaceSpin(f.ctx, a, uuid.New(), "u")
		require.ErrorIs(t, err, mbspin.ErrNotFound, "missing replacement spin = 404")
		_, err = repo.PreviewReplaceSpin(f.ctx, a, uuid.New())
		require.ErrorIs(t, err, mbspin.ErrNotFound)
		_, err = repo.ReplaceSpin(f.ctx, uuid.New(), a1, "u")
		require.ErrorIs(t, err, mbspin.ErrNotFound)

		require.True(t, f.spinSup(a).active, "guards changed nothing")
	})

	t.Run("preview is read-only and counts match", func(t *testing.T) {
		pv, err := repo.PreviewReplaceSpin(f.ctx, a, a1)
		require.NoError(t, err)
		require.Equal(t, 1, pv.TotalParamRows, "locked product excluded")
		require.Len(t, pv.AffectedProducts, 2)
		locked := 0
		for _, ap := range pv.AffectedProducts {
			if ap.Locked {
				locked++
				require.Equal(t, lockedProd, ap.ProductSysID)
			}
		}
		require.Equal(t, 1, locked)
		require.NotEmpty(t, pv.Warnings)
		require.Equal(t, newHead, pv.NewSpin.HeadID)
		require.Equal(t, oldHead, pv.OldSpin.HeadID)
		require.False(t, pv.WillDeactivateHead, "sibling spin from the guard test keeps the head live")
		require.True(t, f.spinSup(a).active)
		require.Equal(t, a.String(), f.pointerOf(prod))
	})

	t.Run("replace repoints, deactivates, then un-supersede reverses", func(t *testing.T) {
		// Make the old head unused apart from A so it is deactivated.
		f.exec(`UPDATE mst_mb_spin SET mbs_is_active = FALSE WHERE mbs_mbh_id = $1 AND mbs_id <> $2`, oldHead, a)
		pv, err := repo.PreviewReplaceSpin(f.ctx, a, a1)
		require.NoError(t, err)
		require.True(t, pv.WillDeactivateHead)

		out, err := repo.ReplaceSpin(f.ctx, a, a1, "tester")
		require.NoError(t, err)
		// RepointedRows also counts fill-group child rows; the preview counts MB_SP_CODE rows (same as recipe supersede).
		require.GreaterOrEqual(t, out.RepointedRows, pv.TotalParamRows)
		require.Contains(t, out.AffectedProductIDs, prod)
		require.Equal(t, []uuid.UUID{oldHead}, out.DeactivatedHeadIDs)
		require.NotEmpty(t, out.Warnings, "locked product skipped")

		require.Equal(t, a1.String(), f.pointerOf(prod))
		require.Equal(t, a.String(), f.pointerOf(lockedProd), "locked product untouched")
		as := f.spinSup(a)
		require.False(t, as.active)
		require.Equal(t, a1.String(), as.supersededBy.String)
		require.False(t, f.headSup(oldHead).active)
		require.Equal(t, 1, f.count(`SELECT COUNT(*) FROM mst_mb_workflow_log
			WHERE mbwl_mbh_id = $1 AND mbwl_to_state = 'SUPERSEDE' AND mbwl_meta->>'role' = 'OLD'`, oldHead))

		_, err = repo.ReplaceSpin(f.ctx, a, a1, "tester")
		require.ErrorIs(t, err, mbspin.ErrReplaceOldNotLive, "second replace is rejected")
		require.ErrorIs(t, err, mbspin.ErrReplaceConflict, "superseded meanwhile = conflict (409)")

		_, err = unsup.Unsupersede(f.ctx, oldHead, a, "tester")
		require.NoError(t, err)
		require.True(t, f.spinSup(a).active)
		require.Equal(t, a.String(), f.pointerOf(prod), "param restored")
		require.True(t, f.headSup(oldHead).active)
		// Replace batch: the pre-existing A1 keeps serving its own FG (not swapped out).
		a1s := f.spinSup(a1)
		require.True(t, a1s.active, "A1 stays live after undoing a replace")
		require.False(t, a1s.supersededBy.Valid, "A1 is not linked to A")
		require.Equal(t, 1, f.count(`SELECT COUNT(*) FROM mst_mb_workflow_log
			WHERE mbwl_mbh_id = $1 AND mbwl_to_state = 'SUPERSEDE' AND mbwl_meta->>'source' = 'REPLACE'`, oldHead))
	})

	t.Run("undo of a replace still rejects a (shade, FG) conflict with the kept spin", func(t *testing.T) {
		_, b1 := f.target(p+"7", "SR2")
		bHead := f.head(true, "SR2")
		g1 := f.poy(p+"8", "SR2")
		b := f.spin(bHead, "SR2", 5, true, &g1)
		_, err := repo.ReplaceSpin(f.ctx, b, b1, "tester")
		require.NoError(t, err)
		// B1 now takes B's (shade, FG): restoring B would create two live spins with it.
		f.exec(`UPDATE mst_mb_spin SET mbs_fg_product_id = $2 WHERE mbs_id = $1`, b1, g1)
		_, err = unsup.Unsupersede(f.ctx, bHead, b, "tester")
		require.ErrorIs(t, err, mbspin.ErrUnsupersedeConflict)
		require.False(t, f.spinSup(b).active, "nothing changed")
		require.True(t, f.spinSup(b1).active)
	})
}

// target is newTarget with an explicit FG code (newTarget prefixes "FG-", too long for the prefix).
func (f *mbasFixture) target(fgCode, shade string) (head, spin uuid.UUID) {
	fg := f.poy(fgCode, shade)
	head = f.head(true, shade)
	return head, f.spin(head, shade, 6, true, &fg)
}
