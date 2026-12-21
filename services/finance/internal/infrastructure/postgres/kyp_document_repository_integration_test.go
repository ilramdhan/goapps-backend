// KYP document repository integration tests (K004). LOCAL PostgreSQL only, via
// internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp/kypfixture"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

// seedKypFixtureMasters adds the masters the PDF fixtures use beyond the K002 seed
// (process/material types, classification-less rows, machines).
func seedKypFixtureMasters(t *testing.T, db *postgres.DB) {
	t.Helper()
	ctx := context.Background()
	_, err := db.ExecContext(ctx, `
		INSERT INTO kyp_process_type (code, name, created_by) VALUES
			('CARPET_TWISTER', 'Carpet Twister', 't'), ('ASSEMBLY_WINDER', 'Assembly Winder', 't'), ('WASHING', 'Washing', 't')
		ON CONFLICT (code) DO NOTHING;
		INSERT INTO kyp_material_type (code, name, created_by) VALUES ('LOW_MELT_YARN', 'LOW MELT YARN', 't')
		ON CONFLICT (code) DO NOTHING;`)
	require.NoError(t, err)
	for id, code := range kypfixture.Machines {
		_, err := db.ExecContext(ctx, `INSERT INTO mst_machine (mc_id, mc_code, mc_name, created_by) VALUES ($1, $2, $2, 't')`, id, code)
		require.NoError(t, err)
	}
}

// err2str returns the error text of a SaveDraft call.
func err2str(_ *kyp.Revision, err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// canonDecimal drops trailing fractional zeros ("2.0" -> "2"), the form NUMERIC reads back in.
func canonDecimal(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

func saveFixture(t *testing.T, repo *postgres.KypDocumentRepository, name string, c kyp.Content) *kyp.Document {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, c.Normalize(), name)
	doc, err := repo.Create(ctx, name, kyp.Header{}, "rnd")
	require.NoError(t, err, name)
	_, err = repo.SaveDraft(ctx, doc.ID, 0, c, "rnd")
	require.NoError(t, err, name)
	return doc
}

func TestKypDocumentRepository_SaveAndGet_AllPDFs(t *testing.T) {
	db := newKypDB(t, "kyp_document_all")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := context.Background()

	for name, c := range kypfixture.All() {
		t.Run(name, func(t *testing.T) {
			doc := saveFixture(t, repo, name, c)
			want := c
			require.NoError(t, want.Normalize())
			got, err := repo.GetRevision(ctx, doc.ID, 0)
			require.NoError(t, err)
			assert.Equal(t, kyp.StatusDraft, got.Status)
			assert.Equal(t, name, got.KypName)
			require.Len(t, got.Materials, len(want.Materials))
			require.Len(t, got.Steps, len(want.Steps))
			assert.Equal(t, canonDecimal(want.Packing.PackingWeightKg), got.Packing.PackingWeightKg, "decimals read back without trailing zeros")
			assert.Equal(t, want.Header.DevelopmentDate, got.Header.DevelopmentDate)
			assert.Equal(t, want.Header.ClassificationCode, got.Header.ClassificationCode)
			for i, s := range got.Steps {
				w := want.Steps[i]
				assert.Equal(t, w.Label, s.Label)
				assert.Equal(t, w.TPM, s.TPM)
				assert.Equal(t, w.TwistDirection, s.TwistDirection)
				assert.Equal(t, len(w.Inputs), len(s.Inputs), s.Label)
				assert.Equal(t, len(w.Params), len(s.Params), s.Label)
				assert.Equal(t, len(w.Machines), len(s.Machines), s.Label)
			}
			// The graph read back is still valid (round trip keeps the refs).
			assert.NoError(t, kyp.ValidateGraph(got.Materials, got.Steps))
		})
	}
}

func TestKypDocumentRepository_Helios2_Details(t *testing.T) {
	db := newKypDB(t, "kyp_document_helios")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := context.Background()

	doc := saveFixture(t, repo, "HELIOS-2", kypfixture.Helios2())
	got, err := repo.GetRevision(ctx, doc.ID, 0)
	require.NoError(t, err)
	assert.Equal(t, "Dopedyed", got.Header.ClassificationName)
	assert.Equal(t, "ATY 1800/432 ALIMA GY + GUNMETAL GY", got.Materials[3].DisplayName())
	assert.Equal(t, "BASE POY", got.Materials[0].MaterialTypeName)
	b := got.Steps[1]
	require.Len(t, b.Inputs, 2)
	assert.Equal(t, kyp.SourceMaterial, b.Inputs[0].SourceType)
	assert.Equal(t, "ATY3", b.Inputs[0].SourceRef)
	assert.Equal(t, kyp.PositionTop, b.Inputs[0].Position)
	assert.Equal(t, kyp.SourceStep, b.Inputs[1].SourceType)
	assert.Equal(t, "A", b.Inputs[1].SourceRef)
	assert.Equal(t, kyp.PositionBottom, b.Inputs[1].Position)
	require.Len(t, got.Steps[2].Machines, 1)
	assert.Equal(t, "TVP-3", got.Steps[2].Machines[0].MachineCode)
	assert.Equal(t, "TRIAL WE USED POY 250/36 WITH DOUBLE CREAL PROCESS", got.Notes)
	assert.Equal(t, "rnd", *got.UpdatedBy)
}

func TestKypDocumentRepository_MachinesOrderedByCode(t *testing.T) {
	db := newKypDB(t, "kyp_document_machines")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)

	// LIZA stores TVP-3 before MCD-3; the read orders by mc_code.
	doc := saveFixture(t, repo, "LIZA", kypfixture.Liza())
	got, err := repo.GetRevision(context.Background(), doc.ID, 0)
	require.NoError(t, err)
	codes := []string{}
	for _, m := range got.Steps[2].Machines {
		codes = append(codes, m.MachineCode)
	}
	assert.Equal(t, []string{"MCD-3", "TVP-3"}, codes)
}

