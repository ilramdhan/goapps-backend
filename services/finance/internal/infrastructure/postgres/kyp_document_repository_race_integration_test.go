// KYP document repository race tests (K005, K011). LOCAL PostgreSQL only; skipped
// unless INTEGRATION_TEST=true. Every call runs under a timeout context so a deadlock
// fails the test instead of hanging it.
package postgres_test

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp/kypfixture"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

// raceTimeout bounds every racing call: a lock cycle surfaces as DeadlineExceeded, not a hung test.
const raceTimeout = 30 * time.Second

func raceCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), raceTimeout)
	t.Cleanup(cancel)
	return ctx
}

// raceTimes runs fn n times at once, released together by a barrier, and returns the errors.
func raceTimes(n int, fn func(i int) error) []error {
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = fn(i)
		}()
	}
	close(start)
	wg.Wait()
	return errs
}

// countOK counts nil errors and fails on any error that is not one of the allowed domain errors
// (a deadline, an unmapped SQL error or a constraint name all fail here).
func countOK(t *testing.T, errs []error, allowed ...error) int {
	t.Helper()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		matched := false
		for _, a := range allowed {
			if errors.Is(err, a) {
				matched = true
				break
			}
		}
		assert.True(t, matched, "unexpected loser error: %v", err)
	}
	return ok
}

// requireRevisionInvariants checks, for one head, at most one DRAFT and one RELEASED,
// and rev_no unique and contiguous from 0.
func requireRevisionInvariants(t *testing.T, db *postgres.DB, kypID int64) {
	t.Helper()
	counts := statusCounts(t, db, kypID)
	assert.LessOrEqual(t, counts["DRAFT"], 1, "at most one DRAFT per head")
	assert.LessOrEqual(t, counts["RELEASED"], 1, "at most one RELEASED per head")
	rows, err := db.QueryContext(context.Background(), `SELECT rev_no FROM kyp_revision WHERE kyp_id = $1 ORDER BY rev_no`, kypID)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var nos []int
	for rows.Next() {
		var n int
		require.NoError(t, rows.Scan(&n))
		nos = append(nos, n)
	}
	require.NoError(t, rows.Err())
	require.True(t, sort.IntsAreSorted(nos))
	for i, n := range nos {
		assert.Equal(t, i, n, "rev_no unique and contiguous: %v", nos)
	}
}

func TestKypDocumentRepository_Race_ConcurrentRelease(t *testing.T) {
	db := newKypDB(t, "kyp_race_release")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := raceCtx(t)

	for round := range 3 {
		doc := readyDraft(t, repo, "RACE-REL-"+string(rune('A'+round)), kypfixture.Helios2())
		errs := raceTimes(6, func(int) error { _, err := repo.Release(ctx, doc.ID, 0, "rnd"); return err })
		ok := countOK(t, errs, kyp.ErrRevisionNotDraft) // losers see the revision already released
		assert.Equal(t, 1, ok, "exactly one release wins")
		assert.Equal(t, map[string]int{"RELEASED": 1}, statusCounts(t, db, doc.ID))
		requireRevisionInvariants(t, db, doc.ID)
	}

	// Releasing the same second draft at once: one wins, the old RELEASED becomes SUPERSEDED.
	doc := readyDraft(t, repo, "RACE-REL-NEXT", kypfixture.Stage())
	_, err := repo.Release(ctx, doc.ID, 0, "rnd")
	require.NoError(t, err)
	_, err = repo.CreateRevision(ctx, doc.ID, "rnd")
	require.NoError(t, err)
	errs := raceTimes(6, func(int) error { _, err := repo.Release(ctx, doc.ID, 1, "rnd"); return err })
	assert.Equal(t, 1, countOK(t, errs, kyp.ErrRevisionNotDraft))
	assert.Equal(t, map[string]int{"RELEASED": 1, "SUPERSEDED": 1}, statusCounts(t, db, doc.ID))
	requireRevisionInvariants(t, db, doc.ID)
}

