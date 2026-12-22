package http

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lcmps/retroxide/application/audit"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
)

// auditRouteStore holds events newest first and remembers the last filter it was asked for.
type auditRouteStore struct {
	events []auditdomain.Event
	filter auditdomain.Filter
	limit  int
	cursor *string
}

func (store *auditRouteStore) AppendAuditEvent(context.Context, auditdomain.Event) error { return nil }

func (store *auditRouteStore) ListAuditEvents(_ context.Context, filter auditdomain.Filter, limit int, cursor *string) (auditdomain.Page, error) {
	store.filter, store.limit, store.cursor = filter, limit, cursor
	page := auditdomain.Page{Items: store.events}
	if len(store.events) > limit {
		page.Items = store.events[:limit]
		next := "next-page"
		page.NextCursor = &next
	}
	return page, nil
}

func (store *auditRouteStore) DeleteAuditEventsBefore(context.Context, time.Time, int) (int64, error) {
	return 0, nil
}

func newAuditRouter(t *testing.T, events ...auditdomain.Event) (http.Handler, *auditRouteStore) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	store := &auditRouteStore{events: events}
	router := NewRouter(Dependencies{Audit: audit.NewService(store), Authenticator: tokenAuthenticator{
		"admin":  {UserID: "usr_admin", Role: identity.RoleAdmin},
		"member": {UserID: "usr_member", Role: identity.RoleUser},
		"client": {UserID: "usr_admin", Role: identity.RoleClient},
	}}, Options{})
	return router, store
}

func TestAuditRoutesPermissions(t *testing.T) {
	router, _ := newAuditRouter(t)
	for _, target := range []string{"/api/v1/audit", "/api/v1/audit/export.csv"} {
		for token, want := range map[string]int{"": http.StatusUnauthorized, "member": http.StatusForbidden, "client": http.StatusForbidden, "admin": http.StatusOK} {
			if response := sendAs(router, token, http.MethodGet, target, ""); response.Code != want {
				t.Errorf("GET %s as %q = %d, want %d", target, token, response.Code, want)
			}
		}
	}
}

func TestAuditListReadsFiltersAndPages(t *testing.T) {
	at := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	router, store := newAuditRouter(t,
		auditdomain.Event{ID: 2, At: at, ActorKind: auditdomain.ActorUser, Action: auditdomain.ActionROMDeleted},
		auditdomain.Event{ID: 1, At: at, ActorKind: auditdomain.ActorUser, Action: auditdomain.ActionROMUpdated},
	)
	response := sendAs(router, "admin", http.MethodGet, "/api/v1/audit?actor=usr_x&action=rom.&target_type=rom&target_id=r1&from=2026-12-01&to=2026-12-15&limit=1&cursor=abc", "")
	var page audit.PageDTO
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil {
		t.Fatalf("list = %d %s", response.Code, response.Body.String())
	}
	if len(page.Items) != 1 || page.Items[0].ID != 2 || page.NextCursor == nil || *page.NextCursor != "next-page" {
		t.Fatalf("page = %+v", page)
	}
	filter := store.filter
	if filter.ActorID != "usr_x" || filter.Action != "rom." || filter.TargetType != "rom" || filter.TargetID != "r1" || store.limit != 1 || store.cursor == nil || *store.cursor != "abc" {
		t.Fatalf("filter = %+v, limit %d, cursor %v", filter, store.limit, store.cursor)
	}
	// A plain "to" day includes the whole day.
	if !filter.From.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || !filter.To.Equal(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("range = %v to %v", filter.From, filter.To)
	}

	sendAs(router, "admin", http.MethodGet, "/api/v1/audit?from=2026-12-01T10:30:00-03:00", "")
	if !store.filter.From.Equal(time.Date(2026, 12, 1, 13, 30, 0, 0, time.UTC)) {
		t.Fatalf("RFC 3339 from = %v", store.filter.From)
	}
	// Plain days are the reader's days when a time zone is named; "to" still covers the whole
	// day, across a daylight saving change too.
	sendAs(router, "admin", http.MethodGet, "/api/v1/audit?from=2026-12-01&to=2026-12-21&tz=America/Sao_Paulo", "")
	if !store.filter.From.Equal(time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)) || !store.filter.To.Equal(time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)) {
		t.Fatalf("São Paulo range = %v to %v", store.filter.From, store.filter.To)
	}
	sendAs(router, "admin", http.MethodGet, "/api/v1/audit?to=2026-03-07&tz=America/New_York", "")
	if !store.filter.To.Equal(time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC)) {
		t.Fatalf("New York to = %v", store.filter.To)
	}
	sendAs(router, "admin", http.MethodGet, "/api/v1/audit?to=2026-03-08&tz=America/New_York", "")
	if !store.filter.To.Equal(time.Date(2026, 3, 9, 4, 0, 0, 0, time.UTC)) {
		t.Fatalf("New York to after the change = %v", store.filter.To)
	}
	for _, query := range []string{"from=yesterday", "to=2026-13-01", "limit=0", "limit=many", "from=2026-12-01&tz=Mars/Olympus", "tz=Local"} {
		if response := sendAs(router, "admin", http.MethodGet, "/api/v1/audit?"+query, ""); response.Code != http.StatusBadRequest {
			t.Errorf("?%s = %d, want 400", query, response.Code)
		}
	}
}

