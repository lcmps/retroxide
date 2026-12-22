package http

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/notifications"
	"github.com/lcmps/retroxide/domain/identity"
	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
)

// stubWebhooks knows one endpoint, whk_1, and one failed delivery, 9.
type stubWebhooks struct {
	lastInput notifications.EndpointInput
	lastLimit int
}

func (stub *stubWebhooks) find(id string) error {
	if id != "whk_1" {
		return fault.NotFound()
	}
	return nil
}

func (stub *stubWebhooks) List(context.Context, identity.Requester) ([]notifications.EndpointDTO, error) {
	return []notifications.EndpointDTO{{ID: "whk_1", Name: "Phone", Format: "ntfy", Host: "ntfy.example.com", Events: []string{"storage.low_space"}, Readable: true}}, nil
}
func (stub *stubWebhooks) Create(_ context.Context, _ identity.Requester, input notifications.EndpointInput) (notifications.EndpointDTO, error) {
	stub.lastInput = input
	if input.Name == nil {
		return notifications.EndpointDTO{}, fault.Validation("name, format and url are required")
	}
	return notifications.EndpointDTO{ID: "whk_2", Name: *input.Name, SigningSecret: "whsec_once"}, nil
}
func (stub *stubWebhooks) Update(_ context.Context, _ identity.Requester, id string, input notifications.EndpointInput) (notifications.EndpointDTO, error) {
	stub.lastInput = input
	return notifications.EndpointDTO{ID: id}, stub.find(id)
}
func (stub *stubWebhooks) RotateSecret(_ context.Context, _ identity.Requester, id string) (notifications.EndpointDTO, error) {
	return notifications.EndpointDTO{ID: id, SigningSecret: "whsec_new"}, stub.find(id)
}
func (stub *stubWebhooks) Delete(_ context.Context, _ identity.Requester, id string) error {
	return stub.find(id)
}
func (stub *stubWebhooks) Test(_ context.Context, _ identity.Requester, id string) (notifications.TestResultDTO, error) {
	return notifications.TestResultDTO{OK: false, Status: 503, Error: "503 Service Unavailable"}, stub.find(id)
}
func (stub *stubWebhooks) Deliveries(_ context.Context, _ identity.Requester, id string, limit int, _ *string) (notifications.DeliveryPageDTO, error) {
	stub.lastLimit = limit
	return notifications.DeliveryPageDTO{Items: []notifications.DeliveryDTO{{ID: 9, Event: "job.failed", Status: "failed"}}}, stub.find(id)
}
func (stub *stubWebhooks) RetryDelivery(_ context.Context, _ identity.Requester, id uint64) error {
	if id != 9 {
		return fault.NotFound()
	}
	return nil
}

func newWebhookRouter(t *testing.T) (http.Handler, *stubWebhooks) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	stub := &stubWebhooks{}
	router := NewRouter(Dependencies{Webhooks: stub, Authenticator: tokenAuthenticator{
		"admin":  {UserID: "usr_admin", Role: identity.RoleAdmin},
		"member": {UserID: "usr_member", Role: identity.RoleUser},
		"client": {UserID: "usr_admin", Role: identity.RoleClient},
	}}, Options{})
	return router, stub
}

func TestWebhookRoutesPermissions(t *testing.T) {
	router, _ := newWebhookRouter(t)
	for _, route := range []struct{ method, target, body string }{
		{http.MethodGet, "/api/v1/webhooks", ""},
		{http.MethodPost, "/api/v1/webhooks", `{"name":"x","format":"ntfy","url":"https://n.example/t"}`},
		{http.MethodPatch, "/api/v1/webhooks/whk_1", `{"enabled":false}`},
		{http.MethodDelete, "/api/v1/webhooks/whk_1", ""},
		{http.MethodPost, "/api/v1/webhooks/whk_1/rotate-secret", ""},
		{http.MethodPost, "/api/v1/webhooks/whk_1/test", ""},
		{http.MethodGet, "/api/v1/webhooks/whk_1/deliveries", ""},
		{http.MethodPost, "/api/v1/webhooks/deliveries/9/retry", ""},
	} {
		for token, want := range map[string]int{"": http.StatusUnauthorized, "member": http.StatusForbidden, "client": http.StatusForbidden} {
			if response := sendAs(router, token, route.method, route.target, route.body); response.Code != want {
				t.Errorf("%s %s as %q = %d, want %d", route.method, route.target, token, response.Code, want)
			}
		}
		if response := sendAs(router, "admin", route.method, route.target, route.body); response.Code >= 300 {
			t.Errorf("%s %s as admin = %d: %s", route.method, route.target, response.Code, response.Body)
		}
	}
}

