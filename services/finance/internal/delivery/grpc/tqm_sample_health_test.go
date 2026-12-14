package grpc

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/config"
)

// TestTqmSampleHealth checks the real server reports SERVING for both
// TQM sample services.
func TestTqmSampleHealth(t *testing.T) {
	srv, err := NewServer(&config.ServerConfig{}, nil, testJWTConfig(), nil, nil)
	require.NoError(t, err)
	financev1.RegisterTqmSampleMasterServiceServer(srv.GRPCServer(), &TqmSampleMasterHandler{})
	financev1.RegisterTqmSampleRequestServiceServer(srv.GRPCServer(), &TqmSampleRequestHandler{})

	lis, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = srv.GRPCServer().Serve(lis) }()
	t.Cleanup(srv.GRPCServer().Stop)

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	hc := grpc_health_v1.NewHealthClient(conn)
	for _, svc := range []string{"finance.v1.TqmSampleMasterService", "finance.v1.TqmSampleRequestService"} {
		resp, err := hc.Check(context.Background(), &grpc_health_v1.HealthCheckRequest{Service: svc})
		require.NoError(t, err, svc)
		require.Equal(t, grpc_health_v1.HealthCheckResponse_SERVING, resp.GetStatus(), svc)
	}
}
