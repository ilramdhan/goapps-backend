package tqmsample

import (
	"encoding/json"
	"time"
)

// Request is a TQM sample development request (COLOR or SAMPLE). Exactly one of
// Color / Advice is set and matches Type.
type Request struct {
	ID              int64         `json:"request_id"`
	Type            Type          `json:"type"`
	RequestNo       string        `json:"request_no"`
	Status          Status        `json:"status"`
	Revision        int32         `json:"revision"`
	CustomerCode    string        `json:"customer_code"`
	CustomerName    string        `json:"customer_name"`
	ParentID        int64         `json:"parent_id"`
	SourceRequestID int64         `json:"source_request_id"`
	SourceVariantID int64         `json:"source_variant_id"`
	RequesterUserID string        `json:"requester_user_id"`
	RequesterName   string        `json:"requester_name"`
	ApproverUserID  string        `json:"approver_user_id"`
	ApproverName    string        `json:"approver_name"`
	SubmittedAt     *time.Time    `json:"submitted_at"`
	DecidedAt       *time.Time    `json:"decided_at"`
	CreatedAt       time.Time     `json:"created_at"`
	CreatedBy       string        `json:"created_by"`
	UpdatedAt       *time.Time    `json:"updated_at"`
	UpdatedBy       *string       `json:"updated_by"`
	Color           *ColorDetail  `json:"color,omitempty"`
	Advice          *AdviceDetail `json:"advice,omitempty"`
}

// IsProspect reports a customer not in the master (no code).
func (r *Request) IsProspect() bool { return r.CustomerCode == "" }

// SnapshotJSON is the full request as JSON (stored on the REVISE history row).
func (r *Request) SnapshotJSON() ([]byte, error) { return json.Marshal(r) }

// Apply records the side effects of a successful transition to status to.
// The number is issued by the caller (it needs the counter).
func (r *Request) Apply(a Action, to Status, actor Actor, now time.Time) {
	r.Status = to
	r.UpdatedAt, r.UpdatedBy = &now, &actor.Name
	switch a {
	case ActionSubmit:
		r.SubmittedAt = &now
	case ActionApprove, ActionReject:
		r.ApproverUserID, r.ApproverName, r.DecidedAt = actor.UserID, actor.Name, &now
	case ActionRevise:
		r.Revision++
		r.ApproverUserID, r.ApproverName, r.DecidedAt, r.SubmittedAt = "", "", nil, nil
	case ActionCancel, ActionUpdate, ActionCreate, ActionDuplicate, ActionSendToLab, ActionCompleteLab,
		ActionAcceptLab, ActionSaveResults, ActionShip, ActionDespatch, ActionUpdateShipment:
	}
}

// Duplicate copies r into a new DRAFT owned by actor: no number, revision 0,
// parent/source cleared, item ids reset (F2.5).
func (r *Request) Duplicate(actor Actor, now time.Time) *Request {
	d := &Request{Type: r.Type, Status: StatusDraft, CustomerCode: r.CustomerCode, CustomerName: r.CustomerName,
		RequesterUserID: actor.UserID, RequesterName: actor.Name, CreatedAt: now, CreatedBy: actor.Name}
	if r.Color != nil {
		c := *r.Color
		d.Color = &c
	}
	if r.Advice != nil {
		a := *r.Advice
		a.Items = make([]AdviceItem, len(r.Advice.Items))
		copy(a.Items, r.Advice.Items)
		for i := range a.Items {
			a.Items[i].ID = 0
		}
		d.Advice = &a
	}
	return d
}

// HistoryEntry is one tqm_sample_request_history row.
type HistoryEntry struct {
	ID          int64
	RequestID   int64
	Action      Action
	FromStatus  Status // empty for CREATE / DUPLICATE
	ToStatus    Status
	Revision    int32
	ActorUserID string
	ActorName   string
	Note        string
	Snapshot    []byte // JSON; nil = none
	CreatedAt   time.Time
}
