package http

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/rom"
	"github.com/lcmps/retroxide/domain/identity"
	"github.com/lcmps/retroxide/infrastructure/auth"
)

// fakeBulk records what it was asked, and downloads a zip naming the requester and selection.
type fakeBulk struct {
	calls []string
}

func (bulk *fakeBulk) call(name string, requester identity.Requester, selection rom.Selection) {
	described := name + " by " + requester.UserID + ": " + strings.Join(selection.ROMIDs, ",")
	if selection.Filter != nil && selection.Filter.Search != nil {
		described += " search " + *selection.Filter.Search
	}
	if len(selection.Exclude) > 0 {
		described += " except " + strings.Join(selection.Exclude, ",")
	}
	bulk.calls = append(bulk.calls, described)
}

func (bulk *fakeBulk) result(name string, requester identity.Requester, selection rom.Selection) (rom.BulkResultDTO, error) {
	bulk.call(name, requester, selection)
	return rom.BulkResultDTO{Done: 1, Skipped: []rom.SkippedDTO{{ID: "gone", Code: rom.SkipNotFound}}}, nil
}

func (bulk *fakeBulk) Preview(_ context.Context, requester identity.Requester, selection rom.Selection) (rom.BulkPreviewDTO, error) {
	bulk.call("preview", requester, selection)
	return rom.BulkPreviewDTO{ROMs: 2, Discs: 3, Bytes: 1024}, nil
}
func (bulk *fakeBulk) Delete(_ context.Context, requester identity.Requester, selection rom.Selection) (rom.BulkResultDTO, error) {
	return bulk.result("delete", requester, selection)
}
func (bulk *fakeBulk) Compress(_ context.Context, requester identity.Requester, selection rom.Selection) (rom.BulkResultDTO, error) {
	return bulk.result("compress", requester, selection)
}
func (bulk *fakeBulk) Rescrape(_ context.Context, requester identity.Requester, selection rom.Selection) (rom.BulkResultDTO, error) {
	return bulk.result("rescrape", requester, selection)
}
func (bulk *fakeBulk) ApplyDATNames(_ context.Context, requester identity.Requester, selection rom.Selection) (rom.BulkResultDTO, error) {
	return bulk.result("dat names", requester, selection)
}
func (bulk *fakeBulk) AddToLibrary(_ context.Context, requester identity.Requester, libraryID string, selection rom.Selection) (rom.BulkResultDTO, error) {
	return bulk.result("add to "+libraryID, requester, selection)
}
func (bulk *fakeBulk) RemoveFromLibrary(_ context.Context, requester identity.Requester, libraryID string, selection rom.Selection) (rom.BulkResultDTO, error) {
	return bulk.result("remove from "+libraryID, requester, selection)
}
func (bulk *fakeBulk) Download(_ context.Context, requester identity.Requester, selection rom.Selection) (rom.DownloadOutput, error) {
	bulk.call("download", requester, selection)
	if slices.Contains(selection.ROMIDs, "too-many") {
		return rom.DownloadOutput{}, fault.TooMany("select at most 5000 ROMs at a time")
	}
	return rom.DownloadOutput{
		Filename: "retroxide-2026-12-15.zip", MIMEType: "application/zip",
		Archive: func(out io.Writer) error {
			_, err := io.WriteString(out, "zip for "+requester.UserID)
			return err
		},
		Served: func(context.Context, int64) { bulk.calls = append(bulk.calls, "served") },
	}, nil
}

func newBulkRouter(t *testing.T) (http.Handler, *fakeBulk, *auth.BulkDownloadSigner) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	bulk, signer := &fakeBulk{}, auth.NewBulkDownloadSigner("secret", time.Minute)
	router := NewRouter(Dependencies{Bulk: bulk, BulkDownloads: signer, Authenticator: tokenAuthenticator{
		"member": {UserID: "usr_member", Role: identity.RoleUser},
		"client": {UserID: "usr_admin", Role: identity.RoleClient},
	}}, Options{})
	return router, bulk, signer
}

func submitDownload(router http.Handler, form url.Values) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, bulkDownloadPath, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestBulkRoutesRefuseClientTokens(t *testing.T) {
	router, bulk, _ := newBulkRouter(t)
	body := `{"action":"delete","selection":{"rom_ids":["a"]}}`
	for _, target := range []string{"/api/v1/rom/bulk", "/api/v1/rom/bulk/preview", "/api/v1/rom/bulk/download-token"} {
		for token, want := range map[string]int{"": http.StatusUnauthorized, "client": http.StatusForbidden} {
			if response := sendAs(router, token, http.MethodPost, target, body); response.Code != want {
				t.Errorf("POST %s as %q = %d, want %d", target, token, response.Code, want)
			}
		}
	}
	if response := submitDownload(router, url.Values{"selection": {`{"rom_ids":["a"]}`}}); response.Code != http.StatusUnauthorized {
		t.Errorf("download without a token = %d, want 401", response.Code)
	}
	if len(bulk.calls) != 0 {
		t.Errorf("refused requests reached the service: %v", bulk.calls)
	}
}

