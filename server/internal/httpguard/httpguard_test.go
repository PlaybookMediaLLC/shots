package httpguard

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestNormalizeRequestIDAndPropagation(t *testing.T) {
	var ctxID, hdrID string
	h := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctxID = RequestIDFromContext(r.Context())
		hdrID = r.Header.Get("X-Request-Id")
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set("X-Request-Id", "req.trace-123:abc_9")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if ctxID != "req.trace-123:abc_9" || hdrID != "req.trace-123:abc_9" || rec.Header().Get("X-Request-Id") != "req.trace-123:abc_9" {
		t.Fatalf("valid request ID not preserved: ctx=%q hdr=%q resp=%q", ctxID, hdrID, rec.Header().Get("X-Request-Id"))
	}

	for _, bad := range []string{"", "bad\nid", "has spaces", strings.Repeat("a", 129), "../escape"} {
		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		if bad != "" {
			req.Header.Set("X-Request-Id", bad)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		got := rec.Header().Get("X-Request-Id")
		if len(got) != 36 || got == bad || !requestIDPattern.MatchString(got) {
			t.Fatalf("bad request ID %q produced invalid replacement %q", bad, got)
		}
		if ctxID != got || hdrID != got {
			t.Fatalf("replacement mismatch: resp=%q ctx=%q hdr=%q", got, ctxID, hdrID)
		}
	}
}

func TestSecurityHeadersImplicit200FlushAndOverrides(t *testing.T) {
	// Implicit 200 (no explicit WriteHeader/Write) still receives Cache-Control: no-store.
	implicit := SecurityHeaders(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {}), true)
	rec := httptest.NewRecorder()
	implicit.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/noop", nil))
	for hdr, want := range map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "no-referrer",
		"Content-Security-Policy":      "default-src 'none'; frame-ancestors 'none'",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Cache-Control":                "no-store",
	} {
		if got := rec.Header().Get(hdr); got != want {
			t.Errorf("implicit 200 header %s = %q, want %q", hdr, got, want)
		}
	}

	// Flush-first handler also commits Cache-Control: no-store before flushing.
	flushed := SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.(http.Flusher).Flush()
	}), false)
	flushRec := httptest.NewRecorder()
	flushed.ServeHTTP(flushRec, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if flushRec.Header().Get("Cache-Control") != "no-store" || flushRec.Header().Get("Cross-Origin-Resource-Policy") != "" {
		t.Fatalf("flush headers unexpected: %v", flushRec.Header())
	}

	// Handler-provided Cache-Control is preserved.
	custom := SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "max-age=3600")
		w.WriteHeader(http.StatusOK)
	}), false)
	customRec := httptest.NewRecorder()
	custom.ServeHTTP(customRec, httptest.NewRequest(http.MethodGet, "/.well-known/x", nil))
	if customRec.Header().Get("Cache-Control") != "max-age=3600" {
		t.Fatalf("custom Cache-Control overwritten: %q", customRec.Header().Get("Cache-Control"))
	}
}

func TestRequestHygieneAndHealthMiddleware(t *testing.T) {
	h := RequestHygiene(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}), HygieneOptions{MaxURILength: 64, MaxBodyBytes: 32, RejectBackslashPath: true})

	for _, method := range []string{http.MethodTrace, http.MethodConnect} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, "/ok", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s expected 405, got %d", method, rec.Code)
		}
	}

	longRec := httptest.NewRecorder()
	h.ServeHTTP(longRec, httptest.NewRequest(http.MethodGet, "/"+strings.Repeat("a", 100), nil))
	if longRec.Code != http.StatusRequestURITooLong {
		t.Fatalf("oversized URI expected 414, got %d", longRec.Code)
	}

	ctrlReq := httptest.NewRequest(http.MethodGet, "/ok", nil)
	ctrlReq.URL.Path = "/bad\x00path"
	ctrlRec := httptest.NewRecorder()
	h.ServeHTTP(ctrlRec, ctrlReq)
	if ctrlRec.Code != http.StatusBadRequest {
		t.Fatalf("control-char path expected 400, got %d", ctrlRec.Code)
	}

	slashReq := httptest.NewRequest(http.MethodGet, "/ok", nil)
	slashReq.URL.Path = `/a\..\b`
	slashRec := httptest.NewRecorder()
	h.ServeHTTP(slashRec, slashReq)
	if slashRec.Code != http.StatusBadRequest {
		t.Fatalf("backslash path expected 400, got %d", slashRec.Code)
	}

	// Bodyless GET leaves http.NoBody unwrapped and succeeds.
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/ok", http.NoBody))
	if getRec.Code != http.StatusOK {
		t.Fatalf("bodyless GET expected 200, got %d", getRec.Code)
	}

	// Streaming oversized body hits MaxBytesReader with 413.
	streamReq := httptest.NewRequest(http.MethodPost, "/ok", bytes.NewReader(make([]byte, 64)))
	streamReq.ContentLength = -1
	streamRec := httptest.NewRecorder()
	h.ServeHTTP(streamRec, streamReq)
	if streamRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("streaming oversized body expected 413, got %d", streamRec.Code)
	}

	// HealthMiddleware enforces headers, RequestID, and TRACE rejection.
	hm := HealthMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	hmRec := httptest.NewRecorder()
	hm.ServeHTTP(hmRec, httptest.NewRequest(http.MethodTrace, "/healthz", nil))
	if hmRec.Code != http.StatusMethodNotAllowed || hmRec.Header().Get("X-Request-Id") == "" || hmRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("HealthMiddleware TRACE unexpected: code=%d hdr=%v", hmRec.Code, hmRec.Header())
	}
}

func TestMaxInFlightReleasesSlotAfterCompletionAndPanic(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	h := MaxInFlight(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow":
			close(entered)
			<-release
		case "/panic":
			panic("boom")
		}
		w.WriteHeader(http.StatusOK)
	}), 1, func(r *http.Request) bool { return r.URL.Path == "/healthz" }, nil)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/slow", nil))
	}()
	<-entered

	shed := httptest.NewRecorder()
	h.ServeHTTP(shed, httptest.NewRequest(http.MethodGet, "/api", nil))
	if shed.Code != http.StatusServiceUnavailable || shed.Header().Get("Retry-After") != "1" {
		t.Fatalf("expected 503 with Retry-After=1, got %d", shed.Code)
	}

	healthRec := httptest.NewRecorder()
	h.ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if healthRec.Code != http.StatusOK {
		t.Fatalf("bypassed /healthz expected 200, got %d", healthRec.Code)
	}

	close(release)
	wg.Wait()

	// Slot is released after normal completion.
	after := httptest.NewRecorder()
	h.ServeHTTP(after, httptest.NewRequest(http.MethodGet, "/api", nil))
	if after.Code != http.StatusOK {
		t.Fatalf("post-release request expected 200, got %d", after.Code)
	}

	// Slot is released even after a handler panic.
	func() {
		defer func() { _ = recover() }()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/panic", nil))
	}()
	afterPanic := httptest.NewRecorder()
	h.ServeHTTP(afterPanic, httptest.NewRequest(http.MethodGet, "/api", nil))
	if afterPanic.Code != http.StatusOK {
		t.Fatalf("post-panic request expected 200, got %d", afterPanic.Code)
	}
}
