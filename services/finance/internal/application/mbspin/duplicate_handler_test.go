// Package mbspin_test provides unit tests for the MB Spin duplicate handler.
package mbspin_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbspin"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbcrosssection"
	mbspindomain "github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

// newTestSpin builds a minimal valid mbspin.Entity for duplicate-handler tests,
// optionally hydrating it with a parent lineage.
func newTestSpin(t *testing.T, headID uuid.UUID, parentSpinID *uuid.UUID) *mbspindomain.Entity {
	t.Helper()
	entity, err := mbspindomain.New(
		headID, "Spin Alpha", nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, "admin",
	)
	require.NoError(t, err)
	entity.HydrateLineage(mbspindomain.Lineage{ParentSpinID: parentSpinID})
	return entity
}

func TestDuplicateHandler_Handle(t *testing.T) {
	t.Run("error - source already has a parent, rejected before any write", func(t *testing.T) {
		mockRepo := new(MockRepository)
		handler := mbspin.NewDuplicateHandler(mockRepo, nil)
		ctx := context.Background()

		headID := uuid.New()
		sourceID := uuid.New()
		grandparentID := uuid.New()
		source := newTestSpin(t, headID, &grandparentID)

		mockRepo.On("GetByID", ctx, sourceID).Return(source, nil)

		result, err := handler.Handle(ctx, mbspin.DuplicateCommand{
			SourceSpinID: sourceID,
			ActorUserID:  "admin",
		})

		assert.Nil(t, result)
		assert.ErrorIs(t, err, mbspindomain.ErrAlreadyDuplicated)
		mockRepo.AssertNotCalled(t, "DuplicateSpin", mock.Anything, mock.Anything)
		mockRepo.AssertExpectations(t)
	})

	t.Run("success - root spin (no parent) may be duplicated", func(t *testing.T) {
		mockRepo := new(MockRepository)
		handler := mbspin.NewDuplicateHandler(mockRepo, nil)
		ctx := context.Background()

		headID := uuid.New()
		sourceID := uuid.New()
		newID := uuid.New()
		source := newTestSpin(t, headID, nil)

		mockRepo.On("GetByID", ctx, sourceID).Return(source, nil)
		mockRepo.On("DuplicateSpin", ctx, mock.MatchedBy(func(in mbspindomain.DuplicateInput) bool {
			return in.SourceSpinID == sourceID && in.ActorUserID == "admin"
		})).Return(
			mbspindomain.DuplicateOutput{
				NewSpinID:    newID,
				ParentSpinID: sourceID,
				HeadID:       headID,
				MgtName:      "Spin Alpha (copy)",
			}, nil,
		)
		clone := newTestSpin(t, headID, &sourceID)
		mockRepo.On("GetByID", ctx, newID).Return(clone, nil)

		result, err := handler.Handle(ctx, mbspin.DuplicateCommand{
			SourceSpinID: sourceID,
			ActorUserID:  "admin",
		})

		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, newID, result.Output.NewSpinID)
		mockRepo.AssertExpectations(t)
	})

	t.Run("error - non-positive LDR rejected before any write", func(t *testing.T) {
		mockRepo := new(MockRepository)
		handler := mbspin.NewDuplicateHandler(mockRepo, nil)
		ctx := context.Background()
		sourceID := uuid.New()
		mockRepo.On("GetByID", ctx, sourceID).Return(newTestSpin(t, uuid.New(), nil), nil)

		zero := 0.0
		result, err := handler.Handle(ctx, mbspin.DuplicateCommand{SourceSpinID: sourceID, ActorUserID: "admin", RunLDRPct: &zero})

		assert.Nil(t, result)
		assert.ErrorIs(t, err, mbspindomain.ErrInvalidDuplicateLDR)
		mockRepo.AssertNotCalled(t, "DuplicateSpin", mock.Anything, mock.Anything)
	})

	t.Run("success - LDR is passed through to the repository", func(t *testing.T) {
		mockRepo := new(MockRepository)
		handler := mbspin.NewDuplicateHandler(mockRepo, nil)
		ctx := context.Background()
		headID, sourceID, newID := uuid.New(), uuid.New(), uuid.New()
		ldr := 0.1234

		mockRepo.On("GetByID", ctx, sourceID).Return(newTestSpin(t, headID, nil), nil)
		mockRepo.On("DuplicateSpin", ctx, mock.MatchedBy(func(in mbspindomain.DuplicateInput) bool {
			return in.RunLDRPct != nil && *in.RunLDRPct == ldr && in.RequireLiveHead
		})).Return(mbspindomain.DuplicateOutput{NewSpinID: newID, ParentSpinID: sourceID, HeadID: headID}, nil)
		mockRepo.On("GetByID", ctx, newID).Return(newTestSpin(t, headID, &sourceID), nil)

		_, err := handler.Handle(ctx, mbspin.DuplicateCommand{SourceSpinID: sourceID, ActorUserID: "admin", RunLDRPct: &ldr, RequireLiveHead: true})
		require.NoError(t, err)
		mockRepo.AssertExpectations(t)
	})

	t.Run("success - command without the flag does not require a live head", func(t *testing.T) {
		mockRepo := new(MockRepository)
		handler := mbspin.NewDuplicateHandler(mockRepo, nil)
		ctx := context.Background()
		headID, sourceID, newID := uuid.New(), uuid.New(), uuid.New()

		mockRepo.On("GetByID", ctx, sourceID).Return(newTestSpin(t, headID, nil), nil)
		mockRepo.On("DuplicateSpin", ctx, mock.MatchedBy(func(in mbspindomain.DuplicateInput) bool {
			return !in.RequireLiveHead
		})).Return(mbspindomain.DuplicateOutput{NewSpinID: newID, ParentSpinID: sourceID, HeadID: headID}, nil)
		mockRepo.On("GetByID", ctx, newID).Return(newTestSpin(t, headID, &sourceID), nil)

		_, err := handler.Handle(ctx, mbspin.DuplicateCommand{SourceSpinID: sourceID, ActorUserID: "admin"})
		require.NoError(t, err)
		mockRepo.AssertExpectations(t)
	})
}

