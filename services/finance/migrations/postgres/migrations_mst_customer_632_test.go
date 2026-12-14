// Migration round-trip test for 20261212031115 (mst_customer). Local PostgreSQL only, via
// internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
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
	preMstCustomer632 uint64 = 20261212031114
	mstCustomer632Ver uint64 = 20261212031115
)

func TestMstCustomer632Migration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "mst_customer_632_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), mstCustomer632Ver)
	require.NoError(t, m.UpTo(ctx, preMstCustomer632))

	const tableQ = `SELECT count(*) FROM information_schema.tables WHERE table_name = 'mst_customer'`
	assert.Equal(t, 0, count(ctx, t, db, tableQ))

	require.NoError(t, m.UpTo(ctx, mstCustomer632Ver))
	assert.Equal(t, 1, count(ctx, t, db, tableQ))

	_, err = db.ExecContext(ctx, `INSERT INTO mst_customer (customer_code, customer_name, customer_source) VALUES ('C1', 'n', 'BAD')`)
	assert.Error(t, err, "source CHECK must reject unknown value")
	_, err = db.ExecContext(ctx, `INSERT INTO mst_customer (customer_code, customer_name) VALUES ('C1', 'n')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO mst_customer (customer_code, customer_name) VALUES ('C1', 'n2')`)
	assert.Error(t, err, "unique customer_code")

	require.NoError(t, m.DownTo(ctx, preMstCustomer632))
	assert.Equal(t, 0, count(ctx, t, db, tableQ))

	require.NoError(t, m.UpTo(ctx, mstCustomer632Ver))
	assert.Equal(t, 1, count(ctx, t, db, tableQ))
}
