package http

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/live"
	"github.com/lcmps/retroxide/domain/identity"
)

// revocableAuthenticator accepts "admin" and "member" until revoked.
type revocableAuthenticator struct{ revoked atomic.Bool }

func (authenticator *revocableAuthenticator) Authenticate(_ context.Context, token string) (identity.Requester, error) {
	if authenticator.revoked.Load() {
		return identity.Requester{}, fault.Unauthorized()
	}
	switch token {
	case "admin":
		return identity.Requester{UserID: "usr_admin", Role: identity.RoleAdmin}, nil
	case "member":
		return identity.Requester{UserID: "usr_member", Role: identity.RoleUser}, nil
	}
	return identity.Requester{}, fault.Unauthorized()
}

func newLiveServer(t *testing.T) (*httptest.Server, *live.Hub, *revocableAuthenticator) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	hub := live.NewHub()
	authenticator := &revocableAuthenticator{}
	server := httptest.NewServer(NewRouter(Dependencies{Live: hub, Authenticator: authenticator}, Options{}))
	t.Cleanup(func() {
		hub.Close()
		server.Close()
	})
	return server, hub, authenticator
}

func openStream(t *testing.T, server *httptest.Server, token, topics string) (*http.Response, *bufio.Reader) {
	t.Helper()
	request, _ := http.NewRequest(http.MethodGet, server.URL+"/api/v1/events?topics="+topics, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept-Encoding", "gzip")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	return response, bufio.NewReader(response.Body)
}

// nextEvent reads up to the blank line ending the next event, skipping comments.
func nextEvent(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	var lines []string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("stream ended: %v (read %q)", err, lines)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case line == "" && len(lines) > 0:
			return strings.Join(lines, "\n")
		case line == "" || strings.HasPrefix(line, ":"):
		default:
			lines = append(lines, line)
		}
	}
}

func TestEventsStreamTellsTheWatchedTopics(t *testing.T) {
	server, hub, _ := newLiveServer(t)
	response, reader := openStream(t, server, "admin", "jobs,file:rf_1")
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" || response.Header.Get("Content-Encoding") != "" {
		t.Fatalf("response = %d %v", response.StatusCode, response.Header)
	}
	if event := nextEvent(t, reader); event != "event: ready\ndata: {}" {
		t.Fatalf("first event = %q", event)
	}
	hub.Publish(live.TopicStorage)
	hub.Publish(live.TopicJobs, live.File("rf_1"))
	if event := nextEvent(t, reader); event != `event: change`+"\n"+`data: {"topics":["file:rf_1","jobs"]}` {
		t.Fatalf("change = %q", event)
	}
}

func TestEventsStreamChecksTopicsAndAccess(t *testing.T) {
	server, _, _ := newLiveServer(t)
	for _, test := range []struct {
		token, topics string
		want          int
	}{
		{"member", "jobs", http.StatusForbidden},
		{"member", "storage", http.StatusForbidden},
		{"member", "file:rf_1,upload:upl_1", http.StatusOK},
		{"admin", "game:1", http.StatusBadRequest},
		{"member", "roms,rom:rom_1", http.StatusOK},
		{"admin", "", http.StatusBadRequest},
		{"nobody", "jobs", http.StatusUnauthorized},
	} {
		response, _ := openStream(t, server, test.token, test.topics)
		_ = response.Body.Close()
		if response.StatusCode != test.want {
			t.Errorf("%s watching %q = %d, want %d", test.token, test.topics, response.StatusCode, test.want)
		}
	}
}

func TestEventsStreamEndsWhenTheSessionDoes(t *testing.T) {
	previous := liveHeartbeat
	liveHeartbeat = 20 * time.Millisecond
	t.Cleanup(func() { liveHeartbeat = previous })
	server, _, authenticator := newLiveServer(t)
	_, reader := openStream(t, server, "admin", "jobs")
	nextEvent(t, reader)
	authenticator.revoked.Store(true)
	done := make(chan error, 1)
	go func() {
		_, err := reader.ReadString('\x00')
		done <- err
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the stream outlived its session")
	}
}

func TestEventsStreamEndsWhenTheHubCloses(t *testing.T) {
	server, hub, _ := newLiveServer(t)
	_, reader := openStream(t, server, "admin", "jobs")
	nextEvent(t, reader)
	hub.Close()
	done := make(chan error, 1)
	go func() {
		_, err := reader.ReadString('\x00')
		done <- err
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the stream outlived the hub")
	}
}
