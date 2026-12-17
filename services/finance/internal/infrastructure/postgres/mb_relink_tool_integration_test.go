package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbsourceautofill"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbsource"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

// Bulk relink tool helpers (cmd/mb-relink-shades): shade listing, detailed force write, revert.
// Runs on a throwaway testcontainers PostgreSQL; gated by INTEGRATION_TEST=true.
func TestMBRelinkTool(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	raw := srv.CreateDatabase(t, "mb_relink_tool", "")
	m, err := pgcontainer.NewMigrator(ctx, raw, "../../../migrations/postgres")
	require.NoError(t, err)
	require.NoError(t, m.Up(ctx))
	exec := func(q string, args ...any) {
		t.Helper()
		_, e := raw.ExecContext(ctx, q, args...)
		require.NoError(t, e)
	}
	var fgType int64
	require.NoError(t, raw.QueryRowContext(ctx, `SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code='FG'`).Scan(&fgType))
	var spParam uuid.UUID
	require.NoError(t, raw.QueryRowContext(ctx, `SELECT id FROM mst_parameter WHERE param_code='MB_SP_CODE' AND deleted_at IS NULL LIMIT 1`).Scan(&spParam))
	var pid int64
	require.NoError(t, raw.QueryRowContext(ctx, `
		INSERT INTO cost_product_master (cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_shade_code, cpm_is_active, cpm_created_by, cpm_updated_by)
		VALUES ('ITEST-RL', $1, 'p', ' rl-1 ', TRUE, 'itest', 'itest') RETURNING cpm_product_sys_id`, fgType).Scan(&pid))
	head, oldSpin, newSpin := uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO mst_mb_head (mbh_id, mbh_oracle_sys_id, mbh_mb_costing, mbh_is_active, mbh_current_version, mbh_entry_status, created_by)
		VALUES ($1, 'RL1', 'H', TRUE, 1, 'VALIDATED', 'itest')`, head)
	for _, id := range []uuid.UUID{oldSpin, newSpin} {
		exec(`INSERT INTO mst_mb_spin (mbs_id, mbs_mbh_id, mbs_mgt_name, mbs_mb_costing, mbs_is_active, created_at, created_by)
			VALUES ($1, $2, 'S', 'S', TRUE, NOW(), 'itest')`, id, head)
	}
	exec(`INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_text, cpp_value_mb_spin_id, cpp_filled_by, cpp_created_by)
		VALUES ($1, $2, 'OLD-ORION', $3, 'manual', 'itest')`, pid, spParam, oldSpin)

	st := postgres.NewMBSourceAutoFillStore(postgres.NewDBFromSQL(raw))
	shades, err := st.AllRelinkShades(ctx)
	require.NoError(t, err)
	require.Contains(t, shades, "RL-1")
	info, err := st.RelinkProductInfo(ctx, []int64{pid})
	require.NoError(t, err)
	require.Equal(t, "OLD-ORION", info[pid].OrionTxt)

	// pointer-less eligibility: owns a live FG spin of its shade -> listed (nil pointer, text "");
	// same shade, no FG spin (PTY-like) -> not listed.
	var own, pty int64
	for code, dst := range map[string]*int64{"ITEST-OWN": &own, "ITEST-PTY": &pty} {
		require.NoError(t, raw.QueryRowContext(ctx, `
			INSERT INTO cost_product_master (cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_shade_code, cpm_is_active, cpm_created_by, cpm_updated_by)
			VALUES ($1, $2, 'p', 'RL-2', TRUE, 'itest', 'itest') RETURNING cpm_product_sys_id`, code, fgType).Scan(dst))
	}
	exec(`INSERT INTO mst_mb_spin (mbs_id, mbs_mbh_id, mbs_mgt_name, mbs_mb_costing, mbs_is_active, mbs_shade_code, mbs_fg_product_id, created_at, created_by)
		VALUES ($1, $2, 'S2', 'S2', TRUE, 'RL-2', $3, NOW(), 'itest')`, uuid.New(), head, own)
	tg, err := st.ListTargetsByShades(ctx, []string{"RL-2"})
	require.NoError(t, err)
	require.Len(t, tg, 1)
	require.Equal(t, own, tg[0].ProductSysID)
	require.Nil(t, tg[0].CurrentSpinID)
	require.Equal(t, "", tg[0].CurrentText)
	shades, err = st.AllRelinkShades(ctx)
	require.NoError(t, err)
	require.Contains(t, shades, "RL-2")
	require.NotEqual(t, pty, tg[0].ProductSysID) // PTY without its own FG spin is not listed

	ps := mbsourceautofill.ParamSet{TriggerID: spParam, Children: map[string]uuid.UUID{}}
	changes, err := st.ApplyForceTaggedDetailed(ctx, ps, mbsourceautofill.Plan{ProductSysID: pid,
		Resolution: mbsource.Resolution{SPCode: "NEW-ORION", Source: mbsource.SourceMBSpin, SpinID: &newSpin}},
		mbsource.FilledByAutoRelink, "itest")
	require.NoError(t, err)
	require.Len(t, changes, 1)
	require.Equal(t, "OLD-ORION", *changes[0].OldText)
	require.Equal(t, newSpin, *changes[0].NewSpinID)

	ok, err := st.RevertForceChange(ctx, changes[0], "itest")
	require.NoError(t, err)
	require.True(t, ok)
	var txt, by string
	var spin uuid.UUID
	require.NoError(t, raw.QueryRowContext(ctx, `SELECT cpp_value_text, cpp_value_mb_spin_id, cpp_filled_by FROM cost_product_parameter
		WHERE cpp_product_sys_id=$1 AND cpp_param_id=$2`, pid, spParam).Scan(&txt, &spin, &by))
	require.Equal(t, "OLD-ORION", txt)
	require.Equal(t, oldSpin, spin)
	require.Equal(t, "manual", by)

	ok, err = st.RevertForceChange(ctx, changes[0], "itest") // row no longer holds the after image
	require.NoError(t, err)
	require.False(t, ok)
}
