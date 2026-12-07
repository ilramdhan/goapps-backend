// Integration coverage for ShadeRepository reads over rows whose ces_shade_name is
// NULL (the column is nullable; MB auto-created codes leave it empty). Before the
// fix one such row failed the whole List page scan, so the Shade Master page
// rendered empty. Gated by INTEGRATION_TEST=true.
//
// SAFETY: fixture rows use the ITEST-SHADENULL- prefix and are hard-deleted
// before and after the test.
package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/shade"
)

const shadeNullFixturePrefix = "ITEST-SHADENULL-"

func TestShadeRepository_NullName_Integration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		mbShadeEnvOrDefault("TEST_DB_HOST", "localhost"),
		mbShadeEnvOrDefault("TEST_DB_PORT", "5434"),
		mbShadeEnvOrDefault("TEST_DB_USER", "finance"),
		mbShadeEnvOrDefault("TEST_DB_PASSWORD", "finance123"),
		mbShadeEnvOrDefault("TEST_DB_NAME", "finance_db"))
	raw, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	require.NoError(t, mbShadeWaitForDB(raw, 10*time.Second))
	db := NewDBFromSQL(raw)
	t.Cleanup(func() { _ = db.Close() })

	cleanup := func() {
		_, cErr := db.ExecContext(ctx, `DELETE FROM cost_erp_shade WHERE ces_shade_code LIKE $1`, shadeNullFixturePrefix+"%")
		require.NoError(t, cErr)
	}
	cleanup()
	t.Cleanup(cleanup)

	_, err = db.ExecContext(ctx, `
		INSERT INTO cost_erp_shade (ces_shade_code, ces_shade_name, ces_is_active, ces_shade_source, created_by)
		VALUES ($1, NULL, TRUE, 'MANUAL', 'itest'), ($2, 'NAMED SHADE', TRUE, 'MANUAL', 'itest')`,
		shadeNullFixturePrefix+"A", shadeNullFixturePrefix+"B")
	require.NoError(t, err)

	repo := NewShadeRepository(db)

	items, total, err := repo.List(ctx, shade.ListFilter{Search: shadeNullFixturePrefix, Page: 1, PageSize: 10})
	require.NoError(t, err, "a NULL ces_shade_name row must not fail the List scan")
	require.EqualValues(t, 2, total)
	require.Len(t, items, 2)
	require.Equal(t, shadeNullFixturePrefix+"A", items[0].Code())
	require.Empty(t, items[0].Name())
	require.Equal(t, "NAMED SHADE", items[1].Name())

	got, err := repo.GetByCode(ctx, shadeNullFixturePrefix+"A")
	require.NoError(t, err)
	require.Empty(t, got.Name())
}
