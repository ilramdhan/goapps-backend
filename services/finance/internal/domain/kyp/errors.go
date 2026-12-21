// Package kyp holds the KYP (Know Your Product) domain: master data (process types,
// classifications, material types) and the KYP document with its revisions.
package kyp

import "errors"

// Domain errors for KYP master data.
var (
	// ErrProcessTypeNotFound is returned when a process type does not exist.
	ErrProcessTypeNotFound = errors.New("kyp process type not found")
	// ErrClassificationNotFound is returned when a classification does not exist.
	ErrClassificationNotFound = errors.New("kyp classification not found")
	// ErrMaterialTypeNotFound is returned when a material type does not exist.
	ErrMaterialTypeNotFound = errors.New("kyp material type not found")
	// ErrAlreadyExists is returned when a code is already used.
	ErrAlreadyExists = errors.New("kyp master code already exists")
	// ErrEmptyCode is returned when the code is empty.
	ErrEmptyCode = errors.New("code cannot be empty")
	// ErrInvalidCode is returned when the code is not upper-case [A-Z][A-Z0-9_ -]* or exceeds 30 chars.
	ErrInvalidCode = errors.New("code must match ^[A-Z][A-Z0-9_ -]*$ and be at most 30 characters")
	// ErrEmptyName is returned when the name is empty.
	ErrEmptyName = errors.New("name cannot be empty")
	// ErrNameTooLong is returned when the name exceeds 100 characters.
	ErrNameTooLong = errors.New("name must be at most 100 characters")
	// ErrInvalidSortOrder is returned when the sort order is outside 0..10000.
	ErrInvalidSortOrder = errors.New("sort order must be between 0 and 10000")
	// ErrInvalidParam is returned when a parameter template row is invalid.
	ErrInvalidParam = errors.New("invalid parameter template row")
	// ErrTooManyParams is returned when a template has more than MaxTemplateParams rows.
	ErrTooManyParams = errors.New("parameter template has too many rows (max 50)")
	// ErrInvalidField is returned when a relevant field is not one of the allowed attribute fields.
	ErrInvalidField = errors.New("invalid relevant field")
	// ErrTooManyFields is returned when a material type lists more fields than allowed.
	ErrTooManyFields = errors.New("too many relevant fields (max 8)")
	// ErrDuplicateField is returned when a relevant field is listed twice.
	ErrDuplicateField = errors.New("duplicate relevant field")
	// ErrEmptyActor is returned when the acting user is empty.
	ErrEmptyActor = errors.New("created_by/updated_by cannot be empty")
)

// Domain errors for KYP documents and revisions (K004).
var (
	// ErrKypNotFound is returned when a KYP does not exist.
	ErrKypNotFound = errors.New("kyp not found")
	// ErrRevisionNotFound is returned when a revision does not exist.
	ErrRevisionNotFound = errors.New("kyp revision not found")
	// ErrKypNameExists is returned when the (case-insensitive) KYP name is already used.
	ErrKypNameExists = errors.New("kyp name already exists")
	// ErrInvalidKypName is returned when the KYP name is empty or longer than 100 characters.
	ErrInvalidKypName = errors.New("kyp name must be 1-100 characters")
	// ErrRevisionNotDraft is returned when a non-DRAFT revision is edited (RELEASED is immutable).
	ErrRevisionNotDraft = errors.New("only a DRAFT revision can be changed")
	// ErrInvalidContent is returned when a revision field is invalid.
	ErrInvalidContent = errors.New("invalid kyp content")
	// ErrDuplicateRefKey is returned when two materials share a ref_key.
	ErrDuplicateRefKey = errors.New("duplicate material ref_key")
	// ErrDuplicateLabel is returned when two steps share a label.
	ErrDuplicateLabel = errors.New("duplicate step label")
	// ErrDuplicateInput is returned when a step lists the same source at the same position twice.
	ErrDuplicateInput = errors.New("duplicate step input")
	// ErrUnknownReference is returned when an input refers to a material or step not in the revision.
	ErrUnknownReference = errors.New("input refers to an unknown material or step")
	// ErrCycle is returned when the step graph has a cycle.
	ErrCycle = errors.New("process graph has a cycle")
	// ErrNotOneFinalStep is returned when the graph does not end in exactly one step.
	ErrNotOneFinalStep = errors.New("exactly one final process must feed the packing")
	// ErrInvalidEnds is returned when an input has ends outside 1..999.
	ErrInvalidEnds = errors.New("ends must be between 1 and 999")
	// ErrUnknownMasterCode is returned when a classification, material type, process type,
	// machine or customer referenced by the revision does not exist.
	ErrUnknownMasterCode = errors.New("unknown master reference")

	// ErrDraftExists is returned when a KYP already has a DRAFT revision, so a new revision cannot be opened (F2.2).
	ErrDraftExists = errors.New("kyp already has a draft revision")
	// ErrEmptyRevision is returned when a revision without any process step is released (K004 review: an empty
	// draft is valid to save, not to release).
	ErrEmptyRevision = errors.New("revision has no process step and cannot be released")
)
