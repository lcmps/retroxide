package jobs

import (
	"context"

	"github.com/lcmps/retroxide/domain/identity"
	"time"

	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
)

// ItemDTO is one piece of background work, as the jobs page shows it.
type ItemDTO struct {
	ID         string  `json:"id"`
	Kind       string  `json:"kind" ts:"JobKind"`
	State      string  `json:"state" ts:"JobState"`
	ROMID      string  `json:"rom_id,omitempty"`
	ROMTitle   string  `json:"rom_title,omitempty"`
	Platform   string  `json:"platform,omitempty"`
	Filename   string  `json:"filename,omitempty"`
	Uploader   string  `json:"uploader,omitempty"`
	Attempt    uint8   `json:"attempt"`
	Reason     string  `json:"reason,omitempty"`
	Percent    *int    `json:"percent,omitempty"`
	EnqueuedAt *string `json:"enqueued_at,omitempty"`
	FailedAt   *string `json:"failed_at,omitempty"`
}

// PageDTO is a page of work, with the cursor of the next page, if any.
type PageDTO struct {
	Items      []ItemDTO `json:"items"`
	NextCursor *string   `json:"next_cursor"`
}

// SummaryDTO counts the work in each state, by kind: summary["failed"]["scrape"].
type SummaryDTO map[string]map[string]int

func itemDTO(item jobsdomain.Item) ItemDTO {
	dto := ItemDTO{
		ID: item.ID, Kind: string(item.Kind), State: string(item.State), ROMID: item.ROMID, ROMTitle: item.ROMTitle,
		Platform: item.Platform, Filename: item.Filename, Uploader: item.UploaderName, Attempt: item.Attempt,
		Reason: item.Reason, Percent: item.Percent, EnqueuedAt: timeText(item.EnqueuedAt), FailedAt: timeText(item.FailedAt),
	}
	return dto
}

func timeText(at *time.Time) *string {
	if at == nil {
		return nil
	}
	text := at.UTC().Format(time.RFC3339)
	return &text
}

func pageDTO(page jobsdomain.Page) PageDTO {
	dto := PageDTO{Items: make([]ItemDTO, 0, len(page.Items)), NextCursor: page.NextCursor}
	for _, item := range page.Items {
		dto.Items = append(dto.Items, itemDTO(item))
	}
	return dto
}

func summaryDTO(summary jobsdomain.Summary) SummaryDTO {
	dto := SummaryDTO{}
	for _, state := range jobsdomain.States {
		dto[string(state)] = map[string]int{}
		for _, kind := range jobsdomain.Kinds {
			dto[string(state)][string(kind)] = summary[state][kind]
		}
	}
	return dto
}

// API is what the HTTP layer needs of the jobs overview.
type API interface {
	Summary(ctx context.Context, requester identity.Requester) (SummaryDTO, error)
	List(ctx context.Context, requester identity.Requester, state jobsdomain.State, kind jobsdomain.Kind, limit int, cursor *string) (PageDTO, error)
	Retry(ctx context.Context, requester identity.Requester, id string) error
	Cancel(ctx context.Context, requester identity.Requester, id string) (jobsdomain.CancelOutcome, error)
	Dismiss(ctx context.Context, requester identity.Requester, id string) error
	RetryFailed(ctx context.Context, requester identity.Requester, kind jobsdomain.Kind) (int, error)
	ClearFailed(ctx context.Context, requester identity.Requester, kind jobsdomain.Kind) (int, error)
}

var _ API = (*Admin)(nil)
