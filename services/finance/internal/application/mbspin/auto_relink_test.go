package mbspin_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbspin"
	mbspindomain "github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

type spyRelinker struct{ shades [][]string }

func (s *spyRelinker) RelinkShadesAsync(_ context.Context, shades []string, _ string) {
	s.shades = append(s.shades, shades)
}

func TestDuplicateHandler_Handle_AutoRelinksCloneShade(t *testing.T) {
	mockRepo := new(MockRepository)
	spy := &spyRelinker{}
	handler := mbspin.NewDuplicateHandler(mockRepo, nil).WithAutoRelink(spy)
	ctx := context.Background()
	headID, sourceID, newID := uuid.New(), uuid.New(), uuid.New()

	mockRepo.On("GetByID", ctx, sourceID).Return(newTestSpin(t, headID, nil), nil)
	mockRepo.On("DuplicateSpin", ctx, mock.Anything).Return(mbspindomain.DuplicateOutput{NewSpinID: newID, HeadID: headID}, nil)
	clone := newTestSpin(t, headID, &sourceID)
	shade := "SH-01"
	require.NoError(t, clone.SetShade(&shade, nil, nil, "admin"))
	mockRepo.On("GetByID", ctx, newID).Return(clone, nil)

	_, err := handler.Handle(ctx, mbspin.DuplicateCommand{SourceSpinID: sourceID, ActorUserID: "admin"})
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"SH-01"}}, spy.shades)
}

func TestDuplicateHandler_Handle_NoShadeNoRelink(t *testing.T) {
	mockRepo := new(MockRepository)
	spy := &spyRelinker{}
	handler := mbspin.NewDuplicateHandler(mockRepo, nil).WithAutoRelink(spy)
	ctx := context.Background()
	headID, sourceID, newID := uuid.New(), uuid.New(), uuid.New()
	mockRepo.On("GetByID", ctx, sourceID).Return(newTestSpin(t, headID, nil), nil)
	mockRepo.On("DuplicateSpin", ctx, mock.Anything).Return(mbspindomain.DuplicateOutput{NewSpinID: newID}, nil)
	mockRepo.On("GetByID", ctx, newID).Return(newTestSpin(t, headID, &sourceID), nil)

	_, err := handler.Handle(ctx, mbspin.DuplicateCommand{SourceSpinID: sourceID, ActorUserID: "admin"})
	require.NoError(t, err)
	assert.Empty(t, spy.shades)
}
