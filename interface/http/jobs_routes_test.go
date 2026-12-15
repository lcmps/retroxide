package http

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lcmps/retroxide/application/jobs"
	"github.com/lcmps/retroxide/domain/identity"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
)

// jobsRouteStore answers as a queue holding one failed scrape and one queued identify.
type jobsRouteStore struct {
	lastState jobsdomain.State
	lastLimit int
}

func (store *jobsRouteStore) ListQueueItems(_ context.Context, state jobsdomain.State, _ jobsdomain.KindFilter, _ time.Time, _ time.Duration, limit int, _ *string) (jobsdomain.Page, error) {
	store.lastState, store.lastLimit = state, limit
	return jobsdomain.Page{Items: []jobsdomain.Item{{ID: "q:1", Kind: jobsdomain.KindIdentify, State: state, Filename: "game.iso"}}}, nil
}
func (store *jobsRouteStore) ListDeadLetterItems(context.Context, jobsdomain.KindFilter, int, *string) (jobsdomain.Page, error) {
	at := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	return jobsdomain.Page{Items: []jobsdomain.Item{{ID: "dl:4", Kind: jobsdomain.KindScrape, State: jobsdomain.StateFailed, Reason: "down", Attempt: 3, FailedAt: &at}}}, nil
}
func (store *jobsRouteStore) ListCompressionItems(context.Context, jobsdomain.State, int, *string) (jobsdomain.Page, error) {
	return jobsdomain.Page{Items: []jobsdomain.Item{}}, nil
}
func (store *jobsRouteStore) DescribeCompression(_ context.Context, id string, state jobsdomain.State) (jobsdomain.Item, error) {
	return jobsdomain.Item{ID: "cmp:" + id, State: state}, nil
}
func (store *jobsRouteStore) CountJobs(context.Context, time.Time, time.Duration) (jobsdomain.Summary, error) {
	summary := jobsdomain.NewSummary()
	summary[jobsdomain.StateFailed][jobsdomain.KindScrape] = 1
	return summary, nil
}
func (store *jobsRouteStore) FindQueueJob(_ context.Context, id string, _ time.Time, _ time.Duration) (*jobsdomain.QueueJob, error) {
	return &jobsdomain.QueueJob{ID: id, Kind: jobsdomain.KindIdentifyROM}, nil
}
func (store *jobsRouteStore) CancelQueuedJob(context.Context, string, time.Time, time.Duration) (bool, error) {
	return true, nil
}
func (store *jobsRouteStore) RetryDeadLetter(_ context.Context, id string) (bool, error) {
	return id == "4", nil
}
func (store *jobsRouteStore) RetryDeadLetters(context.Context, jobsdomain.KindFilter, int) (int, error) {
	return 1, nil
}
func (store *jobsRouteStore) DeleteDeadLetters(context.Context, jobsdomain.KindFilter, []string) (int64, error) {
	return 1, nil
}
func (store *jobsRouteStore) ClearCompressionFailures(context.Context, []string) (int64, error) {
	return 0, nil
}

type idleCompressions struct{}

func (idleCompressions) Compressing() (string, int, bool) { return "", 0, false }
func (idleCompressions) CancelCompression(context.Context, string) (jobsdomain.CancelOutcome, error) {
	return jobsdomain.CancelCancelled, nil
}
func (idleCompressions) RequestCompressionByID(context.Context, string) error { return nil }

func newJobsRouter(t *testing.T) (http.Handler, *jobsRouteStore) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	store := &jobsRouteStore{}
	router := NewRouter(Dependencies{Jobs: jobs.NewAdmin(store, idleCompressions{}, nil), Authenticator: tokenAuthenticator{
		"admin":  {UserID: "usr_admin", Role: identity.RoleAdmin},
		"member": {UserID: "usr_member", Role: identity.RoleUser},
		"client": {UserID: "usr_admin", Role: identity.RoleClient},
	}}, Options{})
	return router, store
}

