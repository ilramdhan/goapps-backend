package tqmsample

import "slices"

// rule is one row of the transition table.
type rule struct {
	from     []Status
	to       Status // empty = unchanged (update)
	approver bool   // true: APPROVER, not owner; false: owner REQUESTER or OFFICER
}

var rules = map[Action]rule{
	ActionSubmit:  {from: []Status{StatusDraft}, to: StatusSubmitted},
	ActionApprove: {from: []Status{StatusSubmitted}, to: StatusApproved, approver: true},
	ActionReject:  {from: []Status{StatusSubmitted}, to: StatusRejected, approver: true},
	ActionRevise:  {from: []Status{StatusSubmitted, StatusApproved, StatusRejected}, to: StatusDraft},
	ActionCancel:  {from: []Status{StatusDraft, StatusSubmitted, StatusApproved, StatusRejected}, to: StatusCancelled},
	ActionUpdate:  {from: []Status{StatusDraft}},
}

// Transition applies the request state machine. It is pure: an unknown action
// or a status the action does not start from gives ErrInvalidTransition; an
// actor without the right gives ErrForbidden. A super admin passes every role
// check and may also approve/reject its own request (owner decision 2026-11-30:
// lets one account walk the full flow).
func Transition(a Action, from Status, actor Actor, ownerUserID string) (Status, error) {
	r, ok := rules[a]
	if !ok || !slices.Contains(r.from, from) {
		return "", ErrInvalidTransition
	}
	isOwner := actor.UserID == ownerUserID
	if r.approver {
		if !actor.Has(RoleApprover) || (isOwner && !actor.IsSuperAdmin()) {
			return "", ErrForbidden
		}
	} else if !canWrite(actor, isOwner) {
		return "", ErrForbidden
	}
	if r.to == "" {
		return from, nil
	}
	return r.to, nil
}

// RequiresReason reports whether the action needs a non-empty note.
func RequiresReason(a Action) bool { return a == ActionReject || a == ActionCancel }

// CanDuplicate reports whether the actor may duplicate any request.
func CanDuplicate(actor Actor) bool { return actor.Has(RoleRequester) || actor.Has(RoleOfficer) }

func canWrite(actor Actor, isOwner bool) bool {
	return actor.Has(RoleOfficer) || (isOwner && actor.Has(RoleRequester))
}
