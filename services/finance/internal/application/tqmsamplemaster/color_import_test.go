// Color import integration test (Q010, Review Focus 5). LOCAL PostgreSQL only.
// Skipped unless INTEGRATION_TEST=true.
package tqmsamplemaster_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apptqm "github.com/mutugading/goapps-backend/services/finance/internal/application/tqmsamplemaster"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsamplemaster"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
	"github.com/mutugading/goapps-backend/services/shared/excel"
)

func TestTqmSampleColorImport_Bulk(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	raw := srv.CreateDatabase(t, "tqm_color_import", "")
	mig, err := pgcontainer.NewMigrator(ctx, raw, "../../../migrations/postgres")
	require.NoError(t, err)
	require.NoError(t, mig.UpTo(ctx, 20261212031116))
	db := postgres.NewDBFromSQL(raw)
	baseRepo := postgres.NewTqmSampleBaseColorRepository(db)
	colorRepo := postgres.NewTqmSampleColorRepository(db)
	svc := apptqm.NewColorService(colorRepo, baseRepo)

	const bases, total = 10, 4346
	for i := 1; i <= bases; i++ {
		require.NoError(t, baseRepo.Create(ctx, &tqm.BaseColor{Code: fmt.Sprintf("B%d", i), Name: "base", IsActive: true}))
	}
	require.NoError(t, baseRepo.Create(ctx, &tqm.BaseColor{Code: "OFF", Name: "inactive", IsActive: false}))

	rows := make([]excel.ExportRow, 0, total+3)
	for i := 0; i < total; i++ {
		rows = append(rows, excel.ExportRow{fmt.Sprintf("B%d", i%bases+1), "", fmt.Sprintf("color %d", i), "Yes"})
	}
	rows = append(rows,
		excel.ExportRow{"B1", "B1001", "dup of first generated", "Yes"}, // existing code: duplicate
		excel.ExportRow{"B1", "B1001", "dup again", "Yes"},              // existing code: duplicate
		excel.ExportRow{"OFF", "", "on inactive base", "Yes"},
	)
	file, err := excel.Export("Colors", []excel.Column{{Header: "Base"}, {Header: "Code"}, {Header: "Name"}, {Header: "Active"}}, rows)
	require.NoError(t, err)
	count := func() (n int) {
		require.NoError(t, raw.QueryRow(`SELECT count(*) FROM tqm_sample_color`).Scan(&n))
		return n
	}

	// duplicate_action=error: any row error rolls the whole file back.
	start := time.Now()
	res, err := svc.Import(ctx, apptqm.ImportCommand{FileContent: file, FileName: "c.xlsx", DuplicateAction: apptqm.DupError, Actor: "t"})
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 30*time.Second)
	assert.Equal(t, 0, count(), "nothing persisted when duplicate_action=error and a row failed")
	assert.EqualValues(t, 3, res.FailedCount)
	assert.Zero(t, res.SuccessCount)

	// duplicate_action=skip: the 4,346 valid rows load, the 3 bad rows are reported.
	start = time.Now()
	res, err = svc.Import(ctx, apptqm.ImportCommand{FileContent: file, FileName: "c.xlsx", DuplicateAction: apptqm.DupSkip, Actor: "t"})
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 30*time.Second, "import must fit the 30s request timeout")
	assert.EqualValues(t, total, res.SuccessCount)
	assert.EqualValues(t, 2, res.SkippedCount, "the two duplicate-code rows are skipped")
	assert.EqualValues(t, 1, res.FailedCount, "the inactive-base row is a row error")
	assert.Equal(t, total, count())
	var seq int
	require.NoError(t, raw.QueryRow(`SELECT last_seq FROM tqm_sample_base_color WHERE code='B1'`).Scan(&seq))
	assert.Equal(t, total/bases+1, seq)
}

