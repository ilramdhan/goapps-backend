package grpc

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	protectedMethod = "/iam.v1.UserService/CreateUser" // needs iam.user.account.create
	internalSecret  = "internal-secret"
)

type fakeStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (f *fakeStream) Context() context.Context { return f.ctx }

func ctxWithInternalToken(token string) context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-internal-token", token))
}

// runStream returns the context the handler saw (nil if the handler was not reached).
func runStream(i grpc.StreamServerInterceptor, ctx context.Context, method string) (context.Context, error) {
	var seen context.Context
	err := i(nil, &fakeStream{ctx: ctx}, &grpc.StreamServerInfo{FullMethod: method},
		func(_ any, ss grpc.ServerStream) error { seen = ss.Context(); return nil })
	return seen, err
}

func runUnary(i grpc.UnaryServerInterceptor, ctx context.Context, method string) (context.Context, error) {
	var seen context.Context
	_, err := i(ctx, nil, &grpc.UnaryServerInfo{FullMethod: method},
		func(c context.Context, _ any) (any, error) { seen = c; return nil, nil })
	return seen, err
}

// The unary and stream interceptors must make the same decisions.
func TestAuthInterceptors_SameDecisions(t *testing.T) {
	svc := newTestJWTService()
	valid := generateTestAccessToken(t, svc)

	for _, secret := range []string{internalSecret, ""} {
		unary, stream := AuthInterceptor(svc, nil, nil, secret), AuthStreamInterceptor(svc, nil, nil, secret)
		for name, tc := range map[string]struct {
			ctx      context.Context
			method   string
			wantUser string
			ok       bool
		}{
			"public without token":   {context.Background(), "/iam.v1.AuthService/Login", "", true},
			"no token":               {context.Background(), protectedMethod, "", false},
			"invalid token":          {ctxWithToken("garbage"), protectedMethod, "", false},
			"valid token":            {ctxWithToken(valid), protectedMethod, "testuser", true},
			"wrong internal token":   {ctxWithInternalToken("nope"), protectedMethod, "", false},
			"empty internal token":   {ctxWithInternalToken(""), protectedMethod, "", false},
			"correct internal token": {ctxWithInternalToken(internalSecret), protectedMethod, "system", secret != ""},
		} {
			t.Run(fmt.Sprintf("secret=%t/%s", secret != "", name), func(t *testing.T) {
				uCtx, uErr := runUnary(unary, tc.ctx, tc.method)
				sCtx, sErr := runStream(stream, tc.ctx, tc.method)
				if !tc.ok {
					assert.Equal(t, codes.Unauthenticated, status.Code(uErr))
					assert.Equal(t, codes.Unauthenticated, status.Code(sErr))
					assert.Nil(t, uCtx, "handler must not run")
					assert.Nil(t, sCtx, "handler must not run")
					return
				}
				require.NoError(t, uErr)
				require.NoError(t, sErr)
				assert.Equal(t, tc.wantUser, GetUsernameFromCtx(uCtx))
				assert.Equal(t, tc.wantUser, GetUsernameFromCtx(sCtx))
			})
		}
	}
}

func TestPermissionInterceptors_SameDecisions(t *testing.T) {
	for name, tc := range map[string]struct {
		roles, perms []string
		method       string
		want         codes.Code
	}{
		"public":              {nil, nil, "/iam.v1.AuthService/Login", codes.OK},
		"super admin":         {[]string{"SUPER_ADMIN"}, nil, "/iam.v1.Unknown/Method", codes.OK},
		"unmapped is denied":  {[]string{"ADMIN"}, []string{"iam.user.account.create"}, "/iam.v1.Unknown/Method", codes.PermissionDenied},
		"authenticated only":  {nil, nil, "/iam.v1.AuthService/GetCurrentUser", codes.OK},
		"has permission":      {nil, []string{"iam.user.account.create"}, protectedMethod, codes.OK},
		"other permission":    {nil, []string{"iam.user.account.view"}, protectedMethod, codes.PermissionDenied},
		"system has no perms": {[]string{"system"}, []string{}, protectedMethod, codes.PermissionDenied},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := ctxWithRolesAndPerms(tc.roles, tc.perms)
			_, uErr := runUnary(PermissionInterceptor(), ctx, tc.method)
			_, sErr := runStream(PermissionStreamInterceptor(), ctx, tc.method)
			assert.Equal(t, tc.want, status.Code(uErr))
			assert.Equal(t, tc.want, status.Code(sErr))
		})
	}
}

func TestRecoveryInterceptors_HidePanicDetails(t *testing.T) {
	_, uErr := RecoveryInterceptor()(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: protectedMethod},
		func(context.Context, any) (any, error) { panic("db password is hunter2") })
	sErr := StreamRecoveryInterceptor()(nil, &fakeStream{ctx: context.Background()}, &grpc.StreamServerInfo{FullMethod: protectedMethod},
		func(any, grpc.ServerStream) error { panic("db password is hunter2") })
	for _, err := range []error{uErr, sErr} {
		assert.Equal(t, codes.Internal, status.Code(err))
		assert.NotContains(t, err.Error(), "hunter2")
	}
}

func TestRequestIDInterceptor(t *testing.T) {
	ctx, err := runUnary(RequestIDInterceptor(), metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-request-id", "abc")), protectedMethod)
	require.NoError(t, err)
	assert.Equal(t, "abc", ctx.Value(RequestIDKey))

	ctx, err = runUnary(RequestIDInterceptor(), context.Background(), protectedMethod)
	require.NoError(t, err)
	assert.NotEmpty(t, ctx.Value(RequestIDKey))
}

func TestTimeoutInterceptor(t *testing.T) {
	ctx, err := runUnary(TimeoutInterceptor(time.Minute), context.Background(), protectedMethod)
	require.NoError(t, err)
	_, ok := ctx.Deadline()
	assert.True(t, ok)

	parent, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	want, _ := parent.Deadline()
	ctx, err = runUnary(TimeoutInterceptor(time.Minute), parent, protectedMethod)
	require.NoError(t, err)
	got, _ := ctx.Deadline()
	assert.Equal(t, want, got, "the caller's deadline is kept")
}

func TestErrorMapper(t *testing.T) {
	require.NoError(t, ErrorMapper(nil))
	for want, err := range map[codes.Code]error{
		codes.Canceled:         fmt.Errorf("query: %w", context.Canceled),
		codes.DeadlineExceeded: fmt.Errorf("query: %w", context.DeadlineExceeded),
		codes.NotFound:         errors.New("entity not found"),
		codes.AlreadyExists:    errors.New("entity already exists"),
		codes.InvalidArgument:  errors.New("invalid credentials"),
		codes.Unauthenticated:  errors.New("unauthorized access"),
		codes.PermissionDenied: errors.New("permission denied"),
		codes.Internal:         errors.New("boom"),
	} {
		assert.Equal(t, want, status.Code(ErrorMapper(err)), err.Error())
	}
}
