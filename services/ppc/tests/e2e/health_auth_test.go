package e2e_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/health/grpc_health_v1"

	ppcv1 "github.com/mutugading/goapps-backend/gen/ppc/v1"
)

func TestHealth_Serving(t *testing.T) {
	skipIfNoE2E(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := grpc_health_v1.NewHealthClient(grpcConn(t)).Check(ctx, &grpc_health_v1.HealthCheckRequest{Service: "ppc.v1.PPCService"})
	if err != nil {
		t.Fatalf("health check: %v", err)
	}
	if resp.GetStatus() != grpc_health_v1.HealthCheckResponse_SERVING {
		t.Fatalf("status = %v, want SERVING", resp.GetStatus())
	}
}

func TestAuth_NoToken_Unauthenticated(t *testing.T) {
	skipIfNoE2E(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := ppcClient(t).ListMachineGroups(ctx, &ppcv1.ListMachineGroupsRequest{Page: 1, PageSize: 10})
	requireStatus(t, resp.GetBase(), err, "401")
}

func TestAuth_BadSignature_Unauthenticated(t *testing.T) {
	skipIfNoE2E(t)
	t.Setenv("E2E_JWT_SECRET", "not-the-server-secret")
	resp, err := ppcClient(t).ListMachineGroups(ctxWithToken(t, mintToken(t, []string{"SUPER_ADMIN"}, nil)),
		&ppcv1.ListMachineGroupsRequest{Page: 1, PageSize: 10})
	requireStatus(t, resp.GetBase(), err, "401")
}

// ListMlrEntries is gated by ppc.plan.mlrmatch.view (rpcPermissions). The
// interceptor rejects before the handler runs, so the probe never writes.
func TestPermission_MissingPermission_Denied(t *testing.T) {
	skipIfNoE2E(t)
	c := ppcClient(t)
	denied := ctxWithToken(t, mintToken(t, []string{"VIEWER"}, []string{"ppc.master.view"}))
	resp, err := c.ListMlrEntries(denied, &ppcv1.ListMlrEntriesRequest{Page: 1, PageSize: 10})
	requireStatus(t, resp.GetBase(), err, "403")

	allowed := ctxWithToken(t, mintToken(t, []string{"VIEWER"}, []string{"ppc.plan.mlrmatch.view"}))
	resp, err = c.ListMlrEntries(allowed, &ppcv1.ListMlrEntriesRequest{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("rpc error: %v", err)
	}
	if resp.GetBase().GetStatusCode() == "403" || resp.GetBase().GetStatusCode() == "401" {
		t.Fatalf("granted permission still rejected: %s", resp.GetBase().GetMessage())
	}
}
