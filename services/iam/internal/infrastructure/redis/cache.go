// Package redis provides Redis cache implementations.
package redis

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog/log"

	"github.com/mutugading/goapps-backend/services/iam/internal/infrastructure/config"
)

// Client wraps the Redis client.
type Client struct {
	*redis.Client
}

// NewClient creates a new Redis client.
func NewClient(cfg *config.RedisConfig) (*Client, error) {
	client := redis.NewClient(&redis.Options{
		Addr:     cfg.Address(),
		Password: cfg.Password,
		DB:       cfg.DB,
	})

	// Verify connection
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("failed to ping redis: %w", err)
	}

	log.Info().
		Str("address", cfg.Address()).
		Int("db", cfg.DB).
		Msg("Redis connection established")

	return &Client{client}, nil
}

// Close closes the Redis connection.
func (c *Client) Close() error {
	if err := c.Client.Close(); err != nil {
		return fmt.Errorf("failed to close redis: %w", err)
	}
	log.Info().Msg("Redis connection closed")
	return nil
}

// SessionCache implements session.CacheRepository interface.
type SessionCache struct {
	client    *Client
	ttl       time.Duration
	blacklist time.Duration
}

// NewSessionCache creates a new SessionCache.
func NewSessionCache(client *Client, cfg *config.RedisConfig) *SessionCache {
	return &SessionCache{
		client:    client,
		ttl:       cfg.SessionTTL,
		blacklist: cfg.TokenBlacklistTTL,
	}
}

const (
	sessionPrefix     = "iam:session:"
	blacklistPrefix   = "iam:blacklist:"
	permissionsPrefix = "iam:user_perms:"
)

// StoreSession stores session data in cache for quick validation.
func (c *SessionCache) StoreSession(ctx context.Context, sessionID uuid.UUID, userID uuid.UUID, expiresIn int64) error {
	key := sessionPrefix + sessionID.String()
	return c.client.Set(ctx, key, userID.String(), time.Duration(expiresIn)*time.Second).Err()
}

// GetSession retrieves session data from cache.
func (c *SessionCache) GetSession(ctx context.Context, sessionID uuid.UUID) (uuid.UUID, error) {
	key := sessionPrefix + sessionID.String()
	val, err := c.client.Get(ctx, key).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return uuid.Nil, nil
		}
		return uuid.Nil, err
	}
	return uuid.Parse(val)
}

// DeleteSession removes a session from cache.
func (c *SessionCache) DeleteSession(ctx context.Context, sessionID uuid.UUID) error {
	key := sessionPrefix + sessionID.String()
	return c.client.Del(ctx, key).Err()
}

// BlacklistToken adds a token to the blacklist (for logout before expiry).
func (c *SessionCache) BlacklistToken(ctx context.Context, tokenID string, expiresIn int64) error {
	key := blacklistPrefix + tokenID
	return c.client.Set(ctx, key, "1", time.Duration(expiresIn)*time.Second).Err()
}

// IsBlacklisted checks if a token is blacklisted.
func (c *SessionCache) IsBlacklisted(ctx context.Context, tokenID string) (bool, error) {
	key := blacklistPrefix + tokenID
	exists, err := c.client.Exists(ctx, key).Result()
	if err != nil {
		return false, err
	}
	return exists > 0, nil
}

// StoreUserPermissions caches a user's permission list by user ID.
// TTL should match the access token TTL so entries expire with the token.
func (c *SessionCache) StoreUserPermissions(ctx context.Context, userID string, permissions []string, ttl time.Duration) error {
	key := permissionsPrefix + userID
	return c.client.Set(ctx, key, strings.Join(permissions, "|"), ttl).Err()
}

// GetUserPermissions retrieves cached permissions for a user.
// Returns nil, nil on cache miss.
func (c *SessionCache) GetUserPermissions(ctx context.Context, userID string) ([]string, error) {
	key := permissionsPrefix + userID
	val, err := c.client.Get(ctx, key).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		return nil, err
	}
	if val == "" {
		return nil, nil
	}
	return strings.Split(val, "|"), nil
}

