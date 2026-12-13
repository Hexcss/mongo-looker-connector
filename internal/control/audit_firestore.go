package control

import (
	"context"
	"errors"
	"time"

	"cloud.google.com/go/firestore"
)

func (s *Store) auditDays(ctx context.Context) (int, error) {
	doc, err := s.db.Collection("settings").Doc(auditPolicy).Get(ctx)
	if errors.Is(storedError(err), ErrNotFound) {
		return defaultAuditDays, nil
	}
	if err != nil {
		return 0, err
	}
	var row auditSettings
	if err := doc.DataTo(&row); err != nil {
		return 0, err
	}
	return auditDays(row.Days)
}

func (s *Store) SetAuditRetention(ctx context.Context, days int) error {
	if _, err := auditDays(days); err != nil {
		return err
	}
	_, err := s.db.Collection("settings").Doc(auditPolicy).Set(ctx, auditSettings{Days: days})
	return storedError(err)
}

func (s *Store) BeginAudit(ctx context.Context, e AuditEvent) error {
	days, err := s.auditDays(ctx)
	if err != nil {
		return err
	}
	if err = e.begin(days); err != nil {
		return err
	}
	_, err = s.db.Collection(auditCollection).Doc(e.RequestID).Create(ctx, e)
	return storedError(err)
}

func (s *Store) FinishAudit(ctx context.Context, e AuditEvent) error {
	if err := e.validateResult(); err != nil {
		return err
	}
	ref := s.db.Collection(auditCollection).Doc(e.RequestID)
	doc, err := ref.Get(ctx)
	if err != nil {
		return storedError(err)
	}
	if outcome, err := doc.DataAt("outcome"); err != nil || outcome != "pending" {
		return ErrConflict
	}
	_, err = ref.Update(ctx, []firestore.Update{
		{Path: "outcome", Value: e.Outcome},
		{Path: "resourceId", Value: e.ResourceID},
		{Path: "revision", Value: e.Revision},
	}, firestore.LastUpdateTime(doc.UpdateTime))
	return storedError(err)
}

func (s *Store) AuditHistory(ctx context.Context) (AuditHistory, error) {
	days, err := s.auditDays(ctx)
	if err != nil {
		return AuditHistory{}, err
	}
	docs, err := s.db.Collection(auditCollection).OrderBy("time", firestore.Desc).Limit(auditLimit).Documents(ctx).GetAll()
	if err != nil {
		return AuditHistory{}, err
	}
	history := AuditHistory{RetentionDays: days, Events: []AuditEvent{}}
	now := time.Now()
	for _, doc := range docs {
		var e AuditEvent
		if err := doc.DataTo(&e); err != nil {
			return AuditHistory{}, err
		}
		// TTL deletion is asynchronous. Filter a bounded page on read too.
		if e.ExpiresAt.After(now) {
			history.Events = append(history.Events, e)
		}
	}
	return history, nil
}
