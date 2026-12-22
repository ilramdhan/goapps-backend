// Package auth provides authentication domain logic.
package auth

import (
	"context"

	"github.com/google/uuid"
)

// Service defines the authentication service interface.
type Service interface {
	// Login authenticates a user and returns tokens.
	Login(ctx context.Context, input LoginInput) (*LoginResult, error)

	// Logout invalidates a user session.
	Logout(ctx context.Context, refreshToken string) error

	// RefreshToken refreshes the access token using a refresh token.
	RefreshToken(ctx context.Context, refreshToken string) (*RefreshResult, error)

	// ForgotPassword initiates the password reset flow.
	ForgotPassword(ctx context.Context, email string) (expiresIn int, err error)

	// VerifyResetOTP verifies the password reset OTP.
	VerifyResetOTP(ctx context.Context, email, otpCode string) (resetToken string, err error)

	// ResetPassword resets the password using a reset token.
	ResetPassword(ctx context.Context, resetToken, newPassword string) error

	// UpdatePassword changes the user's password and revokes all sessions except sessionTokenID.
	UpdatePassword(ctx context.Context, userID uuid.UUID, sessionTokenID, currentPassword, newPassword string) error

	// Enable2FA initiates 2FA setup.
	Enable2FA(ctx context.Context, userID uuid.UUID) (*Enable2FAResult, error)

	// Verify2FA verifies and activates 2FA.
	Verify2FA(ctx context.Context, userID uuid.UUID, totpCode string) error

	// Disable2FA disables 2FA for a user.
	Disable2FA(ctx context.Context, userID uuid.UUID, password, totpCode string) error

	// SendEmailVerification sends a verification code to the authenticated user's email.
	SendEmailVerification(ctx context.Context, userID uuid.UUID) (*EmailVerificationResult, error)

	// VerifyEmail consumes a verification code and marks the user's email as verified.
	VerifyEmail(ctx context.Context, userID uuid.UUID, code string) error

	// ResendEmailVerification re-sends the verification code (rate-limited).
	ResendEmailVerification(ctx context.Context, userID uuid.UUID) (*EmailVerificationResult, error)

	// ValidateUnlockPassword verifies the user's current password for cell-unlock authorization.
	// Returns nil if the password matches, or ErrInvalidCredentials if it does not.
	ValidateUnlockPassword(ctx context.Context, userID uuid.UUID, password string) error

	// CheckPassword verifies a plain-text password against the stored hash for the given user ID.
	// Always returns ErrInvalidCredentials on mismatch or user-not-found to prevent user enumeration.
	CheckPassword(ctx context.Context, userID uuid.UUID, password string) error
}

// LoginInput contains the login request parameters.
type LoginInput struct {
	Username   string
	Password   string
	TOTPCode   string
	DeviceInfo string
	IPAddress  string
	UserAgent  string
}

// LoginResult contains the login response data.
type LoginResult struct {
	AccessToken               string
	RefreshToken              string
	ExpiresIn                 int64
	User                      *UserInfo
	RequiresEmailVerification bool
}

// UserInfo contains basic user info for authentication context.
type UserInfo struct {
	ID               uuid.UUID
	Username         string
	Email            string
	FullName         string
	TwoFactorEnabled bool
	EmailVerified    bool
	Roles            []string
	Permissions      []string
}

// EmailVerificationResult contains the result of sending a verification email.
type EmailVerificationResult struct {
	Message   string
	ExpiresIn int
}

// RefreshResult contains the token refresh response data.
type RefreshResult struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int64
}

// Enable2FAResult contains the 2FA setup data.
type Enable2FAResult struct {
	Secret        string
	QRCodeURL     string
	RecoveryCodes []string
}