func TestJobsRoutesPermissions(t *testing.T) {
	router, _ := newJobsRouter(t)
	for _, route := range []struct{ method, target string }{
		{http.MethodGet, "/api/v1/jobs/summary"},
		{http.MethodGet, "/api/v1/jobs?state=failed&kind=scrape"},
		{http.MethodPost, "/api/v1/jobs/dl:4/retry"},
		{http.MethodPost, "/api/v1/jobs/cmp:rf_a/cancel"},
		{http.MethodDelete, "/api/v1/jobs/dl:4"},
		{http.MethodPost, "/api/v1/jobs/failed/retry?kind=scrape"},
		{http.MethodDelete, "/api/v1/jobs/failed?kind=scrape"},
	} {
		for token, want := range map[string]int{"": http.StatusUnauthorized, "member": http.StatusForbidden, "client": http.StatusForbidden} {
			if response := sendAs(router, token, route.method, route.target, ""); response.Code != want {
				t.Errorf("%s %s as %q = %d, want %d", route.method, route.target, token, response.Code, want)
			}
		}
		if response := sendAs(router, "admin", route.method, route.target, ""); response.Code >= 300 {
			t.Errorf("%s %s as admin = %d: %s", route.method, route.target, response.Code, response.Body)
		}
	}
}

func TestJobsRoutes(t *testing.T) {
	router, store := newJobsRouter(t)
	response := sendAs(router, "admin", http.MethodGet, "/api/v1/jobs/summary", "")
	var summary map[string]map[string]int
	if err := json.Unmarshal(response.Body.Bytes(), &summary); err != nil || summary["failed"]["scrape"] != 1 || len(summary) != 3 || len(summary["queued"]) != 4 {
		t.Errorf("summary = %s, %v", response.Body, err)
	}

	response = sendAs(router, "admin", http.MethodGet, "/api/v1/jobs?state=failed&kind=scrape", "")
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || len(page.Items) != 1 {
		t.Fatalf("failed scrapes = %s, %v", response.Body, err)
	}
	if item := page.Items[0]; item["id"] != "dl:4" || item["reason"] != "down" || item["failed_at"] != "2026-12-15T09:00:00Z" || item["attempt"] != float64(3) {
		t.Errorf("item = %v", item)
	}
	if response = sendAs(router, "admin", http.MethodGet, "/api/v1/jobs?state=queued&kind=identify&limit=500", ""); response.Code != http.StatusOK || store.lastLimit != 500 || store.lastState != jobsdomain.StateQueued {
		t.Errorf("queued identify = %d, limit %d, state %s", response.Code, store.lastLimit, store.lastState)
	}

	for target, want := range map[string]int{
		"/api/v1/jobs?kind=scrape":                      http.StatusBadRequest,
		"/api/v1/jobs?state=failed":                     http.StatusBadRequest,
		"/api/v1/jobs?state=done&kind=scrape":           http.StatusBadRequest,
		"/api/v1/jobs?state=failed&kind=scrape&limit=0": http.StatusBadRequest,
	} {
		if response := sendAs(router, "admin", http.MethodGet, target, ""); response.Code != want {
			t.Errorf("GET %s = %d, want %d", target, response.Code, want)
		}
	}
	for _, check := range []struct {
		method, target string
		want           int
	}{
		{http.MethodPost, "/api/v1/jobs/dl:4/retry", http.StatusNoContent},
		{http.MethodPost, "/api/v1/jobs/dl:5/retry", http.StatusNotFound},
		{http.MethodPost, "/api/v1/jobs/bogus/retry", http.StatusBadRequest},
		{http.MethodPost, "/api/v1/jobs/q:1/cancel", http.StatusConflict},
		{http.MethodDelete, "/api/v1/jobs/dl:4", http.StatusNoContent},
		{http.MethodDelete, "/api/v1/jobs/failed", http.StatusBadRequest},
	} {
		if response := sendAs(router, "admin", check.method, check.target, ""); response.Code != check.want {
			t.Errorf("%s %s = %d, want %d: %s", check.method, check.target, response.Code, check.want, response.Body)
		}
	}
	response = sendAs(router, "admin", http.MethodPost, "/api/v1/jobs/cmp:rf_a/cancel", "")
	if response.Code != http.StatusOK || response.Body.String() != `{"outcome":"cancelled"}` {
		t.Errorf("cancel = %d %s", response.Code, response.Body)
	}
	response = sendAs(router, "admin", http.MethodPost, "/api/v1/jobs/failed/retry?kind=scrape", "")
	if response.Code != http.StatusOK || response.Body.String() != `{"count":1}` {
		t.Errorf("retry all = %d %s", response.Code, response.Body)
	}
}
