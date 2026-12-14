package mbhead_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbhead"
	mbheaddomain "github.com/mutugading/goapps-backend/services/finance/internal/domain/mbhead"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

type fakeSupersedeReader struct {
	cands []mbspin.SupersedeCandidate
	err   error
	calls int
	shade string
	fg    int64
	head  uuid.UUID
}

func (f *fakeSupersedeReader) PreviewSupersede(_ context.Context, headID uuid.UUID, shade string, fg int64) ([]mbspin.SupersedeCandidate, error) {
	f.calls++
	f.head, f.shade, f.fg = headID, shade, fg
	return f.cands, f.err
}

func TestPreviewSupersedeHandler(t *testing.T) {
	ctx := context.Background()

	t.Run("always empty, never reads the reader, even with head FG", func(t *testing.T) {
		head, err := mbheaddomain.New(mbheaddomain.NewParams{MBCosting: "MB-SUP", ShadeCode: "S1", CreatedBy: "a"})
		require.NoError(t, err)
		fg := int64(7)
		require.NoError(t, head.SetFg(&fg, strPtr("ERP-7")))
		repo := new(MockRepository)
		repo.On("GetByID", ctx, head.ID()).Return(head, nil)
		r := &fakeSupersedeReader{cands: []mbspin.SupersedeCandidate{{OldSpinCode: "OLD-1"}}}
		got, err := mbhead.NewPreviewSupersedeHandler(repo, r).Handle(ctx, mbhead.PreviewSupersedeQuery{MbhID: head.ID()})
		require.NoError(t, err)
		assert.False(t, got.RequiresConfirmation)
		assert.Empty(t, got.Candidates)
		assert.Zero(t, r.calls)
	})

	t.Run("head not found propagates", func(t *testing.T) {
		id := uuid.New()
		repo := new(MockRepository)
		repo.On("GetByID", ctx, id).Return(nil, mbheaddomain.ErrNotFound)
		_, err := mbhead.NewPreviewSupersedeHandler(repo, &fakeSupersedeReader{}).Handle(ctx, mbhead.PreviewSupersedeQuery{MbhID: id})
		assert.ErrorIs(t, err, mbheaddomain.ErrNotFound)
	})
}
