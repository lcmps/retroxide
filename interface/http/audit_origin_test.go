package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lcmps/retroxide/application/audit"
)

// originRouter answers GET /origin with the audit origin the request context carries.
func originRouter(t *testing.T, trusted []string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if err := router.SetTrustedProxies(trusted); err != nil {
		t.Fatal(err)
	}
	router.Use(requestIDMiddleware(nil), auditOriginMiddleware())
	router.GET("/origin", func(c *gin.Context) {
		origin := audit.OriginFrom(c.Request.Context())
		c.JSON(http.StatusOK, gin.H{"ip": origin.IP, "request_id": origin.RequestID})
	})
	return router
}

func originOf(t *testing.T, router http.Handler, remoteAddr, forwardedFor string) (string, string, string) {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/origin", nil)
	request.RemoteAddr = remoteAddr
	if forwardedFor != "" {
		request.Header.Set("X-Forwarded-For", forwardedFor)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	var body struct {
		IP        string `json:"ip"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.IP, body.RequestID, response.Header().Get("x-request-id")
}

func TestAuditOriginIgnoresUntrustedForwarding(t *testing.T) {
	ip, requestID, header := originOf(t, originRouter(t, nil), "127.0.0.1:5000", "203.0.113.9")
	if ip != "127.0.0.1" {
		t.Fatalf("untrusted forwarding: ip = %q, want the peer address", ip)
	}
	if requestID == "" || requestID != header {
		t.Fatalf("request id = %q, header %q", requestID, header)
	}
	if ip, _, _ := originOf(t, originRouter(t, []string{"127.0.0.1"}), "127.0.0.1:5000", "203.0.113.9"); ip != "203.0.113.9" {
		t.Fatalf("trusted proxy: ip = %q, want the forwarded address", ip)
	}
}
