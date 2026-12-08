package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/httpguard"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
)

type fakeDistributedLimiter struct {
	mu     sync.Mutex
	counts map[string]int
	err    error
	delay  time.Duration
}

func (f *fakeDistributedLimiter) Increment(ctx context.Context, key string, amount int, _ time.Duration) (int, error) {
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return 0, f.err
	}
	if f.counts == nil {
		f.counts = map[string]int{}
	}
	f.counts[key] += amount
	return f.counts[key], nil
}

func TestClientIPResolutionModesAndSpoofResistance(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/oauth/register", nil)
	req.RemoteAddr = "10.0.0.5:4321"
	req.Header.Set("CF-Connecting-Ip", "198.51.100.20")
	req.Header.Set("X-Forwarded-For", "203.0.113.10, 198.51.100.1")
	req.Header.Set("X-Real-IP", "198.51.100.30")
	req.Header.Set("Do-Connecting-Ip", "198.51.100.77")

	// Default (unset) fails closed to RemoteAddr so internet callers cannot spoof proxy headers.
	if got := clientIP(req, ""); got != "10.0.0.5" {
		t.Fatalf("default clientIP = %q, want 10.0.0.5", got)
	}
	if got := clientIP(req, "direct"); got != "10.0.0.5" {
		t.Fatalf("direct clientIP = %q, want 10.0.0.5", got)
	}

	// digitalocean trusts ONLY Do-Connecting-Ip; missing collapses to "unknown".
	if got := clientIP(req, "digitalocean"); got != "198.51.100.77" {
		t.Fatalf("digitalocean clientIP = %q, want 198.51.100.77", got)
	}
	reqNoDO := httptest.NewRequest(http.MethodPost, "/oauth/register", nil)
	reqNoDO.Header.Set("X-Forwarded-For", "203.0.113.99")
	if got := clientIP(reqNoDO, "digitalocean"); got != "unknown" {
		t.Fatalf("missing Do-Connecting-Ip must collapse to unknown, got %q", got)
	}

	// cloudflare trusts ONLY CF-Connecting-Ip.
	if got := clientIP(req, "cloudflare"); got != "198.51.100.20" {
		t.Fatalf("cloudflare clientIP = %q, want 198.51.100.20", got)
	}

	// proxy mode ignores CF-Connecting-Ip (reserved for cloudflare mode) and reads rightmost valid X-Forwarded-For -> X-Real-IP -> RemoteAddr.
	if got := clientIP(req, "proxy"); got != "198.51.100.1" {
		t.Fatalf("proxy rightmost XFF = %q, want 198.51.100.1", got)
	}
	multiXFF := httptest.NewRequest(http.MethodPost, "/oauth/register", nil)
	multiXFF.RemoteAddr = "10.0.0.9:1234"
	multiXFF.Header.Add("X-Forwarded-For", "203.0.113.1, [2001:db8::1]:44321")
	multiXFF.Header.Add("X-Forwarded-For", "   ")
	if got := clientIP(multiXFF, "proxy"); got != "2001:db8::1" {
		t.Fatalf("multi-line bracketed IPv6 XFF = %q, want 2001:db8::1", got)
	}
	xReal := httptest.NewRequest(http.MethodPost, "/oauth/register", nil)
	xReal.RemoteAddr = "10.0.0.9:1234"
	xReal.Header.Set("X-Real-IP", "::ffff:203.0.113.44")
	if got := clientIP(xReal, "proxy"); got != "203.0.113.44" {
		t.Fatalf("IPv4-mapped IPv6 X-Real-IP = %q, want 203.0.113.44", got)
	}

	// IPv6 zone IDs are rejected so callers cannot mint unlimited rate-limit keys.
	zoneReq := httptest.NewRequest(http.MethodPost, "/oauth/register", nil)
	zoneReq.RemoteAddr = "192.0.2.55:8080"
	zoneReq.Header.Set("X-Forwarded-For", "fe80::1%eth0")
	if got := clientIP(zoneReq, "proxy"); got != "192.0.2.55" {
		t.Fatalf("IPv6 zone ID must be rejected and fall back to RemoteAddr, got %q", got)
	}

	emptyReq := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	emptyReq.RemoteAddr = ""
	if got := clientIP(emptyReq, ""); got != "unknown" {
		t.Fatalf("empty RemoteAddr expected unknown, got %q", got)
	}
}

