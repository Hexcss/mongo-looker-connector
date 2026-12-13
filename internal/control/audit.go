package control

import (
	"context"
	"time"
)

// AuditEvent deliberately has no free-form details, URL, label or request body.
// Only an authenticated actor, a registered action and committed resource IDs
// are included. Expiration is private storage metadata.
type AuditEvent struct {
	Time       time.Time `json:"time" firestore:"time" bson:"time"`
	ActorID    string    `json:"actorId" firestore:"actorId" bson:"actorId"`
	Action     string    `json:"action" firestore:"action" bson:"action"`
	ResourceID string    `json:"resourceId" firestore:"resourceId" bson:"resourceId"`
	Revision   string    `json:"revision" firestore:"revision" bson:"revision"`
	Outcome    string    `json:"outcome" firestore:"outcome" bson:"outcome"`
	RequestID  string    `json:"requestId" firestore:"requestId" bson:"_id"`
	ExpiresAt  time.Time `json:"-" firestore:"expiresAt" bson:"expiresAt"`
}

type AuditHistory struct {
	Events        []AuditEvent `json:"events"`
	RetentionDays int          `json:"retentionDays"`
}

type AuditStore interface {
	BeginAudit(context.Context, AuditEvent) error
	FinishAudit(context.Context, AuditEvent) error
	AuditHistory(context.Context) (AuditHistory, error)
	SetAuditRetention(context.Context, int) error
}

const (
	auditCollection  = "auditEvents"
	auditPolicy      = "auditRetention"
	defaultAuditDays = 90
	auditLimit       = 100
)

type auditSettings struct {
	Days int `firestore:"days" bson:"days"`
}

func auditDays(days int) (int, error) {
	if days < 1 || days > 365 {
		return 0, ErrInvalid
	}
	return days, nil
}

func (e *AuditEvent) begin(days int) error {
	if !tokenID.MatchString(e.RequestID) || !connectionID.MatchString(e.ActorID) || e.Action == "" || e.Time.IsZero() {
		return ErrInvalid
	}
	e.Outcome, e.ResourceID, e.Revision = "pending", "", ""
	e.ExpiresAt = e.Time.Add(time.Duration(days) * 24 * time.Hour)
	return nil
}

func (e AuditEvent) validateResult() error {
	if !tokenID.MatchString(e.RequestID) {
		return ErrInvalid
	}
	switch e.Outcome {
	case "success":
		if connectionID.MatchString(e.ResourceID) && connectionID.MatchString(e.Revision) {
			return nil
		}
	case "failure":
		if e.ResourceID == "" && e.Revision == "" {
			return nil
		}
	}
	return ErrInvalid
}
