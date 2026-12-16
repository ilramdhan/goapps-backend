package mbhead_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbhead"
)

type spyHeadRelinker struct{ heads []uuid.UUID }

func (s *spyHeadRelinker) RelinkHeadAsync(_ context.Context, id uuid.UUID, _ string) {
	s.heads = append(s.heads, id)
}

// Validate re-links the shades of the head's spins after a successful transition only.
func TestValidateHandler_Handle_AutoRelink(t *testing.T) {
	for name, tc := range map[string]struct {
		transErr error
		want     int
	}{"ok": {want: 1}, "failed": {transErr: assert.AnError}} {
		t.Run(name, func(t *testing.T) {
			mockRepo := new(MockRepository)
			mockParams := new(MockParamRepository)
			spy := &spyHeadRelinker{}
			handler := mbhead.NewValidateHandler(mockRepo, mockParams).WithAutoRelink(spy)
			ctx := context.Background()
			entity := costedApprovedHead(0)
			mockRepo.On("GetByID", ctx, entity.ID()).Return(entity, nil)
			mockParams.On("ListActive", ctx).Return(activeParamMasters(t), nil)
			mockRepo.On("TransitionWithAutoGen", ctx, entity.ID(), mock.Anything, mock.Anything,
				mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(tc.transErr)

			_, err := handler.Handle(ctx, mbhead.ValidateCommand{MbhID: entity.ID(), ActorUserID: "tester"})
			if tc.transErr != nil {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Len(t, spy.heads, tc.want)
			if tc.want == 1 {
				assert.Equal(t, entity.ID(), spy.heads[0])
			}
		})
	}
}

type headSpins []uuid.UUID

func (h headSpins) HeadSpinIDs(context.Context, uuid.UUID) ([]uuid.UUID, error) { return h, nil }

type chanSpinSync chan uuid.UUID

func (c chanSpinSync) TriggerSpinSync(_ context.Context, id uuid.UUID, _ string) error {
	c <- id
	return nil
}

// A re-validate (cost product exists) rewrites the root spin's LDR/cc: every live spin of
// the head gets a lookup sync; a first validate (no product yet) gets none.
func TestValidateHandler_RevalidateSpinSync(t *testing.T) {
	for name, tc := range map[string]struct {
		productID int64
		want      int
	}{"re-validate": {productID: 42, want: 2}, "first validate": {productID: 0, want: 0}} {
		t.Run(name, func(t *testing.T) {
			mockRepo := new(MockRepository)
			mockParams := new(MockParamRepository)
			spins := headSpins{uuid.New(), uuid.New()}
			sync := make(chanSpinSync, 4)
			handler := mbhead.NewValidateHandler(mockRepo, mockParams).WithLookupSyncTrigger(sync).WithRevalidateSpinSync(spins)
			ctx := context.Background()
			entity := costedApprovedHead(tc.productID)
			mockRepo.On("GetByID", ctx, entity.ID()).Return(entity, nil)
			mockParams.On("ListActive", ctx).Return(activeParamMasters(t), nil)
			mockRepo.On("TransitionWithAutoGen", ctx, entity.ID(), mock.Anything, mock.Anything,
				mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)

			_, err := handler.Handle(ctx, mbhead.ValidateCommand{MbhID: entity.ID(), ActorUserID: "tester"})
			require.NoError(t, err)
			var got []uuid.UUID
			for range tc.want {
				got = append(got, <-sync)
			}
			assert.ElementsMatch(t, []uuid.UUID(spins[:tc.want]), got)
			assert.Empty(t, sync)
		})
	}
}
