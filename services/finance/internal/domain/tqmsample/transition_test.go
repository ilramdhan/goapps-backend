package tqmsample

import (
	"errors"
	"slices"
	"testing"
)

const ownerID = "u-owner"

var (
	ownerRequester = Actor{UserID: ownerID, Roles: []string{RoleRequester}}
	otherRequester = Actor{UserID: "u-other", Roles: []string{RoleRequester}}
	officer        = Actor{UserID: "u-officer", Roles: []string{RoleOfficer}}
	approver       = Actor{UserID: "u-approver", Roles: []string{RoleApprover}}
	approverOwner  = Actor{UserID: ownerID, Roles: []string{RoleApprover, RoleRequester}}
	superAdmin     = Actor{UserID: "u-admin", Roles: []string{RoleSuperAdmin}}
	superOwner     = Actor{UserID: ownerID, Roles: []string{RoleSuperAdmin}}
	lab            = Actor{UserID: "u-lab", Roles: []string{RoleLab}}
	despatch       = Actor{UserID: "u-despatch", Roles: []string{RoleDespatch}}
)

// subj builds a COLOR subject owned by ownerID on an internal supplier.
func subj(from Status) Subject {
	return Subject{Type: TypeColor, Status: from, OwnerUserID: ownerID, LabInternal: true}
}

// expected outcome: a target status, or one of the two errors.
type outcome struct {
	to  Status
	err error
}

func in(s Status, set ...Status) bool { return slices.Contains(set, s) }

// want encodes the brief's transition table independently of transition.go.
func want(a Action, s Subject, actor Actor) outcome {
	isOwner := actor.UserID == ownerID
	reqOrOfficer := actor.Has(RoleOfficer) || (actor.Has(RoleRequester) && isOwner)
	approverNotOwner := actor.Has(RoleApprover) && (!isOwner || actor.IsSuperAdmin())
	labWorker := actor.Has(RoleOfficer) || (s.LabInternal && actor.Has(RoleLab))
	gate := func(ok bool, to Status) outcome {
		if ok {
			return outcome{to: to}
		}
		return outcome{err: ErrForbidden}
	}
	from, color := s.Status, s.Type == TypeColor
	switch {
	case a == ActionSubmit && from == StatusDraft:
		return gate(reqOrOfficer, StatusSubmitted)
	case a == ActionApprove && from == StatusSubmitted:
		return gate(approverNotOwner, StatusApproved)
	case a == ActionReject && from == StatusSubmitted:
		return gate(approverNotOwner, StatusRejected)
	case a == ActionRevise && in(from, StatusSubmitted, StatusApproved, StatusRejected):
		return gate(reqOrOfficer, StatusDraft)
	case a == ActionCancel && in(from, StatusDraft, StatusSubmitted, StatusApproved, StatusRejected,
		StatusLabTrial, StatusResult, StatusReadyToSend):
		return gate(reqOrOfficer, StatusCancelled)
	case a == ActionUpdate && from == StatusDraft:
		return gate(reqOrOfficer, StatusDraft)
	case a == ActionSendToLab && color && in(from, StatusApproved, StatusResult):
		return gate(actor.Has(RoleOfficer), StatusLabTrial)
	case a == ActionCompleteLab && color && from == StatusLabTrial:
		return gate(labWorker, StatusResult)
	case a == ActionShip && ((color && from == StatusResult) || (!color && from == StatusApproved)):
		return gate(actor.Has(RoleOfficer), StatusReadyToSend)
	case a == ActionDespatch && from == StatusReadyToSend:
		return gate(actor.Has(RoleOfficer) || actor.Has(RoleDespatch), StatusDespatched)
	}
	return outcome{err: ErrInvalidTransition}
}

