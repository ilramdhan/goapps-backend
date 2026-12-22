package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	domainAuth "github.com/mutugading/goapps-backend/services/iam/internal/domain/auth"
	"github.com/mutugading/goapps-backend/services/iam/internal/domain/shared"
	"github.com/mutugading/goapps-backend/services/iam/internal/domain/user"
	"github.com/mutugading/goapps-backend/services/iam/internal/infrastructure/password"
)

// Without Redis these flows must fail; they must never skip verification.
func TestRedisBackedFlows_FailClosedWithoutCache(t *testing.T) {
	ctx, id := context.Background(), uuid.New()
	users := new(MockUserRepo)
	svc := newTestService(t, users, new(MockSessionRepo), new(MockAuditRepo))

	for name, call := range map[string]func() error{
		"ForgotPassword":          func() error { _, err := svc.ForgotPassword(ctx, "a@example.com"); return err },
		"VerifyResetOTP":          func() error { _, err := svc.VerifyResetOTP(ctx, "a@example.com", "123456"); return err },
		"ResetPassword":           func() error { return svc.ResetPassword(ctx, "token", "NewPassword456") },
		"Enable2FA":               func() error { _, err := svc.Enable2FA(ctx, id); return err },
		"Verify2FA":               func() error { return svc.Verify2FA(ctx, id, "123456") },
		"SendEmailVerification":   func() error { _, err := svc.SendEmailVerification(ctx, id); return err },
		"VerifyEmail":             func() error { return svc.VerifyEmail(ctx, id, "123456") },
		"ResendEmailVerification": func() error { _, err := svc.ResendEmailVerification(ctx, id); return err },
	} {
		t.Run(name, func(t *testing.T) { require.ErrorContains(t, call(), "unavailable") })
	}
	assert.Empty(t, users.Calls)
}

func TestLogin_InactiveUserRejected(t *testing.T) {
	ctx := context.Background()
	u := activeUser(t, "inactive", "inactive@example.com", "Password123")
	off := false
	require.NoError(t, u.Update(nil, &off, "test"))
	users, sessions := new(MockUserRepo), new(MockSessionRepo)
	users.On("GetByUsername", ctx, "inactive").Return(u, nil)

	_, err := newTestService(t, users, sessions, new(MockAuditRepo)).
		Login(ctx, domainAuth.LoginInput{Username: "inactive", Password: "Password123"})
	require.ErrorIs(t, err, user.ErrInactive)
	sessions.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
}

func TestPasswordChecks(t *testing.T) {
	ctx := context.Background()
	legacy, err := bcrypt.GenerateFromPassword([]byte("Password123"), bcrypt.MinCost)
	require.NoError(t, err)
	newUser := func(hash string) *user.User {
		u, err := user.NewUser("checker", "checker@example.com", hash, "test")
		require.NoError(t, err)
		return u
	}

	for name, tc := range map[string]struct {
		u    *user.User
		pwd  string
		want error
	}{
		"argon2id match":    {activeUser(t, "checker", "checker@example.com", "Password123"), "Password123", nil},
		"argon2id mismatch": {activeUser(t, "checker", "checker@example.com", "Password123"), "nope", shared.ErrInvalidCredentials},
		"bcrypt match":      {newUser(string(legacy)), "Password123", nil},
		"bcrypt mismatch":   {newUser(string(legacy)), "nope", shared.ErrInvalidCredentials},
		"unknown format":    {newUser("Password123"), "Password123", shared.ErrInvalidCredentials},
	} {
		t.Run(name, func(t *testing.T) {
			users := new(MockUserRepo)
			users.On("GetByID", ctx, tc.u.ID()).Return(tc.u, nil)
			svc := newTestService(t, users, new(MockSessionRepo), new(MockAuditRepo))
			require.ErrorIs(t, svc.CheckPassword(ctx, tc.u.ID(), tc.pwd), tc.want)
			require.ErrorIs(t, svc.ValidateUnlockPassword(ctx, tc.u.ID(), tc.pwd), tc.want)
		})
	}

	t.Run("lookup errors", func(t *testing.T) {
		missing, broken, dbErr := uuid.New(), uuid.New(), errors.New("db down")
		users := new(MockUserRepo)
		users.On("GetByID", ctx, missing).Return(nil, shared.ErrNotFound)
		users.On("GetByID", ctx, broken).Return(nil, dbErr)
		svc := newTestService(t, users, new(MockSessionRepo), new(MockAuditRepo))
		require.ErrorIs(t, svc.CheckPassword(ctx, missing, "x"), shared.ErrInvalidCredentials)
		require.ErrorIs(t, svc.ValidateUnlockPassword(ctx, missing, "x"), shared.ErrInvalidCredentials)
		require.ErrorIs(t, svc.CheckPassword(ctx, broken, "x"), dbErr)
		require.ErrorIs(t, svc.ValidateUnlockPassword(ctx, broken, "x"), dbErr)
	})
}

func TestUpdatePassword_WrongCurrentPassword(t *testing.T) {
	ctx := context.Background()
	u := activeUser(t, "changer", "changer@example.com", "Password123")
	users := new(MockUserRepo)
	users.On("GetByID", ctx, u.ID()).Return(u, nil)
	err := newTestService(t, users, new(MockSessionRepo), new(MockAuditRepo)).UpdatePassword(ctx, u.ID(), "", "nope", "NewPassword456")
	require.ErrorIs(t, err, shared.ErrInvalidCredentials)
	users.AssertNotCalled(t, "Update", mock.Anything, mock.Anything)
}

func TestUpdatePassword_WeakPasswordRejected(t *testing.T) {
	users := new(MockUserRepo)
	u := activeUser(t, "weak", "weak@example.com", "Password123")
	users.On("GetByID", mock.Anything, u.ID()).Return(u, nil)

	err := newTestService(t, users, new(MockSessionRepo), new(MockAuditRepo)).UpdatePassword(context.Background(), u.ID(), "", "Password123", "aaaaaaaa")
	require.ErrorIs(t, err, password.ErrNoUppercase)
	users.AssertNotCalled(t, "Update", mock.Anything, mock.Anything)
}

func TestUpdatePassword_RevokeFailureIsReported(t *testing.T) {
	users, sessions, audits := new(MockUserRepo), new(MockSessionRepo), new(MockAuditRepo)
	u := activeUser(t, "revoke", "revoke@example.com", "Password123")
	users.On("GetByID", mock.Anything, u.ID()).Return(u, nil)
	users.On("Update", mock.Anything, u).Return(nil)
	users.On("GetDetailByUserID", mock.Anything, u.ID()).Return(nil, nil)
	audits.On("Create", mock.Anything, mock.Anything).Return(nil)
	sessions.On("RevokeOthersForUser", mock.Anything, u.ID(), "").Return(assert.AnError)

	err := newTestService(t, users, sessions, audits).UpdatePassword(context.Background(), u.ID(), "", "Password123", "NewPassword456")
	require.ErrorIs(t, err, assert.AnError)
}
