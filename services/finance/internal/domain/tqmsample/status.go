package tqmsample

import "slices"

// Type is the request flow (matches chk_tqm_sample_request_type).
type Type string

// Request types.
const (
	TypeColor  Type = "COLOR"
	TypeSample Type = "SAMPLE"
)

// Status is a request state (PRD §4; matches chk_tqm_sample_request_status).
type Status string

// Request statuses. Phase 1 drives only DRAFT..CANCELLED via Transition; the
// rest exist so the schema and enum stay stable for later phases.
const (
	StatusDraft       Status = "DRAFT"
	StatusSubmitted   Status = "SUBMITTED"
	StatusApproved    Status = "APPROVED"
	StatusRejected    Status = "REJECTED"
	StatusLabTrial    Status = "LAB_TRIAL"
	StatusResult      Status = "RESULT"
	StatusReadyToSend Status = "READY_TO_SEND"
	StatusDespatched  Status = "DESPATCHED"
	StatusFeedback    Status = "FEEDBACK"
	StatusClosed      Status = "CLOSED"
	StatusCancelled   Status = "CANCELLED"
)

// AllStatuses lists every status in enum order.
var AllStatuses = []Status{StatusDraft, StatusSubmitted, StatusApproved, StatusRejected, StatusLabTrial,
	StatusResult, StatusReadyToSend, StatusDespatched, StatusFeedback, StatusClosed, StatusCancelled}

// Action is a request action; also the history action label.
type Action string

// Transition actions (the table in transition.go).
const (
	ActionSubmit  Action = "SUBMIT"
	ActionApprove Action = "APPROVE"
	ActionReject  Action = "REJECT"
	ActionRevise  Action = "REVISE"
	ActionCancel  Action = "CANCEL"
	ActionUpdate  Action = "UPDATE"
)

// History-only actions (not transitions).
const (
	ActionCreate    Action = "CREATE"
	ActionDuplicate Action = "DUPLICATE"
)

// AllActions lists every transition action.
var AllActions = []Action{ActionSubmit, ActionApprove, ActionReject, ActionRevise, ActionCancel, ActionUpdate}

// IAM role codes (IAM migration 000102).
const (
	RoleRequester  = "TQM_SAMPLE_REQUESTER"
	RoleOfficer    = "TQM_SAMPLE_OFFICER"
	RoleApprover   = "TQM_SAMPLE_APPROVER"
	RoleSuperAdmin = "SUPER_ADMIN"
)

// Actor is the user performing an action.
type Actor struct {
	UserID string
	Name   string
	Roles  []string
}

// IsSuperAdmin reports the SUPER_ADMIN role.
func (a Actor) IsSuperAdmin() bool { return slices.Contains(a.Roles, RoleSuperAdmin) }

// Has reports whether the actor holds role; a super admin holds every role.
func (a Actor) Has(role string) bool { return a.IsSuperAdmin() || slices.Contains(a.Roles, role) }
