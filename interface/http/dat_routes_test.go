package http

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/domain/identity"
)

type stubDATs struct {
	uploaded  string
	platform  string
	refreshed bool
	deleted   int64
}

func (stub *stubDATs) List(context.Context, identity.Requester) (appdat.Listing, error) {
	return appdat.Listing{Items: []appdat.FileDTO{{ID: 1, Platform: "nes"}}, Missing: []appdat.MissingPlatform{}}, nil
}
func (stub *stubDATs) Upload(_ context.Context, _ identity.Requester, content io.Reader, platform string) (appdat.FileDTO, error) {
	body, err := io.ReadAll(content)
	if err != nil {
		return appdat.FileDTO{}, err
	}
	stub.uploaded, stub.platform = string(body), platform
	if platform == "" {
		return appdat.FileDTO{}, fault.PlatformRequired("choose the platform this DAT is for")
	}
	return appdat.FileDTO{ID: 2, Platform: platform, State: "pending"}, nil
}
func (stub *stubDATs) Delete(_ context.Context, _ identity.Requester, id int64) error {
	if id == 9 {
		return fault.ConflictBecause("libretro")
	}
	stub.deleted = id
	return nil
}
func (stub *stubDATs) Refresh(context.Context, identity.Requester) error {
	stub.refreshed = true
	return nil
}

type stubCollection struct{ query appdat.CompletenessQuery }

func (stub *stubCollection) Completeness(_ context.Context, _ identity.Requester, query appdat.CompletenessQuery) ([]appdat.PlatformCompleteness, error) {
	stub.query = query
	return []appdat.PlatformCompleteness{{Platform: "nes", Owned: 1, Total: 2}}, nil
}
func (stub *stubCollection) Missing(_ context.Context, _ identity.Requester, query appdat.CompletenessQuery) (appdat.MissingPage, error) {
	stub.query = query
	return appdat.MissingPage{Platform: query.Platform, Items: []appdat.MissingTitle{}}, nil
}

func newDATRouter(t *testing.T) (http.Handler, *stubDATs) {
	router, stub, _ := newDATRouterWithCollection(t)
	return router, stub
}

func newDATRouterWithCollection(t *testing.T) (http.Handler, *stubDATs, *stubCollection) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	stub := &stubDATs{}
	collection := &stubCollection{}
	router := NewRouter(Dependencies{DATs: stub, DATCollection: collection, Authenticator: tokenAuthenticator{
		"admin":  {UserID: "usr_admin", Role: identity.RoleAdmin},
		"member": {UserID: "usr_member", Role: identity.RoleUser},
		"client": {UserID: "usr_admin", Role: identity.RoleClient},
	}}, Options{})
	return router, stub, collection
}

func datUpload(router http.Handler, token, platform, content string) *httptest.ResponseRecorder {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if platform != "" {
		_ = form.WriteField("platform", platform)
	}
	part, _ := form.CreateFormFile("file", "nes.dat")
	_, _ = part.Write([]byte(content))
	_ = form.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/dat", &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestDATRoutesPermissions(t *testing.T) {
	router, _ := newDATRouter(t)
	for _, route := range []struct{ method, target string }{
		{http.MethodGet, "/api/v1/dat"},
		{http.MethodPost, "/api/v1/dat/refresh"},
		{http.MethodDelete, "/api/v1/dat/2"},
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
	for token, want := range map[string]int{"": http.StatusUnauthorized, "member": http.StatusForbidden, "client": http.StatusForbidden, "admin": http.StatusAccepted} {
		if response := datUpload(router, token, "nes", "game ( )"); response.Code != want {
			t.Errorf("upload as %q = %d, want %d", token, response.Code, want)
		}
	}
}

func TestDATRoutes(t *testing.T) {
	router, stub := newDATRouter(t)
	response := datUpload(router, "admin", "nes", "clrmamepro ( )")
	if response.Code != http.StatusAccepted || stub.uploaded != "clrmamepro ( )" || stub.platform != "nes" || !strings.Contains(response.Body.String(), `"state":"pending"`) {
		t.Fatalf("upload = %d %s (%q, %q)", response.Code, response.Body, stub.uploaded, stub.platform)
	}
	if response := datUpload(router, "admin", "", "x"); response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "platform_required") {
		t.Fatalf("upload without a platform = %d %s", response.Code, response.Body)
	}
	if response := sendAs(router, "admin", http.MethodDelete, "/api/v1/dat/4", ""); response.Code != http.StatusNoContent || stub.deleted != 4 {
		t.Fatalf("delete = %d", response.Code)
	}
	if response := sendAs(router, "admin", http.MethodDelete, "/api/v1/dat/9", ""); response.Code != http.StatusConflict {
		t.Fatalf("delete libretro = %d", response.Code)
	}
	if response := sendAs(router, "admin", http.MethodDelete, "/api/v1/dat/nope", ""); response.Code != http.StatusNotFound {
		t.Fatalf("delete nope = %d", response.Code)
	}
	if response := sendAs(router, "admin", http.MethodPost, "/api/v1/dat/refresh", ""); response.Code != http.StatusAccepted || !stub.refreshed {
		t.Fatalf("refresh = %d", response.Code)
	}
}

func TestDATCollectionRoutes(t *testing.T) {
	router, _, collection := newDATRouterWithCollection(t)
	for _, target := range []string{"/api/v1/dat/completeness", "/api/v1/dat/missing?platform=nes"} {
		for token, want := range map[string]int{"": http.StatusUnauthorized, "client": http.StatusForbidden, "member": http.StatusOK, "admin": http.StatusOK} {
			if response := sendAs(router, token, http.MethodGet, target, ""); response.Code != want {
				t.Errorf("%s as %q = %d, want %d", target, token, response.Code, want)
			}
		}
	}
	response := sendAs(router, "member", http.MethodGet, "/api/v1/dat/missing?platform=nes&region=Japan&include=prototype,beta&q=zel&limit=20&cursor=Z", "")
	if response.Code != http.StatusOK || collection.query.Platform != "nes" || collection.query.Region != "Japan" || len(collection.query.Include) != 2 ||
		collection.query.Search != "zel" || collection.query.Limit != 20 || collection.query.Cursor != "Z" {
		t.Fatalf("missing = %d, query %+v", response.Code, collection.query)
	}
	if response := sendAs(router, "member", http.MethodGet, "/api/v1/dat/completeness", ""); !strings.Contains(response.Body.String(), `"items":[{"platform":"nes"`) {
		t.Fatalf("completeness = %s", response.Body)
	}
	if response := sendAs(router, "member", http.MethodGet, "/api/v1/dat/missing?limit=x", ""); response.Code != http.StatusBadRequest {
		t.Fatalf("bad limit = %d", response.Code)
	}
}
