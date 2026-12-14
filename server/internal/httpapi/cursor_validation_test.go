package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/paging"
)

func TestIsValidPaginationCursor(t *testing.T) {
	codec, err := paging.NewCodec([]byte("httpapi-cursor-test-secret-0123456789"))
	if err != nil {
		t.Fatalf("new codec: %v", err)
	}
	signed, err := codec.Encode("created_at", paging.Desc, paging.NewTimeKey(time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC), "cmxn0123456789abcdefghijk"))
	if err != nil {
		t.Fatalf("encode signed cursor: %v", err)
	}
	if len(signed) <= 128 {
		t.Fatalf("expected signed cursor > 128 bytes to exercise audit cap, got len=%d", len(signed))
	}

	cases := []struct {
		name   string
		cursor string
		want   bool
	}{
		{name: "empty", cursor: "", want: true},
		{name: "legacy cuid", cursor: "cmxn0123456789abcdefghijk", want: true},
		{name: "legacy uuid", cursor: "550e8400-e29b-41d4-a716-446655440000", want: true},
		{name: "signed v1 opaque cursor", cursor: signed, want: true},
		{name: "malformed v1 missing signature", cursor: "v1.abc", want: false},
		{name: "malformed v1 invalid charset", cursor: "v1.abc!.def", want: false},
		{name: "oversized v1 cursor", cursor: "v1." + strings.Repeat("a", 510) + ".sig", want: false},
		{name: "invalid raw string", cursor: "bad cursor with spaces", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isValidPaginationCursor(tc.cursor); got != tc.want {
				t.Fatalf("isValidPaginationCursor(%q) = %v, want %v", tc.cursor, got, tc.want)
			}
		})
	}
}

func TestListAuditLogsAndListCampaignsAcceptSignedV1Cursor(t *testing.T) {
	codec, err := paging.NewCodec([]byte("httpapi-cursor-test-secret-0123456789"))
	if err != nil {
		t.Fatal(err)
	}
	signed, err := codec.Encode("created_at", paging.Desc, paging.NewTimeKey(time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC), "cmxn0123456789abcdefghijk"))
	if err != nil {
		t.Fatal(err)
	}

	// Rejecting oversized (>512) cursor in listAuditLogs returns 400 before touching configuration.
	srv := &Server{}
	req := httptest.NewRequest(http.MethodGet, "/api/audit-logs?limit=25&cursor="+url.QueryEscape(strings.Repeat("a", maxOpaqueCursorLength+1)), nil)
	rec := httptest.NewRecorder()
	srv.listAuditLogs(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized audit cursor status = %d, want 400", rec.Code)
	}

	// Malformed v1 cursor in listCampaigns returns 400 before touching configuration.
	reqBadCamp := httptest.NewRequest(http.MethodGet, "/api/campaigns?limit=25&cursor="+url.QueryEscape("v1.bad!"), nil)
	recBadCamp := httptest.NewRecorder()
	srv.listCampaigns(recBadCamp, reqBadCamp)
	if recBadCamp.Code != http.StatusBadRequest {
		t.Fatalf("malformed campaign cursor status = %d, want 400", recBadCamp.Code)
	}

	// Valid signed v1 cursor passes HTTP query validation for both campaigns and audit limits.
	if len(signed) > maxOpaqueCursorLength || !isValidPaginationCursor(signed) {
		t.Fatalf("signed cursor rejected by HTTP validation: len=%d", len(signed))
	}
}