func TestWebhookRoutes(t *testing.T) {
	router, stub := newWebhookRouter(t)
	response := sendAs(router, "admin", http.MethodPost, "/api/v1/webhooks", `{"name":"Hook","format":"generic","url":"https://h.example/in","events":["job.failed"]}`)
	var created map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil || response.Code != http.StatusCreated || created["signing_secret"] != "whsec_once" {
		t.Fatalf("create = %d %s", response.Code, response.Body)
	}
	if stub.lastInput.Events == nil || (*stub.lastInput.Events)[0] != "job.failed" || stub.lastInput.Token != nil {
		t.Errorf("create input = %+v", stub.lastInput)
	}
	// An empty token is passed on as empty, to remove it; a missing one as missing, to keep it.
	sendAs(router, "admin", http.MethodPatch, "/api/v1/webhooks/whk_1", `{"token":""}`)
	if stub.lastInput.Token == nil || *stub.lastInput.Token != "" || stub.lastInput.URL != nil {
		t.Errorf("patch input = %+v", stub.lastInput)
	}
	response = sendAs(router, "admin", http.MethodGet, "/api/v1/webhooks", "")
	var list struct {
		Items  []map[string]any `json:"items"`
		Events []struct {
			Action    string `json:"action"`
			ByDefault bool   `json:"by_default"`
		} `json:"events"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil || len(list.Items) != 1 || list.Items[0]["host"] != "ntfy.example.com" {
		t.Errorf("list = %s", response.Body)
	}
	// The form offers the events the server accepts, so a new one shows up without frontend work.
	if len(list.Events) != len(notificationsdomain.Events()) || list.Events[0].Action != notificationsdomain.Events()[0].Action || !list.Events[0].ByDefault {
		t.Errorf("list events = %+v", list.Events)
	}
	response = sendAs(router, "admin", http.MethodPost, "/api/v1/webhooks/whk_1/test", "")
	var result map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result["ok"] != false || result["status"] != float64(503) {
		t.Errorf("test = %s", response.Body)
	}
	if response = sendAs(router, "admin", http.MethodGet, "/api/v1/webhooks/whk_1/deliveries?limit=5", ""); response.Code != http.StatusOK || stub.lastLimit != 5 {
		t.Errorf("deliveries = %d, limit %d", response.Code, stub.lastLimit)
	}
	for _, check := range []struct {
		method, target, body string
		want                 int
	}{
		{http.MethodPost, "/api/v1/webhooks", `{"format":"ntfy"}`, http.StatusBadRequest},
		{http.MethodPost, "/api/v1/webhooks", `not json`, http.StatusBadRequest},
		{http.MethodGet, "/api/v1/webhooks/whk_1/deliveries?limit=0", "", http.StatusBadRequest},
		{http.MethodDelete, "/api/v1/webhooks/whk_1", "", http.StatusNoContent},
		{http.MethodDelete, "/api/v1/webhooks/whk_9", "", http.StatusNotFound},
		{http.MethodPost, "/api/v1/webhooks/deliveries/9/retry", "", http.StatusNoContent},
		{http.MethodPost, "/api/v1/webhooks/deliveries/abc/retry", "", http.StatusNotFound},
		{http.MethodPost, "/api/v1/webhooks/deliveries/8/retry", "", http.StatusNotFound},
	} {
		if response := sendAs(router, "admin", check.method, check.target, check.body); response.Code != check.want {
			t.Errorf("%s %s = %d, want %d: %s", check.method, check.target, response.Code, check.want, response.Body)
		}
	}
}
