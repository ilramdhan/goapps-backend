// Auth flows that need Redis (OTP, reset token, 2FA setup, blacklist, rate limit).
// Run with INTEGRATION_TEST=true and Redis on TEST_REDIS_HOST:TEST_REDIS_PORT (default
// localhost:6379). Every test uses random user IDs/usernames, so no key is shared or flushed.
package auth_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // RFC 6238 TOTP uses HMAC-SHA1.
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	appauth "github.com/mutugading/goapps-backend/services/iam/internal/application/auth"
	domainAuth "github.com/mutugading/goapps-backend/services/iam/internal/domain/auth"
	"github.com/mutugading/goapps-backend/services/iam/internal/domain/session"
	"github.com/mutugading/goapps-backend/services/iam/internal/domain/shared"
	"github.com/mutugading/goapps-backend/services/iam/internal/domain/user"
	"github.com/mutugading/goapps-backend/services/iam/internal/infrastructure/config"
	"github.com/mutugading/goapps-backend/services/iam/internal/infrastructure/password"
	redisinfra "github.com/mutugading/goapps-backend/services/iam/internal/infrastructure/redis"
)

const (
	flowPassword    = "Password123"
	flowNewPassword = "NewPassword456"
)

// fakeEmail captures the codes a user would receive.
type fakeEmail struct{ otp, verifyCode string }

func (f *fakeEmail) SendOTP(_ context.Context, _, otp string, _ int) error { f.otp = otp; return nil }
func (f *fakeEmail) Send2FANotification(context.Context, string, string) error {
	return nil
}
func (f *fakeEmail) SendEmailVerification(_ context.Context, _, code string, _ int) error {
	f.verifyCode = code
	return nil
}

type flowEnv struct {
	svc      *appauth.Service
	users    *MockUserRepo
	sessions *MockSessionRepo
	email    *fakeEmail
	cache    *redisinfra.SessionCache
	user     *user.User
	redis    *redisinfra.Client
}

func newFlowEnv(t *testing.T) *flowEnv {
	t.Helper()
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("set INTEGRATION_TEST=true (needs Redis)")
	}
	cfg := &config.RedisConfig{Host: "localhost", Port: 6379, SessionTTL: time.Hour, TokenBlacklistTTL: time.Hour}
	if h := os.Getenv("TEST_REDIS_HOST"); h != "" {
		cfg.Host = h
	}
	if p := os.Getenv("TEST_REDIS_PORT"); p != "" {
		n, err := strconv.Atoi(p)
		require.NoError(t, err)
		cfg.Port = n
	}
	client, err := redisinfra.NewClient(cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	name := "flow" + uuid.NewString()[:8]
	e := &flowEnv{
		users:    new(MockUserRepo),
		sessions: new(MockSessionRepo),
		email:    &fakeEmail{},
		cache:    redisinfra.NewSessionCache(client, cfg),
		user:     activeUser(t, name, name+"@example.com", flowPassword),
		redis:    client,
	}
	audits := new(MockAuditRepo)
	audits.On("Create", mock.Anything, mock.Anything).Return(nil)
	e.users.On("GetByID", mock.Anything, e.user.ID()).Return(e.user, nil)
	e.users.On("GetByEmail", mock.Anything, e.user.Email()).Return(e.user, nil)
	e.users.On("GetByUsername", mock.Anything, name).Return(e.user, nil)
	e.users.On("GetDetailByUserID", mock.Anything, e.user.ID()).Return(nil, nil)
	e.users.On("GetRolesAndPermissions", mock.Anything, e.user.ID()).Return([]user.RoleRef{}, []user.PermissionRef{}, nil)
	e.users.On("Update", mock.Anything, e.user).Return(nil)

	sec := testSecurityCfg()
	sec.OTPExpiry = time.Minute
	sec.ResetTokenExpiry = time.Minute
	sec.SessionIdleTimeout = time.Hour
	e.svc = appauth.NewService(e.users, e.sessions, audits, testJWTService(), testTOTPService(),
		e.cache, redisinfra.NewOTPCache(client, time.Minute), redisinfra.NewRateLimitCache(client), sec)
	e.svc.SetEmailService(e.email)
	return e
}

// endCooldowns drops the user's cooldown keys, as if a minute had passed.
func (e *flowEnv) endCooldowns(t *testing.T) {
	t.Helper()
	id := e.user.ID().String()
	require.NoError(t, e.redis.Del(context.Background(), "iam:otp_cooldown:"+id, "iam:email_verify_cooldown:"+id).Err())
}

