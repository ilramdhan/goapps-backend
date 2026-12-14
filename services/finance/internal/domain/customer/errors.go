// Package customer provides domain logic for the finance customer master (mst_customer).
package customer

import "errors"

// Domain errors for customer operations.
var (
	ErrNotFound          = errors.New("customer not found")
	ErrAlreadyExists     = errors.New("customer already exists")
	ErrEmptyCode         = errors.New("customer code cannot be empty")
	ErrCodeTooLong       = errors.New("customer code must be at most 60 characters")
	ErrEmptyName         = errors.New("customer name cannot be empty")
	ErrNameTooLong       = errors.New("customer name must be at most 300 characters")
	ErrShortNameTooLong  = errors.New("customer short name must be at most 60 characters")
	ErrTaxNoTooLong      = errors.New("customer tax no must be at most 60 characters")
	ErrParentCodeTooLong = errors.New("customer parent code must be at most 60 characters")
	ErrEmptyCreatedBy    = errors.New("created_by cannot be empty")
	// ErrSyncNotConfigured is returned when a sync is requested but no Oracle source is wired.
	ErrSyncNotConfigured = errors.New("customer sync is not configured")
)