func TestClassifyPublicRouteMatrix(t *testing.T) {
	cases := []struct {
		method, path, want string
	}{
		{http.MethodPost, "/oauth/register", "oauth_register"},
		{http.MethodGet, "/oauth/register", "default"},
		{http.MethodOptions, "/oauth/register", "default"},
		{http.MethodPost, "/oauth/token", "oauth_token"},
		{http.MethodPost, "/v1/private-runners/run-1/heartbeat", "runner_hb"},
		{http.MethodGet, "/provider-media/media.mp4", "provider_media"},
		{http.MethodPost, "/mcp", "mcp"},
		{http.MethodPost, "/mcp-oauth-claude", "mcp"},
		{http.MethodPost, "/webhooks/notion", "webhook"},
		{http.MethodPost, "/webhooks/gdrive", "webhook"},
		{http.MethodGet, "/v1/docsync/connections", "docsync"},
		{http.MethodGet, "/.well-known/oauth-protected-resource/mcp", "default"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if got := classifyPublicRoute(req); got != tc.want {
			t.Errorf("%s %s classified as %q, want %q", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestPublicConcurrencyBidirectionalIsolationAndSlotRelease(t *testing.T) {
	mediaEntered := make(chan struct{})
	releaseMedia := make(chan struct{})
	apiEntered := make(chan struct{})
	releaseAPI := make(chan struct{})
	h := publicConcurrencyGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/provider-media/"):
			if r.URL.Query().Get("hold") == "1" {
				close(mediaEntered)
				<-releaseMedia
			}
		case r.URL.Path == "/mcp" && r.URL.Query().Get("hold") == "1":
			close(apiEntered)
			<-releaseAPI
		}
		w.WriteHeader(http.StatusOK)
	}), 1, 1)

	// 1. Saturated media pool sheds excess media with 503 + Retry-After, never starving /mcp.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/provider-media/media.mp4?hold=1", nil))
	}()
	<-mediaEntered

	shedMedia := httptest.NewRecorder()
	h.ServeHTTP(shedMedia, httptest.NewRequest(http.MethodGet, "/provider-media/media.mp4", nil))
	if shedMedia.Code != http.StatusServiceUnavailable || shedMedia.Header().Get("Retry-After") != "1" {
		t.Fatalf("saturated media expected 503+Retry-After, got %d retry=%q", shedMedia.Code, shedMedia.Header().Get("Retry-After"))
	}
	mcpRec := httptest.NewRecorder()
	h.ServeHTTP(mcpRec, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if mcpRec.Code != http.StatusOK {
		t.Fatalf("saturated media must not starve /mcp, got %d", mcpRec.Code)
	}
	close(releaseMedia)
	wg.Wait()

	// Post-release media slot works again.
	afterMedia := httptest.NewRecorder()
	h.ServeHTTP(afterMedia, httptest.NewRequest(http.MethodGet, "/provider-media/media.mp4", nil))
	if afterMedia.Code != http.StatusOK {
		t.Fatalf("media slot not released: got %d", afterMedia.Code)
	}

	// 2. Reverse: saturated API pool sheds excess /mcp with 503 + CORS header, never starving /provider-media/.
	wg.Add(1)
	go func() {
		defer wg.Done()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/mcp?hold=1", nil))
	}()
	<-apiEntered

	shedAPI := httptest.NewRecorder()
	h.ServeHTTP(shedAPI, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if shedAPI.Code != http.StatusServiceUnavailable || shedAPI.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("shed /mcp expected 503+CORS, got %d aca=%q", shedAPI.Code, shedAPI.Header().Get("Access-Control-Allow-Origin"))
	}
	mediaRec := httptest.NewRecorder()
	h.ServeHTTP(mediaRec, httptest.NewRequest(http.MethodGet, "/provider-media/media.mp4", nil))
	if mediaRec.Code != http.StatusOK {
		t.Fatalf("saturated API pool must not starve /provider-media/, got %d", mediaRec.Code)
	}
	close(releaseAPI)
	wg.Wait()
}

func TestBoundedIPRateLimiterCapacityOverflowAndEviction(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	lim := newBoundedIPRateLimiter(func() time.Time { return now })
	lim.maxEntries = 3
	policy := rateLimitPolicy{Requests: 2, Window: time.Minute, Burst: 2}

	// Fill capacity with 3 distinct tracked keys.
	for i := 0; i < 3; i++ {
		if ok, _ := lim.allow("mcp", fmt.Sprintf("mcp:198.51.100.%d", i), policy); !ok {
			t.Fatalf("tracked key %d unexpectedly rejected", i)
		}
	}

	// Existing key still succeeds on fast path without growing the map.
	if ok, _ := lim.allow("mcp", "mcp:198.51.100.0", policy); !ok {
		t.Fatal("existing tracked key should still be allowed")
	}
	// Overflow key is served via shared overflow bucket (graceful throttle, not hard 20-min lockout) up to burst 2, then 429.
	if ok, _ := lim.allow("mcp", "mcp:203.0.113.1", policy); !ok {
		t.Fatal("first overflow request should pass via shared overflow bucket")
	}
	if ok, _ := lim.allow("mcp", "mcp:203.0.113.2", policy); !ok {
		t.Fatal("second overflow request should pass via shared overflow bucket")
	}
	if ok, retry := lim.allow("mcp", "mcp:203.0.113.3", policy); ok || retry < time.Second {
		t.Fatalf("third overflow request should be throttled, ok=%v retry=%v", ok, retry)
	}
	if len(lim.entries) != 3 {
		t.Fatalf("map exceeded maxEntries: got %d", len(lim.entries))
	}

	// Advance clock past per-entry TTL (max(2*1m, 2m) = 2m): stale entries evict cleanly and new IP is tracked.
	now = now.Add(3 * time.Minute)
	if ok, _ := lim.allow("mcp", "mcp:203.0.113.9", policy); !ok {
		t.Fatal("new key after TTL eviction should be allowed")
	}
	if len(lim.entries) != 1 {
		t.Fatalf("expected stale entries evicted leaving 1 entry, got %d", len(lim.entries))
	}
}

func TestPublicRateLimitLocalDistributedFallbackAndTimeout(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	distributed := &fakeDistributedLimiter{}
	h := publicMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusCreated, map[string]bool{"registered": true})
	}), publicMiddlewareConfig{
		Limiter: distributed,
		RatePolicies: map[string]rateLimitPolicy{
			"oauth_register": {Requests: 2, Window: time.Minute, Burst: 2, Distributed: true},
		},
		Now: func() time.Time { return now },
	})

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{}`))
		req.RemoteAddr = "203.0.113.42:5555"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("request %d expected 201, got %d", i+1, rec.Code)
		}
	}

	// 3rd request rejected locally with 429 + CORS + Retry-After + X-RateLimit-Limit.
	req3 := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{}`))
	req3.RemoteAddr = "203.0.113.42:5555"
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusTooManyRequests ||
		rec3.Header().Get("Retry-After") == "" ||
		rec3.Header().Get("X-RateLimit-Limit") != "2" ||
		rec3.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("local 429 unexpected: code=%d hdr=%v", rec3.Code, rec3.Header())
	}

	// Second replica shares distributed Redis count and rejects with 429 + Retry-After + X-RateLimit-Limit.
	h2 := publicMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}), publicMiddlewareConfig{
		Limiter: distributed,
		RatePolicies: map[string]rateLimitPolicy{
			"oauth_register": {Requests: 2, Window: time.Minute, Burst: 10, Distributed: true},
		},
		Now: func() time.Time { return now },
	})
	reqReplica := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{}`))
	reqReplica.RemoteAddr = "203.0.113.42:9999"
	recReplica := httptest.NewRecorder()
	h2.ServeHTTP(recReplica, reqReplica)
	if recReplica.Code != http.StatusTooManyRequests ||
		recReplica.Header().Get("Retry-After") == "" ||
		recReplica.Header().Get("X-RateLimit-Limit") != "2" ||
		recReplica.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("distributed 429 unexpected: code=%d hdr=%v", recReplica.Code, recReplica.Header())
	}

	// Redis failure falls back cleanly to local limiter (no 500, still enforces 429 after burst).
	failingRedis := &fakeDistributedLimiter{err: errors.New("redis down")}
	hFallback := publicMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}), publicMiddlewareConfig{
		Limiter: failingRedis,
		RatePolicies: map[string]rateLimitPolicy{
			"oauth_register": {Requests: 1, Window: time.Minute, Burst: 1, Distributed: true},
		},
		Now: func() time.Time { return now },
	})
	r1 := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{}`))
	r1.RemoteAddr = "198.51.100.11:1111"
	w1 := httptest.NewRecorder()
	hFallback.ServeHTTP(w1, r1)
	if w1.Code != http.StatusCreated {
		t.Fatalf("Redis error fallback first req expected 201, got %d", w1.Code)
	}
	r2 := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{}`))
	r2.RemoteAddr = "198.51.100.11:1111"
	w2 := httptest.NewRecorder()
	hFallback.ServeHTTP(w2, r2)
	if w2.Code != http.StatusTooManyRequests {
		t.Fatalf("Redis error fallback second req expected local 429, got %d", w2.Code)
	}

	// Stalled Redis is cut off at distributedRateLimitBudget (250ms) and fails open to local limiter.
	slowRedis := &fakeDistributedLimiter{delay: 5 * time.Second}
	hSlow := publicMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}), publicMiddlewareConfig{
		Limiter: slowRedis,
		RatePolicies: map[string]rateLimitPolicy{
			"oauth_register": {Requests: 5, Window: time.Minute, Burst: 5, Distributed: true},
		},
		Now: func() time.Time { return now },
	})
	start := time.Now()
	slowRec := httptest.NewRecorder()
	hSlow.ServeHTTP(slowRec, httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{}`)))
	if slowRec.Code != http.StatusCreated || time.Since(start) > 2*time.Second {
		t.Fatalf("stalled Redis expected fast fallback 201, got %d in %v", slowRec.Code, time.Since(start))
	}
}

