package graphql

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

func TestGlobalIDCodec(t *testing.T) {
	for nodeType, wantTable := range AllowedNodeTypes() {
		rawID := "cuid_test_12345"
		encoded := EncodeGlobalID(nodeType, rawID)
		gotType, gotTable, gotRaw, err := DecodeGlobalID(encoded)
		if err != nil {
			t.Fatalf("DecodeGlobalID(%s): %v", nodeType, err)
		}
		if gotType != nodeType || gotTable != wantTable || gotRaw != rawID {
			t.Fatalf("got (%s, %s, %s), want (%s, %s, %s)", gotType, gotTable, gotRaw, nodeType, wantTable, rawID)
		}
		matchedRaw, err := DecodeGlobalIDFor(nodeType, encoded)
		if err != nil || matchedRaw != rawID {
			t.Fatalf("DecodeGlobalIDFor(%s): raw=%q err=%v", nodeType, matchedRaw, err)
		}
	}

	// Cross-type decode must fail closed.
	campaignID := EncodeGlobalID(NodeCampaign, "cmp_1")
	if _, err := DecodeGlobalIDFor(NodeScheduledPost, campaignID); !errors.Is(err, product.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for mismatched type, got %v", err)
	}

	// Non-opted-in entity types and malformed payloads must be rejected.
	badInputs := []string{
		"",
		"not-valid-base64!!!",
		base64.RawURLEncoding.EncodeToString([]byte("User:user_123")),
		base64.RawURLEncoding.EncodeToString([]byte("Session:sess_123")),
		base64.RawURLEncoding.EncodeToString([]byte("Apikey:key_123")),
		base64.RawURLEncoding.EncodeToString([]byte("Organization:org_123")),
		base64.RawURLEncoding.EncodeToString([]byte("SupportAccessGrant:grant_1")),
		base64.RawURLEncoding.EncodeToString([]byte("ScheduledPost:")),
		base64.RawURLEncoding.EncodeToString([]byte(":raw_only")),
		base64.RawURLEncoding.EncodeToString([]byte("ScheduledPost:has\x00nul")),
		strings.Repeat("a", maxGlobalIDLen+1),
	}
	for _, bad := range badInputs {
		if _, _, _, err := DecodeGlobalID(bad); !errors.Is(err, product.ErrInvalidInput) {
			t.Errorf("DecodeGlobalID(%q) = %v, want ErrInvalidInput", bad, err)
		}
	}
}

func TestNormalizePagination(t *testing.T) {
	intPtr := func(v int) *int { return &v }

	// Default applies bounded first = DefaultPageSize.
	f, l, err := NormalizePagination(nil, nil)
	if err != nil || f == nil || *f != DefaultPageSize || l != nil {
		t.Fatalf("default pagination = (%v, %v, %v), want (%d, nil, nil)", f, l, err, DefaultPageSize)
	}

	// Boundary values succeed.
	for _, n := range []int{0, 1, MaxPageSize} {
		if gf, gl, err := NormalizePagination(intPtr(n), nil); err != nil || *gf != n || gl != nil {
			t.Fatalf("first=%d failed: (%v, %v, %v)", n, gf, gl, err)
		}
		if gf, gl, err := NormalizePagination(nil, intPtr(n)); err != nil || gf != nil || *gl != n {
			t.Fatalf("last=%d failed: (%v, %v, %v)", n, gf, gl, err)
		}
	}

	// Negative, > MaxPageSize, or both first & last must be rejected.
	invalidCases := [][2]*int{
		{intPtr(-1), nil},
		{nil, intPtr(-1)},
		{intPtr(MaxPageSize + 1), nil},
		{nil, intPtr(MaxPageSize + 1)},
		{intPtr(10), intPtr(10)},
	}
	for _, tc := range invalidCases {
		if _, _, err := NormalizePagination(tc[0], tc[1]); !errors.Is(err, product.ErrInvalidInput) {
			t.Errorf("NormalizePagination(%v, %v) = %v, want ErrInvalidInput", tc[0], tc[1], err)
		}
	}
}