// OTPCache provides OTP storage in Redis.
type OTPCache struct {
	client *Client
	ttl    time.Duration
}

// NewOTPCache creates a new OTPCache.
func NewOTPCache(client *Client, ttl time.Duration) *OTPCache {
	return &OTPCache{
		client: client,
		ttl:    ttl,
	}
}

const (
	otpPrefix             = "iam:otp:"
	otpAttemptPrefix      = "iam:otp_attempt:"
	resetTokenPrefix      = "iam:reset:"
	loginAttemptPrefix    = "iam:login_attempt:"
	emailVerifyPrefix     = "iam:email_verify:"
	emailVerifyCoolPrefix = "iam:email_verify_cooldown:"
)

// maxOTPAttempts is the number of wrong codes after which an OTP is invalidated.
const maxOTPAttempts = 5

// StoreOTP stores an OTP code for a user and resets the attempt counter.
func (c *OTPCache) StoreOTP(ctx context.Context, userID uuid.UUID, otp string) error {
	pipe := c.client.TxPipeline()
	pipe.Set(ctx, otpPrefix+userID.String(), otp, c.ttl)
	pipe.Del(ctx, otpAttemptPrefix+userID.String())
	_, err := pipe.Exec(ctx)
	return err
}

// VerifyOTP verifies and deletes an OTP code.
// The OTP is invalidated after maxOTPAttempts wrong codes.
func (c *OTPCache) VerifyOTP(ctx context.Context, userID uuid.UUID, otp string) (bool, error) {
	key := otpPrefix + userID.String()
	attemptKey := otpAttemptPrefix + userID.String()

	// Count before comparing, so parallel requests cannot exceed the limit.
	pipe := c.client.TxPipeline()
	incr := pipe.Incr(ctx, attemptKey)
	pipe.Expire(ctx, attemptKey, c.ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, fmt.Errorf("count OTP attempt: %w", err)
	}
	if incr.Val() > maxOTPAttempts {
		return false, nil
	}

	stored, err := c.client.Get(ctx, key).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return false, nil
		}
		return false, err
	}

	if stored != otp {
		if incr.Val() == maxOTPAttempts {
			return false, c.client.Del(ctx, key).Err()
		}
		return false, nil
	}

	// Single use: only the request that deletes the code succeeds.
	deleted, err := c.client.Del(ctx, key).Result()
	if err != nil {
		return false, err
	}
	return deleted == 1, nil
}

// StoreResetToken stores a password reset token.
func (c *OTPCache) StoreResetToken(ctx context.Context, token string, userID uuid.UUID, ttl time.Duration) error {
	key := resetTokenPrefix + token
	return c.client.Set(ctx, key, userID.String(), ttl).Err()
}

// GetResetToken retrieves and deletes a reset token.
func (c *OTPCache) GetResetToken(ctx context.Context, token string) (uuid.UUID, error) {
	key := resetTokenPrefix + token
	val, err := c.client.Get(ctx, key).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return uuid.Nil, nil
		}
		return uuid.Nil, err
	}

	// Delete after retrieval
	_ = c.client.Del(ctx, key)
	return uuid.Parse(val)
}

const (
	twoFASecretPrefix = "iam:2fa_setup:" //nolint:gosec // Not a credential, just a Redis key prefix.
	twoFACodesPrefix  = "iam:2fa_codes:" //nolint:gosec // Not a credential, just a Redis key prefix.
)

// Store2FASetup stores a pending 2FA secret and recovery codes in Redis.
func (c *OTPCache) Store2FASetup(ctx context.Context, userID uuid.UUID, secret string, recoveryCodes []string, ttl time.Duration) error {
	key := twoFASecretPrefix + userID.String()
	if err := c.client.Set(ctx, key, secret, ttl).Err(); err != nil {
		return err
	}

	// Store recovery codes as a comma-separated string
	codesKey := twoFACodesPrefix + userID.String()
	codesStr := strings.Join(recoveryCodes, ",")
	return c.client.Set(ctx, codesKey, codesStr, ttl).Err()
}

