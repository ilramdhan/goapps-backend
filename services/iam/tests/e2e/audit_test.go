package e2e_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"testing"

	iamv1 "github.com/mutugading/goapps-backend/gen/iam/v1"
)

func TestAudit_ListLogs(t *testing.T) {
	skipIfNoE2E(t)
	conn := grpcConn(t)
	auditClient := iamv1.NewAuditServiceClient(conn)

	// Login to generate at least one audit event (login event).
	accessToken, _ := loginAsAdmin(t, conn)
	ctx := authCtx(accessToken)

	resp, err := auditClient.ListAuditLogs(ctx, &iamv1.ListAuditLogsRequest{
		Page:     1,
		PageSize: 10,
	})
	if err != nil {
		t.Fatalf("ListAuditLogs RPC failed: %v", err)
	}

	if resp.GetBase() == nil || !resp.GetBase().GetIsSuccess() {
		t.Fatalf("Expected successful response, got: %v", resp.GetBase().GetMessage())
	}

	logs := resp.GetData()
	if len(logs) == 0 {
		t.Fatal("Expected at least 1 audit log after login, got 0")
	}

	// Verify the first log has expected fields populated.
	log := logs[0]
	if log.GetLogId() == "" {
		t.Error("Expected non-empty log ID")
	}
	if log.GetUserId() == "" {
		t.Error("Expected non-empty user ID")
	}
	if log.GetUsername() == "" {
		t.Error("Expected non-empty username")
	}
	if log.GetPerformedAt() == "" {
		t.Error("Expected non-empty performed_at")
	}
	if log.GetEventType() == iamv1.EventType_EVENT_TYPE_UNSPECIFIED {
		t.Error("Expected event type to not be UNSPECIFIED")
	}

	// Verify pagination is returned.
	if resp.GetPagination() == nil {
		t.Error("Expected pagination in response")
	} else if resp.GetPagination().GetTotalItems() == 0 {
		t.Error("Expected total_items > 0")
	}
}

func TestAudit_GetLog(t *testing.T) {
	skipIfNoE2E(t)
	conn := grpcConn(t)
	auditClient := iamv1.NewAuditServiceClient(conn)

	// Login to ensure audit logs exist.
	accessToken, _ := loginAsAdmin(t, conn)
	ctx := authCtx(accessToken)

	// List logs to get a valid log ID.
	listResp, err := auditClient.ListAuditLogs(ctx, &iamv1.ListAuditLogsRequest{
		Page:     1,
		PageSize: 10,
	})
	if err != nil {
		t.Fatalf("ListAuditLogs RPC failed: %v", err)
	}
	if listResp.GetBase() == nil || !listResp.GetBase().GetIsSuccess() {
		t.Fatalf("Expected successful list response, got: %v", listResp.GetBase().GetMessage())
	}
	if len(listResp.GetData()) == 0 {
		t.Fatal("Expected at least 1 audit log to retrieve, got 0")
	}

	logID := listResp.GetData()[0].GetLogId()

	// Get the specific audit log by ID.
	getResp, err := auditClient.GetAuditLog(ctx, &iamv1.GetAuditLogRequest{
		LogId: logID,
	})
	if err != nil {
		t.Fatalf("GetAuditLog RPC failed: %v", err)
	}

	if getResp.GetBase() == nil || !getResp.GetBase().GetIsSuccess() {
		t.Fatalf("Expected successful response, got: %v", getResp.GetBase().GetMessage())
	}

	log := getResp.GetData()
	if log == nil {
		t.Fatal("Expected audit log data in response, got nil")
	}
	if log.GetLogId() != logID {
		t.Errorf("Expected log ID %q, got %q", logID, log.GetLogId())
	}
	if log.GetUserId() == "" {
		t.Error("Expected non-empty user ID")
	}
	if log.GetUsername() == "" {
		t.Error("Expected non-empty username")
	}
	if log.GetPerformedAt() == "" {
		t.Error("Expected non-empty performed_at")
	}
	if log.GetEventType() == iamv1.EventType_EVENT_TYPE_UNSPECIFIED {
		t.Error("Expected event type to not be UNSPECIFIED")
	}
	if log.GetServiceName() == "" {
		t.Error("Expected non-empty service name")
	}
}

