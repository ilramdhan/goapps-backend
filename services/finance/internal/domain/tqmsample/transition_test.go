package tqmsample

import (
	"errors"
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
)

// expected outcome: a target status, or one of the two errors.
type outcome struct {
	to  Status
	err error
}

// want encodes the brief's transition table independently of transition.go.
func want(a Action, from Status, actor Actor) outcome {
	isOwner := actor.UserID == ownerID
	reqOrOfficer := actor.Has(RoleOfficer) || (actor.Has(RoleRequester) && isOwner)
	approverNotOwner := actor.Has(RoleApprover) && (!isOwner || actor.IsSuperAdmin())
	gate := func(ok bool, to Status) outcome {
		if ok {
			return outcome{to: to}
		}
		return outcome{err: ErrForbidden}
	}
	switch {
	case a == ActionSubmit && from == StatusDraft:
		return gate(reqOrOfficer, StatusSubmitted)
	case a == ActionApprove && from == StatusSubmitted:
		return gate(approverNotOwner, StatusApproved)
	case a == ActionReject && from == StatusSubmitted:
		return gate(approverNotOwner, StatusRejected)
	case a == ActionRevise && (from == StatusSubmitted || from == StatusApproved || from == StatusRejected):
		return gate(reqOrOfficer, StatusDraft)
	case a == ActionCancel && (from == StatusDraft || from == StatusSubmitted || from == StatusApproved || from == StatusRejected):
		return gate(reqOrOfficer, StatusCancelled)
	case a == ActionUpdate && from == StatusDraft:
		return gate(reqOrOfficer, StatusDraft)
	}
	return outcome{err: ErrInvalidTransition}
}

func TestTransition_Table(t *testing.T) {
	actors := map[string]Actor{
		"owner-requester": ownerRequester, "other-requester": otherRequester, "officer": officer,
		"approver": approver, "approver-who-is-owner": approverOwner,
		"super-admin": superAdmin, "super-admin-who-is-owner": superOwner,
	}
	n := 0
	for _, a := range AllActions {
		for _, from := range AllStatuses {
			for name, actor := range actors {
				exp := want(a, from, actor)
				got, err := Transition(a, from, actor, ownerID)
				if exp.err != nil {
					if !errors.Is(err, exp.err) {
						t.Errorf("%s %s by %s: err=%v, want %v", a, from, name, err, exp.err)
					}
					continue
				}
				if err != nil || got != exp.to {
					t.Errorf("%s %s by %s: got (%s, %v), want %s", a, from, name, got, err, exp.to)
				}
				n++
			}
		}
	}
	if n == 0 {
		t.Fatal("no allowed transition exercised")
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
	}
	for _, c := range cases {
		got, err := Transition(c.a, c.from, c.actor, ownerID)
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
