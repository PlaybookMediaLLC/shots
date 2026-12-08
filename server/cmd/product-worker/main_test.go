package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	workflowservice "go.temporal.io/api/workflowservice/v1"
)

type fakeHealthStore struct{ err error }

func (f fakeHealthStore) Ping(context.Context) error { return f.err }

type fakeTemporalHealth struct{}

func (fakeTemporalHealth) WorkflowService() workflowservice.WorkflowServiceClient { return nil }

type countingHealthStore struct {
	err   error
	calls int
}

func (f *countingHealthStore) Ping(context.Context) error {
	f.calls++
	return f.err
}

func TestWorkerHealthHandlerGuards(t *testing.T) {
	h := healthHandler(fakeHealthStore{}, fakeTemporalHealth{}, "default")

	okRec := httptest.NewRecorder()
	h.ServeHTTP(okRec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if okRec.Code != http.StatusOK ||
		okRec.Header().Get("Cache-Control") != "no-store" ||
		okRec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		okRec.Header().Get("X-Frame-Options") != "DENY" ||
		okRec.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" ||
		okRec.Header().Get("X-Request-Id") == "" {
		t.Fatalf("unexpected /healthz response: code=%d hdr=%v", okRec.Code, okRec.Header())
	}

	traceRec := httptest.NewRecorder()
	h.ServeHTTP(traceRec, httptest.NewRequest(http.MethodTrace, "/healthz", nil))
	if traceRec.Code != http.StatusMethodNotAllowed || traceRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("TRACE expected 405+nosniff, got %d hdr=%v", traceRec.Code, traceRec.Header())
	}

	// While workersReady is false, /readyz returns 503 immediately without pinging DB/Temporal.
	store := &countingHealthStore{}
	gated := healthHandler(store, fakeTemporalHealth{}, "default", func() bool { return false })
	readyRec := httptest.NewRecorder()
	gated.ServeHTTP(readyRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if readyRec.Code != http.StatusServiceUnavailable || store.calls != 0 {
		t.Fatalf("expected 503 with 0 DB pings while starting, got code=%d pings=%d body=%s", readyRec.Code, store.calls, readyRec.Body.String())
	}

	// Once ready, /readyz checks DB and returns 503 when DB is unhealthy.
	failingStore := &countingHealthStore{err: context.DeadlineExceeded}
	readyHandler := healthHandler(failingStore, fakeTemporalHealth{}, "default", func() bool { return true })
	dbFailRec := httptest.NewRecorder()
	readyHandler.ServeHTTP(dbFailRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if dbFailRec.Code != http.StatusServiceUnavailable || failingStore.calls != 1 {
		t.Fatalf("expected 503 with 1 DB ping when DB unhealthy, got code=%d pings=%d", dbFailRec.Code, failingStore.calls)
	}
}
