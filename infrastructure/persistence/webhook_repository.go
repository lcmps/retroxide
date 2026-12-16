package persistence

import (
	"context"
	"encoding/json"
	"errors"

	"gorm.io/gorm"

	"github.com/lcmps/retroxide/application/fault"
	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
)

// ListWebhookEndpoints returns every endpoint, oldest first.
func (repositories *Repositories) ListWebhookEndpoints(ctx context.Context) ([]notificationsdomain.Endpoint, error) {
	var models []WebhookEndpointModel
	if err := repositories.DB.WithContext(ctx).Order("created_at ASC, id ASC").Find(&models).Error; err != nil {
		return nil, databaseError("listing webhook endpoints", err)
	}
	endpoints := make([]notificationsdomain.Endpoint, 0, len(models))
	for _, model := range models {
		endpoint, err := endpointFromModel(model)
		if err != nil {
			return nil, err
		}
		endpoints = append(endpoints, endpoint)
	}
	return endpoints, nil
}

// FindWebhookEndpoint returns the endpoint with id, or nil.
func (repositories *Repositories) FindWebhookEndpoint(ctx context.Context, id string) (*notificationsdomain.Endpoint, error) {
	var model WebhookEndpointModel
	err := repositories.DB.WithContext(ctx).Where("id = ?", id).Take(&model).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, databaseError("finding webhook endpoint", err)
	}
	endpoint, err := endpointFromModel(model)
	if err != nil {
		return nil, err
	}
	return &endpoint, nil
}

// SaveWebhookEndpoint creates the endpoint, or replaces the one with its id.
func (repositories *Repositories) SaveWebhookEndpoint(ctx context.Context, endpoint notificationsdomain.Endpoint) error {
	events, err := json.Marshal(endpoint.Events)
	if err != nil {
		return fault.Internal(err)
	}
	model := WebhookEndpointModel{
		ID: endpoint.ID, Name: endpoint.Name, Format: string(endpoint.Format), URLHost: endpoint.URLHost,
		Secret: endpoint.Sealed, Events: string(events), Enabled: endpoint.Enabled, CreatedBy: optionalText(endpoint.CreatedBy),
		CreatedAt: endpoint.CreatedAt.UTC().Format(sqlTimestampLayout), UpdatedAt: endpoint.UpdatedAt.UTC().Format(sqlTimestampLayout),
	}
	if err := repositories.DB.WithContext(ctx).Save(&model).Error; err != nil {
		return databaseError("saving webhook endpoint", err)
	}
	return nil
}

// DeleteWebhookEndpoint deletes the endpoint and every delivery for it. It reports whether
// there was an endpoint to delete.
func (repositories *Repositories) DeleteWebhookEndpoint(ctx context.Context, id string) (bool, error) {
	deleted := false
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("endpoint_id = ?", id).Delete(&WebhookDeliveryModel{}).Error; err != nil {
			return err
		}
		result := tx.Where("id = ?", id).Delete(&WebhookEndpointModel{})
		deleted = result.RowsAffected > 0
		return result.Error
	})
	if err != nil {
		return false, databaseError("deleting webhook endpoint", err)
	}
	return deleted, nil
}

// CountWebhookEndpoints returns how many endpoints there are.
func (repositories *Repositories) CountWebhookEndpoints(ctx context.Context) (int, error) {
	var count int64
	if err := repositories.DB.WithContext(ctx).Model(&WebhookEndpointModel{}).Count(&count).Error; err != nil {
		return 0, databaseError("counting webhook endpoints", err)
	}
	return int(count), nil
}

func endpointFromModel(model WebhookEndpointModel) (notificationsdomain.Endpoint, error) {
	var events []string
	if err := json.Unmarshal([]byte(model.Events), &events); err != nil {
		return notificationsdomain.Endpoint{}, fault.Internal(err)
	}
	createdAt, err := parseSQLTimestamp(model.CreatedAt)
	if err != nil {
		return notificationsdomain.Endpoint{}, fault.Internal(err)
	}
	updatedAt, err := parseSQLTimestamp(model.UpdatedAt)
	if err != nil {
		return notificationsdomain.Endpoint{}, fault.Internal(err)
	}
	return notificationsdomain.Endpoint{
		ID: model.ID, Name: model.Name, Format: notificationsdomain.Format(model.Format), URLHost: model.URLHost,
		Sealed: model.Secret, Events: events, Enabled: model.Enabled, CreatedBy: textOrEmpty(model.CreatedBy),
		CreatedAt: createdAt.UTC(), UpdatedAt: updatedAt.UTC(),
	}, nil
}
