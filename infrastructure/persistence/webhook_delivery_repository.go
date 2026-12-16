package persistence

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
)

// deliveryClaimTimeout is how long a claimed delivery is left to its sender before it counts
// as unclaimed again: the sender's request times out well before.
const deliveryClaimTimeout = time.Minute

// storedEvent is the event a delivery carries, as kept in its payload column.
type storedEvent struct {
	At         time.Time      `json:"at"`
	ActorKind  string         `json:"actor_kind"`
	ActorID    string         `json:"actor_id,omitempty"`
	ActorName  string         `json:"actor_name,omitempty"`
	Action     string         `json:"action"`
	TargetType string         `json:"target_type,omitempty"`
	TargetID   string         `json:"target_id,omitempty"`
	TargetName string         `json:"target_name,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
}

// EnqueueDeliveries stores deliveries, all in one insert. The IP address and request ID of
// their events are never stored.
func (repositories *Repositories) EnqueueDeliveries(ctx context.Context, deliveries []notificationsdomain.Delivery) error {
	if len(deliveries) == 0 {
		return nil
	}
	models := make([]WebhookDeliveryModel, 0, len(deliveries))
	for _, delivery := range deliveries {
		event := delivery.Event
		payload, err := json.Marshal(storedEvent{
			At: event.At.UTC(), ActorKind: string(event.ActorKind), ActorID: event.ActorID, ActorName: event.ActorName,
			Action: event.Action, TargetType: event.TargetType, TargetID: event.TargetID, TargetName: event.TargetName,
			Details: event.Details,
		})
		if err != nil {
			return fault.Internal(err)
		}
		status := delivery.Status
		if status == "" {
			status = notificationsdomain.StatusPending
		}
		model := WebhookDeliveryModel{
			EndpointID: delivery.EndpointID, EventAction: event.Action, Payload: string(payload), Attempt: delivery.Attempt,
			Status: string(status), NextAt: delivery.NextAt.UTC().Format(sqlTimestampLayout),
			CreatedAt: delivery.CreatedAt.UTC().Format(sqlTimestampLayout), LastStatus: optionalCode(delivery.LastStatus),
			LastError: optionalText(delivery.LastError),
		}
		if delivery.DeliveredAt != nil {
			deliveredAt := delivery.DeliveredAt.UTC().Format(sqlTimestampLayout)
			model.DeliveredAt = &deliveredAt
		}
		models = append(models, model)
	}
	if err := repositories.DB.WithContext(ctx).Create(&models).Error; err != nil {
		return databaseError("queueing webhook deliveries", err)
	}
	return nil
}

// InsertDelivery stores one delivery as it is and returns its id.
func (repositories *Repositories) InsertDelivery(ctx context.Context, delivery notificationsdomain.Delivery) (uint64, error) {
	var id uint64
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scoped := &Repositories{DB: tx}
		if err := scoped.EnqueueDeliveries(ctx, []notificationsdomain.Delivery{delivery}); err != nil {
			return err
		}
		return tx.Model(&WebhookDeliveryModel{}).Select("MAX(id)").Where("endpoint_id = ?", delivery.EndpointID).Scan(&id).Error
	})
	if err != nil {
		return 0, databaseError("storing a webhook delivery", err)
	}
	return id, nil
}

// ClaimDeliveries claims up to limit deliveries due at now, oldest first. Only an endpoint's
// oldest pending delivery can be claimed, and none while another of its deliveries is claimed,
// so each endpoint gets its events one at a time and in order.
func (repositories *Repositories) ClaimDeliveries(ctx context.Context, now time.Time, limit int) ([]notificationsdomain.Delivery, error) {
	if limit < 1 {
		return nil, nil
	}
	nowText := now.UTC().Format(sqlTimestampLayout)
	staleText := now.Add(-deliveryClaimTimeout).UTC().Format(sqlTimestampLayout)
	var claimed []WebhookDeliveryModel
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var heads []uint64
		if err := tx.Model(&WebhookDeliveryModel{}).Select("MIN(id)").
			Where("status = ?", notificationsdomain.StatusPending).Group("endpoint_id").Pluck("MIN(id)", &heads).Error; err != nil {
			return err
		}
		if len(heads) == 0 {
			return nil
		}
		var due []WebhookDeliveryModel
		if err := tx.Where("id IN ? AND next_at <= ? AND (claimed_at IS NULL OR claimed_at < ?)", heads, nowText, staleText).
			Order("next_at ASC, id ASC").Limit(limit).Find(&due).Error; err != nil {
			return err
		}
		for _, model := range due {
			result := tx.Model(&WebhookDeliveryModel{}).
				Where("id = ? AND status = ? AND (claimed_at IS NULL OR claimed_at < ?)", model.ID, notificationsdomain.StatusPending, staleText).
				Update("claimed_at", nowText)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 1 {
				claimed = append(claimed, model)
			}
		}
		return nil
	})
	if err != nil {
		return nil, databaseError("claiming webhook deliveries", err)
	}
	return deliveriesFromModels(claimed)
}

// MarkDelivered records that a delivery was accepted with HTTP status code at at.
func (repositories *Repositories) MarkDelivered(ctx context.Context, id uint64, attempt uint8, code int, at time.Time) error {
	return repositories.finishDelivery(ctx, id, map[string]any{
		"status": string(notificationsdomain.StatusDelivered), "attempt": attempt, "last_status": optionalCode(code),
		"last_error": nil, "delivered_at": at.UTC().Format(sqlTimestampLayout),
	})
}

// MarkRetry records a failed attempt, to be tried again at next.
func (repositories *Repositories) MarkRetry(ctx context.Context, id uint64, attempt uint8, next time.Time, code int, reason string) error {
	return repositories.finishDelivery(ctx, id, map[string]any{
		"attempt": attempt, "next_at": next.UTC().Format(sqlTimestampLayout), "last_status": optionalCode(code), "last_error": reason,
	})
}

// MarkFailed records that a delivery was given up on after its last attempt.
func (repositories *Repositories) MarkFailed(ctx context.Context, id uint64, attempt uint8, code int, reason string) error {
	return repositories.finishDelivery(ctx, id, map[string]any{
		"status": string(notificationsdomain.StatusFailed), "attempt": attempt, "last_status": optionalCode(code), "last_error": reason,
	})
}

// RetryDelivery sends a failed delivery again from its first attempt, at now. It reports
// whether there was a failed delivery with id.
func (repositories *Repositories) RetryDelivery(ctx context.Context, id uint64, now time.Time) (bool, error) {
	result := repositories.DB.WithContext(ctx).Model(&WebhookDeliveryModel{}).
		Where("id = ? AND status = ?", id, notificationsdomain.StatusFailed).
		Updates(map[string]any{"status": string(notificationsdomain.StatusPending), "attempt": 0, "next_at": now.UTC().Format(sqlTimestampLayout), "claimed_at": nil})
	if result.Error != nil {
		return false, databaseError("retrying webhook delivery", result.Error)
	}
	return result.RowsAffected == 1, nil
}

// finishDelivery applies an attempt's outcome and releases the claim. A delivery whose endpoint
// was deleted meanwhile is gone, and nothing is updated.
func (repositories *Repositories) finishDelivery(ctx context.Context, id uint64, values map[string]any) error {
	values["claimed_at"] = nil
	if err := repositories.DB.WithContext(ctx).Model(&WebhookDeliveryModel{}).Where("id = ?", id).Updates(values).Error; err != nil {
		return databaseError("recording webhook delivery", err)
	}
	return nil
}

// ListDeliveries returns deliveries matching filter, newest first. The cursor is the id of the
// last delivery of the previous page.
func (repositories *Repositories) ListDeliveries(ctx context.Context, filter notificationsdomain.DeliveryFilter, limit int, cursor *string) (notificationsdomain.DeliveryPage, error) {
	limit = min(max(limit, 1), 200)
	query := repositories.DB.WithContext(ctx).Model(&WebhookDeliveryModel{})
	if cursor != nil {
		before, err := strconv.ParseUint(*cursor, 10, 64)
		if err != nil {
			return notificationsdomain.DeliveryPage{}, fault.Validation("invalid delivery cursor")
		}
		query = query.Where("id < ?", before)
	}
	if filter.EndpointID != "" {
		query = query.Where("endpoint_id = ?", filter.EndpointID)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	var models []WebhookDeliveryModel
	if err := query.Order("id DESC").Limit(limit + 1).Find(&models).Error; err != nil {
		return notificationsdomain.DeliveryPage{}, databaseError("listing webhook deliveries", err)
	}
	page := notificationsdomain.DeliveryPage{}
	if len(models) > limit {
		models = models[:limit]
		next := strconv.FormatUint(models[limit-1].ID, 10)
		page.NextCursor = &next
	}
	items, err := deliveriesFromModels(models)
	if err != nil {
		return notificationsdomain.DeliveryPage{}, err
	}
	page.Items = items
	return page, nil
}

// LatestDeliveries returns each endpoint's newest delivery, by endpoint id.
func (repositories *Repositories) LatestDeliveries(ctx context.Context) (map[string]notificationsdomain.Delivery, error) {
	db := repositories.DB.WithContext(ctx)
	var models []WebhookDeliveryModel
	newest := db.Model(&WebhookDeliveryModel{}).Select("MAX(id)").Group("endpoint_id")
	if err := db.Where("id IN (?)", newest).Find(&models).Error; err != nil {
		return nil, databaseError("reading the latest webhook deliveries", err)
	}
	deliveries, err := deliveriesFromModels(models)
	if err != nil {
		return nil, err
	}
	latest := make(map[string]notificationsdomain.Delivery, len(deliveries))
	for _, delivery := range deliveries {
		latest[delivery.EndpointID] = delivery
	}
	return latest, nil
}

// DeleteDeliveriesBefore deletes deliveries created before cutoff and returns how many.
func (repositories *Repositories) DeleteDeliveriesBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	result := repositories.DB.WithContext(ctx).Where("created_at < ?", cutoff.UTC().Format(sqlTimestampLayout)).Delete(&WebhookDeliveryModel{})
	if result.Error != nil {
		return 0, databaseError("pruning webhook deliveries", result.Error)
	}
	return result.RowsAffected, nil
}

// CountDeliveries returns how many deliveries are pending and how many failed.
func (repositories *Repositories) CountDeliveries(ctx context.Context) (pending, failed int, err error) {
	var rows []struct {
		Status string
		Count  int
	}
	if err := repositories.DB.WithContext(ctx).Model(&WebhookDeliveryModel{}).Select("status, COUNT(*) AS count").
		Where("status IN ?", []string{string(notificationsdomain.StatusPending), string(notificationsdomain.StatusFailed)}).
		Group("status").Scan(&rows).Error; err != nil {
		return 0, 0, databaseError("counting webhook deliveries", err)
	}
	for _, row := range rows {
		switch notificationsdomain.DeliveryStatus(row.Status) {
		case notificationsdomain.StatusPending:
			pending = row.Count
		case notificationsdomain.StatusFailed:
			failed = row.Count
		}
	}
	return pending, failed, nil
}

// NextDeliveryAt returns when the soonest pending delivery is due, or nil when none is pending.
func (repositories *Repositories) NextDeliveryAt(ctx context.Context) (*time.Time, error) {
	var next []string
	if err := repositories.DB.WithContext(ctx).Model(&WebhookDeliveryModel{}).Where("status = ?", notificationsdomain.StatusPending).
		Order("next_at ASC").Limit(1).Pluck("next_at", &next).Error; err != nil {
		return nil, databaseError("finding the next webhook delivery", err)
	}
	if len(next) == 0 {
		return nil, nil
	}
	at, err := parseSQLTimestamp(next[0])
	if err != nil {
		return nil, fault.Internal(err)
	}
	return &at, nil
}

func optionalCode(code int) *int {
	if code == 0 {
		return nil
	}
	return &code
}

func deliveriesFromModels(models []WebhookDeliveryModel) ([]notificationsdomain.Delivery, error) {
	deliveries := make([]notificationsdomain.Delivery, 0, len(models))
	for _, model := range models {
		var stored storedEvent
		if err := json.Unmarshal([]byte(model.Payload), &stored); err != nil {
			return nil, fault.Internal(err)
		}
		nextAt, err := parseSQLTimestamp(model.NextAt)
		if err != nil {
			return nil, fault.Internal(err)
		}
		createdAt, err := parseSQLTimestamp(model.CreatedAt)
		if err != nil {
			return nil, fault.Internal(err)
		}
		delivery := notificationsdomain.Delivery{
			ID: model.ID, EndpointID: model.EndpointID, Attempt: model.Attempt, Status: notificationsdomain.DeliveryStatus(model.Status),
			NextAt: nextAt.UTC(), LastError: textOrEmpty(model.LastError), CreatedAt: createdAt.UTC(),
			Event: auditdomain.Event{
				At: stored.At, ActorKind: auditdomain.ActorKind(stored.ActorKind), ActorID: stored.ActorID, ActorName: stored.ActorName,
				Action: stored.Action, TargetType: stored.TargetType, TargetID: stored.TargetID, TargetName: stored.TargetName,
				Details: stored.Details,
			},
		}
		if model.LastStatus != nil {
			delivery.LastStatus = *model.LastStatus
		}
		if model.DeliveredAt != nil {
			if at, err := parseSQLTimestamp(*model.DeliveredAt); err == nil {
				at = at.UTC()
				delivery.DeliveredAt = &at
			}
		}
		deliveries = append(deliveries, delivery)
	}
	return deliveries, nil
}
