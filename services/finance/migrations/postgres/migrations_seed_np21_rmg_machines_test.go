// Round-trip test for 20261221090243 (17 RM groups + 3 machines). Local PostgreSQL only.
package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

const seedNP21Ver uint64 = 20261221090243

func TestSeedNP21RMGroupsMachinesMigration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "seed_np21_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), seedNP21Ver)
	check := func(heads, dets, mcs int) {
		require.Equal(t, heads, count(ctx, t, db, `SELECT count(*) FROM cst_rm_group_head WHERE created_by='seed_np21_rmg'`))
		require.Equal(t, dets, count(ctx, t, db, `SELECT count(*) FROM cst_rm_group_detail WHERE created_by='seed_np21_rmg' AND is_dummy AND NOT is_active`))
		require.Equal(t, mcs, count(ctx, t, db, `SELECT count(*) FROM mst_machine WHERE created_by='seed_np21_machine'`))
	}
	require.NoError(t, m.Up(ctx))
	check(17, 17, 3)
	require.NoError(t, m.DownTo(ctx, seedNP21Ver-1))
	check(0, 0, 0)
	require.NoError(t, m.Up(ctx))
	check(17, 17, 3)
}
