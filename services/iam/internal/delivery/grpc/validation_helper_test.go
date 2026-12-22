package grpc

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/mutugading/goapps-backend/services/iam/internal/domain/user"
	"github.com/mutugading/goapps-backend/services/iam/internal/infrastructure/password"
)

func TestDomainErrorToBaseResponse_AuthErrors(t *testing.T) {
	for err, code := range map[error]string{
		password.ErrPasswordTooShort: "400",
		password.ErrNoUppercase:      "400",
		password.ErrNoLowercase:      "400",
		password.ErrNoNumber:         "400",
		password.ErrNoSpecial:        "400",
		user.ErrInactive:             "403",
		user.ErrAccountLocked:        "403",
	} {
		resp := domainErrorToBaseResponse(fmt.Errorf("wrapped: %w", err))
		assert.Equal(t, code, resp.GetStatusCode(), err)
		assert.Contains(t, resp.GetMessage(), err.Error())
	}
}
