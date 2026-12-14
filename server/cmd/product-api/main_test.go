package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/agentclients"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/docsync"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/media"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/telemetry"
)

// The public port serves agents the MCP server and its OAuth endpoints, and
// nothing of the internal product API.
func TestPublicPortServesOnlyMCPAndOAuth(t *testing.T) {
	t.Setenv("PLATFORM_MCP_URL", "https://mcp.shots.test/mcp")
	t.Setenv("FRONTEND_URL", "https://shots.test")
	t.Setenv("JWT_SECRET", "")
	if _, err := publicHandler(nil, nil, agentclients.New(nil), nil, nil); err == nil {
		t.Fatal("the public port started without JWT_SECRET")
	}
	t.Setenv("JWT_SECRET", "test-secret")
	// No request below reaches the database or the product domain.
	handler, err := publicHandler(nil, nil, agentclients.New(nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/.well-known/oauth-protected-resource/mcp", "", 200},
		{"GET", "/.well-known/oauth-authorization-server/mcp-oauth-dynamic", "", 200},
		{"POST", "/mcp", "{}", 401},
		{"POST", "/mcp-oauth-claude", "{}", 401},
		{"POST", "/oauth/register", "{}", 400},
		{"POST", "/oauth/token", "grant_type=authorization_code&code=shc_x", 401},
		{"GET", "/healthz", "", 404},
		{"GET", "/readyz", "", 404},
		{"GET", "/v1/workspaces", "", 404},
		{"GET", "/provider-media/media.mp4?token=invalid", "", 404},
		{"POST", "/v1/agent-authorizations", "{}", 404},
		{"GET", "/oauth/authorize", "", 404},
		{"GET", "/oauth/userinfo", "", 404},
		{"GET", "/", "", 404},
	} {
		request := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
		if strings.HasPrefix(c.body, "grant_type") {
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != c.status {
			t.Errorf("%s %s: %d %s", c.method, c.path, recorder.Code, recorder.Body)
		}
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server/mcp-oauth-dynamic", nil))
	if body := recorder.Body.String(); !strings.Contains(body, `"token_endpoint":"https://mcp.shots.test/oauth/token"`) ||
		!strings.Contains(body, `"registration_endpoint":"https://mcp.shots.test/oauth/register"`) || strings.Contains(body, "userinfo") {
		t.Fatalf("metadata=%s", body)
	}
}

func TestPublicPortRoutesDocSyncDirectlyWithoutExposingProductAPI(t *testing.T) {
	t.Setenv("PLATFORM_DOCSYNC_URL", "https://dante-sync.shots.test")
	t.Setenv("PLATFORM_MCP_URL", "")
	t.Setenv("JWT_SECRET", "")

	docSyncSvc := docsync.NewService(docsync.Config{
		Auth:          docsync.NewAuthenticator(nil, "https://shots.test", "https://dante-sync.shots.test"),
		PublicBaseURL: "https://dante-sync.shots.test",
	})
	handler, err := publicHandler(nil, nil, agentclients.New(nil), nil, docSyncSvc)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path, auth string
		status             int
	}{
		{http.MethodGet, "/v1/docsync/health", "", http.StatusOK},
		{http.MethodGet, "/v1/docsync/connections", "", http.StatusUnauthorized},
		{http.MethodGet, "/v1/docsync/connections", "Bearer ss_org_api_key", http.StatusForbidden},
		{http.MethodPost, "/webhooks/gdrive", "", http.StatusUnauthorized},
		{http.MethodGet, "/v1/workspaces", "", http.StatusNotFound},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("%s %s: got %d want %d (%s)", tc.method, tc.path, rec.Code, tc.status, rec.Body.String())
		}
		if tc.path == "/v1/docsync/health" {
			for hdr, want := range map[string]string{
				"Cache-Control":           "no-store",
				"X-Content-Type-Options":  "nosniff",
				"Referrer-Policy":         "no-referrer",
				"X-Frame-Options":         "DENY",
				"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
			} {
				if got := rec.Header().Get(hdr); got != want {
					t.Errorf("header %s on %s: got %q want %q", hdr, tc.path, got, want)
				}
			}
		}
	}
}

func TestPublicPortCoexistsMCPAndDocSyncWithCompression(t *testing.T) {
	t.Setenv("PLATFORM_MCP_URL", "https://mcp.shots.test/mcp")
	t.Setenv("PLATFORM_DOCSYNC_URL", "https://dante-sync.shots.test")
	t.Setenv("FRONTEND_URL", "https://shots.test")
	t.Setenv("JWT_SECRET", "test-secret")

	docSyncSvc := docsync.NewService(docsync.Config{
		Auth:          docsync.NewAuthenticator(nil, "https://shots.test", "https://dante-sync.shots.test"),
		PublicBaseURL: "https://dante-sync.shots.test",
	})
	handler, err := publicHandler(nil, nil, agentclients.New(nil), nil, docSyncSvc)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/.well-known/oauth-protected-resource/mcp", http.StatusOK},
		{http.MethodGet, "/v1/docsync/health", http.StatusOK},
		{http.MethodGet, "/v1/docsync/connections", http.StatusUnauthorized},
		{http.MethodGet, "/v1/workspaces", http.StatusNotFound},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("%s %s: got %d want %d", tc.method, tc.path, rec.Code, tc.status)
		}
	}
}

