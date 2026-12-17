package socialidentity

import (
	"errors"
	"strings"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/helpers"
)

func TestXContentUsesVerifiedLimitsWithoutChangingContent(t *testing.T) {
	standard := XStandardPostLimits("read-write", nil)
	for _, text := range []string{strings.Repeat("a", 281), "bad\ufefftext", string([]byte{0xff}), strings.Repeat("example.com ", 12)} {
		if CheckXText(standard, text, nil) == nil {
			t.Fatalf("invalid X text accepted: %q", text)
		}
	}
	for _, text := range []string{"", strings.Repeat("e\u0301", 280), strings.Repeat("🇫🇷", 140), strings.Repeat("a", 280)} {
		if err := CheckXText(standard, text, nil); err != nil {
			t.Fatalf("valid X text refused: %v", err)
		}
	}
	basic := "Basic"
	premium := XVerifiedAccountLimits("read-write", &basic)
	if CheckXText(premium, strings.Repeat("a", 25000), nil) != nil || CheckXText(premium, strings.Repeat("a", 25001), nil) == nil || premium.Articles == nil || *premium.Articles {
		t.Fatal("long posts and Articles must be independent")
	}
	// Text that fits, refused only because its count's budget is spent, with a
	// sentence that still matches the error the publisher retries.
	if err := CheckXText(premium, "see https://a.co/x", helpers.NewScanBudget(0)); !errors.Is(err, helpers.ErrTextTooComplex) ||
		err.Error() != "The X post is too long or too complex to count. Shorten it." {
		t.Fatalf("text too complex to count: %v", err)
	}
	for _, media := range [][]XMedia{
		{{MIME: "image/png", Bytes: 5000001}},
		{{MIME: "image/gif", Bytes: 1}, {MIME: "image/png", Bytes: 1}},
		{{MIME: "video/mp4", Bytes: 1}},
		{{MIME: "image/svg+xml", Bytes: 1}},
		{{MIME: "image/png", Bytes: 0}},
		make([]XMedia, 21),
	} {
		if CheckXMedia(standard, media) == nil {
			t.Fatalf("unsupported selection accepted: %+v", media)
		}
	}
	if CheckXMedia(standard, []XMedia{{MIME: "image/png", Bytes: 5000000}, {MIME: "image/webp", Bytes: 1}}) != nil || CheckXMedia(standard, []XMedia{{MIME: "image/gif", Bytes: 15000000}}) != nil {
		t.Fatal("supported original images refused")
	}
	// A verified account's video allowance bounds the recorded length; an unknown length is left to the publisher.
	none := "None"
	twenty := XVerifiedAccountLimits("read-write", &none)
	if CheckXMedia(twenty, []XMedia{{MIME: "video/mp4", Bytes: 1, DurationMs: 1_200_000}}) != nil ||
		CheckXMedia(twenty, []XMedia{{MIME: "video/mp4", Bytes: 1}}) != nil ||
		CheckXMedia(twenty, []XMedia{{MIME: "video/mp4", Bytes: 1, DurationMs: 1_200_001}}) == nil {
		t.Fatal("video length was not checked against the account allowance")
	}
	// The composer repeats these words (clients/apps/web/lib/write/batch.ts, publication.ts).
	if err := CheckXMedia(twenty, []XMedia{{MIME: "video/mp4", Bytes: 1, DurationMs: 1_200_999}}); err == nil ||
		err.Error() != "This X account takes videos up to 20 minutes; this one is 20:01. Trim it before scheduling." {
		t.Fatalf("over-length wording: %v", err)
	}
	if err := CheckXMedia(XStandardPostLimits("read-write", nil), []XMedia{{MIME: "video/mp4", Bytes: 1}}); err == nil ||
		err.Error() != "Reconnect X to verify this account's video limits." {
		t.Fatalf("unverified wording: %v", err)
	}
}

func TestXPhotoLimitAcrossStoredCapabilities(t *testing.T) {
	photos := make([]XMedia, 21)
	for i := range photos {
		photos[i] = XMedia{MIME: "image/jpeg", Bytes: 1}
	}
	for _, n := range []int{4, 20} {
		caps := XStandardPostLimits("read-write", nil)
		caps.MaxImages = n
		if err := CheckXMedia(caps, photos[:20]); err != nil {
			t.Fatal(n, err)
		}
		if err := CheckXMedia(caps, photos); err == nil {
			t.Fatal("accepted 21 photos", n)
		}
		photos[19].Bytes = 5000001
		if err := CheckXMedia(caps, photos[:20]); err == nil {
			t.Fatal("last photo was not checked")
		}
		photos[19].Bytes = 1
	}
}

func TestMixedXMediaNeedsGrantAndChecksEveryItem(t *testing.T) {
	tier := "None"
	caps := XVerifiedAccountLimits("read-write", &tier)
	files := []XMedia{{MIME: "image/gif", Bytes: 10}, {MIME: "image/png", Bytes: 10}, {MIME: "video/mp4", Bytes: 100, DurationMs: 1000}}
	t.Setenv("PLATFORM_X_MIXED_MEDIA_ENABLED", "true")
	if err := CheckXMedia(caps, files); err != nil {
		t.Fatal(err)
	}
	for _, extra := range []XMedia{files[0], files[2]} {
		if err := CheckXMedia(caps, append(files, extra)); err == nil {
			t.Fatalf("mixed media bypassed the %s count", extra.MIME)
		}
	}
	files[2].DurationMs = 1200001
	if CheckXMedia(caps, files) == nil {
		t.Fatal("overlong video allowed")
	}
	files[2].DurationMs = 1000
	t.Setenv("PLATFORM_X_MIXED_MEDIA_ENABLED", "false")
	if CheckXMedia(caps, files) == nil {
		t.Fatal("revoked grant still works")
	}
}