// fakeCrossSections serves mbcrosssection rows by code (nil map entry => not found).
type fakeCrossSections map[string]bool // code -> isActive

func (f fakeCrossSections) GetByCode(_ context.Context, code string) (*mbcrosssection.Entity, error) {
	active, ok := f[code]
	if !ok {
		return nil, mbcrosssection.ErrNotFound
	}
	return mbcrosssection.Reconstruct("id-"+code, code, code, "", 1, active, "", "", "", "", "", ""), nil
}

// newLDRSpin builds a root source spin with denier/filament and a calculated LDR.
func newLDRSpin(t *testing.T, headID uuid.UUID, den *float64, fil *int, calc *float64) *mbspindomain.Entity {
	t.Helper()
	e, err := mbspindomain.New(headID, "Spin LDR", nil, nil, den, fil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, "admin")
	require.NoError(t, err)
	adj := -0.1
	e.HydrateShadeAndLDR(mbspindomain.ShadeAndLDR{LDRType: mbspindomain.LDRTypeCalculated, LDRCalculatedPct: calc, LDRAdjustmentPct: &adj})
	return e
}

func TestDuplicateHandler_CrossSectionAndScale(t *testing.T) {
	ctx := context.Background()
	f64 := func(v float64) *float64 { return &v }
	i := func(v int) *int { return &v }
	str := func(v string) *string { return &v }

	// run executes one duplicate and returns the DuplicateInput the repo saw.
	run := func(t *testing.T, src *mbspindomain.Entity, cmd mbspin.DuplicateCommand) (mbspindomain.DuplicateInput, error) {
		t.Helper()
		repo := new(MockRepository)
		h := mbspin.NewDuplicateHandler(repo, nil).WithCrossSections(fakeCrossSections{"TBL": true, "OLD": false})
		sourceID, newID := uuid.New(), uuid.New()
		var got mbspindomain.DuplicateInput
		repo.On("GetByID", ctx, sourceID).Return(src, nil)
		repo.On("DuplicateSpin", ctx, mock.Anything).Run(func(a mock.Arguments) {
			got = a.Get(1).(mbspindomain.DuplicateInput)
		}).Return(mbspindomain.DuplicateOutput{NewSpinID: newID, ParentSpinID: sourceID, HeadID: src.HeadID()}, nil).Maybe()
		repo.On("GetByID", ctx, newID).Return(src, nil).Maybe()
		cmd.SourceSpinID, cmd.ActorUserID = sourceID, "admin"
		_, err := h.Handle(ctx, cmd)
		if err != nil {
			repo.AssertNotCalled(t, "DuplicateSpin", mock.Anything, mock.Anything)
		}
		return got, err
	}
	head := uuid.New()

	t.Run("valid override is trimmed and passed", func(t *testing.T) {
		in, err := run(t, newLDRSpin(t, head, nil, nil, nil), mbspin.DuplicateCommand{CrossSection: str("  TBL ")})
		require.NoError(t, err)
		require.NotNil(t, in.CrossSection)
		assert.Equal(t, "TBL", *in.CrossSection)
	})
	t.Run("empty override keeps source", func(t *testing.T) {
		in, err := run(t, newLDRSpin(t, head, nil, nil, nil), mbspin.DuplicateCommand{CrossSection: str("   ")})
		require.NoError(t, err)
		assert.Nil(t, in.CrossSection)
	})
	for _, code := range []string{"NOPE", "OLD"} {
		t.Run("unknown or inactive override rejected: "+code, func(t *testing.T) {
			_, err := run(t, newLDRSpin(t, head, nil, nil, nil), mbspin.DuplicateCommand{CrossSection: str(code)})
			assert.ErrorIs(t, err, mbspindomain.ErrInvalidCrossSection)
		})
	}

	t.Run("golden scale 380/144@1.76 -> 760/216", func(t *testing.T) {
		in, err := run(t, newLDRSpin(t, head, f64(380), i(144), f64(1.76)),
			mbspin.DuplicateCommand{Denier: f64(760), Filament: i(216)})
		require.NoError(t, err)
		require.NotNil(t, in.LDRCalculatedPct)
		assert.InDelta(t, 1.524204710660612, *in.LDRCalculatedPct, 1e-12)
		assert.Nil(t, in.RunLDRPct)
	})
	t.Run("missing denier/filament => no scaled value (repo copies source)", func(t *testing.T) {
		in, err := run(t, newLDRSpin(t, head, nil, i(144), f64(1.76)), mbspin.DuplicateCommand{Denier: f64(760)})
		require.NoError(t, err)
		assert.Nil(t, in.LDRCalculatedPct)
	})
	t.Run("explicit RunLDRPct skips scaling", func(t *testing.T) {
		in, err := run(t, newLDRSpin(t, head, f64(380), i(144), f64(1.76)),
			mbspin.DuplicateCommand{Denier: f64(760), Filament: i(216), RunLDRPct: f64(0.5)})
		require.NoError(t, err)
		assert.Nil(t, in.LDRCalculatedPct)
		assert.InDelta(t, 0.5, *in.RunLDRPct, 1e-12)
	})
}
