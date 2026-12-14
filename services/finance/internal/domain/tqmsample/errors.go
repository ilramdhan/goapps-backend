package tqmsample

import "errors"

// Domain errors. Wrap ErrInvalidInput / ErrNotFound with detail via fmt.Errorf("%w: ...").
var (
	ErrNotFound          = errors.New("tqm sample request not found")
	ErrInvalidTransition = errors.New("action not allowed in the current status")
	ErrForbidden         = errors.New("not allowed to perform this action on this request")
	ErrInvalidInput      = errors.New("invalid tqm sample request")
	ErrReasonRequired    = errors.New("a reason is required")
)
