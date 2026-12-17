package tqmsample

import "slices"

// who is the right a rule requires.
type who int

const (
	whoOwner    who = iota // owner REQUESTER or OFFICER
	whoApprover            // APPROVER, not the owner
	whoOfficer             // OFFICER
	whoLab                 // CanWorkTrial on the subject's supplier
	whoDespatch            // DESPATCH or OFFICER
)

// rule is one row of the transition table.
type rule struct {
	from   []Status
	fromBy map[Type][]Status // when set, replaces from: the start statuses differ per type
	to     Status            // empty = unchanged (update)
	types  []Type            // empty = both
	who    who
}

func (r rule) starts(s Subject) bool {
	if r.fromBy != nil {
		return slices.Contains(r.fromBy[s.Type], s.Status)
	}
	return slices.Contains(r.from, s.Status)
}

var rules = map[Action]rule{
	ActionSubmit:  {from: []Status{StatusDraft}, to: StatusSubmitted},
	ActionApprove: {from: []Status{StatusSubmitted}, to: StatusApproved, who: whoApprover},
	ActionReject:  {from: []Status{StatusSubmitted}, to: StatusRejected, who: whoApprover},
	ActionRevise:  {from: []Status{StatusSubmitted, StatusApproved, StatusRejected}, to: StatusDraft},
	ActionCancel: {from: []Status{StatusDraft, StatusSubmitted, StatusApproved, StatusRejected, StatusLabTrial,
		StatusResult, StatusReadyToSend}, to: StatusCancelled},
	ActionUpdate:      {from: []Status{StatusDraft}},
	ActionSendToLab:   {from: []Status{StatusApproved, StatusResult}, to: StatusLabTrial, types: []Type{TypeColor}, who: whoOfficer},
	ActionCompleteLab: {from: []Status{StatusLabTrial}, to: StatusResult, types: []Type{TypeColor}, who: whoLab},
	// COLOR ships a lab RESULT; SAMPLE has no lab, so it ships once APPROVED.
	ActionShip: {fromBy: map[Type][]Status{TypeColor: {StatusResult}, TypeSample: {StatusApproved}}, to: StatusReadyToSend,
		who: whoOfficer},
	ActionDespatch: {from: []Status{StatusReadyToSend}, to: StatusDespatched, who: whoDespatch},
}

// Subject is what a transition acts on: the request's type, status and owner,
// and whether its lab trial (if any) is at an internal supplier.
type Subject struct {
	Type        Type
	Status      Status
	OwnerUserID string
	LabInternal bool
}

// Transition applies the request state machine. It is pure: an unknown action,
// a status the action does not start from, or a request type the action does
// not apply to gives ErrInvalidTransition; an actor without the right gives
// ErrForbidden. A super admin passes every role check and may also
// approve/reject its own request (owner decision 2026-11-30: lets one account
// walk the full flow).
func Transition(a Action, s Subject, actor Actor) (Status, error) {
	r, ok := rules[a]
	if !ok || !r.starts(s) || (len(r.types) > 0 && !slices.Contains(r.types, s.Type)) {
		return "", ErrInvalidTransition
	}
	if !allowed(r.who, s, actor) {
		return "", ErrForbidden
	}
	if r.to == "" {
		return s.Status, nil
	}
	return r.to, nil
}

func allowed(w who, s Subject, actor Actor) bool {
	isOwner := actor.UserID == s.OwnerUserID
	switch w {
	case whoOwner:
		return canWrite(actor, isOwner)
	case whoApprover:
		return actor.Has(RoleApprover) && (!isOwner || actor.IsSuperAdmin())
	case whoOfficer:
		return actor.Has(RoleOfficer)
	case whoLab:
		return CanWorkTrial(actor, s.LabInternal)
	case whoDespatch:
		return actor.Has(RoleDespatch) || actor.Has(RoleOfficer)
	}
	return false
}

// CanWorkTrial reports whether the actor may accept, record or complete a lab
// trial (Decision 1): internal supplier = LAB or OFFICER, external = OFFICER.
func CanWorkTrial(actor Actor, internal bool) bool {
	return actor.Has(RoleOfficer) || (internal && actor.Has(RoleLab))
}

// RequiresReason reports whether the action needs a non-empty note.
func RequiresReason(a Action) bool { return a == ActionReject || a == ActionCancel }

// CanDuplicate reports whether the actor may duplicate any request.
func CanDuplicate(actor Actor) bool { return actor.Has(RoleRequester) || actor.Has(RoleOfficer) }

func canWrite(actor Actor, isOwner bool) bool {
	return actor.Has(RoleOfficer) || (isOwner && actor.Has(RoleRequester))
}
