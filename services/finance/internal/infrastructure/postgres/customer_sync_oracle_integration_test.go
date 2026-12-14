// Real-Oracle customer sync check (Q004 DoD). Needs INTEGRATION_TEST=true AND
// ORACLE_USER (plus ORACLE_HOST/PORT/SERVICE/PASSWORD). Oracle is SELECT-only; the
// Postgres side is a throwaway pgcontainer database. Credentials are never logged.
package postgres_test

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	appcustomer "github.com/mutugading/goapps-backend/services/finance/internal/application/customer"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/config"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/oracle"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

func TestCustomerSync_RealOracle_RowCountsMatch(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" || os.Getenv("ORACLE_USER") == "" {
		t.Skip("set INTEGRATION_TEST=true and ORACLE_USER/PASSWORD/HOST/PORT/SERVICE")
	}
	port, err := strconv.Atoi(os.Getenv("ORACLE_PORT"))
	require.NoError(t, err)
	ctx := context.Background()

	ora, err := oracle.NewClient(config.OracleConfig{
		Host: os.Getenv("ORACLE_HOST"), Port: port, Service: os.Getenv("ORACLE_SERVICE"),
		User: os.Getenv("ORACLE_USER"), Password: os.Getenv("ORACLE_PASSWORD"),
		MaxOpenConns: 2, ConnMaxLifetime: 5 * time.Minute,
	}, zerolog.Nop())
	require.NoError(t, err)
	t.Cleanup(func() { _ = ora.Close() })

	var oraTotal, oraActive int
	require.NoError(t, ora.DB().QueryRowContext(ctx, `SELECT count(*) FROM MGTDAT.OM_CUSTOMER`).Scan(&oraTotal))
	require.NoError(t, ora.DB().QueryRowContext(ctx,
		`SELECT count(*) FROM MGTDAT.OM_CUSTOMER WHERE NVL(CUST_FRZ_FLAG_NUM,0) <> 1`).Scan(&oraActive))

	srv := pgcontainer.Start(ctx, t)
	raw := srv.CreateDatabase(t, "cust_sync_real_oracle", "")
	mig, err := pgcontainer.NewMigrator(ctx, raw, "../../../migrations/postgres")
	require.NoError(t, err)
	require.NoError(t, mig.UpTo(ctx, 20261212031115))
	repo := postgres.NewCustomerRepository(postgres.NewDBFromSQL(raw))
	sync := appcustomer.NewSyncHandler(oracle.NewCustomerRepository(ora), repo, zerolog.Nop())

	first, err := sync.Execute(ctx)
	require.NoError(t, err)
	var pgTotal, pgActive int
	require.NoError(t, raw.QueryRowContext(ctx, `SELECT count(*) FROM mst_customer`).Scan(&pgTotal))
	require.NoError(t, raw.QueryRowContext(ctx, `SELECT count(*) FROM mst_customer WHERE customer_is_active`).Scan(&pgActive))
	t.Logf("oracle total=%d active=%d | pg total=%d active=%d | first sync: rows=%d inserted=%d updated=%d skipped=%d",
		oraTotal, oraActive, pgTotal, pgActive, first.TotalRows, first.Inserted, first.Updated, first.Skipped)

	// Oracle CUST_CODE collisions after trim/upper-case or empty codes would show up as skipped.
	assert.Equal(t, oraActive, pgActive, "active count must match Oracle non-frozen count")
	assert.Equal(t, oraTotal, pgTotal, "total count must match Oracle")

	second, err := sync.Execute(ctx)
	require.NoError(t, err)
	t.Logf("second sync: rows=%d inserted=%d updated=%d skipped=%d", second.TotalRows, second.Inserted, second.Updated, second.Skipped)
	assert.Equal(t, 0, second.Inserted)
	assert.Equal(t, 0, second.Updated)
}
