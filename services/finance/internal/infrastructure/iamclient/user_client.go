package iamclient

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	iamv1 "github.com/mutugading/goapps-backend/gen/iam/v1"
)

// ErrUserNotFound means IAM has no such user (or the id is not a valid user id).
var ErrUserNotFound = errors.New("iam user not found")

// UserClient resolves IAM users for finance code.
type UserClient interface {
	// DisplayName returns the user's full name, or the username when IAM has no
	// name for them. ErrUserNotFound when the user does not exist.
	DisplayName(ctx context.Context, userID string) (string, error)
	Close() error
}

type grpcUserClient struct {
	conn          *grpc.ClientConn
	client        iamv1.UserServiceClient
	internalToken string
}

// NewUserClient dials IAM like NewClient (insecure in-cluster transport, the
// shared internal token as `x-internal-token`). GetUser / GetUserDetail are open
// to any authenticated caller, which the internal token satisfies.
func NewUserClient(host string, port int, internalToken string) (UserClient, error) {
	addr := fmt.Sprintf("%s:%d", host, port)
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("dial iam %s: %w", addr, err)
	}
	return &grpcUserClient{conn: conn, client: iamv1.NewUserServiceClient(conn), internalToken: internalToken}, nil
}

// DisplayName calls GetUser (existence and username), then GetUserDetail for the
// full name. A user without a detail row keeps the username.
func (g *grpcUserClient) DisplayName(ctx context.Context, userID string) (string, error) {
	if g.internalToken != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, "x-internal-token", g.internalToken)
	}
	u, err := g.client.GetUser(ctx, &iamv1.GetUserRequest{UserId: userID})
	if err != nil {
		return "", fmt.Errorf("get user rpc: %w", err)
	}
	if err := baseErr("get user", u.GetBase().GetIsSuccess(), u.GetBase().GetStatusCode(), u.GetBase().GetMessage()); err != nil {
		return "", err
	}
	username := u.GetData().GetUsername()
	d, err := g.client.GetUserDetail(ctx, &iamv1.GetUserDetailRequest{UserId: userID})
	if err != nil {
		return "", fmt.Errorf("get user detail rpc: %w", err)
	}
	if d.GetBase().GetIsSuccess() {
		if n := strings.TrimSpace(d.GetData().GetDetail().GetFullName()); n != "" {
			return n, nil
		}
		return username, nil
	}
	if d.GetBase().GetStatusCode() == "404" { // no detail row: the username is all IAM has
		return username, nil
	}
	return "", baseErr("get user detail", false, d.GetBase().GetStatusCode(), d.GetBase().GetMessage())
}

// baseErr maps a failed BaseResponse: 400 / 404 is ErrUserNotFound, anything else a plain error.
func baseErr(what string, ok bool, statusCode, msg string) error {
	switch {
	case ok:
		return nil
	case statusCode == "404" || statusCode == "400":
		return fmt.Errorf("%w: %s", ErrUserNotFound, msg)
	}
	return fmt.Errorf("%s: %s (%s)", what, msg, statusCode)
}

// Close releases the underlying gRPC connection.
func (g *grpcUserClient) Close() error { return g.conn.Close() }

type nopUserClient struct{}

// NewNopUserClient returns a UserClient for when IAM is not configured: it
// resolves nothing (empty name, no error).
func NewNopUserClient() UserClient { return nopUserClient{} }

func (nopUserClient) DisplayName(context.Context, string) (string, error) { return "", nil }
func (nopUserClient) Close() error                                        { return nil }
