package notifications

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/id"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
)

const (
	maxNameLength  = 100
	maxURLLength   = 2048
	maxTokenLength = 512
	// testInterval is how often one endpoint may be sent a test.
	testInterval = 5 * time.Second
	// TestAction names the event a test sends. It is not an audit action: tests are recorded as
	// webhook.tested.
	TestAction = "webhook.test"
)

// AdminStore keeps endpoints and their deliveries.
type AdminStore interface {
	Endpoints
	EndpointFinder
	DeliveryQueue
	SaveWebhookEndpoint(ctx context.Context, endpoint notificationsdomain.Endpoint) error
	DeleteWebhookEndpoint(ctx context.Context, id string) (bool, error)
	CountWebhookEndpoints(ctx context.Context) (int, error)
	ListDeliveries(ctx context.Context, filter notificationsdomain.DeliveryFilter, limit int, cursor *string) (notificationsdomain.DeliveryPage, error)
	LatestDeliveries(ctx context.Context) (map[string]notificationsdomain.Delivery, error)
	RetryDelivery(ctx context.Context, id uint64, now time.Time) (bool, error)
	InsertDelivery(ctx context.Context, delivery notificationsdomain.Delivery) (uint64, error)
	MarkDelivered(ctx context.Context, id uint64, attempt uint8, code int, at time.Time) error
	MarkFailed(ctx context.Context, id uint64, attempt uint8, code int, reason string) error
}

// Sealer seals and opens endpoint secrets.
type Sealer interface {
	Opener
	Seal(plain []byte) ([]byte, error)
}

// API is what the HTTP layer asks of webhook administration.
type API interface {
	List(ctx context.Context, requester identity.Requester) ([]EndpointDTO, error)
	Create(ctx context.Context, requester identity.Requester, input EndpointInput) (EndpointDTO, error)
	Update(ctx context.Context, requester identity.Requester, id string, input EndpointInput) (EndpointDTO, error)
	RotateSecret(ctx context.Context, requester identity.Requester, id string) (EndpointDTO, error)
	Delete(ctx context.Context, requester identity.Requester, id string) error
	Test(ctx context.Context, requester identity.Requester, id string) (TestResultDTO, error)
	Deliveries(ctx context.Context, requester identity.Requester, id string, limit int, cursor *string) (DeliveryPageDTO, error)
	RetryDelivery(ctx context.Context, requester identity.Requester, deliveryID uint64) error
}

// EndpointInput is an endpoint as an administrator writes it. In an update, a field left out
// keeps its value; an empty token removes the token.
type EndpointInput struct {
	Name    *string   `json:"name"`
	Format  *string   `json:"format" ts:"WebhookFormat"`
	URL     *string   `json:"url"`
	Token   *string   `json:"token"`
	Events  *[]string `json:"events"`
	Enabled *bool     `json:"enabled"`
}

// EndpointDTO describes an endpoint without its address beyond the host, or its tokens.
type EndpointDTO struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Format   string   `json:"format" ts:"WebhookFormat"`
	Host     string   `json:"host"`
	Events   []string `json:"events"`
	Enabled  bool     `json:"enabled"`
	HasToken bool     `json:"has_token"`
	// Readable is false when the endpoint's secrets were sealed under another server secret
	// and must be entered again.
	Readable     bool             `json:"readable"`
	LastDelivery *LastDeliveryDTO `json:"last_delivery"`
	CreatedAt    time.Time        `json:"created_at"`
	UpdatedAt    time.Time        `json:"updated_at"`
	// SigningSecret is shown once, when a generic endpoint is created or its secret rotated.
	SigningSecret string `json:"signing_secret,omitempty"`
}

type LastDeliveryDTO struct {
	Status string    `json:"status" ts:"WebhookDeliveryStatus"`
	At     time.Time `json:"at"`
}

