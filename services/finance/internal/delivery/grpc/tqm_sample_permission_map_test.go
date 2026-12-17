package grpc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc"

	financev1 "github.com/mutugading/goapps-backend/gen/finance/v1"
)

// tqmWantPermission is the exact permission of every TQM sample RPC (keyed by
// "<service short name>/<method>"). It is written out by hand on purpose: a
// derived expectation would repeat whatever mistake the interceptor map has.
var tqmWantPermission = map[string]string{
	"TqmSampleMasterService/ListTqmSampleLookups":               "finance.tqmsample.lookup.view",
	"TqmSampleMasterService/GetTqmSampleLookup":                 "finance.tqmsample.lookup.view",
	"TqmSampleMasterService/CreateTqmSampleLookup":              "finance.tqmsample.lookup.create",
	"TqmSampleMasterService/UpdateTqmSampleLookup":              "finance.tqmsample.lookup.update",
	"TqmSampleMasterService/DeactivateTqmSampleLookup":          "finance.tqmsample.lookup.delete",
	"TqmSampleMasterService/ExportTqmSampleLookups":             "finance.tqmsample.lookup.export",
	"TqmSampleMasterService/ImportTqmSampleLookups":             "finance.tqmsample.lookup.import",
	"TqmSampleMasterService/DownloadTqmSampleLookupTemplate":    "finance.tqmsample.lookup.view",
	"TqmSampleMasterService/ListTqmSampleBaseColors":            "finance.tqmsample.basecolor.view",
	"TqmSampleMasterService/GetTqmSampleBaseColor":              "finance.tqmsample.basecolor.view",
	"TqmSampleMasterService/CreateTqmSampleBaseColor":           "finance.tqmsample.basecolor.create",
	"TqmSampleMasterService/UpdateTqmSampleBaseColor":           "finance.tqmsample.basecolor.update",
	"TqmSampleMasterService/DeactivateTqmSampleBaseColor":       "finance.tqmsample.basecolor.delete",
	"TqmSampleMasterService/ExportTqmSampleBaseColors":          "finance.tqmsample.basecolor.export",
	"TqmSampleMasterService/ImportTqmSampleBaseColors":          "finance.tqmsample.basecolor.import",
	"TqmSampleMasterService/DownloadTqmSampleBaseColorTemplate": "finance.tqmsample.basecolor.view",
	"TqmSampleMasterService/ListTqmSampleColors":                "finance.tqmsample.color.view",
	"TqmSampleMasterService/GetTqmSampleColor":                  "finance.tqmsample.color.view",
	"TqmSampleMasterService/CreateTqmSampleColor":               "finance.tqmsample.color.create",
	"TqmSampleMasterService/UpdateTqmSampleColor":               "finance.tqmsample.color.update",
	"TqmSampleMasterService/DeactivateTqmSampleColor":           "finance.tqmsample.color.delete",
	"TqmSampleMasterService/ExportTqmSampleColors":              "finance.tqmsample.color.export",
	"TqmSampleMasterService/ImportTqmSampleColors":              "finance.tqmsample.color.import",
	"TqmSampleMasterService/DownloadTqmSampleColorTemplate":     "finance.tqmsample.color.view",
	"TqmSampleMasterService/ListTqmSampleSuppliers":             "finance.tqmsample.supplier.view",
	"TqmSampleMasterService/GetTqmSampleSupplier":               "finance.tqmsample.supplier.view",
	"TqmSampleMasterService/CreateTqmSampleSupplier":            "finance.tqmsample.supplier.create",
	"TqmSampleMasterService/UpdateTqmSampleSupplier":            "finance.tqmsample.supplier.update",
	"TqmSampleMasterService/DeactivateTqmSampleSupplier":        "finance.tqmsample.supplier.delete",
	"TqmSampleMasterService/ExportTqmSampleSuppliers":           "finance.tqmsample.supplier.export",
	"TqmSampleMasterService/ImportTqmSampleSuppliers":           "finance.tqmsample.supplier.import",
	"TqmSampleMasterService/DownloadTqmSampleSupplierTemplate":  "finance.tqmsample.supplier.view",

	"TqmSampleRequestService/CreateTqmSampleRequest":      "finance.tqmsample.request.create",
	"TqmSampleRequestService/GetTqmSampleRequest":         "finance.tqmsample.request.view",
	"TqmSampleRequestService/UpdateTqmSampleRequest":      "finance.tqmsample.request.update",
	"TqmSampleRequestService/ListTqmSampleRequests":       "finance.tqmsample.request.view",
	"TqmSampleRequestService/SubmitTqmSampleRequest":      "finance.tqmsample.request.submit",
	"TqmSampleRequestService/ApproveTqmSampleRequest":     "finance.tqmsample.request.approve",
	"TqmSampleRequestService/RejectTqmSampleRequest":      "finance.tqmsample.request.reject",
	"TqmSampleRequestService/ReviseTqmSampleRequest":      "finance.tqmsample.request.revise",
	"TqmSampleRequestService/CancelTqmSampleRequest":      "finance.tqmsample.request.cancel",
	"TqmSampleRequestService/DuplicateTqmSampleRequest":   "finance.tqmsample.request.duplicate",
	"TqmSampleRequestService/CreateTqmSampleFromColor":    "finance.tqmsample.request.create",
	"TqmSampleRequestService/ListTqmSampleRequestHistory": "finance.tqmsample.request.view",

	"TqmSampleLabService/SendTqmSampleToLab":              "finance.tqmsample.labtrial.create",
	"TqmSampleLabService/AcceptTqmSampleLabTrial":         "finance.tqmsample.labtrial.confirm",
	"TqmSampleLabService/SaveTqmSampleLabResults":         "finance.tqmsample.labtrial.update",
	"TqmSampleLabService/CompleteTqmSampleLabTrial":       "finance.tqmsample.labtrial.submit",
	"TqmSampleLabService/ListTqmSampleLabTrials":          "finance.tqmsample.labtrial.view",
	"TqmSampleLabService/ListTqmSampleLabTrialsByRequest": "finance.tqmsample.labtrial.view",

	"TqmSampleShipmentService/CreateTqmSampleShipment":       "finance.tqmsample.shipment.create",
	"TqmSampleShipmentService/UpdateTqmSampleShipment":       "finance.tqmsample.shipment.update",
	"TqmSampleShipmentService/DespatchTqmSampleShipment":     "finance.tqmsample.shipment.send",
	"TqmSampleShipmentService/GetTqmSampleShipmentByRequest": "finance.tqmsample.shipment.view",
	"TqmSampleShipmentService/ListTqmSampleShipments":        "finance.tqmsample.shipment.view",

	"TqmSampleAttachmentService/UploadTqmSampleAttachment":         "finance.tqmsample.attachment.create",
	"TqmSampleAttachmentService/ListTqmSampleAttachments":          "finance.tqmsample.attachment.view",
	"TqmSampleAttachmentService/GetTqmSampleAttachmentDownloadURL": "finance.tqmsample.attachment.view",
	"TqmSampleAttachmentService/DeleteTqmSampleAttachment":         "finance.tqmsample.attachment.delete",
}

