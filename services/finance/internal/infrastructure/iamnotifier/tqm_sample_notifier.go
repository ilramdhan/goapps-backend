package iamnotifier

import (
	"context"
	"fmt"

	"github.com/rs/zerolog/log"

	iamv1 "github.com/mutugading/goapps-backend/gen/iam/v1"
	tqm "github.com/mutugading/goapps-backend/services/finance/internal/domain/tqmsample"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/iamclient"
)

// Event types sent to IAM for the Head of TQM decision.
const (
	EventTqmSampleApproved = "TQM_SAMPLE_APPROVED"
	EventTqmSampleRejected = "TQM_SAMPLE_REJECTED"
	// EventTqmSampleLabResult: a lab trial completed (Decision 9).
	EventTqmSampleLabResult = "TQM_SAMPLE_LAB_RESULT"
	// EventTqmSampleDespatched: the shipment was despatched (Decision 9).
	EventTqmSampleDespatched = "TQM_SAMPLE_DESPATCHED"
)

// TqmSampleNotifier implements tqmsample.Notifier: it tells the requester about
// an approve or reject decision or a completed lab trial. Best-effort: failures
// are logged, never returned.
type TqmSampleNotifier struct {
	client iamclient.NotificationClient
}

// NewTqmSampleNotifier constructs the notifier.
func NewTqmSampleNotifier(client iamclient.NotificationClient) *TqmSampleNotifier {
	return &TqmSampleNotifier{client: client}
}

// Notify sends the decision to the requester; other actions are ignored.
func (n *TqmSampleNotifier) Notify(ctx context.Context, r *tqm.Request, a tqm.Action, _ tqm.Actor) {
	p, ok := buildTqmSampleParams(r, a)
	if !ok {
		return
	}
	if err := n.client.RequestNotification(ctx, p); err != nil {
		log.Warn().Err(err).Int64("request_id", r.ID).Str("event", p.EventType).Msg("tqm sample notification failed")
	}
}

func buildTqmSampleParams(r *tqm.Request, a tqm.Action) (iamclient.RequestNotificationParams, bool) {
	p := iamclient.RequestNotificationParams{
		SourceService: "finance",
		SourceType:    "tqm_sample_request",
		SourceID:      fmt.Sprint(r.ID),
		Rules:         []iamclient.RecipientRule{{RuleType: iamv1.RecipientRuleType_RECIPIENT_RULE_TYPE_BY_USER_ID, Value: r.RequesterUserID}},
		Type:          iamv1.NotificationType_NOTIFICATION_TYPE_APPROVAL,
		ActionType:    iamv1.NotificationActionType_NOTIFICATION_ACTION_TYPE_NAVIGATE,
		ActionPayload: fmt.Sprintf(`{"path":"/tqm/sample/requests/%d"}`, r.ID),
	}
	switch a {
	case tqm.ActionApprove:
		p.EventType, p.Severity = EventTqmSampleApproved, iamv1.NotificationSeverity_NOTIFICATION_SEVERITY_INFO
		p.Title, p.Body = "Sample request approved", fmt.Sprintf("Sample request %s was approved.", r.RequestNo)
	case tqm.ActionReject:
		p.EventType, p.Severity = EventTqmSampleRejected, iamv1.NotificationSeverity_NOTIFICATION_SEVERITY_WARNING
		p.Title, p.Body = "Sample request rejected", fmt.Sprintf("Sample request %s was rejected.", r.RequestNo)
	case tqm.ActionCompleteLab:
		p.EventType, p.Severity = EventTqmSampleLabResult, iamv1.NotificationSeverity_NOTIFICATION_SEVERITY_INFO
		p.Title, p.Body = "Lab result ready", fmt.Sprintf("The lab trial of sample request %s is complete.", r.RequestNo)
		p.Type = iamv1.NotificationType_NOTIFICATION_TYPE_SYSTEM
	case tqm.ActionDespatch:
		p.EventType, p.Severity = EventTqmSampleDespatched, iamv1.NotificationSeverity_NOTIFICATION_SEVERITY_INFO
		p.Title, p.Body = "Sample despatched", fmt.Sprintf("Sample request %s has been despatched.", r.RequestNo)
		p.Type = iamv1.NotificationType_NOTIFICATION_TYPE_SYSTEM
	default:
		return p, false
	}
	// Revision is in the key so a re-approval after revise notifies again.
	p.IdempotencyKey = fmt.Sprintf("%s:%d:%d", p.EventType, r.ID, r.Revision)
	if a == tqm.ActionCompleteLab && r.UpdatedAt != nil {
		// Every retry trial completes without a revise: the completion time keeps them apart.
		p.IdempotencyKey += fmt.Sprintf(":%d", r.UpdatedAt.UnixNano())
	}
	return p, true
}
