// Migration round-trip test for 20261220114639 (extra KYP masters, PR #380 review). Local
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

const kypExtraMastersVer uint64 = 20261220114639

func TestKypExtraMastersMigration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "kyp_extra_masters_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), kypExtraMastersVer)

	const (
		procQ = `SELECT count(*) FROM kyp_process_type WHERE code IN ('CARPET_TWISTER', 'ASSEMBLY_WINDER')`
		matQ  = `SELECT count(*) FROM kyp_material_type WHERE code = 'LOW_MELT_YARN'`
	)
	require.NoError(t, m.UpTo(ctx, kypExtraMastersVer-1))
	assert.Equal(t, 0, count(ctx, t, db, procQ))
	assert.Equal(t, 0, count(ctx, t, db, matQ))

	require.NoError(t, m.UpTo(ctx, kypExtraMastersVer))
	assert.Equal(t, 2, count(ctx, t, db, procQ))
	assert.Equal(t, 1, count(ctx, t, db, matQ))
	assert.Equal(t, 17, count(ctx, t, db, `SELECT count(*) FROM kyp_process_type`))
	assert.Equal(t, 5, count(ctx, t, db, `SELECT count(*) FROM kyp_material_type`))
	assert.Equal(t, 0, count(ctx, t, db, `SELECT count(*) FROM kyp_material_type WHERE code = 'LOW_MELT_YARN' AND NOT is_active`))

	// A master edited by an admin stays as is when the seed runs again.
	mustExec(ctx, t, db, `UPDATE kyp_process_type SET name = 'Edited' WHERE code = 'CARPET_TWISTER'`)
	require.NoError(t, pgcontainer.ExecFile(ctx, db, migDir+"/20261220114639_seed_kyp_extra_masters.up.sql"))
	assert.Equal(t, 1, count(ctx, t, db, `SELECT count(*) FROM kyp_process_type WHERE code = 'CARPET_TWISTER' AND name = 'Edited'`))

	// down removes the seed rows, but keeps a master a document already uses.
	mustExec(ctx, t, db, `INSERT INTO kyp_head (name) VALUES ('NELSON-1')`)
	mustExec(ctx, t, db, `INSERT INTO kyp_revision (kyp_id, rev_no) SELECT kyp_id, 0 FROM kyp_head WHERE name = 'NELSON-1'`)
	mustExec(ctx, t, db, `INSERT INTO kyp_step (revision_id, label, process_type_code) SELECT revision_id, 'A', 'ASSEMBLY_WINDER' FROM kyp_revision`)
	require.NoError(t, m.DownTo(ctx, kypExtraMastersVer-1))
	assert.Equal(t, 1, count(ctx, t, db, procQ), "ASSEMBLY_WINDER is in use, CARPET_TWISTER is removed")
	assert.Equal(t, 0, count(ctx, t, db, matQ))
}
