// KYP master repository integration tests (K003). LOCAL PostgreSQL only, via
// internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

// kypTablesMigration is the newest KYP migration (K014: kyp_material_source, KD-11).
const kypTablesMigration uint64 = 20261218084500

func newKypDB(t *testing.T, name string) *postgres.DB {
	t.Helper()
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	raw := srv.CreateDatabase(t, name, "")
	mig, err := pgcontainer.NewMigrator(ctx, raw, "../../../migrations/postgres")
	require.NoError(t, err)
	require.NoError(t, mig.UpTo(ctx, kypTablesMigration))
	return postgres.NewDBFromSQL(raw)
}

func TestKypProcessTypeRepository(t *testing.T) {
	db := newKypDB(t, "kyp_process_type_repo")
	ctx := context.Background()
	repo := postgres.NewKypProcessTypeRepository(db)

	// seeded rows (K002) are visible, with an empty (non-nil) template when none
	page, total, err := repo.List(ctx, kyp.ListFilter{Page: 1, PageSize: 100, SortBy: "code"})
	require.NoError(t, err)
	assert.Equal(t, int64(15), total)
	assert.Len(t, page, 15)
	for _, p := range page {
		assert.NotNil(t, p.Params, p.Code)
	}

	p, err := kyp.NewProcessType("zz_test", "ZZ Test", 900, []kyp.ParamTemplate{
		{Label: "SECOND", Unit: "m/min", SortOrder: 2}, {Label: "FIRST", Unit: "C", SortOrder: 1}}, "tester")
	require.NoError(t, err)
	require.NoError(t, repo.Create(ctx, p))
	require.NotZero(t, p.ID)

	dup, _ := kyp.NewProcessType("ZZ_TEST", "Other", 1, nil, "tester")
	assert.ErrorIs(t, repo.Create(ctx, dup), kyp.ErrAlreadyExists)

	got, err := repo.GetByID(ctx, p.ID)
	require.NoError(t, err)
	assert.Equal(t, "ZZ_TEST", got.Code)
	assert.True(t, got.IsActive)
	assert.Equal(t, "tester", got.CreatedBy)
	assert.Nil(t, got.UpdatedAt)
	require.Len(t, got.Params, 2)
	assert.Equal(t, "FIRST", got.Params[0].Label, "template is ordered by sort_order")
	assert.Equal(t, "m/min", got.Params[1].Unit)

	// update without replacing the template keeps it
	name := "ZZ Renamed"
	require.NoError(t, got.Update(kyp.MasterPatch{Name: &name}, false, nil, "editor"))
	require.NoError(t, repo.Update(ctx, got, false))
	got, err = repo.GetByID(ctx, p.ID)
	require.NoError(t, err)
	assert.Equal(t, "ZZ Renamed", got.Name)
	assert.Len(t, got.Params, 2)
	require.NotNil(t, got.UpdatedBy)
	assert.Equal(t, "editor", *got.UpdatedBy)

	// replace the template, then clear it
	require.NoError(t, got.Update(kyp.MasterPatch{}, true, []kyp.ParamTemplate{{Label: "ONLY", SortOrder: 0}}, "editor"))
	require.NoError(t, repo.Update(ctx, got, true))
	got, err = repo.GetByID(ctx, p.ID)
	require.NoError(t, err)
	require.Len(t, got.Params, 1)
	assert.Equal(t, "ONLY", got.Params[0].Label)
	require.NoError(t, got.Update(kyp.MasterPatch{}, true, nil, "editor"))
	require.NoError(t, repo.Update(ctx, got, true))
	got, err = repo.GetByID(ctx, p.ID)
	require.NoError(t, err)
	assert.Empty(t, got.Params)

	// soft delete + filters
	off := false
	require.NoError(t, got.Update(kyp.MasterPatch{IsActive: &off}, false, nil, "editor"))
	require.NoError(t, repo.Update(ctx, got, false))
	inactive, total, err := repo.List(ctx, kyp.ListFilter{Page: 1, PageSize: 10, IsActive: &off})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Equal(t, "ZZ_TEST", inactive[0].Code)
	_, total, err = repo.List(ctx, kyp.ListFilter{Page: 1, PageSize: 10, Search: "renamed"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	_, total, err = repo.List(ctx, kyp.ListFilter{Page: 1, PageSize: 10, Search: "100%"})
	require.NoError(t, err)
	assert.Equal(t, int64(0), total, "LIKE wildcards are escaped")

	// paging + desc sort
	two, total, err := repo.List(ctx, kyp.ListFilter{Page: 2, PageSize: 2, SortBy: "sort_order", SortOrder: "desc"})
	require.NoError(t, err)
	assert.Equal(t, int64(16), total)
	assert.Len(t, two, 2)

	// missing rows
	_, err = repo.GetByID(ctx, 987654)
	assert.ErrorIs(t, err, kyp.ErrProcessTypeNotFound)
	ghost := &kyp.ProcessType{ID: 987654, Name: "x"}
	assert.ErrorIs(t, repo.Update(ctx, ghost, true), kyp.ErrProcessTypeNotFound)
}

func TestKypClassificationRepository(t *testing.T) {
	db := newKypDB(t, "kyp_classification_repo")
	ctx := context.Background()
	repo := postgres.NewKypClassificationRepository(db)

	_, total, err := repo.List(ctx, kyp.ListFilter{Page: 1, PageSize: 10})
	require.NoError(t, err)
	assert.Equal(t, int64(4), total, "seeded by K002")

	c, err := kyp.NewClassification("new_cls", "New Class", 50, "tester")
	require.NoError(t, err)
	require.NoError(t, repo.Create(ctx, c))
	require.NotZero(t, c.ID)
	again, _ := kyp.NewClassification("NEW_CLS", "Again", 1, "tester")
	assert.ErrorIs(t, repo.Create(ctx, again), kyp.ErrAlreadyExists)

	got, err := repo.GetByID(ctx, c.ID)
	require.NoError(t, err)
	assert.Equal(t, "NEW_CLS", got.Code)

	off := false
	require.NoError(t, got.Update(kyp.MasterPatch{IsActive: &off}, "editor"))
	require.NoError(t, repo.Update(ctx, got))
	got, err = repo.GetByID(ctx, c.ID)
	require.NoError(t, err)
	assert.False(t, got.IsActive)
	require.NotNil(t, got.UpdatedAt)

	active := true
	_, total, err = repo.List(ctx, kyp.ListFilter{Page: 1, PageSize: 10, IsActive: &active})
	require.NoError(t, err)
	assert.Equal(t, int64(4), total, "inactive row is filtered out")

	_, err = repo.GetByID(ctx, 987654)
	assert.ErrorIs(t, err, kyp.ErrClassificationNotFound)
	assert.ErrorIs(t, repo.Update(ctx, &kyp.Classification{ID: 987654, Name: "x"}), kyp.ErrClassificationNotFound)
}

func TestKypMaterialTypeRepository(t *testing.T) {
	db := newKypDB(t, "kyp_material_type_repo")
	ctx := context.Background()
	repo := postgres.NewKypMaterialTypeRepository(db)

	items, total, err := repo.List(ctx, kyp.ListFilter{Page: 1, PageSize: 10})
	require.NoError(t, err)
	assert.Equal(t, int64(4), total, "seeded by K002")
	for _, m := range items {
		assert.NotNil(t, m.RelevantFields, m.Code)
	}

	m, err := kyp.NewMaterialType("new_mat", "New Material", 70, []string{"DENIER", "LUSTER"}, "tester")
	require.NoError(t, err)
	require.NoError(t, repo.Create(ctx, m))
	again, _ := kyp.NewMaterialType("NEW_MAT", "Again", 1, nil, "tester")
	assert.ErrorIs(t, repo.Create(ctx, again), kyp.ErrAlreadyExists)

	got, err := repo.GetByID(ctx, m.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"DENIER", "LUSTER"}, got.RelevantFields)

	require.NoError(t, got.Update(kyp.MasterPatch{}, true, []string{"ITEM_CODE"}, "editor"))
	require.NoError(t, repo.Update(ctx, got))
	got, err = repo.GetByID(ctx, m.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"ITEM_CODE"}, got.RelevantFields)

	require.NoError(t, got.Update(kyp.MasterPatch{}, true, nil, "editor"))
	require.NoError(t, repo.Update(ctx, got))
	got, err = repo.GetByID(ctx, m.ID)
	require.NoError(t, err)
	assert.Empty(t, got.RelevantFields)
	assert.NotNil(t, got.RelevantFields)

	_, err = repo.GetByID(ctx, 987654)
	assert.ErrorIs(t, err, kyp.ErrMaterialTypeNotFound)
	assert.ErrorIs(t, repo.Update(ctx, &kyp.MaterialType{ID: 987654, Name: "x"}), kyp.ErrMaterialTypeNotFound)
}