func (e *flowEnv) login(password, totpCode string) (*domainAuth.LoginResult, error) {
	return e.svc.Login(context.Background(), domainAuth.LoginInput{
		Username: e.user.Username(), Password: password, TOTPCode: totpCode, DeviceInfo: "test", IPAddress: "127.0.0.1",
	})
}

// wrongCode returns a 6-digit code that differs from code.
func wrongCode(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

// totpNow computes the current RFC 6238 code independently of the production service.
func totpNow(t *testing.T, secret string) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	require.NoError(t, err)
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(time.Now().Unix()/30)) //nolint:gosec // positive
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[off:off+4])&0x7fffffff)%1_000_000)
}

func TestPasswordReset_FullFlow(t *testing.T) {
	e := newFlowEnv(t)
	ctx := context.Background()
	e.user.VerifyEmail()

	expires, err := e.svc.ForgotPassword(ctx, e.user.Email())
	require.NoError(t, err)
	assert.Equal(t, 60, expires)
	require.Regexp(t, `^\d{6}$`, e.email.otp)

	_, err = e.svc.VerifyResetOTP(ctx, e.user.Email(), wrongCode(e.email.otp))
	require.ErrorIs(t, err, shared.ErrInvalidOTP)

	token, err := e.svc.VerifyResetOTP(ctx, e.user.Email(), e.email.otp)
	require.NoError(t, err)
	_, err = e.svc.VerifyResetOTP(ctx, e.user.Email(), e.email.otp)
	require.ErrorIs(t, err, shared.ErrInvalidOTP, "OTP is single use")

	require.ErrorIs(t, e.svc.ResetPassword(ctx, token, "aaaaaaaa"), password.ErrNoUppercase)
	e.sessions.AssertNotCalled(t, "RevokeAllForUser", mock.Anything, mock.Anything)

	e.sessions.On("RevokeAllForUser", mock.Anything, e.user.ID()).Return(nil).Once()
	require.NoError(t, e.svc.ResetPassword(ctx, token, flowNewPassword), "a weak password must not consume the token")
	e.sessions.AssertExpectations(t)
	require.ErrorIs(t, e.svc.ResetPassword(ctx, token, "Another789"), shared.ErrInvalidToken, "reset token is single use")

	require.NoError(t, e.svc.CheckPassword(ctx, e.user.ID(), flowNewPassword))
	require.ErrorIs(t, e.svc.CheckPassword(ctx, e.user.ID(), flowPassword), shared.ErrInvalidCredentials)
}

func TestPasswordReset_RevokeFailureIsReported(t *testing.T) {
	e := newFlowEnv(t)
	ctx := context.Background()
	e.user.VerifyEmail()
	_, err := e.svc.ForgotPassword(ctx, e.user.Email())
	require.NoError(t, err)
	token, err := e.svc.VerifyResetOTP(ctx, e.user.Email(), e.email.otp)
	require.NoError(t, err)

	e.sessions.On("RevokeAllForUser", mock.Anything, e.user.ID()).Return(assert.AnError)
	require.ErrorIs(t, e.svc.ResetPassword(ctx, token, flowNewPassword), assert.AnError)
}

func TestVerifyResetOTP_AttemptLimit(t *testing.T) {
	e := newFlowEnv(t)
	ctx := context.Background()
	e.user.VerifyEmail()
	request := func() {
		e.endCooldowns(t)
		_, err := e.svc.ForgotPassword(ctx, e.user.Email())
		require.NoError(t, err)
	}
	fail := func(n int) {
		for range n {
			_, err := e.svc.VerifyResetOTP(ctx, e.user.Email(), wrongCode(e.email.otp))
			require.ErrorIs(t, err, shared.ErrInvalidOTP)
		}
	}

	request()
	fail(5)
	_, err := e.svc.VerifyResetOTP(ctx, e.user.Email(), e.email.otp)
	require.ErrorIs(t, err, shared.ErrInvalidOTP, "code is invalid after 5 wrong attempts")

	request()
	fail(4)
	_, err = e.svc.VerifyResetOTP(ctx, e.user.Email(), e.email.otp)
	require.NoError(t, err, "a new code starts with a fresh counter")
}

