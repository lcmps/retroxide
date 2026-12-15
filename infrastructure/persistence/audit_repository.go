package persistence

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
)

const (
	auditPageMin = 1
	auditPageMax = 200
)

// AppendAuditEvent records one event. Its time is stored in UTC.
func (repositories *Repositories) AppendAuditEvent(ctx context.Context, event auditdomain.Event) error {
	model := AuditEventModel{
		At:         event.At.UTC().Format(sqlTimestampLayout),
		ActorKind:  string(event.ActorKind),
		ActorID:    optionalText(event.ActorID),
		ActorName:  optionalText(event.ActorName),
		Action:     event.Action,
		TargetType: optionalText(event.TargetType),
		TargetID:   optionalText(event.TargetID),
		TargetName: optionalText(event.TargetName),
		IP:         optionalText(event.IP),
		RequestID:  optionalText(event.RequestID),
	}
	if event.Details != nil {
		encoded, err := json.Marshal(event.Details)
		if err != nil {
			return fault.Internal(err)
		}
		details := string(encoded)
		model.Details = &details
	}
	if err := repositories.DB.WithContext(ctx).Create(&model).Error; err != nil {
		return databaseError("recording audit event", err)
	}
	return nil
}

// ListAuditEvents returns events matching filter, newest first. The cursor is the id of the
// last event of the previous page.
func (repositories *Repositories) ListAuditEvents(ctx context.Context, filter auditdomain.Filter, limit int, cursor *string) (auditdomain.Page, error) {
	limit = min(max(limit, auditPageMin), auditPageMax)
	query := repositories.DB.WithContext(ctx).Model(&AuditEventModel{})
	if cursor != nil {
		before, err := strconv.ParseUint(*cursor, 10, 64)
		if err != nil {
			return auditdomain.Page{}, fault.Validation("invalid audit cursor")
		}
		query = query.Where("id < ?", before)
	}
	if filter.ActorID != "" {
		query = query.Where("actor_id = ?", filter.ActorID)
	}
	if prefix, isGroup := strings.CutSuffix(filter.Action, "."); isGroup {
		query = query.Where("action LIKE ? ESCAPE '!'", escapeLike(prefix)+".%")
	} else if filter.Action != "" {
		query = query.Where("action = ?", filter.Action)
	}
	if filter.TargetType != "" {
		query = query.Where("target_type = ?", filter.TargetType)
	}
	if filter.TargetID != "" {
		query = query.Where("target_id = ?", filter.TargetID)
	}
	if filter.From != nil {
		query = query.Where("at >= ?", filter.From.UTC().Format(sqlTimestampLayout))
	}
	if filter.To != nil {
		query = query.Where("at < ?", filter.To.UTC().Format(sqlTimestampLayout))
	}
	var models []AuditEventModel
	if err := query.Order("id DESC").Limit(limit + 1).Find(&models).Error; err != nil {
		return auditdomain.Page{}, databaseError("listing audit events", err)
	}
	page := auditdomain.Page{Items: make([]auditdomain.Event, 0, min(len(models), limit))}
	for index, model := range models {
		if index == limit {
			next := strconv.FormatUint(models[limit-1].ID, 10)
			page.NextCursor = &next
			break
		}
		event, err := auditEventFromModel(model)
		if err != nil {
			return auditdomain.Page{}, err
		}
		page.Items = append(page.Items, event)
	}
	return page, nil
}

// DeleteAuditEventsBefore deletes at most batch events recorded before cutoff, oldest first,
// and returns how many it deleted. Callers repeat it until fewer than batch are deleted, so no
// single statement holds the table for long.
func (repositories *Repositories) DeleteAuditEventsBefore(ctx context.Context, cutoff time.Time, batch int) (int64, error) {
	at := cutoff.UTC().Format(sqlTimestampLayout)
	db := repositories.DB.WithContext(ctx)
	var result = db.Exec("DELETE FROM audit_event WHERE id IN (SELECT id FROM audit_event WHERE at < ? ORDER BY id LIMIT ?)", at, batch)
	if isMySQL(db) {
		// MySQL refuses LIMIT inside an IN subquery, but allows it on DELETE itself.
		result = db.Exec("DELETE FROM audit_event WHERE at < ? ORDER BY id LIMIT ?", at, batch)
	}
	if result.Error != nil {
		return 0, databaseError("pruning audit events", result.Error)
	}
	return result.RowsAffected, nil
}

func auditEventFromModel(model AuditEventModel) (auditdomain.Event, error) {
	at, err := parseAuditTimestamp(model.At)
	if err != nil {
		return auditdomain.Event{}, fault.Internal(err)
	}
	event := auditdomain.Event{
		ID:         model.ID,
		At:         at,
		ActorKind:  auditdomain.ActorKind(model.ActorKind),
		ActorID:    textOrEmpty(model.ActorID),
		ActorName:  textOrEmpty(model.ActorName),
		Action:     model.Action,
		TargetType: textOrEmpty(model.TargetType),
		TargetID:   textOrEmpty(model.TargetID),
		TargetName: textOrEmpty(model.TargetName),
		IP:         textOrEmpty(model.IP),
		RequestID:  textOrEmpty(model.RequestID),
	}
	if model.Details != nil && *model.Details != "" {
		if err := json.Unmarshal([]byte(*model.Details), &event.Details); err != nil {
			return auditdomain.Event{}, fault.Internal(err)
		}
	}
	return event, nil
}

// parseAuditTimestamp reads a stored time. MySQL drivers configured to parse times hand
// DATETIME columns back in RFC 3339.
func parseAuditTimestamp(value string) (time.Time, error) {
	if at, err := time.ParseInLocation(sqlTimestampLayout, value, time.UTC); err == nil {
		return at, nil
	}
	return time.Parse(time.RFC3339, value)
}

func optionalText(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func textOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
