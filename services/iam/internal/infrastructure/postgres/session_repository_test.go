package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/iam/internal/domain/session"
	"github.com/mutugading/goapps-backend/services/iam/internal/domain/shared"
	"github.com/mutugading/goapps-backend/services/iam/internal/domain/user"
	"github.com/mutugading/goapps-backend/services/iam/internal/infrastructure/postgres"
)

func TestSessionRepository_Revocation(t *testing.T) {
	db := setupTestDB(t)
	repo := postgres.NewSessionRepository(db)
	ctx := context.Background()

	suffix := uniqueSuffix()
	u, err := user.NewUser("sess_"+suffix, "sess_"+suffix+"@example.com", "hash", "integration-test")
	require.NoError(t, err)
	t.Cleanup(func() { cleanupUser(t, db, u.ID()) })
	require.NoError(t, postgres.NewUserRepository(db).Create(ctx, u, nil))

	tokenID := uuid.NewString()
	require.NoError(t, repo.Create(ctx, session.NewSession(u.ID(), tokenID, "test", "127.0.0.1", "goapps", time.Now().Add(time.Hour))))
	isRevoked := func() bool {
		s, err := repo.GetByTokenID(ctx, tokenID)
		require.NoError(t, err)
		return s.IsRevoked()
	}
	loaded, err := repo.GetByTokenID(ctx, tokenID)
	require.NoError(t, err)

	require.NoError(t, repo.RevokeOthersForUser(ctx, u.ID(), tokenID))
	assert.False(t, isRevoked(), "the kept session stays active")
	require.NoError(t, repo.RevokeOthersForUser(ctx, u.ID(), "another-token"))
	assert.True(t, isRevoked())

	// A refresh that loaded the session before the revocation must not reactivate it.
	loaded.TouchActivity()
	require.ErrorIs(t, repo.Update(ctx, loaded), shared.ErrNotFound)
	assert.True(t, isRevoked())
}
