package iamclient_test

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	commonv1 "github.com/mutugading/goapps-backend/gen/common/v1"
	iamv1 "github.com/mutugading/goapps-backend/gen/iam/v1"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/iamclient"
)

type fakeUsers struct {
	iamv1.UnimplementedUserServiceServer
	token  string
	noName map[string]bool // users whose detail has no full name
	noRow  map[string]bool // users without a detail row
}

func fail(code string) *commonv1.BaseResponse {
	return &commonv1.BaseResponse{IsSuccess: false, StatusCode: code, Message: "nope"}
}

func (f *fakeUsers) GetUser(ctx context.Context, r *iamv1.GetUserRequest) (*iamv1.GetUserResponse, error) {
	if md, _ := metadata.FromIncomingContext(ctx); len(md.Get("x-internal-token")) == 0 || md.Get("x-internal-token")[0] != f.token {
		return &iamv1.GetUserResponse{Base: fail("401")}, nil
	}
	switch r.GetUserId() {
	case "missing":
		return &iamv1.GetUserResponse{Base: fail("404")}, nil
	case "boom":
		return &iamv1.GetUserResponse{Base: fail("500")}, nil
	}
	return &iamv1.GetUserResponse{Base: &commonv1.BaseResponse{IsSuccess: true, StatusCode: "200"},
		Data: &iamv1.User{Username: "login-" + r.GetUserId()}}, nil
}

func (f *fakeUsers) GetUserDetail(_ context.Context, r *iamv1.GetUserDetailRequest) (*iamv1.GetUserDetailResponse, error) {
	if f.noRow[r.GetUserId()] {
		return &iamv1.GetUserDetailResponse{Base: fail("404")}, nil
	}
	name := "Full " + r.GetUserId()
	if f.noName[r.GetUserId()] {
		name = " "
	}
	return &iamv1.GetUserDetailResponse{Base: &commonv1.BaseResponse{IsSuccess: true, StatusCode: "200"},
		Data: &iamv1.UserWithDetail{Detail: &iamv1.UserDetail{FullName: name}}}, nil
}

func TestUserClient_DisplayName(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := grpc.NewServer()
	iamv1.RegisterUserServiceServer(srv, &fakeUsers{token: "secret", noName: map[string]bool{"anon": true}, noRow: map[string]bool{"nodetail": true}})
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	c, err := iamclient.NewUserClient("127.0.0.1", lis.Addr().(*net.TCPAddr).Port, "secret")
	require.NoError(t, err)
	defer func() { require.NoError(t, c.Close()) }()
	ctx := context.Background()

	for id, want := range map[string]string{"u1": "Full u1", "anon": "login-anon", "nodetail": "login-nodetail"} {
		got, err := c.DisplayName(ctx, id)
		require.NoError(t, err, id)
		assert.Equal(t, want, got, id)
	}
	_, err = c.DisplayName(ctx, "missing")
	assert.ErrorIs(t, err, iamclient.ErrUserNotFound)
	_, err = c.DisplayName(ctx, "boom")
	require.Error(t, err)
	assert.NotErrorIs(t, err, iamclient.ErrUserNotFound, "a 500 is an error, not an unknown user")

	bad, err := iamclient.NewUserClient("127.0.0.1", lis.Addr().(*net.TCPAddr).Port, "wrong")
	require.NoError(t, err)
	defer func() { require.NoError(t, bad.Close()) }()
	_, err = bad.DisplayName(ctx, "u1")
	assert.Error(t, err, "the internal token is sent and checked")
}

func TestNopUserClient(t *testing.T) {
	name, err := iamclient.NewNopUserClient().DisplayName(context.Background(), "u1")
	require.NoError(t, err)
	assert.Empty(t, name)
}