// TestTqmSamplePermissionMap checks every TQM sample RPC maps to its exact
// permission and the table above has no stale entry.
func TestTqmSamplePermissionMap(t *testing.T) {
	seen := map[string]bool{}
	for _, sd := range []grpc.ServiceDesc{
		financev1.TqmSampleMasterService_ServiceDesc,
		financev1.TqmSampleRequestService_ServiceDesc,
		financev1.TqmSampleLabService_ServiceDesc,
		financev1.TqmSampleShipmentService_ServiceDesc,
		financev1.TqmSampleAttachmentService_ServiceDesc,
	} {
		assert.NotEmpty(t, sd.Methods, sd.ServiceName)
		for _, m := range sd.Methods {
			key := sd.ServiceName[len("finance.v1."):] + "/" + m.MethodName
			seen[key] = true
			want, ok := tqmWantPermission[key]
			if !assert.True(t, ok, "no expected permission for %s", key) {
				continue
			}
			assert.Equal(t, want, getRequiredPermission("/"+sd.ServiceName+"/"+m.MethodName), key)
		}
	}
	for key := range tqmWantPermission {
		assert.True(t, seen[key], "stale table entry %s", key)
	}
	assert.Len(t, seen, 59, "32 master + 12 request + 6 lab + 5 shipment + 4 attachment")
}