func TestAuditExportWritesSafeCSV(t *testing.T) {
	at := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	router, _ := newAuditRouter(t, auditdomain.Event{
		ID: 1, At: at, ActorKind: auditdomain.ActorUser, ActorID: "usr_a", ActorName: "=HYPERLINK(\"http://evil\")",
		Action: auditdomain.ActionROMUpdated, TargetType: "rom", TargetID: "r1", TargetName: "Title, with \"quotes\"",
		IP: "10.0.0.1", Details: map[string]any{"fields": []string{"title"}},
	})
	response := sendAs(router, "admin", http.MethodGet, "/api/v1/audit/export.csv", "")
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" ||
		!strings.HasPrefix(response.Header().Get("Content-Type"), "text/csv") ||
		!strings.Contains(response.Header().Get("Content-Disposition"), `filename="retroxide-audit-`) {
		t.Fatalf("export = %d, headers %v", response.Code, response.Header())
	}
	rows, err := csv.NewReader(strings.NewReader(response.Body.String())).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || strings.Join(rows[0], ",") != strings.Join(auditCSVColumns, ",") {
		t.Fatalf("rows = %q", rows)
	}
	row := rows[1]
	if row[0] != "2026-12-15T08:00:00Z" || row[3] != `'=HYPERLINK("http://evil")` || row[7] != `Title, with "quotes"` || row[10] != `{"fields":["title"]}` {
		t.Fatalf("row = %q", row)
	}
}

func TestAuditExportIsNamedByTheReadersDay(t *testing.T) {
	router, _ := newAuditRouter(t, auditdomain.Event{ID: 1, At: time.Now(), ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionROMUpdated})
	// Fourteen hours ahead of UTC, the reader's day is often not the server's.
	zone, err := time.LoadLocation("Pacific/Kiritimati")
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().In(zone).Format(time.DateOnly)
	response := sendAs(router, "admin", http.MethodGet, "/api/v1/audit/export.csv?tz=Pacific/Kiritimati", "")
	after := time.Now().In(zone).Format(time.DateOnly)
	disposition := response.Header().Get("Content-Disposition")
	if !strings.Contains(disposition, "retroxide-audit-"+before+".csv") && !strings.Contains(disposition, "retroxide-audit-"+after+".csv") {
		t.Fatalf("Content-Disposition = %q, want the day %s", disposition, after)
	}
	if response := sendAs(router, "admin", http.MethodGet, "/api/v1/audit/export.csv?tz=Mars/Olympus", ""); response.Code != http.StatusBadRequest {
		t.Fatalf("unknown zone = %d, want 400", response.Code)
	}
}

func TestAuditExportOfNothingStillHasAHeader(t *testing.T) {
	router, _ := newAuditRouter(t)
	response := sendAs(router, "admin", http.MethodGet, "/api/v1/audit/export.csv", "")
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != strings.Join(auditCSVColumns, ",") {
		t.Fatalf("empty export = %d %q", response.Code, response.Body.String())
	}
}

func TestNeutralizeFormula(t *testing.T) {
	for input, want := range map[string]string{"=1+1": "'=1+1", "+1": "'+1", "-1": "'-1", "@SUM": "'@SUM", "plain": "plain", "": ""} {
		if got := neutralizeFormula(input); got != want {
			t.Errorf("neutralizeFormula(%q) = %q, want %q", input, got, want)
		}
	}
}