func TestRequestLoggingNeverLogsQueryStringAndLogsMetadata(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	h := httpguard.RequestID(requestLogging(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("hello"))
	}), "public"))

	req := httptest.NewRequest(http.MethodGet, "/provider-media/media.mp4?token=secret-grant-canary-999", nil)
	req.Header.Set("X-Request-Id", "req-log-test-1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	logged := buf.String()
	if strings.Contains(logged, "secret-grant-canary-999") || strings.Contains(logged, "token=") {
		t.Fatalf("request log leaked query string: %s", logged)
	}
	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("invalid JSON log line: %v (%s)", err, logged)
	}
	if entry["surface"] != "public" || entry["path"] != "/provider-media/media.mp4" ||
		entry["status"] != float64(201) || entry["bytes"] != float64(5) ||
		entry["requestId"] != "req-log-test-1" {
		t.Fatalf("unexpected log fields: %v", entry)
	}
}

func TestValidateActorHeadersMatrix(t *testing.T) {
	cases := []struct {
		name       string
		actor      product.Actor
		clientHdr  string
		wantStatus int
	}{
		{"valid empty session", product.Actor{OrganizationID: "org-1", UserID: "u-1", SessionID: "s-1"}, "", 0},
		{"valid explicit session", product.Actor{Kind: "session", OrganizationID: "org-1", UserID: "u-1", SessionID: "s-1"}, "", 0},
		{"valid api_key", product.Actor{Kind: "api_key", OrganizationID: "org-1", KeyID: "k-1"}, "", 0},
		{"valid support", product.Actor{Kind: "support", OrganizationID: "org-1", UserID: "u-1", GrantID: "g-1"}, "", 0},
		{"valid webhook", product.Actor{Kind: "webhook", OrganizationID: "org-1"}, "", 0},
		{"valid service", product.Actor{Kind: "service", OrganizationID: "org-1"}, "", 0},
		{"unsupported kind", product.Actor{Kind: "superadmin"}, "", http.StatusBadRequest},
		{"oversized header", product.Actor{OrganizationID: strings.Repeat("x", maxActorHeaderBytes+1)}, "", http.StatusBadRequest},
		{"DEL control char in client", product.Actor{OrganizationID: "org-1"}, "bad\x7fclient", http.StatusBadRequest},
		{"session with api key", product.Actor{Kind: "session", KeyID: "k-1"}, "", http.StatusUnauthorized},
		{"empty kind with grant", product.Actor{GrantID: "g-1"}, "", http.StatusUnauthorized},
		{"api_key missing KeyID", product.Actor{Kind: "api_key"}, "", http.StatusUnauthorized},
		{"api_key with GrantID", product.Actor{Kind: "api_key", KeyID: "k-1", GrantID: "g-1"}, "", http.StatusUnauthorized},
		{"api_key with UserID", product.Actor{Kind: "api_key", KeyID: "k-1", UserID: "u-1"}, "", http.StatusUnauthorized},
		{"api_key with SessionID", product.Actor{Kind: "api_key", KeyID: "k-1", SessionID: "s-1"}, "", http.StatusUnauthorized},
		{"support missing GrantID", product.Actor{Kind: "support", UserID: "u-1"}, "", http.StatusUnauthorized},
		{"support missing UserID", product.Actor{Kind: "support", GrantID: "g-1"}, "", http.StatusUnauthorized},
		{"support with KeyID", product.Actor{Kind: "support", UserID: "u-1", GrantID: "g-1", KeyID: "k-1"}, "", http.StatusUnauthorized},
		{"webhook with KeyID", product.Actor{Kind: "webhook", KeyID: "k-1"}, "", http.StatusUnauthorized},
		{"service with UserID", product.Actor{Kind: "service", UserID: "u-1"}, "", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/v1/items", nil)
			if tc.clientHdr != "" {
				req.Header.Set("X-Principal-Client", tc.clientHdr)
			}
			got, _ := validateActorHeaders(req, tc.actor)
			if got != tc.wantStatus {
				t.Fatalf("status = %d, want %d", got, tc.wantStatus)
			}
		})
	}
}

