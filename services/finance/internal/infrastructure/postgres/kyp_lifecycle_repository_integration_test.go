// KYP lifecycle integration tests (K005): release, reject, duplicate, delete.
// LOCAL PostgreSQL only; skipped unless INTEGRATION_TEST=true.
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

func TestKypDocumentRepository_ReleaseLifecycle(t *testing.T) {
	db := newKypDB(t, "kyp_lifecycle")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := context.Background()

	doc := readyDraft(t, repo, "HELIOS-2", kypfixture.Helios2())
	rel, err := repo.Release(ctx, doc.ID, 0, "rnd")
	require.NoError(t, err)
	assert.Equal(t, kyp.StatusReleased, rel.Status)
	assert.Equal(t, "rnd", rel.ReleasedBy)
	require.NotNil(t, rel.ReleasedAt)
	assert.Len(t, rel.Steps, len(kypfixture.Helios2().Steps))

	// RELEASED is immutable and cannot be released or deleted again.
	_, err = repo.SaveDraft(ctx, doc.ID, 0, kyp.Content{}, "rnd")
	assert.ErrorIs(t, err, kyp.ErrRevisionNotDraft)
	_, err = repo.Release(ctx, doc.ID, 0, "rnd")
	assert.ErrorIs(t, err, kyp.ErrRevisionNotDraft)
	_, err = repo.DeleteDraft(ctx, doc.ID, 0, "rnd")
	assert.ErrorIs(t, err, kyp.ErrRevisionNotDraft)
	_, err = repo.Release(ctx, doc.ID, 9, "rnd")
	assert.ErrorIs(t, err, kyp.ErrRevisionNotFound)
	_, err = repo.Release(ctx, 999999, 0, "rnd")
	assert.ErrorIs(t, err, kyp.ErrKypNotFound)

	// New revision: copy of the RELEASED one, as DRAFT rev 1; a second one is refused.
	rev1, err := repo.CreateRevision(ctx, doc.ID, "rnd2")
	require.NoError(t, err)
	assert.Equal(t, int32(1), rev1.RevNo)
	assert.Equal(t, kyp.StatusDraft, rev1.Status)
	assert.Nil(t, rev1.ReleasedAt)
	assert.Empty(t, rev1.ReleasedBy)
	assert.Equal(t, rel.Notes, rev1.Notes)
	assert.Equal(t, rel.Header, rev1.Header)
	assert.Equal(t, rel.Packing, rev1.Packing)
	require.Len(t, rev1.Steps, len(rel.Steps))
	for i, s := range rev1.Steps {
		w := rel.Steps[i]
		assert.Equal(t, w.Label, s.Label)
		assert.Equal(t, w.Inputs, s.Inputs)
		assert.Equal(t, w.Machines, s.Machines)
		assert.Equal(t, w.Params, s.Params)
		assert.Equal(t, w.TPM, s.TPM)
		assert.NotEqual(t, w.ID, s.ID, "a copy has its own rows")
	}
	require.Len(t, rev1.Materials, len(rel.Materials))
	assert.NoError(t, kyp.ValidateGraph(rev1.Materials, rev1.Steps))
	_, err = repo.CreateRevision(ctx, doc.ID, "rnd2")
	assert.ErrorIs(t, err, kyp.ErrDraftExists)

	// Editing the draft does not touch the RELEASED revision.
	small := kypfixture.Liza()
	require.NoError(t, small.Normalize())
	_, err = repo.SaveDraft(ctx, doc.ID, 1, small, "rnd2")
	require.NoError(t, err)
	still, err := repo.GetRevision(ctx, doc.ID, 0)
	require.NoError(t, err)
	assert.Len(t, still.Steps, len(rel.Steps))

	// Release rev 1: rev 0 becomes SUPERSEDED, one RELEASED remains.
	rel1, err := repo.Release(ctx, doc.ID, 1, "rnd3")
	require.NoError(t, err)
	assert.Equal(t, "rnd3", rel1.ReleasedBy)
	assert.Equal(t, map[string]int{"RELEASED": 1, "SUPERSEDED": 1}, statusCounts(t, db, doc.ID))
	old, err := repo.GetRevision(ctx, doc.ID, 0)
	require.NoError(t, err)
	assert.Equal(t, kyp.StatusSuperseded, old.Status)
	assert.Equal(t, "rnd", old.ReleasedBy, "the supersede keeps the original release stamp")
	require.NotNil(t, old.ReleasedAt)

	// The next revision copies the newest RELEASED (rev 1, LIZA content), not the SUPERSEDED one.
	rev2, err := repo.CreateRevision(ctx, doc.ID, "rnd")
	require.NoError(t, err)
	assert.Equal(t, int32(2), rev2.RevNo)
	assert.Len(t, rev2.Steps, 3)

	// Deleting the draft keeps the head and the released history.
	gone, err := repo.DeleteDraft(ctx, doc.ID, 2, "rnd")
	require.NoError(t, err)
	assert.False(t, gone)
	d, revs, err := repo.Get(ctx, doc.ID)
	require.NoError(t, err)
	assert.Equal(t, "HELIOS-2", d.Name)
	assert.Len(t, revs, 2)
	assert.False(t, d.HasDraft)
	_, err = repo.GetRevision(ctx, doc.ID, 2)
	assert.ErrorIs(t, err, kyp.ErrRevisionNotFound)
	var orphans int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM kyp_step s LEFT JOIN kyp_revision r ON r.revision_id = s.revision_id WHERE r.revision_id IS NULL)`).Scan(&orphans))
	assert.Zero(t, orphans)
	// rev_no is not reused by a deleted draft's neighbour: the next one is MAX+1 = 2 again (no gap risk).
	rev2b, err := repo.CreateRevision(ctx, doc.ID, "rnd")
	require.NoError(t, err)
	assert.Equal(t, int32(2), rev2b.RevNo)
}

func TestKypDocumentRepository_ReleaseRejections(t *testing.T) {
	db := newKypDB(t, "kyp_release_reject")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := context.Background()

	// An empty draft is valid to save, not to release (K004 review).
	empty, err := repo.Create(ctx, "EMPTY", kyp.Header{}, "rnd")
	require.NoError(t, err)
	_, err = repo.Release(ctx, empty.ID, 0, "rnd")
	assert.ErrorIs(t, err, kyp.ErrEmptyRevision)
	assert.Equal(t, map[string]int{"DRAFT": 1}, statusCounts(t, db, empty.ID))

	// A graph that became invalid in the database (service validation bypassed) is refused.
	doc := readyDraft(t, repo, "STAGE", kypfixture.Stage())
	_, err = db.ExecContext(ctx, `DELETE FROM kyp_step_input WHERE step_id = (
		SELECT s.step_id FROM kyp_step s JOIN kyp_revision r ON r.revision_id = s.revision_id
		WHERE r.kyp_id = $1 AND s.label = 'C') AND source_step_id IS NOT NULL`, doc.ID)
	require.NoError(t, err)
	_, err = repo.Release(ctx, doc.ID, 0, "rnd")
	assert.ErrorIs(t, err, kyp.ErrNotOneFinalStep)
	assert.Equal(t, map[string]int{"DRAFT": 1}, statusCounts(t, db, doc.ID), "a refused release changes nothing")

	// CreateRevision with no RELEASED revision (only a DRAFT exists) is refused as a draft conflict.
	_, err = repo.CreateRevision(ctx, doc.ID, "rnd")
	assert.ErrorIs(t, err, kyp.ErrDraftExists)
	_, err = repo.CreateRevision(ctx, 999999, "rnd")
	assert.ErrorIs(t, err, kyp.ErrKypNotFound)
}

func TestKypDocumentRepository_Duplicate(t *testing.T) {
	db := newKypDB(t, "kyp_duplicate")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := context.Background()

	src := readyDraft(t, repo, "HELIOS-1", kypfixture.Helios2())
	// Only a DRAFT exists: fallback to the newest revision.
	d, err := repo.Duplicate(ctx, src.ID, nil, "HELIOS-2", "dari HELIOS-1", "rnd")
	require.NoError(t, err)
	assert.Equal(t, "HELIOS-2", d.Name)
	assert.Equal(t, src.ID, d.DuplicatedFromID)
	assert.Equal(t, "HELIOS-1", d.DuplicatedFromName)
	assert.Equal(t, "dari HELIOS-1", d.DuplicateNote)
	assert.Equal(t, int32(0), d.LatestRevNo)
	assert.Equal(t, kyp.StatusDraft, d.LatestStatus)
	assert.Equal(t, int32(1), d.RevisionCount)
	copied, err := repo.GetRevision(ctx, d.ID, 0)
	require.NoError(t, err)
	assert.Equal(t, "HELIOS-2", copied.KypName)
	assert.Len(t, copied.Steps, len(kypfixture.Helios2().Steps))
	assert.NoError(t, kyp.ValidateGraph(copied.Materials, copied.Steps))

	// Name uniqueness is case-insensitive; a missing source or revision is reported.
	_, err = repo.Duplicate(ctx, src.ID, nil, "helios-2", "", "rnd")
	assert.ErrorIs(t, err, kyp.ErrKypNameExists)
	_, err = repo.Duplicate(ctx, 999999, nil, "NOPE", "", "rnd")
	assert.ErrorIs(t, err, kyp.ErrKypNotFound)
	nine := int32(9)
	_, err = repo.Duplicate(ctx, src.ID, &nine, "NOPE", "", "rnd")
	assert.ErrorIs(t, err, kyp.ErrRevisionNotFound)
	var heads int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM kyp_head`).Scan(&heads))
	assert.Equal(t, 2, heads, "failed duplicates leave no head behind")

	// Default source = newest RELEASED, even when a newer DRAFT exists; explicit rev_no 0 picks the old one.
	_, err = repo.Release(ctx, src.ID, 0, "rnd")
	require.NoError(t, err)
	_, err = repo.CreateRevision(ctx, src.ID, "rnd")
	require.NoError(t, err)
	small := kypfixture.Liza()
	require.NoError(t, small.Normalize())
	_, err = repo.SaveDraft(ctx, src.ID, 1, small, "rnd")
	require.NoError(t, err)
	d2, err := repo.Duplicate(ctx, src.ID, nil, "FROM-RELEASED", "", "rnd")
	require.NoError(t, err)
	assert.Empty(t, d2.DuplicateNote)
	r2, err := repo.GetRevision(ctx, d2.ID, 0)
	require.NoError(t, err)
	assert.Len(t, r2.Steps, len(kypfixture.Helios2().Steps), "copied the RELEASED rev 0, not the newer LIZA draft")
	one := int32(1)
	d3, err := repo.Duplicate(ctx, src.ID, &one, "FROM-DRAFT", "x", "rnd")
	require.NoError(t, err)
	r3, err := repo.GetRevision(ctx, d3.ID, 0)
	require.NoError(t, err)
	assert.Len(t, r3.Steps, 3, "explicit revision 1 = the LIZA draft")
	assert.Equal(t, kyp.StatusDraft, r3.Status, "a copy always starts as DRAFT")

	// The source may be deleted later: the copy keeps existing and its origin is cleared (ON DELETE SET NULL).
	_, err = db.ExecContext(ctx, `DELETE FROM kyp_head WHERE kyp_id = $1`, src.ID)
	require.NoError(t, err)
	got, _, err := repo.Get(ctx, d.ID)
	require.NoError(t, err)
	assert.Zero(t, got.DuplicatedFromID)
}