func TestForgotPassword_CooldownIsSilent(t *testing.T) {
	e := newFlowEnv(t)
	ctx := context.Background()
	e.user.VerifyEmail()
	first, err := e.svc.ForgotPassword(ctx, e.user.Email())
	require.NoError(t, err)
	code := e.email.otp

	e.email.otp = ""
	second, err := e.svc.ForgotPassword(ctx, e.user.Email())
	require.NoError(t, err)
	assert.Equal(t, first, second, "response must not differ during the cooldown")
	assert.Empty(t, e.email.otp, "no second code during the cooldown")
	_, err = e.svc.VerifyResetOTP(ctx, e.user.Email(), code)
	require.NoError(t, err, "the first code stays valid")

	e.endCooldowns(t)
	_, err = e.svc.ForgotPassword(ctx, e.user.Email())
	require.NoError(t, err)
	assert.NotEmpty(t, e.email.otp)
}

func TestVerifyEmail_AttemptLimit(t *testing.T) {
	e := newFlowEnv(t)
	ctx := context.Background()
	id := e.user.ID()
	_, err := e.svc.SendEmailVerification(ctx, id)
	require.NoError(t, err)
	code := e.email.verifyCode
	for range 5 {
		require.ErrorIs(t, e.svc.VerifyEmail(ctx, id, wrongCode(code)), shared.ErrInvalidVerifyCode)
	}
	require.ErrorIs(t, e.svc.VerifyEmail(ctx, id, code), shared.ErrInvalidVerifyCode)

	// Reloading the page neither sends a code nor resets the counter.
	e.email.verifyCode = ""
	_, err = e.svc.SendEmailVerification(ctx, id)
	require.NoError(t, err)
	assert.Empty(t, e.email.verifyCode)
	require.ErrorIs(t, e.svc.VerifyEmail(ctx, id, code), shared.ErrInvalidVerifyCode)

	e.endCooldowns(t)
	_, err = e.svc.ResendEmailVerification(ctx, id)
	require.NoError(t, err)
	require.NoError(t, e.svc.VerifyEmail(ctx, id, e.email.verifyCode))
}

func TestVerifyResetOTP_ParallelRequestsSucceedOnce(t *testing.T) {
	e := newFlowEnv(t)
	ctx := context.Background()
	e.user.VerifyEmail()
	_, err := e.svc.ForgotPassword(ctx, e.user.Email())
	require.NoError(t, err)

	var ok atomic.Int32
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.svc.VerifyResetOTP(ctx, e.user.Email(), e.email.otp); err == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	assert.EqualValues(t, 1, ok.Load())
}

func TestForgotPassword_UnknownEmailLooksLikeSuccess(t *testing.T) {
	e := newFlowEnv(t)
	e.users.On("GetByEmail", mock.Anything, "ghost@example.com").Return(nil, shared.ErrNotFound)

	expires, err := e.svc.ForgotPassword(context.Background(), "ghost@example.com")
	require.NoError(t, err, "must not reveal that the account does not exist")
	assert.Equal(t, 60, expires)
	assert.Empty(t, e.email.otp)
}

func TestForgotPassword_UnverifiedEmailLooksLikeSuccess(t *testing.T) {
	e := newFlowEnv(t)
	expires, err := e.svc.ForgotPassword(context.Background(), e.user.Email())
	require.NoError(t, err)
	assert.Equal(t, 60, expires)
	assert.Empty(t, e.email.otp, "no code for an unverified email")
}

func TestVerifyResetOTP_UnknownEmailLooksLikeWrongCode(t *testing.T) {
	e := newFlowEnv(t)
	e.users.On("GetByEmail", mock.Anything, "ghost@example.com").Return(nil, shared.ErrNotFound)
	_, err := e.svc.VerifyResetOTP(context.Background(), "ghost@example.com", "123456")
	require.ErrorIs(t, err, shared.ErrInvalidOTP)
}

func TestResetPassword_UnknownToken(t *testing.T) {
	e := newFlowEnv(t)
	require.ErrorIs(t, e.svc.ResetPassword(context.Background(), uuid.NewString(), flowNewPassword), shared.ErrInvalidToken)
	e.users.AssertNotCalled(t, "Update", mock.Anything, mock.Anything)
}

