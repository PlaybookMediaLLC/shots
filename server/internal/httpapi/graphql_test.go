package httpapi

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	internalgraphql "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/graphql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

func TestGraphQLEndpointAuthMethodBodyLimitAndPrincipalPropagation(t *testing.T) {
	var capturedOrg, capturedUser, capturedKind string
	var readErr error
	spyGraphQL := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := internalgraphql.PrincipalFromContext(r.Context())
		if ok {
			capturedOrg = actor.OrganizationID
			capturedUser = actor.UserID
			capturedKind = actor.Kind
		}
		_, readErr = io.ReadAll(r.Body)
		if readErr != nil {
			var maxBytes *http.MaxBytesError
			if errors.As(readErr, &maxBytes) {
				writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
				return
			}
			writeError(w, http.StatusBadRequest, "bad body")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]string{"__typename": "Query"}})
	})

	cfg := &fakeConfiguration{}
	handler := NewWithGraphQL(&fakeStore{}, &fakeScheduler{}, &fakeVerifier{}, "secret", cfg, nil, spyGraphQL)

	// 1. Unauthenticated request rejected with 401.
	req := httptest.NewRequest(http.MethodPost, "/v1/graphql", strings.NewReader(`{"query":"{__typename}"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated POST /v1/graphql status = %d, want 401", rec.Code)
	}

	// 2. Missing X-Organization-ID rejected with 400.
	req = httptest.NewRequest(http.MethodPost, "/v1/graphql", strings.NewReader(`{"query":"{__typename}"}`))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("X-User-ID", "user_1")
	req.Header.Set("X-Session-ID", "sess_1")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing org header status = %d, want 400", rec.Code)
	}

	// 3. GET /v1/graphql rejected with 405 (POST-only).
	req = httptest.NewRequest(http.MethodGet, "/v1/graphql", nil)
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("X-Organization-ID", "org_1")
	req.Header.Set("X-User-ID", "user_1")
	req.Header.Set("X-Session-ID", "sess_1")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /v1/graphql status = %d, want 405", rec.Code)
	}

	// 4. Forbidden workspace authorization rejected with 403.
	forbiddenHandler := NewWithGraphQL(&fakeStore{}, &fakeScheduler{}, &fakeVerifier{}, "secret", &fakeConfiguration{readError: publishing.ErrForbidden}, nil, spyGraphQL)
	req = httptest.NewRequest(http.MethodPost, "/v1/graphql", strings.NewReader(`{"query":"{__typename}"}`))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("X-Organization-ID", "org_1")
	req.Header.Set("X-User-ID", "user_1")
	req.Header.Set("X-Session-ID", "sess_1")
	rec = httptest.NewRecorder()
	forbiddenHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("forbidden POST /v1/graphql status = %d, want 403", rec.Code)
	}

	// 5. Authenticated request propagates verified principal into GraphQL context.
	req = httptest.NewRequest(http.MethodPost, "/v1/graphql", strings.NewReader(`{"query":"{__typename}"}`))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("X-Organization-ID", "org_alpha")
	req.Header.Set("X-User-ID", "user_alpha")
	req.Header.Set("X-Session-ID", "sess_alpha")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authenticated POST /v1/graphql status = %d body=%s", rec.Code, rec.Body.String())
	}
	if capturedOrg != "org_alpha" || capturedUser != "user_alpha" || capturedKind != "" {
		t.Fatalf("captured principal = (%q, %q, %q), want (org_alpha, user_alpha, \"\")", capturedOrg, capturedUser, capturedKind)
	}

	// 6. Oversized body (> 1 MiB) is rejected by http.MaxBytesReader.
	oversized := bytes.Repeat([]byte("a"), maxGraphQLBodyBytes+1024)
	req = httptest.NewRequest(http.MethodPost, "/v1/graphql", bytes.NewReader(oversized))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("X-Organization-ID", "org_alpha")
	req.Header.Set("X-User-ID", "user_alpha")
	req.Header.Set("X-Session-ID", "sess_alpha")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized POST /v1/graphql status = %d, want 413", rec.Code)
	}

	// 7. When GraphQL handler is nil (default NewWithOnboarding), fails closed with 503.
	unconfigured := NewWithOnboarding(&fakeStore{}, &fakeScheduler{}, &fakeVerifier{}, "secret", cfg, nil)
	req = httptest.NewRequest(http.MethodPost, "/v1/graphql", strings.NewReader(`{"query":"{__typename}"}`))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("X-Organization-ID", "org_alpha")
	req.Header.Set("X-User-ID", "user_alpha")
	req.Header.Set("X-Session-ID", "sess_alpha")
	rec = httptest.NewRecorder()
	unconfigured.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured POST /v1/graphql status = %d, want 503", rec.Code)
	}
}