func TestKypDocumentRepository_DeleteDraft(t *testing.T) {
	db := newKypDB(t, "kyp_delete_draft")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := context.Background()

	// Sole DRAFT: the head goes with it, with all content.
	solo := readyDraft(t, repo, "SOLO", kypfixture.Belmont())
	gone, err := repo.DeleteDraft(ctx, solo.ID, 0, "rnd")
	require.NoError(t, err)
	assert.True(t, gone)
	_, _, err = repo.Get(ctx, solo.ID)
	assert.ErrorIs(t, err, kyp.ErrKypNotFound)
	var rows int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM kyp_revision) + (SELECT COUNT(*) FROM kyp_step) + (SELECT COUNT(*) FROM kyp_material)`).Scan(&rows))
	assert.Zero(t, rows)
	_, err = repo.DeleteDraft(ctx, solo.ID, 0, "rnd")
	assert.ErrorIs(t, err, kyp.ErrKypNotFound)

	// DRAFT next to a RELEASED revision: only the draft goes, the head survives.
	doc := readyDraft(t, repo, "KEEP", kypfixture.Liza())
	_, err = repo.Release(ctx, doc.ID, 0, "rnd")
	require.NoError(t, err)
	_, err = repo.CreateRevision(ctx, doc.ID, "rnd")
	require.NoError(t, err)
	gone, err = repo.DeleteDraft(ctx, doc.ID, 1, "rnd")
	require.NoError(t, err)
	assert.False(t, gone)
	assert.Equal(t, map[string]int{"RELEASED": 1}, statusCounts(t, db, doc.ID))
	_, err = repo.DeleteDraft(ctx, doc.ID, 5, "rnd")
	assert.ErrorIs(t, err, kyp.ErrRevisionNotFound)

	// A head whose only revision is SUPERSEDED/RELEASED can never be deleted through DeleteDraft,
	// and a draft left next to a SUPERSEDED-only history keeps the head.
	_, err = repo.CreateRevision(ctx, doc.ID, "rnd")
	require.NoError(t, err)
	_, err = repo.Release(ctx, doc.ID, 1, "rnd")
	require.NoError(t, err)
	_, err = repo.DeleteDraft(ctx, doc.ID, 0, "rnd")
	assert.ErrorIs(t, err, kyp.ErrRevisionNotDraft, "rev 0 is SUPERSEDED")
	_, err = repo.DeleteDraft(ctx, doc.ID, 1, "rnd")
	assert.ErrorIs(t, err, kyp.ErrRevisionNotDraft, "rev 1 is RELEASED")
	_, _, err = repo.Get(ctx, doc.ID)
	assert.NoError(t, err, "the head with released history is never hard-deleted")
}
