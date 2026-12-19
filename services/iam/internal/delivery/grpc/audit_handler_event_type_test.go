package grpc

import (
	"testing"

	"github.com/stretchr/testify/assert"

	iamv1 "github.com/mutugading/goapps-backend/gen/iam/v1"
)

// Every proto EventType must map to a domain value and back, so list filters and
// the returned event_type never silently degrade to UNSPECIFIED.
func TestEventTypeMapping_RoundTrip(t *testing.T) {
	for v, name := range iamv1.EventType_name {
		et := iamv1.EventType(v)
		if et == iamv1.EventType_EVENT_TYPE_UNSPECIFIED {
			continue
		}
		d := eventTypeToString(et)
		assert.NotEmpty(t, d, "%s has no domain mapping", name)
		assert.Equal(t, et, eventTypeToProto(d), "%s does not round-trip", name)
	}
}