func TestPresentErrorMapsDomainErrorsAndSanitizesSQL(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		err      error
		wantCode string
		wantMsg  string
	}{
		{
			name:     "unauthorized",
			err:      publishing.ErrUnauthorized,
			wantCode: "UNAUTHENTICATED",
			wantMsg:  publishing.ErrUnauthorized.Error(),
		},
		{
			name:     "forbidden",
			err:      publishing.ErrForbidden,
			wantCode: "FORBIDDEN",
			wantMsg:  publishing.ErrForbidden.Error(),
		},
		{
			name:     "not found hides raw id",
			err:      &ent.NotFoundError{},
			wantCode: "NOT_FOUND",
			wantMsg:  "resource was not found",
		},
		{
			name:     "conflict",
			err:      publishing.ErrInvalidState,
			wantCode: "CONFLICT",
			wantMsg:  publishing.ErrInvalidState.Error(),
		},
		{
			name:     "invalid input",
			err:      product.ErrInvalidInput,
			wantCode: "BAD_USER_INPUT",
			wantMsg:  product.ErrInvalidInput.Error(),
		},
		{
			name: "prohibited terms",
			err: &product.ProhibitedTermsError{
				Matches: []product.TermMatch{{Term: "Acme", Reason: "Competitor"}},
			},
			wantCode: "CONFLICT",
			wantMsg:  "Acme",
		},
		{
			name:     "raw SQL error sanitized",
			err:      errors.New(`ERROR: relation "secret_table" does not exist (SQLSTATE 42P01)`),
			wantCode: "INTERNAL_SERVER_ERROR",
			wantMsg:  "internal server error",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := PresentError(ctx, tc.err)
			if got == nil {
				t.Fatal("expected non-nil error")
			}
			if got.Extensions["code"] != tc.wantCode {
				t.Fatalf("code = %v, want %q", got.Extensions["code"], tc.wantCode)
			}
			if !strings.Contains(got.Message, tc.wantMsg) {
				t.Fatalf("message = %q, want substring %q", got.Message, tc.wantMsg)
			}
			if strings.Contains(got.Message, "secret_table") || strings.Contains(got.Message, "SQLSTATE") {
				t.Fatalf("raw SQL leaked in error message: %q", got.Message)
			}
		})
	}
}

type noopDriver struct{}

func (noopDriver) Exec(context.Context, string, any, any) error {
	return errors.New("unexpected db exec")
}
func (noopDriver) Query(context.Context, string, any, any) error {
	return errors.New("unexpected db query")
}
func (noopDriver) Tx(context.Context) (dialect.Tx, error) { return nil, errors.New("unexpected db tx") }
func (noopDriver) Close() error                           { return nil }
func (noopDriver) Dialect() string                        { return dialect.Postgres }

type gqlResp struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message    string         `json:"message"`
		Extensions map[string]any `json:"extensions"`
	} `json:"errors"`
}

