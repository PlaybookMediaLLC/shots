package bluesky

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBlueskyAnalyticsHistory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xrpc/app.bsky.actor.getProfile":
			_, _ = io.WriteString(w, `{"followersCount":420,"postsCount":88}`)
		case "/xrpc/app.bsky.feed.getAuthorFeed":
			_, _ = io.WriteString(w, `{"feed":[{"post":{"uri":"at://did:plc:abc/app.bsky.feed.post/3kxyz","author":{"did":"did:plc:abc","handle":"builder.bsky.social"},"record":{"text":"Shipped v2","createdAt":"2026-11-20T14:00:00Z"},"likeCount":19,"replyCount":4,"repostCount":3,"quoteCount":2}}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	orig := publicAnalyticsAPI
	publicAnalyticsAPI = srv.URL
	defer func() { publicAnalyticsAPI = orig }()

	p := newProvider(srv.Client())
	cur, err := p.CurrentMetrics(context.Background(), "did:plc:abc", "")
	if err != nil {
		t.Fatalf("CurrentMetrics: %v", err)
	}
	if cur["followers"] != 420 || cur["posts"] != 88 {
		t.Fatalf("unexpected current metrics: %+v", cur)
	}

	posts, err := p.PublishedMetrics(context.Background(), "did:plc:abc", "", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("PublishedMetrics: %v", err)
	}
	if len(posts) != 1 || posts[0].Counters["likes"] != 19 || posts[0].Counters["replies"] != 4 || posts[0].URL != "https://bsky.app/profile/builder.bsky.social/post/3kxyz" {
		t.Fatalf("unexpected posts: %+v", posts)
	}
}