func TestValidateJSONContentTypeMatrix(t *testing.T) {
	for _, okType := range []string{"", "application/json", "application/json; charset=utf-8", "application/problem+json", "APPLICATION/MERGE-PATCH+JSON"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/items", nil)
		if okType != "" {
			req.Header.Set("Content-Type", okType)
		}
		if err := validateJSONContentType(req); err != nil {
			t.Errorf("Content-Type %q should be allowed, got err=%v", okType, err)
		}
	}
	for _, badType := range []string{"text/plain", "text/html", "application/x-www-form-urlencoded", "text/foo+json", "application/+json", "application/json; =bad"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/items", nil)
		req.Header.Set("Content-Type", badType)
		if err := validateJSONContentType(req); err == nil {
			t.Errorf("Content-Type %q should be rejected", badType)
		}
	}
}

func TestStrictBearerPrefixActorHeaderAndJSONContentTypeGuards(t *testing.T) {
	store := &fakeStore{}
	handler := New(store, &fakeScheduler{}, &fakeVerifier{}, "top-secret-token")

	// 1. Authorization header WITHOUT "Bearer " prefix must fail closed.
	noBearer := httptest.NewRequest(http.MethodGet, "/v1/channel-connections", nil)
	noBearer.Header.Set("Authorization", "top-secret-token")
	noBearer.Header.Set("X-Organization-ID", "org-1")
	noBearer.Header.Set("X-User-ID", "user-1")
	noBearer.Header.Set("X-Session-ID", "sess-1")
	noBearerRec := httptest.NewRecorder()
	handler.ServeHTTP(noBearerRec, noBearer)
	if noBearerRec.Code != http.StatusUnauthorized || !strings.Contains(noBearerRec.Body.String(), "unauthorized") {
		t.Fatalf("raw token without Bearer prefix must return 401, got %d %s", noBearerRec.Code, noBearerRec.Body.String())
	}

	// 2. Unsupported X-Principal-Kind fails closed with 400 + exact error message.
	badKind := httptest.NewRequest(http.MethodGet, "/v1/channel-connections", nil)
	badKind.Header.Set("Authorization", "Bearer top-secret-token")
	badKind.Header.Set("X-Organization-ID", "org-1")
	badKind.Header.Set("X-Principal-Kind", "superadmin")
	badKindRec := httptest.NewRecorder()
	handler.ServeHTTP(badKindRec, badKind)
	if badKindRec.Code != http.StatusBadRequest || !strings.Contains(badKindRec.Body.String(), "unsupported principal kind") {
		t.Fatalf("unsupported X-Principal-Kind expected 400, got %d %s", badKindRec.Code, badKindRec.Body.String())
	}

	// 3. Control characters in actor headers fail closed with 400.
	badCtrl := httptest.NewRequest(http.MethodGet, "/v1/channel-connections", nil)
	badCtrl.Header.Set("Authorization", "Bearer top-secret-token")
	badCtrl.Header.Set("X-Organization-ID", "org-1\ninjected")
	badCtrl.Header.Set("X-User-ID", "user-1")
	badCtrl.Header.Set("X-Session-ID", "sess-1")
	badCtrlRec := httptest.NewRecorder()
	handler.ServeHTTP(badCtrlRec, badCtrl)
	if badCtrlRec.Code != http.StatusBadRequest || !strings.Contains(badCtrlRec.Body.String(), "invalid actor header") {
		t.Fatalf("control-char X-Organization-ID expected 400, got %d %s", badCtrlRec.Code, badCtrlRec.Body.String())
	}

	// 4. Conflicting principal headers (session kind + X-API-Key-ID) fail closed with 401.
	conflict := httptest.NewRequest(http.MethodGet, "/v1/channel-connections", nil)
	conflict.Header.Set("Authorization", "Bearer top-secret-token")
	conflict.Header.Set("X-Organization-ID", "org-1")
	conflict.Header.Set("X-User-ID", "user-1")
	conflict.Header.Set("X-Session-ID", "sess-1")
	conflict.Header.Set("X-Principal-Kind", "session")
	conflict.Header.Set("X-API-Key-ID", "key-spoof")
	conflictRec := httptest.NewRecorder()
	handler.ServeHTTP(conflictRec, conflict)
	if conflictRec.Code != http.StatusUnauthorized || !strings.Contains(conflictRec.Body.String(), "conflicting authentication headers") {
		t.Fatalf("conflicting session + X-API-Key-ID expected 401, got %d %s", conflictRec.Code, conflictRec.Body.String())
	}

	// 5. Non-JSON Content-Type (text/plain) on JSON endpoint is rejected by decodeJSON.
	body, _ := json.Marshal(map[string]string{"externalAccountId": "acc-1", "platform": "x"})
	badCT := httptest.NewRequest(http.MethodPost, "/v1/channel-connections", bytes.NewReader(body))
	badCT.Header.Set("Authorization", "Bearer top-secret-token")
	badCT.Header.Set("X-Organization-ID", "org-1")
	badCT.Header.Set("X-User-ID", "user-1")
	badCT.Header.Set("X-Session-ID", "sess-1")
	badCT.Header.Set("Content-Type", "text/plain")
	badCTRec := httptest.NewRecorder()
	handler.ServeHTTP(badCTRec, badCT)
	if badCTRec.Code != http.StatusBadRequest || !strings.Contains(badCTRec.Body.String(), "invalid request body") {
		t.Fatalf("text/plain Content-Type on JSON endpoint expected 400, got %d %s", badCTRec.Code, badCTRec.Body.String())
	}
}