func Test2FA_EnableLoginDisable(t *testing.T) {
	e := newFlowEnv(t)
	ctx := context.Background()
	id := e.user.ID()

	require.Error(t, e.svc.Verify2FA(ctx, id, "123456"), "verify before setup must fail")

	setup, err := e.svc.Enable2FA(ctx, id)
	require.NoError(t, err)
	assert.Len(t, setup.RecoveryCodes, 8)
	assert.False(t, e.user.TwoFactorEnabled(), "2FA stays off until the code is verified")

	require.ErrorIs(t, e.svc.Verify2FA(ctx, id, "not-a-code"), shared.ErrInvalid2FACode)
	assert.False(t, e.user.TwoFactorEnabled())

	var stored []string
	e.users.On("StoreRecoveryCodes", mock.Anything, id, mock.Anything).
		Run(func(a mock.Arguments) { stored = a.Get(2).([]string) }).Return(nil)
	require.NoError(t, e.svc.Verify2FA(ctx, id, totpNow(t, setup.Secret)))
	assert.True(t, e.user.TwoFactorEnabled())
	require.Len(t, stored, 8)
	assert.NotContains(t, stored, setup.RecoveryCodes[0], "recovery codes are stored hashed")

	_, err = e.svc.Enable2FA(ctx, id)
	require.ErrorIs(t, err, shared.ErrTwoFAAlreadyEnabled)

	_, err = e.login(flowPassword, "")
	require.ErrorIs(t, err, shared.ErrTwoFARequired)
	_, err = e.login(flowPassword, "not-a-code")
	require.ErrorIs(t, err, shared.ErrInvalid2FACode)
	e.sessions.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
	e.sessions.On("Create", mock.Anything, mock.Anything).Return(nil)
	_, err = e.login(flowPassword, totpNow(t, setup.Secret))
	require.NoError(t, err)

	require.ErrorIs(t, e.svc.Disable2FA(ctx, id, "wrong", totpNow(t, setup.Secret)), shared.ErrInvalidCredentials)
	e.users.On("UseRecoveryCode", mock.Anything, id, stored[0]).Return(true, nil)
	e.users.On("UseRecoveryCode", mock.Anything, id, mock.Anything).Return(false, nil)
	require.ErrorIs(t, e.svc.Disable2FA(ctx, id, flowPassword, "bad-recovery"), shared.ErrInvalid2FACode)
	assert.True(t, e.user.TwoFactorEnabled())

	e.users.On("DeleteRecoveryCodes", mock.Anything, id).Return(nil)
	require.NoError(t, e.svc.Disable2FA(ctx, id, flowPassword, setup.RecoveryCodes[0]))
	assert.False(t, e.user.TwoFactorEnabled())
	require.ErrorIs(t, e.svc.Disable2FA(ctx, id, flowPassword, "x"), shared.ErrTwoFANotEnabled)
}

func TestEmailVerification_Flow(t *testing.T) {
	e := newFlowEnv(t)
	ctx := context.Background()
	id := e.user.ID()

	res, err := e.svc.SendEmailVerification(ctx, id)
	require.NoError(t, err)
	assert.Contains(t, res.Message, "f***@example.com")
	assert.NotContains(t, res.Message, e.user.Email())

	_, err = e.svc.ResendEmailVerification(ctx, id)
	require.ErrorIs(t, err, shared.ErrVerificationCooldown)

	require.ErrorIs(t, e.svc.VerifyEmail(ctx, id, wrongCode(e.email.verifyCode)), shared.ErrInvalidVerifyCode)
	assert.False(t, e.user.IsEmailVerified())
	require.NoError(t, e.svc.VerifyEmail(ctx, id, e.email.verifyCode))
	assert.True(t, e.user.IsEmailVerified())

	require.ErrorIs(t, e.svc.VerifyEmail(ctx, id, e.email.verifyCode), shared.ErrEmailAlreadyVerified)
	_, err = e.svc.SendEmailVerification(ctx, id)
	require.ErrorIs(t, err, shared.ErrEmailAlreadyVerified)
}

func TestLogin_LocksAfterMaxAttempts(t *testing.T) {
	e := newFlowEnv(t)
	for range testSecurityCfg().MaxLoginAttempts {
		_, err := e.login("wrong", "")
		require.ErrorIs(t, err, shared.ErrInvalidCredentials)
	}
	assert.True(t, e.user.IsLocked())
	_, err := e.login(flowPassword, "")
	require.ErrorIs(t, err, shared.ErrAccountLocked, "correct password must not bypass the lock")
}

func TestLogin_SuccessResetsAttemptCounter(t *testing.T) {
	e := newFlowEnv(t)
	e.sessions.On("Create", mock.Anything, mock.Anything).Return(nil)
	limit := testSecurityCfg().MaxLoginAttempts
	for range 2 {
		for range limit - 1 {
			_, err := e.login("wrong", "")
			require.ErrorIs(t, err, shared.ErrInvalidCredentials)
		}
		_, err := e.login(flowPassword, "")
		require.NoError(t, err)
	}
}

