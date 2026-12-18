package grpc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	payrollv1 "github.com/mutugading/goapps-backend/gen/payroll/v1"

	"github.com/mutugading/goapps-backend/services/payroll/internal/domain/apperr"
)

// D-79 (4), T033q: SUPER_ADMIN is subject to permissions like any other role. These cover the in-handler checks
// that used to accept the role (commit run, PII reveal) and the idempotency rights hash.

func adminCtx(perms ...string) context.Context {
	ctx := context.WithValue(context.Background(), AuthRolesKey, []string{"SUPER_ADMIN"})
	return context.WithValue(ctx, AuthPermissionsKey, perms)
}

func TestValidateCreateRun_CommitNeedsPermissionForAdmin(t *testing.T) {
	req := &payrollv1.CreateRunRequest{Yymm: 202611, Mode: payrollv1.RunMode_RUN_MODE_COMMIT, ProcessDate: "2026-11-25"}
	_, err := validateCreateRun(adminCtx(permRunDry), req)
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != apperr.CodePermissionDenied {
		t.Fatalf("admin without %s: err = %v, want PermissionDenied", permRunCommit, err)
	}
	if _, err := validateCreateRun(adminCtx(permRunDry, permRunCommit), req); err != nil {
		t.Fatalf("admin with %s: %v", permRunCommit, err)
	}
}

func TestCaller_RevealPIINeedsPermissionForAdmin(t *testing.T) {
	if caller(adminCtx(permEmployeeView)).RevealPII {
		t.Fatal("SUPER_ADMIN without employee.update must not see PII")
	}
	if !caller(adminCtx(permEmployeeUpdate)).RevealPII {
		t.Fatal("holder of employee.update must see PII")
	}
}

func TestCallerRightsHash_IgnoresRoles(t *testing.T) {
	plain := context.WithValue(context.Background(), AuthPermissionsKey, []string{permEmployeeView})
	if callerRightsHash(adminCtx(permEmployeeView)) != callerRightsHash(plain) {
		t.Fatal("rights hash must depend on scopes and permissions only, not on the SUPER_ADMIN role")
	}
	if callerRightsHash(adminCtx(permEmployeeView)) == callerRightsHash(adminCtx(permEmployeeView, permEmployeeUpdate)) {
		t.Fatal("a permission change must change the rights hash")
	}
}

// TestIAMSeedCoversPermissions: every permission the payroll service checks must be seeded by the IAM payroll
// migrations (seed_payroll_menu_and_permissions grants SUPER_ADMIN all payroll.* except salary.amount.view; the other three seed_payroll_* grant what they
// insert), otherwise admins are locked out now that the role bypass is gone (D-79 (4)).
func TestIAMSeedCoversPermissions(t *testing.T) {
	files, err := filepath.Glob("../../../../iam/migrations/postgres/*_seed_payroll_*.up.sql")
	if err != nil || len(files) != 4 {
		t.Fatalf("IAM payroll seeds not found: %v %v", files, err)
	}
	var seed strings.Builder
	for _, f := range files {
		b, err := os.ReadFile(f) //nolint:gosec // fixed in-repo path
		if err != nil {
			t.Fatal(err)
		}
		seed.Write(b)
	}
	want := map[string]bool{permRunCommit: true, permEmployeeUpdate: true, permSalaryAmount: true}
	for _, p := range rpcPermissions {
		want[p] = true
	}
	for p := range want {
		if !strings.Contains(seed.String(), "'"+p+"'") {
			t.Errorf("%s is checked by payroll but not seeded in IAM seed_payroll_* migrations", p)
		}
	}
}