func TestReadyChecksAndOptionalJSONValidation(t *testing.T) {
	redisOK := false
	handler := NewWithOnboarding(&fakeStore{}, &fakeScheduler{}, &fakeVerifier{}, "secret", nil, nil, ReadyCheck{
		Name: "redis",
		Check: func(context.Context) error {
			if !redisOK {
				return errors.New("redis down")
			}
			return nil
		},
	})
	downRec := httptest.NewRecorder()
	handler.ServeHTTP(downRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if downRec.Code != http.StatusServiceUnavailable || !strings.Contains(downRec.Body.String(), "redis is unavailable") {
		t.Fatalf("expected 503 when redis ready check fails, got %d %s", downRec.Code, downRec.Body.String())
	}
	redisOK = true
	upRec := httptest.NewRecorder()
	handler.ServeHTTP(upRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if upRec.Code != http.StatusOK {
		t.Fatalf("expected 200 when redis ready check passes, got %d %s", upRec.Code, upRec.Body.String())
	}

	// decodeOptionalJSON: accepts empty body, rejects malformed JSON and unknown fields.
	var empty struct {
		Version string `json:"version"`
	}
	if err := decodeOptionalJSON(httptest.NewRequest(http.MethodPost, "/", nil), &empty); err != nil {
		t.Fatalf("empty body should pass decodeOptionalJSON: %v", err)
	}
	badReq := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"version":`))
	badReq.Header.Set("Content-Type", "application/json")
	if err := decodeOptionalJSON(badReq, &empty); err == nil {
		t.Fatal("malformed JSON should fail decodeOptionalJSON")
	}
	unknownReq := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"unexpected":true}`))
	unknownReq.Header.Set("Content-Type", "application/json")
	if err := decodeOptionalJSON(unknownReq, &empty); err == nil {
		t.Fatal("unknown field should fail decodeOptionalJSON")
	}
}
