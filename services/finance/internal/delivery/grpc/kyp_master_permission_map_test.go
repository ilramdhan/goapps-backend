package grpc

import (
	"testing"

	"github.com/stretchr/testify/assert"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
)

// kypMasterWantPermission is written out by hand on purpose (see tqmWantPermission).
var kypMasterWantPermission = map[string]string{
	"CreateKypProcessType":    "finance.kyp.master.create",
	"GetKypProcessType":       "finance.kyp.master.view",
	"ListKypProcessTypes":     "finance.kyp.master.view",
	"UpdateKypProcessType":    "finance.kyp.master.update",
	"DeleteKypProcessType":    "finance.kyp.master.delete",
	"CreateKypClassification": "finance.kyp.master.create",
	"GetKypClassification":    "finance.kyp.master.view",
	"ListKypClassifications":  "finance.kyp.master.view",
	"UpdateKypClassification": "finance.kyp.master.update",
	"DeleteKypClassification": "finance.kyp.master.delete",
	"CreateKypMaterialType":   "finance.kyp.master.create",
	"GetKypMaterialType":      "finance.kyp.master.view",
	"ListKypMaterialTypes":    "finance.kyp.master.view",
	"UpdateKypMaterialType":   "finance.kyp.master.update",
	"DeleteKypMaterialType":   "finance.kyp.master.delete",
}

func TestKypMasterPermissionMap(t *testing.T) {
	sd := financev1.KypMasterService_ServiceDesc
	assert.Len(t, sd.Methods, len(kypMasterWantPermission))
	for _, m := range sd.Methods {
		want, ok := kypMasterWantPermission[m.MethodName]
		if !assert.True(t, ok, "no expected permission for %s", m.MethodName) {
			continue
		}
		assert.Equal(t, want, getRequiredPermission("/"+sd.ServiceName+"/"+m.MethodName), m.MethodName)
	}
}
