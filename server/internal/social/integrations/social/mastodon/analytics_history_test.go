package mastodon

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMastodonAnalyticsHistory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/accounts/verify_credentials":
			_, _ = io.WriteString(w, `{"followers_count":315,"statuses_count":42}`)
		case "/api/v1/accounts/acct-1/statuses":
			_, _ = io.WriteString(w, `[{"id":"st-1","url":"https://mastodon.social/@dev/1","content":"<p>Hello <b>fediverse</b></p>","created_at":"2026-11-22T10:00:00Z","favourites_count":14,"reblogs_count":5,"replies_count":2}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	t.Setenv("MASTODON_URL", srv.URL)
	p := NewForWithClient("mastodon", srv.Client())

	cur, err := p.CurrentMetrics(context.Background(), "acct-1", "tok-123")
	if err != nil {
		t.Fatalf("CurrentMetrics: %v", err)
	}
	if cur["followers"] != 315 || cur["posts"] != 42 {
		t.Fatalf("unexpected current metrics: %+v", cur)
	}

	posts, err := p.PublishedMetrics(context.Background(), "acct-1", "tok-123", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("PublishedMetrics: %v", err)
	}
	if len(posts) != 1 || posts[0].Text != "Hello fediverse" || posts[0].Counters["likes"] != 14 || posts[0].Counters["reposts"] != 5 {
		t.Fatalf("unexpected posts: %+v", posts)
	}
}