// TestTransition_Table: every action × status × type × supplier scope × 9 actors
// (the 7 phase-1 actors plus LAB and DESPATCH; LAB on an external supplier is
// LAB with LabInternal=false).
func TestTransition_Table(t *testing.T) {
	actors := map[string]Actor{
		"owner-requester": ownerRequester, "other-requester": otherRequester, "officer": officer,
		"approver": approver, "approver-who-is-owner": approverOwner,
		"super-admin": superAdmin, "super-admin-who-is-owner": superOwner, "lab": lab, "despatch": despatch,
	}
	n := 0
	for _, a := range AllActions {
		for _, from := range AllStatuses {
			for _, typ := range []Type{TypeColor, TypeSample} {
				for _, internal := range []bool{true, false} {
					s := Subject{Type: typ, Status: from, OwnerUserID: ownerID, LabInternal: internal}
					for name, actor := range actors {
						n += checkTransition(t, a, s, name, actor)
					}
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no allowed transition exercised")
	}
}

// checkTransition compares Transition with want and returns 1 for an allowed case.
func checkTransition(t *testing.T, a Action, s Subject, name string, actor Actor) int {
	t.Helper()
	exp := want(a, s, actor)
	got, err := Transition(a, s, actor)
	if exp.err != nil {
		if !errors.Is(err, exp.err) {
			t.Errorf("%s %+v by %s: err=%v, want %v", a, s, name, err, exp.err)
		}
		return 0
	}
	if err != nil || got != exp.to {
		t.Errorf("%s %+v by %s: got (%s, %v), want %s", a, s, name, got, err, exp.to)
	}
	return 1
}

func TestCanWorkTrial(t *testing.T) {
	cases := []struct {
		actor    Actor
		internal bool
		want     bool
	}{
		{lab, true, true}, {lab, false, false}, {officer, true, true}, {officer, false, true},
		{superAdmin, false, true}, {despatch, true, false}, {ownerRequester, true, false},
	}
	for _, c := range cases {
		if got := CanWorkTrial(c.actor, c.internal); got != c.want {
			t.Errorf("CanWorkTrial(%v, internal=%v)=%v, want %v", c.actor.Roles, c.internal, got, c.want)
		}
	}
}

func TestTransition_SpotChecks(t *testing.T) {
	cases := []struct {
		name  string
		a     Action
		from  Status
		actor Actor
		err   error
		to    Status
	}{
		{"approver who is owner cannot approve", ActionApprove, StatusSubmitted, approverOwner, ErrForbidden, ""},
		{"super admin who is owner can approve", ActionApprove, StatusSubmitted, superOwner, nil, StatusApproved},
		{"super admin who is owner can reject", ActionReject, StatusSubmitted, superOwner, nil, StatusRejected},
		{"super admin approves others", ActionApprove, StatusSubmitted, superAdmin, nil, StatusApproved},
		{"other requester cannot submit", ActionSubmit, StatusDraft, otherRequester, ErrForbidden, ""},
		{"officer submits anyone's", ActionSubmit, StatusDraft, officer, nil, StatusSubmitted},
		{"approve from draft", ActionApprove, StatusDraft, approver, ErrInvalidTransition, ""},
		{"cancel from cancelled", ActionCancel, StatusCancelled, ownerRequester, ErrInvalidTransition, ""},
		{"update outside draft", ActionUpdate, StatusSubmitted, ownerRequester, ErrInvalidTransition, ""},
		{"unknown action", Action("BOGUS"), StatusDraft, superAdmin, ErrInvalidTransition, ""},
		{"officer sends to lab", ActionSendToLab, StatusApproved, officer, nil, StatusLabTrial},
		{"officer retries from result", ActionSendToLab, StatusResult, officer, nil, StatusLabTrial},
		{"requester cannot send to lab", ActionSendToLab, StatusApproved, ownerRequester, ErrForbidden, ""},
		{"lab completes internal", ActionCompleteLab, StatusLabTrial, lab, nil, StatusResult},
		{"despatch cannot complete", ActionCompleteLab, StatusLabTrial, despatch, ErrForbidden, ""},
		{"cancel during lab trial", ActionCancel, StatusLabTrial, ownerRequester, nil, StatusCancelled},
		{"no cancel after despatch", ActionCancel, StatusDespatched, officer, ErrInvalidTransition, ""},
		{"no revise in lab trial", ActionRevise, StatusLabTrial, officer, ErrInvalidTransition, ""},
		{"COLOR ships from result", ActionShip, StatusResult, officer, nil, StatusReadyToSend},
		{"COLOR cannot skip the lab", ActionShip, StatusApproved, officer, ErrInvalidTransition, ""},
		{"requester cannot ship", ActionShip, StatusResult, ownerRequester, ErrForbidden, ""},
		{"despatch role despatches", ActionDespatch, StatusReadyToSend, despatch, nil, StatusDespatched},
		{"officer despatches", ActionDespatch, StatusReadyToSend, officer, nil, StatusDespatched},
		{"despatch role cannot ship", ActionShip, StatusResult, despatch, ErrForbidden, ""},
		{"requester cannot despatch", ActionDespatch, StatusReadyToSend, ownerRequester, ErrForbidden, ""},
		{"no despatch before ship", ActionDespatch, StatusResult, officer, ErrInvalidTransition, ""},
		{"cancel when ready to send", ActionCancel, StatusReadyToSend, officer, nil, StatusCancelled},
		{"nothing leaves despatched", ActionDespatch, StatusDespatched, superAdmin, ErrInvalidTransition, ""},
	}
	for _, c := range cases {
		got, err := Transition(c.a, subj(c.from), c.actor)
		if c.err != nil {
			if !errors.Is(err, c.err) {
				t.Errorf("%s: err=%v, want %v", c.name, err, c.err)
			}
			continue
		}
		if err != nil || got != c.to {
			t.Errorf("%s: got (%s, %v), want %s", c.name, got, err, c.to)
		}
	}
}

func TestCanDuplicate(t *testing.T) {
	if !CanDuplicate(otherRequester) || !CanDuplicate(officer) || !CanDuplicate(superAdmin) {
		t.Error("requester, officer and super admin may duplicate")
	}
	if CanDuplicate(approver) || CanDuplicate(Actor{UserID: "x"}) {
		t.Error("approver-only or role-less actor must not duplicate")
	}
}

func TestTransition_LabScopeAndType(t *testing.T) {
	ext := Subject{Type: TypeColor, Status: StatusLabTrial, OwnerUserID: ownerID}
	if _, err := Transition(ActionCompleteLab, ext, lab); !errors.Is(err, ErrForbidden) {
		t.Errorf("lab on external supplier: err=%v, want ErrForbidden", err)
	}
	if got, err := Transition(ActionCompleteLab, ext, officer); err != nil || got != StatusResult {
		t.Errorf("officer on external supplier: (%s, %v)", got, err)
	}
	sample := Subject{Type: TypeSample, Status: StatusApproved, OwnerUserID: ownerID}
	if _, err := Transition(ActionSendToLab, sample, officer); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("SAMPLE to lab: err=%v, want ErrInvalidTransition", err)
	}
	if got, err := Transition(ActionShip, sample, officer); err != nil || got != StatusReadyToSend {
		t.Errorf("SAMPLE ships from APPROVED: (%s, %v)", got, err)
	}
	sample.Status = StatusResult
	if _, err := Transition(ActionShip, sample, officer); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("SAMPLE never has a RESULT: err=%v", err)
	}
}