type DeliveryDTO struct {
	ID          uint64     `json:"id"`
	Event       string     `json:"event"`
	Subject     string     `json:"subject,omitempty"`
	Status      string     `json:"status" ts:"WebhookDeliveryStatus"`
	Attempt     uint8      `json:"attempt"`
	LastStatus  *int       `json:"last_status"`
	LastError   string     `json:"last_error,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	DeliveredAt *time.Time `json:"delivered_at"`
	NextAt      *time.Time `json:"next_at"`
}

type DeliveryPageDTO struct {
	Items      []DeliveryDTO `json:"items"`
	NextCursor *string       `json:"next_cursor"`
}

type TestResultDTO struct {
	OK     bool   `json:"ok"`
	Status int    `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Reloader is told when endpoints change.
type Reloader interface{ Reload() }

// Admin lets administrators manage endpoints.
type Admin struct {
	store    AdminStore
	sealer   Sealer
	sender   *Sender
	reloader Reloader
	events   audit.Recorder
	now      func() time.Time

	testMu   sync.Mutex
	lastTest map[string]time.Time
}

func NewAdmin(store AdminStore, sealer Sealer, sender *Sender, reloader Reloader) *Admin {
	return &Admin{store: store, sealer: sealer, sender: sender, reloader: reloader, events: audit.Nop, now: time.Now, lastTest: map[string]time.Time{}}
}

// WithAudit records changes and tests with recorder.
func (admin *Admin) WithAudit(recorder audit.Recorder) *Admin {
	admin.events = audit.OrNop(recorder)
	return admin
}

func requireAdmin(requester identity.Requester) error {
	if !requester.IsAdmin() {
		return fault.Forbidden()
	}
	return nil
}

// List returns every endpoint with its latest delivery.
func (admin *Admin) List(ctx context.Context, requester identity.Requester) ([]EndpointDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return nil, err
	}
	endpoints, err := admin.store.ListWebhookEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	latest, err := admin.store.LatestDeliveries(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]EndpointDTO, 0, len(endpoints))
	for _, endpoint := range endpoints {
		dto := admin.describe(endpoint)
		if delivery, ok := latest[endpoint.ID]; ok {
			dto.LastDelivery = lastDelivery(delivery)
		}
		result = append(result, dto)
	}
	return result, nil
}

// Create adds an endpoint. A generic endpoint's signing secret is returned this once.
func (admin *Admin) Create(ctx context.Context, requester identity.Requester, input EndpointInput) (EndpointDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return EndpointDTO{}, err
	}
	if input.Name == nil || input.Format == nil || input.URL == nil {
		return EndpointDTO{}, fault.Validation("name, format and url are required")
	}
	count, err := admin.store.CountWebhookEndpoints(ctx)
	if err != nil {
		return EndpointDTO{}, err
	}
	if count >= notificationsdomain.MaxEndpoints {
		return EndpointDTO{}, fault.TooMany("a server keeps at most 20 webhooks")
	}
	newID, err := id.New("whk")
	if err != nil {
		return EndpointDTO{}, fault.Internal(err)
	}
	now := admin.now().UTC()
	endpoint := notificationsdomain.Endpoint{ID: newID, Events: notificationsdomain.DefaultEvents(), Enabled: true, CreatedBy: requester.UserID, CreatedAt: now, UpdatedAt: now}
	secrets := notificationsdomain.Secrets{}
	revealed, err := admin.apply(&endpoint, &secrets, input)
	if err != nil {
		return EndpointDTO{}, err
	}
	if err := admin.save(ctx, &endpoint, secrets); err != nil {
		return EndpointDTO{}, err
	}
	admin.record(ctx, requester, auditdomain.ActionWebhookCreated, endpoint, nil)
	dto := admin.describe(endpoint)
	dto.SigningSecret = revealed
	return dto, nil
}

// Update changes the fields input names. Secrets that cannot be read must be entered again:
// an update of such an endpoint needs its url.
func (admin *Admin) Update(ctx context.Context, requester identity.Requester, endpointID string, input EndpointInput) (EndpointDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return EndpointDTO{}, err
	}
	endpoint, err := admin.find(ctx, endpointID)
	if err != nil {
		return EndpointDTO{}, err
	}
	secrets, readable := admin.open(*endpoint)
	if !readable {
		if input.URL == nil {
			return EndpointDTO{}, fault.Validation("this webhook's address can no longer be read; enter its url again")
		}
		secrets = notificationsdomain.Secrets{}
	}
	revealed, err := admin.apply(endpoint, &secrets, input)
	if err != nil {
		return EndpointDTO{}, err
	}
	endpoint.UpdatedAt = admin.now().UTC()
	if err := admin.save(ctx, endpoint, secrets); err != nil {
		return EndpointDTO{}, err
	}
	admin.record(ctx, requester, auditdomain.ActionWebhookUpdated, *endpoint, map[string]any{"changed": changedFields(input)})
	dto := admin.describe(*endpoint)
	dto.SigningSecret = revealed
	return dto, nil
}

