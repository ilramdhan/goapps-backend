// KYP material source integration tests (K014, KD-11): save/read, copy on new revision and
// duplicate, RELEASED immutable, and the table constraints. LOCAL PostgreSQL only (pgcontainer);
// skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp/kypfixture"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

// helios2Sourced is HELIOS-2 with the POY -> ATY "X3" lines of the PDF.
func helios2Sourced() kyp.Content {
	c := kypfixture.Helios2()
	ms := append([]kyp.Material{}, c.Materials...)
	ms[3].Sources = []kyp.MaterialSource{{SourceRef: "POY1", Ends: 3}, {SourceRef: "POY2", Ends: 3, SortOrder: 1}}
	ms[4].Sources = []kyp.MaterialSource{{SourceRef: "POY2", Ends: 3}, {SourceRef: "POY3", Ends: 3, SortOrder: 1}}
	ms[5].Sources = []kyp.MaterialSource{{SourceRef: "poy3", Ends: 2}, {SourceRef: "POY1", Ends: 3, SortOrder: 1}}
	c.Materials = ms
	return c
}

func sourcesByRef(r *kyp.Revision) map[string][]kyp.MaterialSource {
	out := make(map[string][]kyp.MaterialSource, len(r.Materials))
	for _, m := range r.Materials {
		out[m.RefKey] = m.Sources
	}
	return out
}

func assertHeliosSources(t *testing.T, r *kyp.Revision) {
	t.Helper()
	got := sourcesByRef(r)
	assert.Empty(t, got["POY1"])
	assert.NotNil(t, got["POY1"], "no sources reads back as an empty slice")
	assert.Equal(t, []kyp.MaterialSource{{SourceRef: "POY1", Ends: 3}, {SourceRef: "POY2", Ends: 3, SortOrder: 1}}, got["ATY1"])
	// The stored ref_key of the source is returned, whatever case the client sent.
	assert.Equal(t, []kyp.MaterialSource{{SourceRef: "POY3", Ends: 2}, {SourceRef: "POY1", Ends: 3, SortOrder: 1}}, got["ATY3"])
	assert.NoError(t, kyp.ValidateGraph(r.Materials, r.Steps))
}

func TestKypDocumentRepository_MaterialSources_SaveAndGet(t *testing.T) {
	db := newKypDB(t, "kyp_material_source_save")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := context.Background()

	doc := saveFixture(t, repo, "HELIOS-2", helios2Sourced())
	got, err := repo.GetRevision(ctx, doc.ID, 0)
	require.NoError(t, err)
	assertHeliosSources(t, got)

	// Save replaces the sources whole; an old-style content without sources clears them.
	plain := kypfixture.Helios2()
	require.NoError(t, plain.Normalize())
	_, err = repo.SaveDraft(ctx, doc.ID, 0, plain, "rnd")
	require.NoError(t, err)
	var n int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM kyp_material_source`).Scan(&n))
	assert.Zero(t, n)

	// A source that is not in the content is rejected by the repository too (defence in depth).
	bad := kypfixture.Helios2()
	require.NoError(t, bad.Normalize())
	bad.Materials[3].Sources = []kyp.MaterialSource{{SourceRef: "NOPE", Ends: 1}}
	_, err = repo.SaveDraft(ctx, doc.ID, 0, bad, "rnd")
	assert.ErrorIs(t, err, kyp.ErrUnknownReference)
}

func TestKypDocumentRepository_MaterialSources_CopyAndRelease(t *testing.T) {
	db := newKypDB(t, "kyp_material_source_copy")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := context.Background()

	src := readyDraft(t, repo, "HELIOS-2", helios2Sourced())
	rel, err := repo.Release(ctx, src.ID, 0, "rnd")
	require.NoError(t, err)
	assertHeliosSources(t, rel)

	// RELEASED is immutable: saving it fails and the sources stay as released.
	c := helios2Sourced()
	require.NoError(t, c.Normalize())
	c.Materials[3].Sources = nil
	_, err = repo.SaveDraft(ctx, src.ID, 0, c, "rnd")
	require.ErrorIs(t, err, kyp.ErrRevisionNotDraft)
	again, err := repo.GetRevision(ctx, src.ID, 0)
	require.NoError(t, err)
	assertHeliosSources(t, again)

	// CreateRevision copies the sources into the new DRAFT (own material ids).
	next, err := repo.CreateRevision(ctx, src.ID, "rnd")
	require.NoError(t, err)
	assertHeliosSources(t, next)
	var crossRev int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM kyp_material_source ms
		JOIN kyp_material m ON m.material_id = ms.source_material_id WHERE m.revision_id <> ms.revision_id`).Scan(&crossRev))
	assert.Zero(t, crossRev)

	// Editing the new DRAFT leaves the RELEASED sources untouched.
	_, err = repo.SaveDraft(ctx, src.ID, next.RevNo, c, "rnd")
	require.NoError(t, err)
	edited, err := repo.GetRevision(ctx, src.ID, next.RevNo)
	require.NoError(t, err)
	assert.Empty(t, sourcesByRef(edited)["ATY1"])
	old, err := repo.GetRevision(ctx, src.ID, 0)
	require.NoError(t, err)
	assertHeliosSources(t, old)

	// Duplicate copies the sources of the RELEASED revision.
	d, err := repo.Duplicate(ctx, src.ID, nil, "HELIOS-3", "", "rnd")
	require.NoError(t, err)
	dup, err := repo.GetRevision(ctx, d.ID, 0)
	require.NoError(t, err)
	assertHeliosSources(t, dup)
}

func TestKypMaterialSource_Constraints(t *testing.T) {
	db := newKypDB(t, "kyp_material_source_chk")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := context.Background()

	a := saveFixture(t, repo, "A-KYP", kypfixture.Helios2())
	b := saveFixture(t, repo, "B-KYP", kypfixture.Helios2())
	ra, err := repo.GetRevision(ctx, a.ID, 0)
	require.NoError(t, err)
	rb, err := repo.GetRevision(ctx, b.ID, 0)
	require.NoError(t, err)
	ins := func(rev, mat, src int64, ends int) error {
		_, err := db.ExecContext(ctx, `INSERT INTO kyp_material_source (revision_id, material_id, source_material_id, ends)
			VALUES ($1, $2, $3, $4)`, rev, mat, src, ends)
		return err
	}
	aty, poy := ra.Materials[3].ID, ra.Materials[0].ID
	assert.Error(t, ins(ra.ID, aty, aty, 1), "self reference")
	assert.Error(t, ins(ra.ID, aty, poy, 0), "ends >= 1")
	assert.Error(t, ins(ra.ID, aty, rb.Materials[0].ID, 1), "source from another revision")
	require.NoError(t, ins(ra.ID, aty, poy, 3))
	assert.Error(t, ins(ra.ID, aty, poy, 2), "same source twice")

	// Deleting the source material cascades.
	_, err = db.ExecContext(ctx, `DELETE FROM kyp_material WHERE material_id = $1`, poy)
	require.NoError(t, err)
	var n int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM kyp_material_source`).Scan(&n))
	assert.Zero(t, n)
}