func TestAudit_GetSummary(t *testing.T) {
	skipIfNoE2E(t)
	conn := grpcConn(t)
	auditClient := iamv1.NewAuditServiceClient(conn)

	// Login to ensure some audit events exist and get a token.
	accessToken, _ := loginAsAdmin(t, conn)
	ctx := authCtx(accessToken)

	resp, err := auditClient.GetAuditSummary(ctx, &iamv1.GetAuditSummaryRequest{
		TimeRange: "month",
	})
	if err != nil {
		t.Fatalf("GetAuditSummary RPC failed: %v", err)
	}

	if resp.GetBase() == nil || !resp.GetBase().GetIsSuccess() {
		t.Fatalf("Expected successful response, got: %v", resp.GetBase().GetMessage())
	}

	summary := resp.GetData()
	if summary == nil {
		t.Fatal("Expected audit summary data in response, got nil")
	}

	// After at least one login, we expect total events and login count to be positive.
	if summary.GetTotalEvents() <= 0 {
		t.Errorf("Expected total_events > 0, got %d", summary.GetTotalEvents())
	}
	if summary.GetLoginCount() <= 0 {
		t.Errorf("Expected login_count > 0 after logging in, got %d", summary.GetLoginCount())
	}
}

// TestAudit_ChangePasswordRecorded guards chk_event_type: the PASSWORD_CHANGE audit
// insert used to fail (raw "CHANGE_PASSWORD") and was only logged as a warning.
func TestAudit_ChangePasswordRecorded(t *testing.T) {
	skipIfNoE2E(t)
	conn := grpcConn(t)
	adminToken, _ := loginAsAdmin(t, conn)
	adminCtx := authCtx(adminToken)

	// Throwaway user, so the shared admin password stays unchanged.
	suffix := fmt.Sprintf("%06d", rand.IntN(999999))
	username := "e2epwd_" + suffix
	created, err := iamv1.NewUserServiceClient(conn).CreateUser(adminCtx, &iamv1.CreateUserRequest{
		Username: username, Email: username + "@test.local", Password: "TestPass123!",
		EmployeeCode: "PWD" + suffix, FullName: "E2E Pwd " + suffix, FirstName: "E2E", LastName: "Pwd" + suffix,
	})
	if err != nil || !created.GetBase().GetIsSuccess() {
		t.Fatalf("CreateUser failed: %v %v", err, created.GetBase().GetMessage())
	}
	userID := created.GetData().GetUser().GetUserId()

	authClient := iamv1.NewAuthServiceClient(conn)
	login, err := authClient.Login(context.Background(), &iamv1.LoginRequest{Username: username, Password: "TestPass123!", DeviceInfo: "e2e-test"})
	if err != nil || !login.GetBase().GetIsSuccess() {
		t.Fatalf("Login as new user failed: %v %v", err, login.GetBase().GetMessage())
	}
	upd, err := authClient.UpdatePassword(authCtx(login.GetData().GetAccessToken()), &iamv1.UpdatePasswordRequest{
		CurrentPassword: "TestPass123!", NewPassword: "NewPass456!", ConfirmPassword: "NewPass456!",
	})
	if err != nil || !upd.GetBase().GetIsSuccess() {
		t.Fatalf("UpdatePassword failed: %v %v", err, upd.GetBase().GetMessage())
	}
	// The session that changed the password stays signed in.
	refreshed, err := authClient.RefreshToken(context.Background(), &iamv1.RefreshTokenRequest{RefreshToken: login.GetData().GetRefreshToken()})
	if err != nil || !refreshed.GetBase().GetIsSuccess() {
		t.Fatalf("RefreshToken after password change failed: %v %v", err, refreshed.GetBase().GetMessage())
	}

	// The audit write is synchronous within UpdatePassword, so the row exists now.
	logs, err := iamv1.NewAuditServiceClient(conn).ListAuditLogs(adminCtx, &iamv1.ListAuditLogsRequest{
		Page: 1, PageSize: 10, EventType: iamv1.EventType_EVENT_TYPE_PASSWORD_CHANGE, UserId: &userID,
	})
	if err != nil || !logs.GetBase().GetIsSuccess() {
		t.Fatalf("ListAuditLogs failed: %v %v", err, logs.GetBase().GetMessage())
	}
	if len(logs.GetData()) != 1 {
		t.Fatalf("Expected 1 PASSWORD_CHANGE audit row for %s, got %d", username, len(logs.GetData()))
	}
	if got := logs.GetData()[0].GetEventType(); got != iamv1.EventType_EVENT_TYPE_PASSWORD_CHANGE {
		t.Errorf("Expected event type PASSWORD_CHANGE, got %v", got)
	}
}