// Get2FASetup retrieves a pending 2FA secret and recovery codes from Redis.
func (c *OTPCache) Get2FASetup(ctx context.Context, userID uuid.UUID) (string, []string, error) {
	key := twoFASecretPrefix + userID.String()
	secret, err := c.client.Get(ctx, key).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return "", nil, nil
		}
		return "", nil, err
	}

	codesKey := twoFACodesPrefix + userID.String()
	codesStr, err := c.client.Get(ctx, codesKey).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return secret, nil, err
	}

	var codes []string
	if codesStr != "" {
		codes = strings.Split(codesStr, ",")
	}

	return secret, codes, nil
}

// Delete2FASetup removes a pending 2FA setup from Redis.
func (c *OTPCache) Delete2FASetup(ctx context.Context, userID uuid.UUID) error {
	pipe := c.client.Pipeline()
	pipe.Del(ctx, twoFASecretPrefix+userID.String())
	pipe.Del(ctx, twoFACodesPrefix+userID.String())
	_, err := pipe.Exec(ctx)
	return err
}

// StoreEmailVerificationOTP stores a 6-digit email verification code for a user.
func (c *OTPCache) StoreEmailVerificationOTP(ctx context.Context, userID uuid.UUID, code string, ttl time.Duration) error {
	key := emailVerifyPrefix + userID.String()
	return c.client.Set(ctx, key, code, ttl).Err()
}

// VerifyEmailOTP verifies and deletes an email verification code.
func (c *OTPCache) VerifyEmailOTP(ctx context.Context, userID uuid.UUID, code string) (bool, error) {
	key := emailVerifyPrefix + userID.String()
	stored, err := c.client.Get(ctx, key).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return false, nil
		}
		return false, err
	}

	if stored != code {
		return false, nil
	}

	// Delete after successful verification.
	if delErr := c.client.Del(ctx, key).Err(); delErr != nil {
		return true, fmt.Errorf("verified but failed to delete key: %w", delErr)
	}
	return true, nil
}

// SetEmailVerifyCooldown sets a 60-second cooldown to prevent resend spam.
func (c *OTPCache) SetEmailVerifyCooldown(ctx context.Context, userID uuid.UUID) error {
	key := emailVerifyCoolPrefix + userID.String()
	return c.client.Set(ctx, key, "1", 60*time.Second).Err()
}

// IsEmailVerifyCooldown checks if the user is still in the resend cooldown period.
func (c *OTPCache) IsEmailVerifyCooldown(ctx context.Context, userID uuid.UUID) (bool, error) {
	key := emailVerifyCoolPrefix + userID.String()
	_, err := c.client.Get(ctx, key).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// RateLimitCache provides rate limiting functionality.
type RateLimitCache struct {
	client *Client
}

// NewRateLimitCache creates a new RateLimitCache.
func NewRateLimitCache(client *Client) *RateLimitCache {
	return &RateLimitCache{client: client}
}

// IncrementLoginAttempt increments the login attempt counter.
func (c *RateLimitCache) IncrementLoginAttempt(ctx context.Context, identifier string, ttl time.Duration) (int64, error) {
	key := loginAttemptPrefix + identifier
	pipe := c.client.Pipeline()
	incr := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, ttl)
	_, err := pipe.Exec(ctx)
	if err != nil {
		return 0, err
	}
	return incr.Val(), nil
}

// GetLoginAttempts gets the current login attempt count.
func (c *RateLimitCache) GetLoginAttempts(ctx context.Context, identifier string) (int64, error) {
	key := loginAttemptPrefix + identifier
	val, err := c.client.Get(ctx, key).Int64()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return 0, nil
		}
		return 0, err
	}
	return val, nil
}

// ResetLoginAttempts resets the login attempt counter.
func (c *RateLimitCache) ResetLoginAttempts(ctx context.Context, identifier string) error {
	key := loginAttemptPrefix + identifier
	return c.client.Del(ctx, key).Err()
}