func TestPublicMediaRouteStreamsPastAPIDeadlineWithoutExposingProductAPI(t *testing.T) {
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/assets/org/one/clip.mp4" {
			t.Errorf("unexpected object: %s", r.URL.Path)
		}
		time.Sleep(50 * time.Millisecond)
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", "5")
		io.WriteString(w, "video")
	}))
	defer storage.Close()
	for key, value := range map[string]string{
		"R2_ENDPOINT": storage.URL, "R2_BUCKET_NAME": "assets", "R2_ACCESS_KEY_ID": "test", "R2_SECRET_ACCESS_KEY": "test",
		"PLATFORM_PROVIDER_MEDIA_ORIGIN": "https://shots.test", "PUBLISHING_SERVICE_TOKEN": strings.Repeat("s", 32),
		"PLATFORM_MCP_URL": "https://mcp.shots.test/mcp", "FRONTEND_URL": "https://shots.test", "JWT_SECRET": "test-secret",
	} {
		t.Setenv(key, value)
	}
	objects, err := media.NewS3StoreFromEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	handler, err := publicHandler(nil, nil, agentclients.New(nil), objects, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(telemetry.Handler(handler, true))
	server.Config.WriteTimeout = 5 * time.Millisecond
	server.Start()
	defer server.Close()
	location, err := objects.SignDelivery(context.Background(), "org/one/clip.mp4")
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(location)
	response, err := server.Client().Get(server.URL + parsed.RequestURI())
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != 200 || string(body) != "video" {
		t.Fatalf("status=%d body=%q err=%v", response.StatusCode, body, err)
	}
	for path, status := range map[string]int{"/provider-media/media.mp4?token=invalid": 403, "/v1/workspaces": 404} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
		if response.Code != status {
			t.Errorf("%s: %d", path, response.Code)
		}
	}
}

func TestPublicPortMiddlewareGuards(t *testing.T) {
	t.Setenv("PLATFORM_MCP_URL", "https://mcp.shots.test/mcp")
	t.Setenv("FRONTEND_URL", "https://shots.test")
	t.Setenv("JWT_SECRET", "test-secret")
	t.Setenv("CLIENT_IP_SOURCE", "")

	handler, err := publicHandler(nil, nil, agentclients.New(nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Well-known metadata gets OWASP headers + X-Request-Id while preserving max-age=3600.
	wkReq := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil)
	wkReq.RemoteAddr = "203.0.113.10:1234"
	wkRec := httptest.NewRecorder()
	handler.ServeHTTP(wkRec, wkReq)
	if wkRec.Code != http.StatusOK {
		t.Fatalf("well-known status=%d", wkRec.Code)
	}
	if wkRec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		wkRec.Header().Get("X-Frame-Options") != "DENY" ||
		wkRec.Header().Get("Referrer-Policy") != "no-referrer" ||
		wkRec.Header().Get("X-Request-Id") == "" ||
		wkRec.Header().Get("Cache-Control") != "max-age=3600" {
		t.Fatalf("unexpected well-known headers: %v", wkRec.Header())
	}

	// TRACE method rejected with 405 before reaching MCP/OAuth handlers.
	traceReq := httptest.NewRequest(http.MethodTrace, "/mcp", nil)
	traceReq.RemoteAddr = "203.0.113.11:1234"
	traceRec := httptest.NewRecorder()
	handler.ServeHTTP(traceRec, traceReq)
	if traceRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("TRACE expected 405, got %d", traceRec.Code)
	}

	// Backslash path rejected with 400.
	badReq := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	badReq.URL.Path = `/mcp\..\secret`
	badReq.RemoteAddr = "203.0.113.12:1234"
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("backslash path expected 400, got %d", badRec.Code)
	}

	// Repeated unauthenticated POST /oauth/register requests from one IP allow burst (5) then return 429 on #6.
	for i := 0; i < 6; i++ {
		regReq := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{}`))
		regReq.RemoteAddr = "203.0.113.99:4444"
		regRec := httptest.NewRecorder()
		handler.ServeHTTP(regRec, regReq)
		if i < 5 {
			if regRec.Code == http.StatusTooManyRequests {
				t.Fatalf("request %d within burst=5 unexpectedly rate limited (429)", i+1)
			}
			continue
		}
		if regRec.Code != http.StatusTooManyRequests {
			t.Fatalf("request 6 expected 429 after burst=5, got %d", regRec.Code)
		}
		if regRec.Header().Get("Retry-After") == "" ||
			regRec.Header().Get("X-RateLimit-Limit") != "10" ||
			regRec.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("429 missing required headers: %v", regRec.Header())
		}
	}
}

func TestAPIPoolConfigDefaultsAndOverrides(t *testing.T) {
	t.Setenv("DB_MAX_OPEN_CONNS", "")
	t.Setenv("DB_MAX_IDLE_CONNS", "")
	t.Setenv("DB_CONN_MAX_IDLE_TIME", "")

	cfg := apiPoolConfig()
	if cfg.MaxOpenConns != 25 || cfg.MaxIdleConns != 15 || cfg.ConnMaxIdleTime != 15*time.Minute {
		t.Fatalf("unexpected apiPoolConfig defaults: %+v", cfg)
	}

	t.Setenv("DB_MAX_OPEN_CONNS", "12")
	t.Setenv("DB_MAX_IDLE_CONNS", "8")
	t.Setenv("DB_CONN_MAX_IDLE_TIME", "4m")

	cfg = apiPoolConfig()
	if cfg.MaxOpenConns != 12 || cfg.MaxIdleConns != 8 || cfg.ConnMaxIdleTime != 4*time.Minute {
		t.Fatalf("unexpected apiPoolConfig overrides: %+v", cfg)
	}
}
