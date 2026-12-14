// TQM sample master repository integration tests (Q010). LOCAL PostgreSQL only,
// via internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"fmt"
	"os"
	"sort"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

func newTqmMasterDB(t *testing.T, name string) *postgres.DB {
	t.Helper()
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	raw := srv.CreateDatabase(t, name, "")
	mig, err := pgcontainer.NewMigrator(ctx, raw, "../../../migrations/postgres")
	require.NoError(t, err)
	require.NoError(t, mig.UpTo(ctx, 20261212031116))
	return postgres.NewDBFromSQL(raw)
}

func mustBase(t *testing.T, db *postgres.DB, code string) *tqm.BaseColor {
	t.Helper()
	b := &tqm.BaseColor{Code: code, Name: "base " + code, IsActive: true}
	b.CreatedBy = "tester"
	require.NoError(t, postgres.NewTqmSampleBaseColorRepository(db).Create(context.Background(), b))
	return b
}

func lastSeq(t *testing.T, db *postgres.DB, id int64) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRow(`SELECT last_seq FROM tqm_sample_base_color WHERE base_color_id=$1`, id).Scan(&n))
	return n
}

func TestTqmSampleColor_CreateNextConcurrent(t *testing.T) {
	db := newTqmMasterDB(t, "tqm_color_concurrent")
	ctx := context.Background()
	base := mustBase(t, db, "1")
	repo := postgres.NewTqmSampleColorRepository(db)

	const n = 20
	codes := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c, err := repo.CreateNext(ctx, base.ID, fmt.Sprintf("c%d", i), "tester")
			errs[i] = err
			if err == nil {
				codes[i] = c.ColorCode
			}
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	sort.Strings(codes)
	want := make([]string, n)
	for i := range want {
		want[i] = fmt.Sprintf("1%03d", i+1)
	}
	assert.Equal(t, want, codes)
	assert.Equal(t, n, lastSeq(t, db, base.ID))
}

func TestTqmSampleColor_UpsertLegacyBumpsSeq(t *testing.T) {
	db := newTqmMasterDB(t, "tqm_color_legacy")
	ctx := context.Background()
	base := mustBase(t, db, "1")
	repo := postgres.NewTqmSampleColorRepository(db)

	out, err := repo.UpsertLegacy(ctx, base.ID, "1057", "legacy", true)
	require.NoError(t, err)
	assert.Equal(t, tqm.OutcomeInserted, out)
	next, err := repo.CreateNext(ctx, base.ID, "fresh", "tester")
	require.NoError(t, err)
	assert.Equal(t, "1058", next.ColorCode)

	_, err = repo.UpsertLegacy(ctx, base.ID, "1X", "odd", true)
	require.NoError(t, err)
	assert.Equal(t, 58, lastSeq(t, db, base.ID), "non-matching legacy code must not move last_seq")

	out, err = repo.UpsertLegacy(ctx, base.ID, "1057", "legacy", true)
	require.NoError(t, err)
	assert.Equal(t, tqm.OutcomeSkipped, out, "unchanged row is skipped")
	out, err = repo.UpsertLegacy(ctx, base.ID, "1057", "renamed", true)
	require.NoError(t, err)
	assert.Equal(t, tqm.OutcomeUpdated, out)
}

func TestTqmSampleColor_CreateNextInactiveAndExhausted(t *testing.T) {
	db := newTqmMasterDB(t, "tqm_color_edge")
	ctx := context.Background()
	repo := postgres.NewTqmSampleColorRepository(db)

	base := mustBase(t, db, "9")
	_, err := db.Exec(`UPDATE tqm_sample_base_color SET is_active=false WHERE base_color_id=$1`, base.ID)
	require.NoError(t, err)
	_, err = repo.CreateNext(ctx, base.ID, "x", "tester")
	assert.ErrorIs(t, err, tqm.ErrBaseColorInactive)
	_, err = repo.CreateNext(ctx, 999999, "x", "tester")
	assert.ErrorIs(t, err, tqm.ErrBaseColorInactive)

	full := mustBase(t, db, "8")
	_, err = db.Exec(`UPDATE tqm_sample_base_color SET last_seq=999 WHERE base_color_id=$1`, full.ID)
	require.NoError(t, err)
	_, err = repo.CreateNext(ctx, full.ID, "x", "tester")
	assert.ErrorIs(t, err, tqm.ErrColorSeqExhausted)
	assert.Equal(t, 999, lastSeq(t, db, full.ID))
}

func TestTqmSampleMaster_LookupGetActiveAndUpsert(t *testing.T) {
	db := newTqmMasterDB(t, "tqm_lookup")
	ctx := context.Background()
	repo := postgres.NewTqmSampleLookupRepository(db)

	usd, err := repo.GetActive(ctx, tqm.CategoryCurrency, "USD")
	require.NoError(t, err)
	assert.Equal(t, int32(2), usd.DecimalPlaces)
	_, err = repo.GetActive(ctx, tqm.CategoryCurrency, "NOPE")
	assert.ErrorIs(t, err, tqm.ErrLookupNotFound)

	out, err := repo.UpsertByCode(ctx, tqm.Lookup{Category: tqm.CategoryCurrency, Code: "JPY", Name: "Yen", DecimalPlaces: 0, IsActive: true})
	require.NoError(t, err)
	assert.Equal(t, tqm.OutcomeInserted, out)
	out, err = repo.UpsertByCode(ctx, tqm.Lookup{Category: tqm.CategoryCurrency, Code: "JPY", Name: "Yen", DecimalPlaces: 0, IsActive: true})
	require.NoError(t, err)
	assert.Equal(t, tqm.OutcomeSkipped, out)
	out, err = repo.UpsertByCode(ctx, tqm.Lookup{Category: tqm.CategoryCurrency, Code: "JPY", Name: "Yen", DecimalPlaces: 0, IsActive: false})
	require.NoError(t, err)
	assert.Equal(t, tqm.OutcomeUpdated, out)
	_, err = repo.GetActive(ctx, tqm.CategoryCurrency, "JPY")
	assert.ErrorIs(t, err, tqm.ErrLookupNotFound, "inactive lookups are not active")

	items, total, err := repo.List(ctx, tqm.ListFilter{Page: 1, PageSize: 10, Category: "CURRENCY"})
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	assert.Len(t, items, 2)
}
