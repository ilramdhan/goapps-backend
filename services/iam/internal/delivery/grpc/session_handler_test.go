package grpc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	iamv1 "github.com/mutugading/goapps-backend/gen/iam/v1"
	"github.com/mutugading/goapps-backend/services/iam/internal/domain/session"
)

// stubSessionRepo serves GetActiveByUserID only; other methods panic via the nil embed.
type stubSessionRepo struct {
	session.Repository
	active *session.Session
}

func (s stubSessionRepo) GetActiveByUserID(_ context.Context, userID uuid.UUID) (*session.Session, error) {
	if s.active.UserID() != userID {
		panic("unexpected user")
	}
	return s.active, nil
}

// GetCurrentSession used to read a "session_id" context value no interceptor sets,
// so it always answered "not authenticated". It must resolve via the user ID.
func TestGetCurrentSession_ResolvesActiveSessionOfCaller(t *testing.T) {
	vh, err := NewValidationHelper()
	require.NoError(t, err)
	userID := uuid.New()
	active := session.NewSession(userID, "rt", "dev", "127.0.0.1", "goapps", time.Now().Add(time.Hour))
	h := NewSessionHandler(stubSessionRepo{active: active}, vh)

	ctx := context.WithValue(context.WithValue(context.Background(), UserIDKey, userID.String()), UsernameKey, "admin")
	resp, err := h.GetCurrentSession(ctx, &iamv1.GetCurrentSessionRequest{})
	require.NoError(t, err)
	require.True(t, resp.GetBase().GetIsSuccess(), resp.GetBase().GetMessage())
	require.Equal(t, active.ID().String(), resp.GetData().GetSessionId())
	require.Equal(t, "admin", resp.GetData().GetUsername())

	resp, err = h.GetCurrentSession(context.Background(), &iamv1.GetCurrentSessionRequest{})
	require.NoError(t, err)
	require.False(t, resp.GetBase().GetIsSuccess())
}