// An over-length name in the middle of a file must be a row error, never a poisoned tx / 500.
func TestTqmSampleColorImport_OverLengthNameIsRowError(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	raw := srv.CreateDatabase(t, "tqm_color_import_len", "")
	mig, err := pgcontainer.NewMigrator(ctx, raw, "../../../migrations/postgres")
	require.NoError(t, err)
	require.NoError(t, mig.UpTo(ctx, 20261212031116))
	db := postgres.NewDBFromSQL(raw)
	baseRepo := postgres.NewTqmSampleBaseColorRepository(db)
	svc := apptqm.NewColorService(postgres.NewTqmSampleColorRepository(db), baseRepo)
	require.NoError(t, baseRepo.Create(ctx, &tqm.BaseColor{Code: "1", Name: "RED", IsActive: true}))

	long := strings.Repeat("x", 101)
	rows := []excel.ExportRow{
		{"1", "", "ok 1", "Yes"},
		{"1", "", long, "Yes"},
		{"1", "", "ok 2", "Yes"},
	}
	file, err := excel.Export("Colors", []excel.Column{{Header: "Base"}, {Header: "Code"}, {Header: "Name"}, {Header: "Active"}}, rows)
	require.NoError(t, err)
	count := func() (n int) {
		require.NoError(t, raw.QueryRow(`SELECT count(*) FROM tqm_sample_color`).Scan(&n))
		return n
	}

	res, err := svc.Import(ctx, apptqm.ImportCommand{FileContent: file, FileName: "c.xlsx", DuplicateAction: apptqm.DupError, Actor: "t"})
	require.NoError(t, err)
	assert.Equal(t, 0, count())
	assert.EqualValues(t, 1, res.FailedCount)

	res, err = svc.Import(ctx, apptqm.ImportCommand{FileContent: file, FileName: "c.xlsx", DuplicateAction: apptqm.DupSkip, Actor: "t"})
	require.NoError(t, err)
	assert.Equal(t, 2, count())
	assert.EqualValues(t, 2, res.SuccessCount)
	require.Len(t, res.Errors, 1)
	assert.EqualValues(t, 3, res.Errors[0].RowNumber)
}

// An unforeseen DB error (here: unique violation) must be isolated by the per-row
// savepoint so later rows still load.
func TestTqmSampleColor_InSavepointIsolatesDBError(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	raw := srv.CreateDatabase(t, "tqm_color_savepoint", "")
	mig, err := pgcontainer.NewMigrator(ctx, raw, "../../../migrations/postgres")
	require.NoError(t, err)
	require.NoError(t, mig.UpTo(ctx, 20261212031116))
	db := postgres.NewDBFromSQL(raw)
	baseRepo := postgres.NewTqmSampleBaseColorRepository(db)
	repo := postgres.NewTqmSampleColorRepository(db)
	base := &tqm.BaseColor{Code: "1", Name: "RED", IsActive: true}
	require.NoError(t, baseRepo.Create(ctx, base))
	// Pre-existing code 1001 while last_seq is still 0: the next CreateNext collides.
	_, err = raw.Exec(`INSERT INTO tqm_sample_color (base_color_id, color_code, name) VALUES ($1, '1001', 'squatter')`, base.ID)
	require.NoError(t, err)

	err = repo.InTx(ctx, func(tr tqm.ColorRepository) error {
		bad := tr.InSavepoint(ctx, func() error {
			_, e := tr.CreateNext(ctx, base.ID, "collides", "t")
			return e
		})
		require.Error(t, bad)
		return tr.InSavepoint(ctx, func() error { // tx must still be usable; last_seq bump was rolled back with the savepoint
			c, e := tr.CreateNext(ctx, base.ID, "later", "t")
			if e == nil {
				assert.Equal(t, "1001", c.ColorCode)
			}
			return e
		})
	})
	assert.Error(t, err, "the second CreateNext also collides on 1001, but as a clean error, not 25P02")
	assert.NotContains(t, fmt.Sprint(err), "25P02")
}
