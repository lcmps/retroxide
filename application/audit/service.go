package audit

import (
	"context"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
)

const (
	// exportPageSize is how many events an export reads at a time.
	exportPageSize = 200
	// MaxExportEvents caps one export.
	MaxExportEvents = 50_000
)

// EventDTO is an event as the API presents it.
type EventDTO struct {
	ID         uint64         `json:"id"`
	At         string         `json:"at"`
	ActorKind  string         `json:"actor_kind" ts:"ActorKind"`
	ActorID    string         `json:"actor_id,omitempty"`
	ActorName  string         `json:"actor_name,omitempty"`
	Action     string         `json:"action"`
	TargetType string         `json:"target_type,omitempty"`
	TargetID   string         `json:"target_id,omitempty"`
	TargetName string         `json:"target_name,omitempty"`
	IP         string         `json:"ip,omitempty"`
	RequestID  string         `json:"request_id,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
}

// PageDTO is one page of events, newest first.
type PageDTO struct {
	Items      []EventDTO `json:"items"`
	NextCursor *string    `json:"next_cursor"`
}

// Service reads recorded events. Only administrators may read them.
type Service struct {
	store Store
}

func NewService(store Store) *Service {
	return &Service{store: store}
}

// List returns one page of events matching filter.
func (service *Service) List(ctx context.Context, requester identity.Requester, filter auditdomain.Filter, limit int, cursor *string) (PageDTO, error) {
	if !requester.IsAdmin() {
		return PageDTO{}, fault.Forbidden()
	}
	page, err := service.store.ListAuditEvents(ctx, filter, limit, cursor)
	if err != nil {
		return PageDTO{}, err
	}
	result := PageDTO{Items: make([]EventDTO, 0, len(page.Items)), NextCursor: page.NextCursor}
	for _, event := range page.Items {
		result.Items = append(result.Items, EventToDTO(event))
	}
	return result, nil
}

// Export passes every event matching filter, newest first and at most MaxExportEvents, to
// write. It stops at the first error write returns.
func (service *Service) Export(ctx context.Context, requester identity.Requester, filter auditdomain.Filter, write func(EventDTO) error) error {
	if !requester.IsAdmin() {
		return fault.Forbidden()
	}
	var cursor *string
	written := 0
	for {
		page, err := service.store.ListAuditEvents(ctx, filter, exportPageSize, cursor)
		if err != nil {
			return err
		}
		for _, event := range page.Items {
			if written == MaxExportEvents {
				return nil
			}
			if err := write(EventToDTO(event)); err != nil {
				return err
			}
			written++
		}
		if page.NextCursor == nil {
			return nil
		}
		cursor = page.NextCursor
	}
}

// EventToDTO presents event for the API.
func EventToDTO(event auditdomain.Event) EventDTO {
	return EventDTO{
		ID:         event.ID,
		At:         event.At.UTC().Format(time.RFC3339),
		ActorKind:  string(event.ActorKind),
		ActorID:    event.ActorID,
		ActorName:  event.ActorName,
		Action:     event.Action,
		TargetType: event.TargetType,
		TargetID:   event.TargetID,
		TargetName: event.TargetName,
		IP:         event.IP,
		RequestID:  event.RequestID,
		Details:    event.Details,
	}
}

// API reads the audit log.
type API interface {
	List(ctx context.Context, requester identity.Requester, filter auditdomain.Filter, limit int, cursor *string) (PageDTO, error)
	Export(ctx context.Context, requester identity.Requester, filter auditdomain.Filter, write func(EventDTO) error) error
}

var _ API = (*Service)(nil)