// refreshFixture issues a refresh token and the session that belongs to it.
func (e *flowEnv) refreshFixture(t *testing.T, lastActivity time.Time, revokedAt *time.Time) (string, string, *session.Session) {
	t.Helper()
	pair, err := testJWTService().GenerateTokenPair(e.user.ID(), e.user.Username(), e.user.Email(), nil, nil, nil)
	require.NoError(t, err)
	s := session.ReconstructSession(uuid.New(), e.user.ID(), "hash", "test", "127.0.0.1", "goapps",
		pair.RefreshExp, time.Now(), revokedAt, lastActivity)
	e.sessions.On("GetByTokenID", mock.Anything, pair.TokenID).Return(s, nil)
	e.sessions.On("Update", mock.Anything, s).Return(nil)
	return pair.RefreshToken, pair.TokenID, s
}

func TestRefreshToken_RotatesAndBlacklistsOldToken(t *testing.T) {
	e := newFlowEnv(t)
	ctx := context.Background()
	refresh, tokenID, s := e.refreshFixture(t, time.Now(), nil)

	res, err := e.svc.RefreshToken(ctx, refresh)
	require.NoError(t, err)
	assert.NotEqual(t, refresh, res.RefreshToken)
	claims, err := testJWTService().ValidateRefreshToken(res.RefreshToken)
	require.NoError(t, err)
	assert.True(t, s.ValidateToken(claims.ID), "session must follow the new token")

	blacklisted, err := e.cache.IsBlacklisted(ctx, tokenID)
	require.NoError(t, err)
	assert.True(t, blacklisted)
	_, err = e.svc.RefreshToken(ctx, refresh)
	require.ErrorIs(t, err, shared.ErrTokenRevoked, "old refresh token cannot be replayed")
}

func TestRefreshToken_Rejected(t *testing.T) {
	e := newFlowEnv(t)
	ctx := context.Background()

	_, err := e.svc.RefreshToken(ctx, "garbage")
	require.ErrorIs(t, err, shared.ErrInvalidToken)

	now := time.Now()
	revoked, _, _ := e.refreshFixture(t, now, &now)
	_, err = e.svc.RefreshToken(ctx, revoked)
	require.ErrorIs(t, err, shared.ErrSessionNotFound)

	idle, idleID, s := e.refreshFixture(t, now.Add(-2*time.Hour), nil)
	_, err = e.svc.RefreshToken(ctx, idle)
	require.ErrorIs(t, err, shared.ErrSessionExpired)
	assert.True(t, s.IsRevoked())
	blacklisted, err := e.cache.IsBlacklisted(ctx, idleID)
	require.NoError(t, err)
	assert.True(t, blacklisted)
}

func TestRefreshToken_InactiveUserRejected(t *testing.T) {
	e := newFlowEnv(t)
	ctx := context.Background()
	refresh, tokenID, s := e.refreshFixture(t, time.Now(), nil)
	inactive := false
	require.NoError(t, e.user.Update(nil, &inactive, "test"))

	_, err := e.svc.RefreshToken(ctx, refresh)
	require.ErrorIs(t, err, user.ErrInactive)
	assert.True(t, s.IsRevoked())
	blacklisted, err := e.cache.IsBlacklisted(ctx, tokenID)
	require.NoError(t, err)
	assert.True(t, blacklisted)
}

func TestRefreshToken_LockedUserKeepsSession(t *testing.T) {
	e := newFlowEnv(t)
	refresh, _, _ := e.refreshFixture(t, time.Now(), nil)
	e.user.RecordLoginFailure(1, time.Hour)
	require.True(t, e.user.IsLocked())

	_, err := e.svc.RefreshToken(context.Background(), refresh)
	require.NoError(t, err)
}

func TestLogout_BlacklistsToken(t *testing.T) {
	e := newFlowEnv(t)
	ctx := context.Background()
	refresh, tokenID, _ := e.refreshFixture(t, time.Now(), nil)
	e.sessions.On("RevokeByTokenID", mock.Anything, tokenID).Return(nil)

	require.NoError(t, e.svc.Logout(ctx, refresh))
	_, err := e.svc.RefreshToken(ctx, refresh)
	require.ErrorIs(t, err, shared.ErrTokenRevoked)
	require.ErrorIs(t, e.svc.Logout(ctx, "garbage"), shared.ErrInvalidToken)
}
