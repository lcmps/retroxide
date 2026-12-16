package notifications

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
)

// Formatter writes deliveries as requests for each format.
type Formatter struct {
	// PublicURL is where links in messages point; empty for no links.
	PublicURL string
}

// Discord's limits on an embed, in characters.
const (
	discordTitleLimit       = 256
	discordDescriptionLimit = 4096
	discordFieldNameLimit   = 256
	discordFieldValueLimit  = 1024
	discordFieldCount       = 10
)

// genericBody is what a generic endpoint receives.
type genericBody struct {
	ID      string         `json:"id"`
	Event   string         `json:"event"`
	At      string         `json:"at"`
	Actor   genericActor   `json:"actor"`
	Target  *genericTarget `json:"target,omitempty"`
	Details map[string]any `json:"details,omitempty"`
	Title   string         `json:"title"`
	Text    string         `json:"text"`
	Link    string         `json:"link,omitempty"`
}

type genericActor struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
}

type genericTarget struct {
	Type string `json:"type"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// Build writes delivery as the request endpoint's format wants, signed or authorized with
// secrets, at now.
func (formatter Formatter) Build(ctx context.Context, endpoint notificationsdomain.Endpoint, secrets notificationsdomain.Secrets, delivery notificationsdomain.Delivery, now time.Time) (*http.Request, error) {
	msg := describe(delivery.Event, formatter.PublicURL)
	switch endpoint.Format {
	case notificationsdomain.FormatGeneric:
		return formatter.generic(ctx, secrets, delivery, msg, now)
	case notificationsdomain.FormatDiscord:
		return discord(ctx, secrets, delivery, msg)
	case notificationsdomain.FormatNtfy:
		return ntfy(ctx, secrets, msg)
	case notificationsdomain.FormatGotify:
		return gotify(ctx, secrets, msg)
	}
	return nil, fmt.Errorf("unknown webhook format %q", endpoint.Format)
}

func (formatter Formatter) generic(ctx context.Context, secrets notificationsdomain.Secrets, delivery notificationsdomain.Delivery, msg message, now time.Time) (*http.Request, error) {
	event := delivery.Event
	body := genericBody{
		ID: strconv.FormatUint(delivery.ID, 10), Event: event.Action, At: event.At.UTC().Format(time.RFC3339),
		Actor: genericActor{Kind: string(event.ActorKind), Name: event.ActorName}, Details: event.Details,
		Title: msg.Title, Text: msg.Text, Link: msg.Link,
	}
	if event.TargetType != "" {
		body.Target = &genericTarget{Type: event.TargetType, ID: event.TargetID, Name: event.TargetName}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	request, err := jsonRequest(ctx, secrets.URL, encoded)
	if err != nil {
		return nil, err
	}
	timestamp := strconv.FormatInt(now.Unix(), 10)
	request.Header.Set("X-Retroxide-Event", event.Action)
	request.Header.Set("X-Retroxide-Delivery", body.ID)
	request.Header.Set("X-Retroxide-Timestamp", timestamp)
	if secrets.SigningSecret != "" {
		request.Header.Set("X-Retroxide-Signature", "sha256="+Sign(secrets.SigningSecret, timestamp, encoded))
	}
	return request, nil
}

// Sign returns the hex HMAC-SHA256 of timestamp "." body under secret, as generic deliveries
// carry it.
func Sign(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func discord(ctx context.Context, secrets notificationsdomain.Secrets, delivery notificationsdomain.Delivery, msg message) (*http.Request, error) {
	type discordField struct {
		Name   string `json:"name"`
		Value  string `json:"value"`
		Inline bool   `json:"inline"`
	}
	type discordEmbed struct {
		Title       string         `json:"title"`
		Description string         `json:"description"`
		URL         string         `json:"url,omitempty"`
		Color       int            `json:"color"`
		Timestamp   string         `json:"timestamp"`
		Fields      []discordField `json:"fields,omitempty"`
	}
	embed := discordEmbed{
		Title: cut(msg.Title, discordTitleLimit), Description: cut(msg.Text, discordDescriptionLimit), URL: msg.Link,
		Color: discordColor(msg.Priority), Timestamp: delivery.Event.At.UTC().Format(time.RFC3339),
	}
	for _, item := range msg.Fields {
		if len(embed.Fields) == discordFieldCount {
			break
		}
		embed.Fields = append(embed.Fields, discordField{Name: cut(item.Name, discordFieldNameLimit), Value: cut(item.Value, discordFieldValueLimit), Inline: true})
	}
	encoded, err := json.Marshal(map[string]any{"username": "Retroxide", "embeds": []discordEmbed{embed}})
	if err != nil {
		return nil, err
	}
	return jsonRequest(ctx, secrets.URL, encoded)
}

func discordColor(priority Priority) int {
	switch priority {
	case PriorityHigh:
		return 0xD93F3F
	case PriorityLow:
		return 0x8A8F98
	}
	return 0x3F7FD9
}

func ntfy(ctx context.Context, secrets notificationsdomain.Secrets, msg message) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, secrets.URL, strings.NewReader(msg.Text))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "text/plain; charset=utf-8")
	request.Header.Set("User-Agent", "Retroxide-Webhook/1")
	// Headers are ASCII; anything else is sent as an RFC 2047 encoded word, which ntfy reads.
	request.Header.Set("Title", mime.BEncoding.Encode("UTF-8", msg.Title))
	request.Header.Set("Priority", strconv.Itoa(ntfyPriority(msg.Priority)))
	if len(msg.Tags) > 0 {
		request.Header.Set("Tags", strings.Join(msg.Tags, ","))
	}
	if msg.Link != "" {
		request.Header.Set("Click", msg.Link)
	}
	if secrets.Token != "" {
		request.Header.Set("Authorization", "Bearer "+secrets.Token)
	}
	return request, nil
}

func ntfyPriority(priority Priority) int {
	switch priority {
	case PriorityHigh:
		return 4
	case PriorityLow:
		return 2
	}
	return 3
}

func gotify(ctx context.Context, secrets notificationsdomain.Secrets, msg message) (*http.Request, error) {
	body := map[string]any{"title": msg.Title, "message": msg.Text, "priority": gotifyPriority(msg.Priority)}
	if msg.Link != "" {
		body["extras"] = map[string]any{"client::notification": map[string]any{"click": map[string]string{"url": msg.Link}}}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	request, err := jsonRequest(ctx, strings.TrimRight(secrets.URL, "/")+"/message", encoded)
	if err != nil {
		return nil, err
	}
	if secrets.Token == "" {
		return nil, errors.New("gotify needs an application token")
	}
	request.Header.Set("X-Gotify-Key", secrets.Token)
	return request, nil
}

func gotifyPriority(priority Priority) int {
	switch priority {
	case PriorityHigh:
		return 8
	case PriorityLow:
		return 2
	}
	return 5
}

func jsonRequest(ctx context.Context, target string, body []byte) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "Retroxide-Webhook/1")
	return request, nil
}

// cut shortens text to limit characters, ending it with an ellipsis when cut.
func cut(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit-1]) + "…"
}