func TestKypDocumentRepository_Race_ConcurrentCreateRevision(t *testing.T) {
	db := newKypDB(t, "kyp_race_newrev")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := raceCtx(t)

	doc := readyDraft(t, repo, "RACE-NEW", kypfixture.Helios2())
	_, err := repo.Release(ctx, doc.ID, 0, "rnd")
	require.NoError(t, err)

	errs := raceTimes(8, func(int) error { _, err := repo.CreateRevision(ctx, doc.ID, "rnd"); return err })
	// losers are told a draft exists, not a constraint name
	assert.Equal(t, 1, countOK(t, errs, kyp.ErrDraftExists), "exactly one new draft")
	assert.Equal(t, map[string]int{"RELEASED": 1, "DRAFT": 1}, statusCounts(t, db, doc.ID))
	requireRevisionInvariants(t, db, doc.ID)
}

// Release, save and delete of the same sole DRAFT at once. All three take the head lock, so
// the outcome is one of two consistent endings: a delete won (head gone, no release) or a
// release won (one RELEASED, nothing else). Never both, never neither.
func TestKypDocumentRepository_Race_ReleaseVsSaveVsDelete(t *testing.T) {
	db := newKypDB(t, "kyp_race_mixed")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := raceCtx(t)

	small := kypfixture.Liza()
	require.NoError(t, small.Normalize())
	helios := kypfixture.Helios2()
	require.NoError(t, helios.Normalize())

	for round := range 4 {
		doc := readyDraft(t, repo, "RACE-MIX-"+string(rune('A'+round)), kypfixture.Helios2())
		errs := raceTimes(6, func(i int) error {
			switch i % 3 {
			case 0:
				_, err := repo.Release(ctx, doc.ID, 0, "rnd")
				return err
			case 1:
				_, err := repo.SaveDraft(ctx, doc.ID, 0, small, "rnd")
				return err
			default:
				_, err := repo.DeleteDraft(ctx, doc.ID, 0, "rnd")
				return err
			}
		})
		var releaseErrs, saveErrs, deleteErrs []error
		for i, err := range errs {
			switch i % 3 {
			case 0:
				releaseErrs = append(releaseErrs, err)
			case 1:
				saveErrs = append(saveErrs, err)
			default:
				deleteErrs = append(deleteErrs, err)
			}
		}
		allowed := []error{kyp.ErrRevisionNotDraft, kyp.ErrKypNotFound}
		released := countOK(t, releaseErrs, allowed...)
		countOK(t, saveErrs, allowed...)
		deleted := countOK(t, deleteErrs, allowed...)

		assert.Equal(t, 1, released+deleted, "exactly one of release/delete wins (round %d)", round)
		counts := statusCounts(t, db, doc.ID)
		requireRevisionInvariants(t, db, doc.ID)
		if released == 1 {
			assert.Equal(t, map[string]int{"RELEASED": 1}, counts)
			rev, err := repo.GetRevision(ctx, doc.ID, 0)
			require.NoError(t, err)
			assert.NoError(t, kyp.ValidateGraph(rev.Materials, rev.Steps), "a released revision is a complete graph")
			assert.Contains(t, []int{len(helios.Steps), len(small.Steps)}, len(rev.Steps), "released content is one whole save, not a mix")
		} else {
			assert.Empty(t, counts, "the deleted sole draft takes its head with it")
			_, _, err := repo.Get(ctx, doc.ID)
			assert.ErrorIs(t, err, kyp.ErrKypNotFound)
		}
	}
}

