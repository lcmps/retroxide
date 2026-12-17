package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
)

const (
	// maxInFlight is how many deliveries are sent at once, each to a different endpoint.
	maxInFlight = 4
	// sendTimeout bounds one attempt, from connecting to reading the answer.
	sendTimeout = 10 * time.Second
	// responseReadLimit is how much of an answer is read; responseErrorBytes how much of it is
	// kept as the reason an attempt failed.
	responseReadLimit  = 64 << 10
	responseErrorBytes = 200
	// retryBase is the wait after the first failed attempt; it doubles after each one, up to
	// retryCap.
	retryBase = time.Minute
	retryCap  = 6 * time.Hour
	// idleWait is the longest the sender sleeps with nothing due, in case it missed a wake-up.
	idleWait = time.Minute

	// ReasonSecretsUnreadable is why deliveries fail when an endpoint's sealed secrets cannot be
	// opened, as after the server's secret changed.
	ReasonSecretsUnreadable = "secrets need re-entering"
)

// SenderDeliveries are the deliveries the sender claims and settles.
type SenderDeliveries interface {
	ClaimDeliveries(ctx context.Context, now time.Time, limit int) ([]notificationsdomain.Delivery, error)
	MarkDelivered(ctx context.Context, id uint64, attempt uint8, code int, at time.Time) error
	MarkRetry(ctx context.Context, id uint64, attempt uint8, next time.Time, code int, reason string) error
	MarkFailed(ctx context.Context, id uint64, attempt uint8, code int, reason string) error
	NextDeliveryAt(ctx context.Context) (*time.Time, error)
}

// EndpointFinder finds one endpoint.
type EndpointFinder interface {
	FindWebhookEndpoint(ctx context.Context, id string) (*notificationsdomain.Endpoint, error)
}

// Opener opens sealed secrets.
type Opener interface {
	Open(sealed []byte) ([]byte, error)
}

// Outcome is how one attempt went.
type Outcome struct {
	// Code is the HTTP status the endpoint answered with; 0 when it did not answer.
	Code int
	// Reason says why the attempt failed; empty when it succeeded.
	Reason string
	// RetryAfter is how long the endpoint asked to be left alone, if it did.
	RetryAfter time.Duration
}

// OK reports whether the endpoint accepted the delivery.
func (outcome Outcome) OK() bool { return outcome.Reason == "" }

// Sender sends queued deliveries, retrying failures with backoff.
type Sender struct {
	deliveries SenderDeliveries
	endpoints  EndpointFinder
	opener     Opener
	formatter  Formatter
	client     *http.Client
	logger     *slog.Logger
	now        func() time.Time
	jitter     func() float64
	counted    func(format, result string)
	wake       chan struct{}
}

func NewSender(deliveries SenderDeliveries, endpoints EndpointFinder, opener Opener, formatter Formatter, logger *slog.Logger) *Sender {
	if logger == nil {
		logger = slog.Default()
	}
	return &Sender{
		deliveries: deliveries, endpoints: endpoints, opener: opener, formatter: formatter, logger: logger, now: time.Now,
		jitter: func() float64 { return rand.Float64()*0.2 - 0.1 },
		client: &http.Client{
			Timeout: sendTimeout,
			// A redirect is answered as it is, and counts as a failure: following it could send
			// the event somewhere the administrator did not choose.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		wake: make(chan struct{}, 1),
	}
}

// OnAttempt sets what is told of each attempt's format and result (delivered, retried or
// failed), for metrics.
func (sender *Sender) OnAttempt(count func(format, result string)) *Sender {
	sender.counted = count
	return sender
}

// Wake has the sender look for due deliveries now.
func (sender *Sender) Wake() {
	select {
	case sender.wake <- struct{}{}:
	default: // a wake-up is already pending
	}
}

// Run sends deliveries until ctx ends, at most maxInFlight at once.
func (sender *Sender) Run(ctx context.Context) {
	var inFlight sync.WaitGroup
	defer inFlight.Wait()
	done := make(chan struct{}, maxInFlight)
	running := 0
	for ctx.Err() == nil {
		if free := maxInFlight - running; free > 0 {
			claimed, err := sender.deliveries.ClaimDeliveries(ctx, sender.now(), free)
			if err != nil && ctx.Err() == nil {
				sender.logger.WarnContext(ctx, "could not claim webhook deliveries", "error", err)
			}
			for _, delivery := range claimed {
				running++
				inFlight.Go(func() {
					defer func() { done <- struct{}{} }()
					sender.Deliver(context.WithoutCancel(ctx), delivery)
				})
			}
		}
		wait := sender.untilNext(ctx)
		if running == maxInFlight {
			wait = idleWait
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-sender.wake:
		case <-done:
			running--
		case <-timer.C:
		}
		timer.Stop()
	}
}

// untilNext is how long to sleep before the next delivery is due, at most idleWait.
func (sender *Sender) untilNext(ctx context.Context) time.Duration {
	next, err := sender.deliveries.NextDeliveryAt(ctx)
	if err != nil || next == nil {
		return idleWait
	}
	// Times are kept to the second, so a delivery is due at most a second after next.
	wait := next.Sub(sender.now()) + time.Second
	return min(max(wait, time.Second), idleWait)
}

// Deliver makes one attempt at delivery and records how it went.
func (sender *Sender) Deliver(ctx context.Context, delivery notificationsdomain.Delivery) {
	attempt := delivery.Attempt + 1
	endpoint, err := sender.endpoints.FindWebhookEndpoint(ctx, delivery.EndpointID)
	if err != nil {
		// The database is unavailable: leave the claim to go stale and try again later.
		sender.logger.WarnContext(ctx, "could not read webhook endpoint", "endpoint_id", delivery.EndpointID, "error", err)
		return
	}
	if endpoint == nil {
		// Deleted while this was claimed; its deliveries went with it.
		return
	}
	if !endpoint.Enabled {
		sender.settle(ctx, *endpoint, delivery, attempt, Outcome{Reason: "endpoint was turned off"}, true)
		return
	}
	secrets, err := sender.Secrets(*endpoint)
	if err != nil {
		sender.settle(ctx, *endpoint, delivery, attempt, Outcome{Reason: ReasonSecretsUnreadable}, true)
		return
	}
	outcome := sender.Send(ctx, *endpoint, secrets, delivery)
	sender.settle(ctx, *endpoint, delivery, attempt, outcome, false)
}

// Secrets opens an endpoint's sealed secrets.
func (sender *Sender) Secrets(endpoint notificationsdomain.Endpoint) (notificationsdomain.Secrets, error) {
	plain, err := sender.opener.Open(endpoint.Sealed)
	if err != nil {
		return notificationsdomain.Secrets{}, err
	}
	var secrets notificationsdomain.Secrets
	if err := json.Unmarshal(plain, &secrets); err != nil || secrets.URL == "" {
		return notificationsdomain.Secrets{}, errors.New(ReasonSecretsUnreadable)
	}
	return secrets, nil
}

// Send makes one attempt at sending delivery to endpoint and returns how it went. The reason a
// failure gives never includes the endpoint's address beyond its host.
func (sender *Sender) Send(ctx context.Context, endpoint notificationsdomain.Endpoint, secrets notificationsdomain.Secrets, delivery notificationsdomain.Delivery) Outcome {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	request, err := sender.formatter.Build(ctx, endpoint, secrets, delivery, sender.now())
	if err != nil {
		return Outcome{Reason: "could not write the message: " + scrub(err, secrets)}
	}
	response, err := sender.client.Do(request)
	if err != nil {
		return Outcome{Reason: "could not reach " + endpoint.URLHost + ": " + scrub(err, secrets)}
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, responseReadLimit))
	outcome := Outcome{Code: response.StatusCode}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return outcome
	}
	outcome.Reason = response.Status
	if snippet := firstBytes(strings.TrimSpace(string(body)), responseErrorBytes); snippet != "" {
		outcome.Reason = firstBytes(response.Status+": "+snippet, responseErrorBytes)
	}
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		outcome.Reason = response.Status + ": redirects are not followed"
	}
	outcome.RetryAfter = retryAfter(response.Header.Get("Retry-After"), sender.now())
	return outcome
}

