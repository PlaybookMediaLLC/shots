package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBrowserbaseContextsSessionsLiveViewAndClose(t *testing.T) {
	var createdContext atomic.Bool
	var lastPersist atomic.Bool
	var closed atomic.Bool
	var deleted atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-BB-API-Key") != "bb_live_test_key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/contexts/ctx_abc":
			if deleted.Swap(true) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/contexts/unavailable":
			w.WriteHeader(http.StatusServiceUnavailable)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/contexts":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode context: %v", err)
			}
			if body["projectId"] != "proj_123" {
				t.Fatalf("unexpected projectId: %v", body["projectId"])
			}
			createdContext.Store(true)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "ctx_abc"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions":
			var body struct {
				ProjectID       string `json:"projectId"`
				Proxies         bool   `json:"proxies"`
				BrowserSettings struct {
					LogSession     *bool    `json:"logSession"`
					RecordSession  *bool    `json:"recordSession"`
					AllowedDomains []string `json:"allowedDomains"`
					Context        struct {
						ID      string `json:"id"`
						Persist bool   `json:"persist"`
					} `json:"context"`
				} `json:"browserSettings"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode session: %v", err)
			}
			if body.ProjectID != "proj_123" || body.BrowserSettings.Context.ID != "ctx_abc" {
				t.Fatalf("unexpected session payload: %+v", body)
			}
			settings := body.BrowserSettings
			if settings.LogSession == nil || *settings.LogSession || settings.RecordSession == nil || *settings.RecordSession ||
				len(settings.AllowedDomains) != 1 || settings.AllowedDomains[0] != "staging.example.com" {
				t.Error("missing privacy or navigation policy")
			}
			lastPersist.Store(body.BrowserSettings.Context.Persist)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         "sess_999",
				"connectUrl": "wss://connect.browserbase.com?signingKey=tok&sessionId=sess_999",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/sessions/sess_999/debug":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"debuggerFullscreenUrl": "https://www.browserbase.com/devtools-fullscreen/sess_999",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions/sess_999":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["status"] != "REQUEST_RELEASE" {
				t.Fatalf("expected REQUEST_RELEASE, got %v", body["status"])
			}
			closed.Store(true)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	bb := &Browserbase{
		Base:      srv.URL,
		APIKey:    "bb_live_test_key",
		ProjectID: "proj_123",
		HTTP:      srv.Client(),
	}
	ctx := context.Background()

	ctxID, err := bb.CreateContext(ctx)
	if err != nil || ctxID != "ctx_abc" || !createdContext.Load() {
		t.Fatalf("CreateContext=%q err=%v", ctxID, err)
	}

	// Writer session uses persist: true
	sessID, err := bb.AllocateWithOptions(ctx, AllocateOptions{
		Hosts:          []string{"staging.example.com"},
		KeepAlive:      3 * time.Minute,
		ContextID:      ctxID,
		PersistContext: true,
		StickyProxy:    true,
	})
	if err != nil || sessID != "sess_999" || !lastPersist.Load() {
		t.Fatalf("writer AllocateWithOptions=%q persist=%v err=%v", sessID, lastPersist.Load(), err)
	}

	// Fan-out capture session uses persist: false
	if _, err := bb.AllocateWithOptions(ctx, AllocateOptions{
		Hosts:          []string{"staging.example.com"},
		KeepAlive:      2 * time.Minute,
		ContextID:      ctxID,
		PersistContext: false,
	}); err != nil || lastPersist.Load() {
		t.Fatalf("fan-out AllocateWithOptions persist=%v err=%v", lastPersist.Load(), err)
	}

	liveURL, err := bb.LiveView(ctx, sessID, 5*time.Minute)
	if err != nil || !strings.Contains(liveURL, "devtools-fullscreen/sess_999") {
		t.Fatalf("LiveView=%q err=%v", liveURL, err)
	}

	if err := bb.Close(ctx, sessID); err != nil || !closed.Load() {
		t.Fatalf("Close err=%v closed=%v", err, closed.Load())
	}

	router := &RuntimeRouter{Default: RuntimeBrowserbase, Browserbase: bb}
	if router.ForRuntime(RuntimeBrowserbase) != bb || router.ContextProviderFor(RuntimeBrowserbase) == nil {
		t.Fatal("RuntimeRouter failed to route browserbase")
	}
	// Private VPC runner MUST fail closed (never route to shared cloud browser providers).
	if router.ForRuntime(RuntimePrivateRunner) != nil {
		t.Fatal("RuntimeRouter must return nil (fail closed) for private_runner")
	}
	// HostApproved normalizes both host and pattern case & whitespace.
	if !HostApproved("STAGING.Example.COM", []string{"*.EXAMPLE.COM"}) {
		t.Fatal("expected case-insensitive wildcard match in HostApproved")
	}
	if HostApproved("evil-example.com", []string{"*.example.com"}) {
		t.Fatal("suffix spoofing host must not match wildcard")
	}
	runner := Runner{Provider: bb}
	for i := 0; i < 2; i++ {
		if err := runner.DeleteContext(ctx, RuntimeBrowserbase, ctxID); err != nil || !deleted.Load() {
			t.Fatalf("delete profile: %v", err)
		}
	}
	if err := runner.DeleteContext(ctx, RuntimeBrowserbase, "unavailable"); err == nil {
		t.Fatal("failed delete must be retried")
	}
	// Non-wss connect URL on non-loopback host must be refused by Browserbase.Connect.
	bb.storeConnectURL("sess_bad", "ws://connect.browserbase.com/insecure")
	if _, err := bb.Connect(ctx, "sess_bad"); err == nil {
		t.Fatal("expected non-wss remote Browserbase connectUrl to be refused")
	}
}