func TestBulkActions(t *testing.T) {
	router, bulk, _ := newBulkRouter(t)
	response := sendAs(router, "member", http.MethodPost, "/api/v1/rom/bulk", `{"action":"delete","selection":{"rom_ids":["a","b"]}}`)
	var result struct {
		Done    int `json:"done"`
		Skipped []struct {
			ID   string `json:"id"`
			Code string `json:"code"`
		} `json:"skipped"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || response.Code != http.StatusOK || result.Done != 1 || len(result.Skipped) != 1 || result.Skipped[0].Code != "not_found" {
		t.Errorf("delete = %d %s", response.Code, response.Body)
	}
	for _, body := range []string{
		`{"action":"compress","selection":{"filter":{"search":"mario"},"exclude":["c"]}}`,
		`{"action":"rescrape","selection":{"rom_ids":["a"]}}`,
		`{"action":"dat_name","selection":{"rom_ids":["a"]}}`,
		`{"action":"library_add","library_id":"lib","selection":{"rom_ids":["a"]}}`,
		`{"action":"library_remove","library_id":"lib","selection":{"rom_ids":["a"]}}`,
	} {
		if response := sendAs(router, "member", http.MethodPost, "/api/v1/rom/bulk", body); response.Code != http.StatusOK {
			t.Errorf("%s = %d %s", body, response.Code, response.Body)
		}
	}
	if response := sendAs(router, "member", http.MethodPost, "/api/v1/rom/bulk", `{"action":"explode","selection":{"rom_ids":["a"]}}`); response.Code != http.StatusBadRequest {
		t.Errorf("unknown action = %d", response.Code)
	}
	response = sendAs(router, "member", http.MethodPost, "/api/v1/rom/bulk/preview", `{"selection":{"rom_ids":["a"]}}`)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"bytes":1024`) {
		t.Errorf("preview = %d %s", response.Code, response.Body)
	}
	want := []string{
		"delete by usr_member: a,b", "compress by usr_member:  search mario except c", "rescrape by usr_member: a", "dat names by usr_member: a",
		"add to lib by usr_member: a", "remove from lib by usr_member: a", "preview by usr_member: a",
	}
	if !slices.Equal(bulk.calls, want) {
		t.Errorf("calls =\n%s\nwant\n%s", strings.Join(bulk.calls, "\n"), strings.Join(want, "\n"))
	}
}

func TestBulkDownloadToken(t *testing.T) {
	router, bulk, _ := newBulkRouter(t)
	response := sendAs(router, "member", http.MethodPost, "/api/v1/rom/bulk/download-token", "")
	var issued struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &issued); err != nil || response.Code != http.StatusCreated || issued.Token == "" || time.Until(issued.ExpiresAt) <= 0 {
		t.Fatalf("token = %d %s", response.Code, response.Body)
	}

	// The download is authorized by the token alone, as the member it was signed for.
	response = submitDownload(router, url.Values{"token": {issued.Token}, "selection": {`{"rom_ids":["a","b"]}`}})
	if response.Code != http.StatusOK || response.Body.String() != "zip for usr_member" {
		t.Fatalf("download = %d %s", response.Code, response.Body)
	}
	if disposition := response.Header().Get("Content-Disposition"); !strings.HasPrefix(disposition, "attachment") || !strings.Contains(disposition, "retroxide-2026-12-15.zip") {
		t.Errorf("Content-Disposition = %q", disposition)
	}
	if !slices.Equal(bulk.calls, []string{"download by usr_member: a,b", "served"}) {
		t.Errorf("calls = %v", bulk.calls)
	}

	link, _, _ := auth.NewDownloadLinkSigner("secret", time.Minute).Sign(identity.Requester{UserID: "usr_member", Role: identity.RoleUser}, "a")
	for name, form := range map[string]url.Values{
		"tampered token":  {"token": {"x" + issued.Token[1:]}, "selection": {`{"rom_ids":["a"]}`}},
		"a download link": {"token": {link}, "selection": {`{"rom_ids":["a"]}`}},
	} {
		if response := submitDownload(router, form); response.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401", name, response.Code)
		}
	}
	for name, form := range map[string]url.Values{
		"bad selection": {"token": {issued.Token}, "selection": {`not json`}},
		"too many":      {"token": {issued.Token}, "selection": {`{"rom_ids":["too-many"]}`}},
	} {
		if response := submitDownload(router, form); response.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, response.Code)
		}
	}
}