// settle records an attempt's outcome: delivered, to be retried, or given up on. final gives
// up at once, for failures retrying cannot help.
func (sender *Sender) settle(ctx context.Context, endpoint notificationsdomain.Endpoint, delivery notificationsdomain.Delivery, attempt uint8, outcome Outcome, final bool) {
	var err error
	result := "delivered"
	switch {
	case outcome.OK():
		err = sender.deliveries.MarkDelivered(ctx, delivery.ID, attempt, outcome.Code, sender.now())
	case final || attempt >= notificationsdomain.MaxAttempts:
		result = "failed"
		sender.logger.WarnContext(ctx, "webhook delivery failed", "endpoint_id", endpoint.ID, "host", endpoint.URLHost,
			"event", delivery.Event.Action, "attempt", attempt, "reason", outcome.Reason)
		err = sender.deliveries.MarkFailed(ctx, delivery.ID, attempt, outcome.Code, outcome.Reason)
	default:
		result = "retried"
		next := sender.now().Add(sender.backoff(attempt, outcome.RetryAfter))
		sender.logger.InfoContext(ctx, "webhook delivery will be retried", "endpoint_id", endpoint.ID, "host", endpoint.URLHost,
			"event", delivery.Event.Action, "attempt", attempt, "next_at", next, "reason", outcome.Reason)
		err = sender.deliveries.MarkRetry(ctx, delivery.ID, attempt, next, outcome.Code, outcome.Reason)
	}
	if err != nil {
		sender.logger.WarnContext(ctx, "could not record webhook delivery", "delivery_id", delivery.ID, "error", err)
	}
	if sender.counted != nil {
		sender.counted(string(endpoint.Format), result)
	}
}

// backoff is how long to wait after a failed attempt: retryBase doubled for each attempt
// before it, give or take 10%, or what the endpoint asked for; never more than retryCap.
func (sender *Sender) backoff(attempt uint8, asked time.Duration) time.Duration {
	if asked > 0 {
		return min(asked, retryCap)
	}
	wait := retryCap
	if attempt <= 16 {
		wait = min(retryBase<<(attempt-1), retryCap)
	}
	return min(time.Duration(float64(wait)*(1+sender.jitter())), retryCap)
}

// retryAfter reads a Retry-After header, in seconds or as a date.
func retryAfter(header string, now time.Time) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(header); err == nil {
		return max(time.Duration(seconds)*time.Second, 0)
	}
	if at, err := http.ParseTime(header); err == nil {
		return max(at.Sub(now), 0)
	}
	return 0
}

// scrub is err's message without the endpoint's address or tokens, which errors from the HTTP
// client quote in full.
func scrub(err error, secrets notificationsdomain.Secrets) string {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		err = urlErr.Err
	}
	message := err.Error()
	for _, secret := range []string{secrets.URL, secrets.Token, secrets.SigningSecret} {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[redacted]")
		}
	}
	return firstBytes(message, responseErrorBytes)
}

// firstBytes cuts text to limit bytes without splitting a character, and makes it valid UTF-8.
func firstBytes(text string, limit int) string {
	text = strings.ToValidUTF8(text, "�")
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}
