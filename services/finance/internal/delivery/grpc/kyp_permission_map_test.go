package grpc

import (
	"testing"

	"github.com/stretchr/testify/assert"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
)

// kypWantPermission is written out by hand on purpose (see tqmWantPermission).
var kypWantPermission = map[string]string{
	"ListKyps":            "finance.kyp.document.view",
	"GetKyp":              "finance.kyp.document.view",
	"GetRevision":         "finance.kyp.document.view",
	"CreateKyp":           "finance.kyp.document.create",
	"SaveRevision":        "finance.kyp.document.update",
	"ReleaseRevision":     "finance.kyp.document.update",
	"CreateRevision":      "finance.kyp.document.update",
	"DuplicateKyp":        "finance.kyp.document.create",
	"DeleteDraftRevision": "finance.kyp.document.delete",
}

func TestKypPermissionMap(t *testing.T) {
	sd := financev1.KypService_ServiceDesc
	assert.Len(t, sd.Methods, len(kypWantPermission))
	for _, m := range sd.Methods {
		want, ok := kypWantPermission[m.MethodName]
		if !assert.True(t, ok, "no expected permission for %s", m.MethodName) {
			continue
		}
		assert.Equal(t, want, getRequiredPermission("/"+sd.ServiceName+"/"+m.MethodName), m.MethodName)
	}
}