// Duplicate (shared head lock) racing a save and a release of its source: every duplicate
// succeeds, and its copy is one whole version of the source (before or after the save).
func TestKypDocumentRepository_Race_DuplicateVsSaveVsRelease(t *testing.T) {
	db := newKypDB(t, "kyp_race_dup")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := raceCtx(t)

	small := kypfixture.Liza()
	require.NoError(t, small.Normalize())
	helios := kypfixture.Helios2()
	require.NoError(t, helios.Normalize())

	for round := range 3 {
		src := readyDraft(t, repo, "RACE-DUP-SRC-"+string(rune('A'+round)), kypfixture.Helios2())
		errs := raceTimes(8, func(i int) error {
			switch i % 4 {
			case 0:
				_, err := repo.Release(ctx, src.ID, 0, "rnd")
				return err
			case 1:
				_, err := repo.SaveDraft(ctx, src.ID, 0, small, "rnd")
				return err
			default:
				name := "RACE-DUP-" + string(rune('A'+round)) + string(rune('0'+i))
				_, err := repo.Duplicate(ctx, src.ID, nil, name, "race", "rnd")
				return err
			}
		})
		var releaseErrs, saveErrs, dupErrs []error
		for i, err := range errs {
			switch i % 4 {
			case 0:
				releaseErrs = append(releaseErrs, err)
			case 1:
				saveErrs = append(saveErrs, err)
			default:
				dupErrs = append(dupErrs, err)
			}
		}
		assert.Equal(t, 1, countOK(t, releaseErrs, kyp.ErrRevisionNotDraft), "one release wins")
		countOK(t, saveErrs, kyp.ErrRevisionNotDraft) // a save after the release loses
		assert.Equal(t, len(dupErrs), countOK(t, dupErrs), "duplicates never fail: the source stays readable")

		assert.Equal(t, map[string]int{"RELEASED": 1}, statusCounts(t, db, src.ID))
		requireRevisionInvariants(t, db, src.ID)

		list, _, err := repo.List(ctx, kyp.DocumentFilter{Search: "RACE-DUP-" + string(rune('A'+round)), Page: 1, PageSize: 50})
		require.NoError(t, err)
		copies := 0
		for _, d := range list {
			if d.ID == src.ID {
				continue
			}
			copies++
			assert.Equal(t, map[string]int{"DRAFT": 1}, statusCounts(t, db, d.ID), "a copy is one DRAFT rev 0")
			requireRevisionInvariants(t, db, d.ID)
			rev, err := repo.GetRevision(ctx, d.ID, 0)
			require.NoError(t, err)
			assert.NoError(t, kyp.ValidateGraph(rev.Materials, rev.Steps))
			assert.Contains(t, []int{len(helios.Steps), len(small.Steps)}, len(rev.Steps), "copy is one whole version of the source")
		}
		assert.Equal(t, 4, copies)
	}
}

// Release of the open DRAFT racing CreateRevision on the same head: a create before the
// release is told ErrDraftExists, a create after it opens the next DRAFT; the head never
// ends with two DRAFTs, two RELEASED, a repeated rev_no or a deadlock.
func TestKypDocumentRepository_Race_ReleaseVsCreateRevision(t *testing.T) {
	db := newKypDB(t, "kyp_race_rel_new")
	seedKypFixtureMasters(t, db)
	repo := postgres.NewKypDocumentRepository(db)
	ctx := raceCtx(t)

	for round := range 3 {
		doc := readyDraft(t, repo, "RACE-RN-"+string(rune('A'+round)), kypfixture.Helios2())
		_, err := repo.Release(ctx, doc.ID, 0, "rnd")
		require.NoError(t, err)
		_, err = repo.CreateRevision(ctx, doc.ID, "rnd") // DRAFT rev 1
		require.NoError(t, err)

		var releaseErrs, createErrs []error
		errs := raceTimes(8, func(i int) error {
			if i%2 == 0 {
				_, err := repo.Release(ctx, doc.ID, 1, "rnd")
				return err
			}
			_, err := repo.CreateRevision(ctx, doc.ID, "rnd")
			return err
		})
		for i, err := range errs {
			if i%2 == 0 {
				releaseErrs = append(releaseErrs, err)
			} else {
				createErrs = append(createErrs, err)
			}
		}
		assert.Equal(t, 1, countOK(t, releaseErrs, kyp.ErrRevisionNotDraft), "rev 1 is released exactly once")
		created := countOK(t, createErrs, kyp.ErrDraftExists)
		assert.LessOrEqual(t, created, 1, "at most one new draft")

		counts := statusCounts(t, db, doc.ID)
		assert.Equal(t, 1, counts["RELEASED"])
		assert.Equal(t, 1, counts["SUPERSEDED"])
		assert.Equal(t, created, counts["DRAFT"], "a DRAFT exists iff a create won after the release")
		requireRevisionInvariants(t, db, doc.ID)
	}
}
