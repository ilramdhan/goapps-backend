package iamnotifier

import (
	"context"
	"errors"

	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/iamclient"
)

// TqmUserNames implements tqmsample.UserNameResolver on the IAM user client.
type TqmUserNames struct{ client iamclient.UserClient }

// NewTqmUserNames constructs the resolver.
func NewTqmUserNames(client iamclient.UserClient) *TqmUserNames { return &TqmUserNames{client: client} }

// UserName returns the display name of a user; an unknown user is tqm.ErrUserNotFound.
func (r *TqmUserNames) UserName(ctx context.Context, userID string) (string, error) {
	name, err := r.client.DisplayName(ctx, userID)
	if errors.Is(err, iamclient.ErrUserNotFound) {
		return "", tqm.ErrUserNotFound
	}
	return name, err
}
