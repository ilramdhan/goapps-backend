package postgres_test

// Shade-wide auto-relink (mb-spin-auto-relink T2): runs inside FgGoldenSuite (shared fixtures).

import (
	"github.com/google/uuid"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbsourceautofill"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbsource"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

// TestRelinkShades_OnlyWhenNeeded covers D1 (2026-12-16): manual pick on a LIVE spin untouched;
// pointer to an inactive spin relinked; shade-only live pointer + FG spin -> FG; empty, text-only,
// locked and NONE untouched; idempotent; deactivated FG spin -> shade fallback.
func (s *FgGoldenSuite) TestRelinkShades_OnlyWhenNeeded() {
	f := s.fgFixture()
	p := fgGoldenPrefix
	none := s.product("NONE", "DTY", p+"nm", false)
	deadSpin := s.spin(fgSpinOpt{shade: p + "S1", status: "Spinning", orion: "DEAD", active: false})
	put := func(pid int64, spin *uuid.UUID) {
		_, err := s.db.ExecContext(s.ctx, `INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_text,
			cpp_value_mb_spin_id, cpp_filled_by, cpp_created_by) VALUES ($1, $2, 'MANUAL-PICK', $3, 'user', 'user')`,
			pid, s.paramID(mbsource.ParamSPCode), spin)
		s.Require().NoError(err)
	}
	put(f.manual, &f.legacy) // live shade-only pointer, FG spin exists -> relinked
	put(f.dty, &deadSpin)    // inactive pointer -> relinked
	put(f.poy, &f.fgPoy)     // already the FG spin, non-canonical text -> text rewritten
	put(f.melBoth, nil)      // text only, no pointer -> untouched
	put(f.lock, &deadSpin)   // locked -> untouched
	put(none, &deadSpin)     // NONE -> kept
	store := postgres.NewMBSourceAutoFillStore(s.db)
	ls := s.linkService().WithShadeRelink(store, nil)

	out, err := ls.RelinkShades(s.ctx, []string{" " + p + "s1 ", p + "NM"}, "relinker")
	s.Require().NoError(err)
	// S1 with pointer: MANUAL, DTY, POY (already FG, text rewritten to canonical); MELB has no pointer
	// and owns no FG spin, LOCK locked; NM: NONE.
	s.Require().Equal(mbsourceautofill.RelinkOutcome{Considered: 4, Relinked: 3, None: 1}, out)
	for _, pid := range []int64{f.manual, f.dty, f.poy} {
		txt, sid, by := s.mbCode(pid)
		s.Require().Equal(p+"FG-POY", txt, "product %d", pid)
		s.Require().Equal(f.fgPoy, sid.UUID)
		s.Require().Equal(mbsource.FilledByAutoRelink, by)
	}
	for _, pid := range []int64{f.melBoth, f.lock, none} {
		txt, _, by := s.mbCode(pid)
		s.Require().Equal("MANUAL-PICK", txt, "product %d untouched", pid)
		s.Require().Equal("user", by)
	}

	again, err := ls.RelinkShades(s.ctx, []string{p + "S1"}, "relinker")
	s.Require().NoError(err)
	s.Require().Zero(again.Relinked, "idempotent")

	shades, err := store.HeadSpinShades(s.ctx, s.headID)
	s.Require().NoError(err)
	s.Require().Contains(shades, mbsource.NormalizeShade(p+"S1"))
}
