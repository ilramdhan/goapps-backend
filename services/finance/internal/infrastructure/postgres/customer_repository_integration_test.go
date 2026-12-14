// Customer master sync integration tests (Q004). LOCAL PostgreSQL only, via
// internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	appcustomer "github.com/mutugading/goapps-backend/services/finance/internal/application/customer"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/customer"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

type fakeCustomerSource struct{ rows []customer.Sourced }

func (f *fakeCustomerSource) ListCustomers(context.Context) ([]customer.Sourced, error) {
	return f.rows, nil
}

func newCustomerSyncFixture(t *testing.T, name string, rows ...customer.Sourced) (*postgres.CustomerRepository, *fakeCustomerSource, *appcustomer.SyncHandler) {
	t.Helper()
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	raw := srv.CreateDatabase(t, name, "")
	mig, err := pgcontainer.NewMigrator(ctx, raw, "../../../migrations/postgres")
	require.NoError(t, err)
	require.NoError(t, mig.UpTo(ctx, 20261212031115))
	repo := postgres.NewCustomerRepository(postgres.NewDBFromSQL(raw))
	src := &fakeCustomerSource{rows: rows}
	return repo, src, appcustomer.NewSyncHandler(src, repo, zerolog.Nop())
}

func TestSync_DoesNotOverwriteManual(t *testing.T) {
	repo, _, sync := newCustomerSyncFixture(t, "cust_sync_manual",
		customer.Sourced{Code: "C001", Name: "Y", IsActive: true})
	ctx := context.Background()

	manual, err := customer.New(customer.NewParams{Code: "C001", Name: "X", CreatedBy: "tester"})
	require.NoError(t, err)
	require.NoError(t, repo.Create(ctx, manual))

	res, err := sync.Execute(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Skipped)

	got, err := repo.GetByCode(ctx, "C001")
	require.NoError(t, err)
	assert.Equal(t, "X", got.Name())
	assert.Equal(t, customer.SourceManual, got.Source())
}

func TestSync_FrozenDeactivates(t *testing.T) {
	repo, src, sync := newCustomerSyncFixture(t, "cust_sync_frozen",
		customer.Sourced{Code: "C002", Name: "Acme", IsActive: true})
	ctx := context.Background()

	_, err := sync.Execute(ctx)
	require.NoError(t, err)
	got, err := repo.GetByCode(ctx, "C002")
	require.NoError(t, err)
	assert.True(t, got.IsActive())

	src.rows[0].IsActive = false // CUST_FRZ_FLAG_NUM = 1
	res, err := sync.Execute(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Updated)

	got, err = repo.GetByCode(ctx, "C002")
	require.NoError(t, err, "row must not be deleted")
	assert.False(t, got.IsActive())
}

func TestSync_Idempotent(t *testing.T) {
	short := "AC"
	_, _, sync := newCustomerSyncFixture(t, "cust_sync_idem",
		customer.Sourced{Code: "C003", Name: "Acme", ShortName: &short, IsActive: true},
		customer.Sourced{Code: "C004", Name: "Beta", IsActive: false})
	ctx := context.Background()

	first, err := sync.Execute(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, first.Inserted)

	second, err := sync.Execute(ctx)
	require.NoError(t, err)
	assert.Equal(t, 0, second.Inserted)
	assert.Equal(t, 0, second.Updated)
}