// RotateSecret gives a generic endpoint a new signing secret and returns it this once.
func (admin *Admin) RotateSecret(ctx context.Context, requester identity.Requester, endpointID string) (EndpointDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return EndpointDTO{}, err
	}
	endpoint, err := admin.find(ctx, endpointID)
	if err != nil {
		return EndpointDTO{}, err
	}
	if endpoint.Format != notificationsdomain.FormatGeneric {
		return EndpointDTO{}, fault.Validation("only generic JSON webhooks are signed")
	}
	secrets, readable := admin.open(*endpoint)
	if !readable {
		return EndpointDTO{}, fault.Validation("this webhook's address can no longer be read; enter its url again")
	}
	if secrets.SigningSecret, err = newSigningSecret(); err != nil {
		return EndpointDTO{}, err
	}
	endpoint.UpdatedAt = admin.now().UTC()
	if err := admin.save(ctx, endpoint, secrets); err != nil {
		return EndpointDTO{}, err
	}
	admin.record(ctx, requester, auditdomain.ActionWebhookUpdated, *endpoint, map[string]any{"changed": []string{"signing_secret"}})
	dto := admin.describe(*endpoint)
	dto.SigningSecret = secrets.SigningSecret
	return dto, nil
}

// Delete removes an endpoint and its deliveries.
func (admin *Admin) Delete(ctx context.Context, requester identity.Requester, endpointID string) error {
	if err := requireAdmin(requester); err != nil {
		return err
	}
	endpoint, err := admin.find(ctx, endpointID)
	if err != nil {
		return err
	}
	deleted, err := admin.store.DeleteWebhookEndpoint(ctx, endpointID)
	if err != nil {
		return err
	}
	if !deleted {
		return fault.NotFound()
	}
	admin.reload()
	admin.record(ctx, requester, auditdomain.ActionWebhookDeleted, *endpoint, nil)
	return nil
}

// Test sends a test event now, keeps it in the delivery history, and says how it went.
func (admin *Admin) Test(ctx context.Context, requester identity.Requester, endpointID string) (TestResultDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return TestResultDTO{}, err
	}
	endpoint, err := admin.find(ctx, endpointID)
	if err != nil {
		return TestResultDTO{}, err
	}
	if !admin.mayTest(endpointID) {
		return TestResultDTO{}, fault.RateLimited()
	}
	now := admin.now().UTC()
	event := auditdomain.Event{At: now, ActorKind: auditdomain.ActorUser, ActorID: requester.UserID, Action: TestAction,
		TargetType: auditdomain.TargetWebhook, TargetID: endpoint.ID, TargetName: endpoint.Name}
	// The test is stored first, so the request carries its real id. It is stored as failed, which
	// the sender never claims, and settled once sent.
	delivery := notificationsdomain.Delivery{EndpointID: endpoint.ID, Event: event, Status: notificationsdomain.StatusFailed,
		LastError: "sending", NextAt: now, CreatedAt: now}
	if delivery.ID, err = admin.store.InsertDelivery(ctx, delivery); err != nil {
		return TestResultDTO{}, err
	}
	var outcome Outcome
	if secrets, readable := admin.open(*endpoint); readable {
		outcome = admin.sender.Send(ctx, *endpoint, secrets, delivery)
	} else {
		outcome = Outcome{Reason: ReasonSecretsUnreadable}
	}
	if outcome.OK() {
		err = admin.store.MarkDelivered(ctx, delivery.ID, 1, outcome.Code, admin.now())
	} else {
		err = admin.store.MarkFailed(ctx, delivery.ID, 1, outcome.Code, outcome.Reason)
	}
	if err != nil {
		return TestResultDTO{}, err
	}
	admin.record(ctx, requester, auditdomain.ActionWebhookTested, *endpoint, map[string]any{"ok": outcome.OK(), "status": outcome.Code})
	return TestResultDTO{OK: outcome.OK(), Status: outcome.Code, Error: outcome.Reason}, nil
}

