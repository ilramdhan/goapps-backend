// Migration round-trip test for 20261222030000 (KYP process types ATY and DTY). Local
// PostgreSQL only, via internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

const kypAtyDtyVer uint64 = 20261222030000

func TestKypAtyDtyProcessTypesMigration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "kyp_aty_dty_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), kypAtyDtyVer)

	const procQ = `SELECT count(*) FROM kyp_process_type WHERE code IN ('ATY', 'DTY')`
	require.NoError(t, m.UpTo(ctx, kypAtyDtyVer-1))
	assert.Equal(t, 0, count(ctx, t, db, procQ))

	require.NoError(t, m.UpTo(ctx, kypAtyDtyVer))
	assert.Equal(t, 2, count(ctx, t, db, procQ))
	assert.Equal(t, 0, count(ctx, t, db, `SELECT count(*) FROM kyp_process_type WHERE code IN ('ATY', 'DTY') AND NOT is_active`))
	// The process type codes do not collide with the material type codes of the same name.
	assert.Equal(t, 2, count(ctx, t, db, `SELECT count(*) FROM kyp_material_type WHERE code IN ('ATY', 'DTY')`))

	// A master edited by an admin stays as is when the seed runs again.
	mustExec(ctx, t, db, `UPDATE kyp_process_type SET name = 'Edited' WHERE code = 'ATY'`)
	require.NoError(t, pgcontainer.ExecFile(ctx, db, migDir+"/20261222030000_seed_kyp_aty_dty_process_types.up.sql"))
	assert.Equal(t, 1, count(ctx, t, db, `SELECT count(*) FROM kyp_process_type WHERE code = 'ATY' AND name = 'Edited'`))

	// down removes the seed rows, but keeps a master a document already uses.
	mustExec(ctx, t, db, `INSERT INTO kyp_head (name) VALUES ('CITRA-6')`)
	mustExec(ctx, t, db, `INSERT INTO kyp_revision (kyp_id, rev_no) SELECT kyp_id, 0 FROM kyp_head WHERE name = 'CITRA-6'`)
	mustExec(ctx, t, db, `INSERT INTO kyp_step (revision_id, label, process_type_code) SELECT revision_id, 'A', 'DTY' FROM kyp_revision`)
	require.NoError(t, m.DownTo(ctx, kypAtyDtyVer-1))
	assert.Equal(t, 1, count(ctx, t, db, procQ), "DTY is in use, ATY is removed")
}