func execGraphQLHTTP(t *testing.T, h http.Handler, actor *product.Actor, query string, variables map[string]any) (*httptest.ResponseRecorder, gqlResp) {
	t.Helper()
	payload := map[string]any{"query": query}
	if variables != nil {
		payload["variables"] = variables
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/graphql", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if actor != nil {
		req = req.WithContext(WithPrincipal(req.Context(), *actor))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out gqlResp
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func TestHardeningIntrospectionDepthComplexityAndPlayground(t *testing.T) {
	// Missing Driver and SQL fails closed rather than mutating a shared client.
	if _, err := NewServer(Config{}); err == nil {
		t.Fatal("expected NewServer(Config{}) to fail closed when Driver and SQL are nil")
	}

	// Playground is disabled by default.
	if h := DevPlaygroundHandler(Config{}, "/v1/graphql"); h != nil {
		t.Fatal("expected nil playground handler when EnablePlayground is false")
	}
	if h := DevPlaygroundHandler(Config{EnablePlayground: true}, "/v1/graphql"); h == nil {
		t.Fatal("expected non-nil playground handler when EnablePlayground is true")
	}

	actor := &product.Actor{OrganizationID: "org_1", UserID: "user_1", SessionID: "sess_1"}

	// 1. Introspection disabled by default (direct + fragment spread).
	srv, err := NewServer(Config{Driver: noopDriver{}, ComplexityLimit: 50, MaxDepth: 4})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`{ __schema { types { name } } }`,
		`{ __type(name: "ScheduledPost") { name } }`,
		`fragment F on Query { __schema { queryType { name } } } query { ...F }`,
	} {
		_, resp := execGraphQLHTTP(t, srv, actor, q, nil)
		if len(resp.Errors) == 0 || resp.Errors[0].Extensions["code"] != "INTROSPECTION_DISABLED" {
			t.Fatalf("expected INTROSPECTION_DISABLED for %q, got %+v", q, resp.Errors)
		}
	}

	// __typename is NOT blocked by DisableIntrospectionExtension.
	_, typenameResp := execGraphQLHTTP(t, srv, actor, `{ __typename }`, nil)
	if len(typenameResp.Errors) != 0 {
		t.Fatalf("expected __typename to succeed, got errors: %+v", typenameResp.Errors)
	}

	// Opt-in introspection works when EnableIntrospection: true.
	introSrv, err := NewServer(Config{Driver: noopDriver{}, EnableIntrospection: true})
	if err != nil {
		t.Fatal(err)
	}
	_, introResp := execGraphQLHTTP(t, introSrv, actor, `{ __schema { queryType { name } } }`, nil)
	if len(introResp.Errors) != 0 || !strings.Contains(string(introResp.Data), `"Query"`) {
		t.Fatalf("expected opt-in introspection to succeed, data=%s errors=%+v", string(introResp.Data), introResp.Errors)
	}

	// 2. Query depth limit enforced (including through nested edges & fragments).
	deepQuery := `{
		scheduledPosts(first: 1) {
			edges {
				node {
					channelConnection {
						scheduledPosts {
							id
						}
					}
				}
			}
		}
	}`
	_, depthResp := execGraphQLHTTP(t, srv, actor, deepQuery, nil)
	if len(depthResp.Errors) == 0 || depthResp.Errors[0].Extensions["code"] != "QUERY_DEPTH_LIMIT_EXCEEDED" {
		t.Fatalf("expected QUERY_DEPTH_LIMIT_EXCEEDED, got %+v", depthResp.Errors)
	}

	// 3. Query complexity limit enforced.
	lowComplexSrv, err := NewServer(Config{Driver: noopDriver{}, ComplexityLimit: 5, MaxDepth: 10})
	if err != nil {
		t.Fatal(err)
	}
	complexQuery := `{
		a: campaigns(first: 10) { edges { node { id name objective status } } }
		b: releases(first: 10) { edges { node { id title status } } }
	}`
	_, compResp := execGraphQLHTTP(t, lowComplexSrv, actor, complexQuery, nil)
	if len(compResp.Errors) == 0 || compResp.Errors[0].Extensions["code"] != "COMPLEXITY_LIMIT_EXCEEDED" {
		t.Fatalf("expected COMPLEXITY_LIMIT_EXCEEDED, got %+v", compResp.Errors)
	}

	// 4. Missing tenant principal fails closed BEFORE hitting DB driver.
	_, noTenantResp := execGraphQLHTTP(t, srv, nil, `{ campaigns(first: 1) { totalCount } }`, nil)
	if len(noTenantResp.Errors) == 0 || noTenantResp.Errors[0].Extensions["code"] != "UNAUTHENTICATED" {
		t.Fatalf("expected UNAUTHENTICATED without principal, got %+v", noTenantResp.Errors)
	}

	// 5. GET transport is NOT enabled (POST-only).
	getReq := httptest.NewRequest(http.MethodGet, "/v1/graphql?query=%7B__typename%7D", nil)
	getRec := httptest.NewRecorder()
	srv.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusBadRequest || !strings.Contains(getRec.Body.String(), "transport not supported") {
		t.Fatalf("expected GET to be rejected with transport not supported, got status %d body=%s", getRec.Code, getRec.Body.String())
	}
}