func (admin *Admin) mayTest(endpointID string) bool {
	admin.testMu.Lock()
	defer admin.testMu.Unlock()
	now := admin.now()
	if last, ok := admin.lastTest[endpointID]; ok && now.Sub(last) < testInterval {
		return false
	}
	for other, at := range admin.lastTest {
		if now.Sub(at) >= testInterval {
			delete(admin.lastTest, other)
		}
	}
	admin.lastTest[endpointID] = now
	return true
}

// Deliveries lists an endpoint's deliveries, newest first.
func (admin *Admin) Deliveries(ctx context.Context, requester identity.Requester, endpointID string, limit int, cursor *string) (DeliveryPageDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return DeliveryPageDTO{}, err
	}
	if _, err := admin.find(ctx, endpointID); err != nil {
		return DeliveryPageDTO{}, err
	}
	page, err := admin.store.ListDeliveries(ctx, notificationsdomain.DeliveryFilter{EndpointID: endpointID}, limit, cursor)
	if err != nil {
		return DeliveryPageDTO{}, err
	}
	result := DeliveryPageDTO{Items: make([]DeliveryDTO, 0, len(page.Items)), NextCursor: page.NextCursor}
	for _, delivery := range page.Items {
		dto := DeliveryDTO{
			ID: delivery.ID, Event: delivery.Event.Action, Subject: delivery.Event.TargetName, Status: string(delivery.Status),
			Attempt: delivery.Attempt, LastError: delivery.LastError, CreatedAt: delivery.CreatedAt, DeliveredAt: delivery.DeliveredAt,
		}
		if delivery.LastStatus != 0 {
			code := delivery.LastStatus
			dto.LastStatus = &code
		}
		if delivery.Status == notificationsdomain.StatusPending {
			next := delivery.NextAt
			dto.NextAt = &next
		}
		result.Items = append(result.Items, dto)
	}
	return result, nil
}

// RetryDelivery sends a failed delivery again.
func (admin *Admin) RetryDelivery(ctx context.Context, requester identity.Requester, deliveryID uint64) error {
	if err := requireAdmin(requester); err != nil {
		return err
	}
	retried, err := admin.store.RetryDelivery(ctx, deliveryID, admin.now())
	if err != nil {
		return err
	}
	if !retried {
		return fault.NotFound()
	}
	if admin.sender != nil {
		admin.sender.Wake()
	}
	return nil
}

// apply validates input into endpoint and secrets. It returns a new signing secret, when it
// made one, to show once.
func (admin *Admin) apply(endpoint *notificationsdomain.Endpoint, secrets *notificationsdomain.Secrets, input EndpointInput) (string, error) {
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" || utf8.RuneCountInString(name) > maxNameLength {
			return "", fault.Validation("name must be 1 to 100 characters")
		}
		endpoint.Name = name
	}
	if input.Format != nil {
		format := notificationsdomain.Format(strings.TrimSpace(*input.Format))
		if !notificationsdomain.IsFormat(format) {
			return "", fault.Validation("format must be generic, discord, ntfy or gotify")
		}
		endpoint.Format = format
	}
	if input.URL != nil {
		host, err := checkURL(*input.URL)
		if err != nil {
			return "", err
		}
		secrets.URL, endpoint.URLHost = strings.TrimSpace(*input.URL), host
	}
	if input.Token != nil {
		token := strings.TrimSpace(*input.Token)
		if len(token) > maxTokenLength || strings.ContainsAny(token, "\r\n") {
			return "", fault.Validation("token must be at most 512 characters on one line")
		}
		secrets.Token = token
	}
	if input.Events != nil {
		events, err := checkEvents(*input.Events)
		if err != nil {
			return "", err
		}
		endpoint.Events = events
	}
	if input.Enabled != nil {
		endpoint.Enabled = *input.Enabled
	}
	// Only ntfy and Gotify take a token; Gotify cannot do without one.
	if endpoint.Format != notificationsdomain.FormatNtfy && endpoint.Format != notificationsdomain.FormatGotify {
		secrets.Token = ""
	}
	if endpoint.Format == notificationsdomain.FormatGotify && secrets.Token == "" {
		return "", fault.Validation("gotify needs an application token")
	}
	revealed := ""
	if endpoint.Format == notificationsdomain.FormatGeneric {
		if secrets.SigningSecret == "" {
			secret, err := newSigningSecret()
			if err != nil {
				return "", err
			}
			secrets.SigningSecret, revealed = secret, secret
		}
	} else {
		secrets.SigningSecret = ""
	}
	return revealed, nil
}

func checkURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxURLLength {
		return "", fault.Validation("url must be 1 to 2048 characters")
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", fault.Validation("url must be an http or https address")
	}
	if parsed.User != nil {
		return "", fault.Validation("url must not carry a user name or password; use the token field")
	}
	return parsed.Host, nil
}

func checkEvents(events []string) ([]string, error) {
	var chosen []string
	for _, action := range events {
		if !notificationsdomain.IsNotifiable(action) {
			return nil, fault.Validation("cannot subscribe to " + action)
		}
		if !slices.Contains(chosen, action) {
			chosen = append(chosen, action)
		}
	}
	if len(chosen) == 0 {
		return nil, fault.Validation("choose at least one event")
	}
	return chosen, nil
}

func newSigningSecret() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fault.Internal(err)
	}
	return "whsec_" + hex.EncodeToString(raw), nil
}

func (admin *Admin) find(ctx context.Context, endpointID string) (*notificationsdomain.Endpoint, error) {
	endpoint, err := admin.store.FindWebhookEndpoint(ctx, endpointID)
	if err != nil {
		return nil, err
	}
	if endpoint == nil {
		return nil, fault.NotFound()
	}
	return endpoint, nil
}

func (admin *Admin) open(endpoint notificationsdomain.Endpoint) (notificationsdomain.Secrets, bool) {
	plain, err := admin.sealer.Open(endpoint.Sealed)
	if err != nil {
		return notificationsdomain.Secrets{}, false
	}
	var secrets notificationsdomain.Secrets
	if err := json.Unmarshal(plain, &secrets); err != nil || secrets.URL == "" {
		return notificationsdomain.Secrets{}, false
	}
	return secrets, true
}

func (admin *Admin) save(ctx context.Context, endpoint *notificationsdomain.Endpoint, secrets notificationsdomain.Secrets) error {
	plain, err := json.Marshal(secrets)
	if err != nil {
		return fault.Internal(err)
	}
	if endpoint.Sealed, err = admin.sealer.Seal(plain); err != nil {
		return fault.Internal(err)
	}
	if err := admin.store.SaveWebhookEndpoint(ctx, *endpoint); err != nil {
		return err
	}
	admin.reload()
	return nil
}

func (admin *Admin) reload() {
	if admin.reloader != nil {
		admin.reloader.Reload()
	}
}

func (admin *Admin) describe(endpoint notificationsdomain.Endpoint) EndpointDTO {
	secrets, readable := admin.open(endpoint)
	events := endpoint.Events
	if events == nil {
		events = []string{}
	}
	return EndpointDTO{
		ID: endpoint.ID, Name: endpoint.Name, Format: string(endpoint.Format), Host: endpoint.URLHost, Events: events,
		Enabled: endpoint.Enabled, HasToken: secrets.Token != "", Readable: readable,
		CreatedAt: endpoint.CreatedAt, UpdatedAt: endpoint.UpdatedAt,
	}
}

func lastDelivery(delivery notificationsdomain.Delivery) *LastDeliveryDTO {
	at := delivery.CreatedAt
	if delivery.DeliveredAt != nil {
		at = *delivery.DeliveredAt
	}
	return &LastDeliveryDTO{Status: string(delivery.Status), At: at}
}

// record audits a change to endpoint with its name, format, host and how many events it has:
// never its address or tokens.
func (admin *Admin) record(ctx context.Context, requester identity.Requester, action string, endpoint notificationsdomain.Endpoint, extra map[string]any) {
	details := map[string]any{"format": string(endpoint.Format), "host": endpoint.URLHost, "events": len(endpoint.Events), "enabled": endpoint.Enabled}
	maps.Copy(details, extra)
	admin.events.Record(ctx, audit.By(requester, auditdomain.Event{
		Action: action, TargetType: auditdomain.TargetWebhook, TargetID: endpoint.ID, TargetName: endpoint.Name, Details: details,
	}))
}

// changedFields names the fields an update set, for its audit event.
func changedFields(input EndpointInput) []string {
	var fields []string
	for name, set := range map[string]bool{
		"name": input.Name != nil, "format": input.Format != nil, "url": input.URL != nil, "token": input.Token != nil,
		"events": input.Events != nil, "enabled": input.Enabled != nil,
	} {
		if set {
			fields = append(fields, name)
		}
	}
	slices.Sort(fields)
	return fields
}
