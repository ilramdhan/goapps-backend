// Package e2e_test holds end-to-end tests that run against a live PPC server.
// Run via `make test-e2e-ci` (throwaway stack) or `make test-e2e` against a running server.
package e2e_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	commonv1 "github.com/mutugading/goapps-backend/gen/common/v1"
	ppcv1 "github.com/mutugading/goapps-backend/gen/ppc/v1"
)

func skipIfNoE2E(t *testing.T) {
	t.Helper()
	if os.Getenv("E2E_TEST") != "true" {
		t.Skip("Skipping E2E test (set E2E_TEST=true)")
	}
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func grpcConn(t *testing.T) *grpc.ClientConn {
	t.Helper()
	conn, err := grpc.NewClient(envOrDefault("PPC_GRPC_ADDR", "localhost:50053"),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("Failed to connect to gRPC: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func ppcClient(t *testing.T) ppcv1.PPCServiceClient {
	t.Helper()
	return ppcv1.NewPPCServiceClient(grpcConn(t))
}

// mintToken signs an IAM-shaped access token with the secret the runner passes to
// the server as JWT_ACCESS_SECRET. PPC validates JWTs locally, so no IAM is needed.
func mintToken(t *testing.T, roles, perms []string) string {
	t.Helper()
	now := time.Now()
	claims := jwt.MapClaims{
		"token_type":  "access",
		"user_id":     "00000000-0000-0000-0000-0000000000e2",
		"username":    "e2e-user",
		"email":       "e2e@example.com",
		"roles":       roles,
		"permissions": perms,
		"iss":         "goapps-iam",
		"iat":         now.Unix(),
		"exp":         now.Add(15 * time.Minute).Unix(),
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).
		SignedString([]byte(envOrDefault("E2E_JWT_SECRET", "e2e-access-secret")))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return tok
}

func ctxWithToken(t *testing.T, token string) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}

// adminCtx authenticates as SUPER_ADMIN (bypasses the per-RPC permission check).
func adminCtx(t *testing.T) context.Context {
	t.Helper()
	return ctxWithToken(t, mintToken(t, []string{"SUPER_ADMIN"}, nil))
}

// uniq returns a short per-run suffix so parallel/repeated runs never collide.
func uniq(t *testing.T) string {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return hex.EncodeToString(b)
}

// requireOK fails unless the call returned no transport error and base.is_success.
func requireOK(t *testing.T, base *commonv1.BaseResponse, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("rpc error: %v", err)
	}
	if !base.GetIsSuccess() {
		t.Fatalf("expected success, got %s: %s", base.GetStatusCode(), base.GetMessage())
	}
}

// requireStatus asserts a structured failure. PPC's StructuredErrorInterceptor wraps
// gRPC errors (Unauthenticated, PermissionDenied, ...) into base.status_code.
func requireStatus(t *testing.T, base *commonv1.BaseResponse, err error, want string) {
	t.Helper()
	if err != nil {
		t.Fatalf("rpc error: %v", err)
	}
	if base.GetIsSuccess() || base.GetStatusCode() != want {
		t.Fatalf("expected status %s, got success=%v %s: %s", want, base.GetIsSuccess(), base.GetStatusCode(), base.GetMessage())
	}
}
