package grpc

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
)

// tqmVerbs maps the RPC verb prefix to the permission action segment.
var tqmVerbs = []struct{ prefix, action string }{
	{"List", "view"}, {"Get", "view"}, {"Download", "view"},
	{"Create", "create"}, {"Update", "update"}, {"Deactivate", "delete"},
	{"Export", "export"}, {"Import", "import"},
	{"Submit", "submit"}, {"Approve", "approve"}, {"Reject", "reject"},
	{"Revise", "revise"}, {"Cancel", "cancel"}, {"Duplicate", "duplicate"},
}

// tqmEntities maps the entity name in the RPC to the permission entity segment.
// BaseColor must be checked before Color.
var tqmEntities = []struct{ name, entity string }{
	{"Lookup", "lookup"}, {"BaseColor", "basecolor"}, {"Color", "color"},
	{"Supplier", "supplier"}, {"Request", "request"},
}

// wantTqmPermission derives finance.tqmsample.<entity>.<action> from a method name.
func wantTqmPermission(t *testing.T, method string) string {
	t.Helper()
	action := ""
	for _, v := range tqmVerbs {
		if strings.HasPrefix(method, v.prefix) {
			action = v.action
			break
		}
	}
	_, rest, _ := strings.Cut(method, "TqmSample")
	entity := ""
	for _, e := range tqmEntities {
		if strings.HasPrefix(rest, e.name) {
			entity = e.entity
			break
		}
	}
	if action == "" || entity == "" {
		t.Fatalf("no expected permission for %s (action %q, entity %q)", method, action, entity)
	}
	return "finance.tqmsample." + entity + "." + action
}

func TestTqmSamplePermissionMap(t *testing.T) {
	n := 0
	for _, sd := range []grpc.ServiceDesc{financev1.TqmSampleMasterService_ServiceDesc, financev1.TqmSampleRequestService_ServiceDesc} {
		assert.NotEmpty(t, sd.Methods, sd.ServiceName)
		for _, m := range sd.Methods {
			got := getRequiredPermission("/" + sd.ServiceName + "/" + m.MethodName)
			assert.Equal(t, wantTqmPermission(t, m.MethodName), got, m.MethodName)
			n++
		}
	}
	assert.Equal(t, "finance.tqmsample.request.view", wantTqmPermission(t, "ListTqmSampleRequestHistory"))
	assert.Equal(t, "finance.tqmsample.basecolor.delete", wantTqmPermission(t, "DeactivateTqmSampleBaseColor"))
	assert.Positive(t, n)
}
