package tqmsample

import "errors"

// Domain errors. Wrap ErrInvalidInput / ErrNotFound with detail via fmt.Errorf("%w: ...").
var (
	ErrNotFound           = errors.New("tqm sample request not found")
	ErrInvalidTransition  = errors.New("action not allowed in the current status")
	ErrForbidden          = errors.New("not allowed to perform this action on this request")
	ErrInvalidInput       = errors.New("invalid tqm sample request")
	ErrReasonRequired     = errors.New("a reason is required")
	ErrLabNotFound        = errors.New("lab trial or variant not found")
	ErrShipmentNotFound   = errors.New("tqm sample shipment not found")
	ErrAttachmentNotFound = errors.New("tqm sample attachment not found")
	ErrUserNotFound       = errors.New("user not found")
	ErrShipmentExists     = errors.New("the request already has a shipment")
	ErrLabIncomplete      = errors.New("lab trial needs at least one variant and a result on every variant")
)
