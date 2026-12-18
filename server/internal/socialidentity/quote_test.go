package socialidentity

import "testing"

func TestBlueskyQuoteReference(t *testing.T) {
	for _, ref := range []string{"https://bsky.app/profile/alice.bsky.social/post/3key", "at://did:plc:abcdefghijklmnopqrstuvwx/app.bsky.feed.post/3key"} {
		if _, err := BlueskyPostURI(ref); err != nil {
			t.Fatal(err)
		}
	}
	for _, ref := range []string{"https://bsky.app.evil/profile/alice.bsky.social/post/key", "https://user@bsky.app/profile/alice.bsky.social/post/key", "at://did:plc:short/app.bsky.feed.post/key", "at://alice.bsky.social/app.bsky.graph.list/key", "at://alice.bsky.social/app.bsky.feed.post/.."} {
		if _, err := BlueskyPostURI(ref); err == nil {
			t.Fatalf("accepted %s", ref)
		}
	}
}

func TestValidQuoteTarget(t *testing.T) {
	for _, tc := range []struct {
		platform, remote string
		valid            bool
	}{
		{"x", "19000000000123", true}, {"x", "not-received", false},
		{"threads", "120", true}, {"threads", "https://threads.net/@hello/post/code", false},
		{"linkedin-page", "urn:li:share:1234", true}, {"linkedin", "urn:li:organization:1", false},
		{"mastodon-custom", "https://example.social/@ada/123", true}, {"mastodon", "123", false},
		{"bluesky", "at://ada.bsky.social/app.bsky.feed.post/abc", true}, {"bluesky", "did:plc:xyz", false},
		{"unknown", "123", false},
	} {
		if ValidQuoteTarget(tc.platform, tc.remote) != tc.valid {
			t.Errorf("%s: %s", tc.platform, tc.remote)
		}
	}
}
