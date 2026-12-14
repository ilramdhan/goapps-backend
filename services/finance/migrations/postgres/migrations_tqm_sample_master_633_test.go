// Migration round-trip test for 20261212031116 (TQM sample master data). Local PostgreSQL
// only, via internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

const (
	preTqmSampleMaster633 uint64 = 20261212031115
	tqmSampleMaster633Ver uint64 = 20261212031116
)

func TestTqmSampleMaster633Migration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "tqm_sample_master_633_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), tqmSampleMaster633Ver)
	require.NoError(t, m.UpTo(ctx, preTqmSampleMaster633))

	const tablesQ = `SELECT count(*) FROM information_schema.tables WHERE table_name IN
		('tqm_sample_lookup','tqm_sample_base_color','tqm_sample_color','tqm_sample_supplier')`
	assert.Equal(t, 0, count(ctx, t, db, tablesQ))

	require.NoError(t, m.UpTo(ctx, tqmSampleMaster633Ver))
	assert.Equal(t, 4, count(ctx, t, db, tablesQ))
	assert.Equal(t, 1, count(ctx, t, db,
		`SELECT count(*) FROM tqm_sample_lookup WHERE category='CURRENCY' AND code='USD' AND decimal_places=2`))

	_, err = db.ExecContext(ctx, `INSERT INTO tqm_sample_lookup (category, code, name, decimal_places) VALUES ('POLYMER','X','n',2)`)
	assert.Error(t, err, "non-currency lookup must not carry decimal_places")
	_, err = db.ExecContext(ctx, `INSERT INTO tqm_sample_lookup (category, code, name) VALUES ('CURRENCY','EUR','n')`)
	assert.Error(t, err, "currency lookup needs decimal_places")
	_, err = db.ExecContext(ctx, `INSERT INTO tqm_sample_lookup (category, code, name) VALUES ('BOGUS','X','n')`)
	assert.Error(t, err, "category CHECK")
	_, err = db.ExecContext(ctx, `INSERT INTO tqm_sample_lookup (category, code, name) VALUES ('POLYMER','PET','n')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO tqm_sample_lookup (category, code, name) VALUES ('POLYMER','PET','n2')`)
	assert.Error(t, err, "unique (category, code)")
	_, err = db.ExecContext(ctx, `INSERT INTO tqm_sample_base_color (code, name, last_seq) VALUES ('1','RED',1000)`)
	assert.Error(t, err, "last_seq <= 999")

	require.NoError(t, m.DownTo(ctx, preTqmSampleMaster633))
	assert.Equal(t, 0, count(ctx, t, db, tablesQ))

	require.NoError(t, m.UpTo(ctx, tqmSampleMaster633Ver))
	assert.Equal(t, 4, count(ctx, t, db, tablesQ))
}
