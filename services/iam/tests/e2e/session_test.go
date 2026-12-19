package e2e_test

import (
	"testing"

	iamv1 "github.com/mutugading/goapps-backend/gen/iam/v1"
)

func TestSession_ListActiveSessions(t *testing.T) {
	skipIfNoE2E(t)
	conn := grpcConn(t)
	sessionClient := iamv1.NewSessionServiceClient(conn)

	// Login first to ensure at least one active session exists.
	accessToken, _ := loginAsAdmin(t, conn)
	ctx := authCtx(accessToken)

	resp, err := sessionClient.ListActiveSessions(ctx, &iamv1.ListActiveSessionsRequest{
		Page:     1,
		PageSize: 10,
	})
	if err != nil {
		t.Fatalf("ListActiveSessions RPC failed: %v", err)
	}

	if resp.GetBase() == nil || !resp.GetBase().GetIsSuccess() {
		t.Fatalf("Expected successful response, got: %v", resp.GetBase().GetMessage())
	}

	sessions := resp.GetData()
	if len(sessions) == 0 {
		t.Fatal("Expected at least 1 active session after login, got 0")
	}

	// Verify the first session has expected fields populated.
	s := sessions[0]
	if s.GetSessionId() == "" {
		t.Error("Expected non-empty session ID")
	}
	if s.GetUserId() == "" {
		t.Error("Expected non-empty user ID")
	}
	if s.GetUsername() == "" {
		t.Error("Expected non-empty username")
	}
	if s.GetCreatedAt() == "" {
		t.Error("Expected non-empty created_at")
	}

	// Verify pagination is returned.
	if resp.GetPagination() == nil {
		t.Error("Expected pagination in response")
	} else if resp.GetPagination().GetTotalItems() == 0 {
		t.Error("Expected total_items > 0")
	}
}

func TestSession_GetCurrentSession(t *testing.T) {
	skipIfNoE2E(t)
	conn := grpcConn(t)
	sessionClient := iamv1.NewSessionServiceClient(conn)

	// Login to create a session and get an access token.
	accessToken, _ := loginAsAdmin(t, conn)
	ctx := authCtx(accessToken)

	resp, err := sessionClient.GetCurrentSession(ctx, &iamv1.GetCurrentSessionRequest{})
	if err != nil {
		t.Fatalf("GetCurrentSession RPC failed: %v", err)
	}

	if resp.GetBase() == nil || !resp.GetBase().GetIsSuccess() {
		t.Fatalf("Expected successful response, got: %v", resp.GetBase().GetMessage())
	}

	session := resp.GetData()
	if session == nil {
		t.Fatal("Expected session data in response, got nil")
	}
	if session.GetSessionId() == "" {
		t.Error("Expected non-empty session ID")
	}
	if session.GetUserId() == "" {
		t.Error("Expected non-empty user ID")
	}
	if session.GetUsername() != "admin" {
		t.Errorf("Expected username 'admin', got %q", session.GetUsername())
	}
	if session.GetDeviceInfo() == "" {
		t.Error("Expected non-empty device info")
	}
	if session.GetCreatedAt() == "" {
		t.Error("Expected non-empty created_at")
	}
	if session.GetExpiresAt() == "" {
		t.Error("Expected non-empty expires_at")
	}
}

func TestSession_RevokeSession(t *testing.T) {
	skipIfNoE2E(t)
	conn := grpcConn(t)
	sessionClient := iamv1.NewSessionServiceClient(conn)

	// Single-device policy: each login revokes the user's previous sessions, so the
	// only session we can meaningfully revoke is the one just created. The access
	// token stays valid after revocation (JWT, not session-bound) so we reuse it.
	accessToken, _ := loginAsAdmin(t, conn)
	ctx := authCtx(accessToken)

	currentResp, err := sessionClient.GetCurrentSession(ctx, &iamv1.GetCurrentSessionRequest{})
	if err != nil {
		t.Fatalf("GetCurrentSession RPC failed: %v", err)
	}
	if currentResp.GetBase() == nil || !currentResp.GetBase().GetIsSuccess() {
		t.Fatalf("Expected successful GetCurrentSession, got: %v", currentResp.GetBase().GetMessage())
	}
	sessionID := currentResp.GetData().GetSessionId()
	userID := currentResp.GetData().GetUserId()

	revokeResp, err := sessionClient.RevokeSession(ctx, &iamv1.RevokeSessionRequest{SessionId: sessionID})
	if err != nil {
		t.Fatalf("RevokeSession RPC failed: %v", err)
	}
	if revokeResp.GetBase() == nil || !revokeResp.GetBase().GetIsSuccess() {
		t.Fatalf("Expected successful revocation, got: %v", revokeResp.GetBase().GetMessage())
	}

	listResp, err := sessionClient.ListActiveSessions(ctx, &iamv1.ListActiveSessionsRequest{
		Page:     1,
		PageSize: 100,
		UserId:   &userID,
	})
	if err != nil {
		t.Fatalf("ListActiveSessions RPC failed after revocation: %v", err)
	}
	for _, s := range listResp.GetData() {
		if s.GetSessionId() == sessionID {
			t.Errorf("Revoked session %q still listed as active", sessionID)
		}
	}

	// With no active session left, GetCurrentSession must not succeed.
	afterResp, err := sessionClient.GetCurrentSession(ctx, &iamv1.GetCurrentSessionRequest{})
	if err == nil && afterResp.GetBase().GetIsSuccess() {
		t.Error("Expected GetCurrentSession to fail after revoking the only session")
	}
}