func TestKypDocumentRepository_SaveReplacesWhole(t *testing.T) {
	db := newKypDB(t, "kyp_document_replace")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := context.Background()

	doc := saveFixture(t, repo, "BELMONT", kypfixture.Belmont())
	small := kypfixture.Liza()
	require.NoError(t, small.Normalize())
	saved, err := repo.SaveDraft(ctx, doc.ID, 0, small, "rnd2")
	require.NoError(t, err)
	assert.Len(t, saved.Steps, 3, "SaveDraft returns the revision read in its transaction")
	got, err := repo.GetRevision(ctx, doc.ID, 0)
	require.NoError(t, err)
	assert.Len(t, got.Materials, 2)
	assert.Len(t, got.Steps, 3)
	var orphans int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM kyp_step_input i JOIN kyp_revision r ON r.revision_id = i.revision_id WHERE r.kyp_id = $1) +
		(SELECT COUNT(*) FROM kyp_step_param p JOIN kyp_step s ON s.step_id = p.step_id JOIN kyp_revision r ON r.revision_id = s.revision_id WHERE r.kyp_id = $1)`,
		doc.ID).Scan(&orphans))
	assert.Equal(t, 3, orphans, "only LIZA's 3 inputs remain, no params")

	// Saving an empty content clears everything.
	_, err = repo.SaveDraft(ctx, doc.ID, 0, kyp.Content{}, "rnd2")
	require.NoError(t, err)
	got, err = repo.GetRevision(ctx, doc.ID, 0)
	require.NoError(t, err)
	assert.Empty(t, got.Materials)
	assert.Empty(t, got.Steps)
}

func TestKypDocumentRepository_SaveErrors(t *testing.T) {
	db := newKypDB(t, "kyp_document_errors")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := context.Background()

	doc := saveFixture(t, repo, "STAGE", kypfixture.Stage())

	_, err := repo.SaveDraft(ctx, 999999, 0, kyp.Content{}, "x")
	assert.ErrorIs(t, err, kyp.ErrKypNotFound)
	_, err = repo.SaveDraft(ctx, doc.ID, 5, kyp.Content{}, "x")
	assert.ErrorIs(t, err, kyp.ErrRevisionNotFound)

	// Unknown master code -> ErrUnknownMasterCode, and the transaction rolls back.
	bad := kypfixture.Stage()
	require.NoError(t, bad.Normalize())
	bad.Steps[0].ProcessTypeCode = "NOPE"
	_, err = repo.SaveDraft(ctx, doc.ID, 0, bad, "x")
	assert.ErrorIs(t, err, kyp.ErrUnknownMasterCode)
	got, err := repo.GetRevision(ctx, doc.ID, 0)
	require.NoError(t, err)
	assert.NotContains(t, err2str(repo.SaveDraft(ctx, doc.ID, 0, bad, "x")), "fkey", "no constraint names to clients")
	assert.Len(t, got.Steps, 5, "failed save left the previous content")
	assert.Equal(t, "AUTOCLAVE", got.Steps[0].ProcessTypeCode)

	// A RELEASED revision is immutable (release itself is K005; set the state directly).
	_, err = db.ExecContext(ctx, `UPDATE kyp_revision SET status = 'RELEASED', released_at = NOW(), released_by = 'rnd'
		WHERE kyp_id = $1 AND rev_no = 0`, doc.ID)
	require.NoError(t, err)
	_, err = repo.SaveDraft(ctx, doc.ID, 0, kyp.Content{}, "x")
	assert.ErrorIs(t, err, kyp.ErrRevisionNotDraft)
}

func TestKypDocumentRepository_CreateListGet(t *testing.T) {
	db := newKypDB(t, "kyp_document_list")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := context.Background()

	for _, name := range []string{"HELIOS-2", "STAGE", "BELMONT", "LIZA"} {
		saveFixture(t, repo, name, kypfixture.All()[name])
	}
	_, err := repo.Create(ctx, "helios-2", kyp.Header{}, "rnd")
	assert.ErrorIs(t, err, kyp.ErrKypNameExists, "names are unique case-insensitively")

	created, err := repo.Create(ctx, "NEW-1", kyp.Header{ClassificationCode: "DOPEDYED", CustomerCode: "C001",
		CustomerName: "SNAP", DevelopmentDate: "2026-12-18"}, "rnd")
	require.NoError(t, err)
	assert.Equal(t, int32(0), created.LatestRevNo)
	assert.Equal(t, kyp.StatusDraft, created.LatestStatus)
	assert.True(t, created.HasDraft)
	assert.Equal(t, int32(1), created.RevisionCount)
	assert.Equal(t, "Dopedyed", created.ClassificationName)
	assert.Equal(t, "2026-12-18", created.DevelopmentDate)

	_, err = repo.Create(ctx, "BAD-CLASS", kyp.Header{ClassificationCode: "NOPE"}, "rnd")
	assert.ErrorIs(t, err, kyp.ErrUnknownMasterCode)

	list := func(f kyp.DocumentFilter) []string {
		t.Helper()
		f.Normalize()
		items, total, err := repo.List(ctx, f)
		require.NoError(t, err)
		names := make([]string, 0, len(items))
		for _, d := range items {
			names = append(names, d.Name)
		}
		assert.Equal(t, int64(len(names)), total)
		sort.Strings(names)
		return names
	}
	assert.Len(t, list(kyp.DocumentFilter{PageSize: 100}), 5)
	assert.Equal(t, []string{"HELIOS-2"}, list(kyp.DocumentFilter{Search: "ttm 5400"}), "search by product description")
	assert.Equal(t, []string{"STAGE"}, list(kyp.DocumentFilter{Search: "sta"}), "search by name")
	assert.Equal(t, []string{"HELIOS-2", "NEW-1"}, list(kyp.DocumentFilter{ClassificationCode: "dopedyed"}))
	assert.Equal(t, []string{"BELMONT"}, list(kyp.DocumentFilter{Customer: "inte"}), "partial customer name")
	assert.Equal(t, []string{"NEW-1"}, list(kyp.DocumentFilter{Customer: "c001"}), "customer code")
	assert.Len(t, list(kyp.DocumentFilter{Status: kyp.StatusDraft}), 5)
	assert.Empty(t, list(kyp.DocumentFilter{Status: kyp.StatusReleased}))

	// Paging + sort by name.
	f := kyp.DocumentFilter{Page: 2, PageSize: 2, SortBy: "name", SortOrder: "asc"}
	f.Normalize()
	page, total, err := repo.List(ctx, f)
	require.NoError(t, err)
	assert.Equal(t, int64(5), total)
	require.Len(t, page, 2)
	assert.Equal(t, "LIZA", page[0].Name)
	assert.Equal(t, "NEW-1", page[1].Name)

	d, revs, err := repo.Get(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, "NEW-1", d.Name)
	require.Len(t, revs, 1)
	assert.Equal(t, kyp.StatusDraft, revs[0].Status)
	assert.Nil(t, revs[0].ReleasedAt)

	_, _, err = repo.Get(ctx, 999999)
	assert.ErrorIs(t, err, kyp.ErrKypNotFound)
	_, err = repo.GetRevision(ctx, created.ID, 3)
	assert.ErrorIs(t, err, kyp.ErrRevisionNotFound)
}

// readyDraft creates a KYP whose DRAFT rev 0 holds the given fixture content.
func readyDraft(t *testing.T, repo *postgres.KypDocumentRepository, name string, c kyp.Content) *kyp.Document {
	t.Helper()
	return saveFixture(t, repo, name, c)
}

func statusCounts(t *testing.T, db *postgres.DB, kypID int64) map[string]int {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `SELECT status, COUNT(*) FROM kyp_revision WHERE kyp_id = $1 GROUP BY status`, kypID)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		require.NoError(t, rows.Scan(&s, &n))
		out[s] = n
	}
	require.NoError(t, rows.Err())
	return out
}

// TestKypDocumentRepository_SaveRejectsRetiredMasters: FKs accept a soft-deleted machine and an
// inactive master, so SaveDraft checks them itself (KD-08) and leaves the old content untouched.
func TestKypDocumentRepository_SaveRejectsRetiredMasters(t *testing.T) {
	db := newKypDB(t, "kyp_document_retired")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := context.Background()

	doc := saveFixture(t, repo, "HELIOS-2", kypfixture.Helios2())
	before, err := repo.GetRevision(ctx, doc.ID, 0)
	require.NoError(t, err)

	// Cumulative on purpose: each case retires one more master that SaveDraft checks earlier than
	// the ones retired before (machine, process, material, classification), so the error names it.
	cases := []struct {
		name  string
		retir string
		field string
	}{
		{"machine soft-deleted", `UPDATE mst_machine SET deleted_at = NOW() WHERE mc_id = '` + kypfixture.MachineTVP3 + `'`, "machine_id"},
		{"process type inactive", `UPDATE kyp_process_type SET is_active = FALSE WHERE code = 'SUPERBA_HEATSET'`, "process_type_code"},
		{"material type inactive", `UPDATE kyp_material_type SET is_active = FALSE WHERE code IN (SELECT material_type_code FROM kyp_material)`, "material_type_code"},
		{"classification inactive", `UPDATE kyp_classification SET is_active = FALSE WHERE code = 'DOPEDYED'`, "classification_code"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := kypfixture.Helios2()
			require.NoError(t, c.Normalize())
			_, err := db.ExecContext(ctx, tc.retir)
			require.NoError(t, err)

			_, err = repo.SaveDraft(ctx, doc.ID, 0, c, "x")
			require.ErrorIs(t, err, kyp.ErrUnknownMasterCode)
			assert.Contains(t, err.Error(), tc.field, "error names the field")

			got, err := repo.GetRevision(ctx, doc.ID, 0)
			require.NoError(t, err)
			assert.Len(t, got.Steps, len(before.Steps), "failed save left the previous content")
			assert.Len(t, got.Materials, len(before.Materials))
		})
	}
}
