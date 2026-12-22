package http

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/lcmps/retroxide/application/fault"
	appstorage "github.com/lcmps/retroxide/application/storage"
	"github.com/lcmps/retroxide/domain/identity"
)

// stubStorage knows the main volume and one more, vol_1.
type stubStorage struct {
	lastInput appstorage.VolumeInput
	lastDays  int
}

func (stub *stubStorage) snapshot() appstorage.SnapshotDTO {
	return appstorage.SnapshotDTO{Volumes: []appstorage.VolumeUsage{{ID: "main", Name: "Main", Main: true, Online: true}, {ID: "vol_1", Name: "NAS"}}}
}

func (stub *stubStorage) find(id string) error {
	if id != "main" && id != "vol_1" {
		return fault.NotFound()
	}
	return nil
}

func (stub *stubStorage) Snapshot(context.Context, identity.Requester) (appstorage.SnapshotDTO, error) {
	return stub.snapshot(), nil
}
func (stub *stubStorage) History(_ context.Context, _ identity.Requester, days int) ([]appstorage.HistoryPoint, error) {
	stub.lastDays = days
	return nil, nil
}
func (stub *stubStorage) AddVolume(_ context.Context, _ identity.Requester, input appstorage.VolumeInput) (appstorage.SnapshotDTO, error) {
	stub.lastInput = input
	if input.Path == nil {
		return appstorage.SnapshotDTO{}, fault.Validation("name and path are required")
	}
	return stub.snapshot(), nil
}
func (stub *stubStorage) UpdateVolume(_ context.Context, _ identity.Requester, id string, input appstorage.VolumeInput) (appstorage.SnapshotDTO, error) {
	stub.lastInput = input
	return stub.snapshot(), stub.find(id)
}
func (stub *stubStorage) DrainVolume(_ context.Context, _ identity.Requester, id string) (appstorage.SnapshotDTO, error) {
	return stub.snapshot(), stub.find(id)
}
func (stub *stubStorage) UndrainVolume(_ context.Context, _ identity.Requester, id string) (appstorage.SnapshotDTO, error) {
	return stub.snapshot(), stub.find(id)
}
func (stub *stubStorage) Duplicates(context.Context, identity.Requester) (appstorage.DuplicatesDTO, error) {
	return appstorage.DuplicatesDTO{Items: []appstorage.DuplicateDiscDTO{}}, nil
}

func (stub *stubStorage) MergeDuplicates(context.Context, identity.Requester) (appstorage.MergedDTO, error) {
	return appstorage.MergedDTO{}, nil
}

func (stub *stubStorage) RemoveVolume(_ context.Context, _ identity.Requester, id string) (appstorage.SnapshotDTO, error) {
	if id == "main" {
		return appstorage.SnapshotDTO{}, fault.ConflictBecause("the main storage cannot be removed")
	}
	return stub.snapshot(), stub.find(id)
}

func newStorageRouter(t *testing.T) (http.Handler, *stubStorage) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	stub := &stubStorage{}
	router := NewRouter(Dependencies{Storage: stub, Authenticator: tokenAuthenticator{
		"admin":  {UserID: "usr_admin", Role: identity.RoleAdmin},
		"member": {UserID: "usr_member", Role: identity.RoleUser},
		"client": {UserID: "usr_admin", Role: identity.RoleClient},
	}}, Options{})
	return router, stub
}

func TestStorageRoutesPermissions(t *testing.T) {
	router, _ := newStorageRouter(t)
	for _, route := range []struct{ method, target, body string }{
		{http.MethodGet, "/api/v1/storage", ""},
		{http.MethodGet, "/api/v1/storage/history", ""},
		{http.MethodPost, "/api/v1/storage/volumes", `{"name":"NAS","path":"/mnt/nas"}`},
		{http.MethodPatch, "/api/v1/storage/volumes/vol_1", `{"name":"Big"}`},
		{http.MethodDelete, "/api/v1/storage/volumes/vol_1", ""},
		{http.MethodPost, "/api/v1/storage/volumes/vol_1/drain", ""},
		{http.MethodPost, "/api/v1/storage/volumes/vol_1/undrain", ""},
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

func TestStorageRoutes(t *testing.T) {
	router, stub := newStorageRouter(t)
	response := sendAs(router, "admin", http.MethodPost, "/api/v1/storage/volumes", `{"name":"NAS","path":"/mnt/nas","reserve_bytes":1024}`)
	var snapshot map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil || response.Code != http.StatusCreated || len(snapshot["volumes"].([]any)) != 2 {
		t.Fatalf("add = %d %s", response.Code, response.Body)
	}
	if stub.lastInput.Reserve == nil || *stub.lastInput.Reserve != 1024 || *stub.lastInput.Path != "/mnt/nas" {
		t.Errorf("add input = %+v", stub.lastInput)
	}
	sendAs(router, "admin", http.MethodPatch, "/api/v1/storage/volumes/vol_1", `{"position":0}`)
	if stub.lastInput.Position == nil || *stub.lastInput.Position != 0 || stub.lastInput.Name != nil {
		t.Errorf("patch input = %+v", stub.lastInput)
	}
	response = sendAs(router, "admin", http.MethodGet, "/api/v1/storage/history?days=30", "")
	if response.Code != http.StatusOK || stub.lastDays != 30 || response.Body.String() != `{"items":[]}` {
		t.Errorf("history = %d %s (days %d)", response.Code, response.Body, stub.lastDays)
	}
	if sendAs(router, "admin", http.MethodGet, "/api/v1/storage/history", ""); stub.lastDays != appstorage.HistoryDays {
		t.Errorf("default days = %d", stub.lastDays)
	}
	for _, check := range []struct {
		method, target, body string
		want                 int
	}{
		{http.MethodPost, "/api/v1/storage/volumes", `{"name":"x"}`, http.StatusBadRequest},
		{http.MethodPost, "/api/v1/storage/volumes", `not json`, http.StatusBadRequest},
		{http.MethodGet, "/api/v1/storage/history?days=0", "", http.StatusBadRequest},
		{http.MethodGet, "/api/v1/storage/history?days=91", "", http.StatusBadRequest},
		{http.MethodDelete, "/api/v1/storage/volumes/main", "", http.StatusConflict},
		{http.MethodPost, "/api/v1/storage/volumes/vol_9/drain", "", http.StatusNotFound},
	} {
		if response := sendAs(router, "admin", check.method, check.target, check.body); response.Code != check.want {
			t.Errorf("%s %s = %d, want %d: %s", check.method, check.target, response.Code, check.want, response.Body)
		}
	}
}
