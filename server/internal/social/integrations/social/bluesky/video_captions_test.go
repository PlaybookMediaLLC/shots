package bluesky

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/integrations"
)

func TestVideoUploadAttachesWebVTTCaptionsAndAspectRatio(t *testing.T) {
	f := newFakePDS(t)

	var mu sync.Mutex
	var uploadedBlobTypes []string
	f.override = func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/xrpc/com.atproto.repo.uploadBlob":
			mu.Lock()
			uploadedBlobTypes = append(uploadedBlobTypes, r.Header.Get("Content-Type"))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"blob":{"$type":"blob","ref":{"$link":"bafkcaption"},"mimeType":"text/vtt","size":42}}`))
			return true
		case "/media/en.vtt":
			w.Header().Set("Content-Type", "text/vtt")
			_, _ = w.Write([]byte("WEBVTT\n\n00:00:00.000 --> 00:00:02.000\nHello world\n"))
			return true
		case "/media/huge.vtt":
			w.Header().Set("Content-Type", "text/vtt")
			_, _ = w.Write([]byte("WEBVTT\n\n" + strings.Repeat("A", 21_000)))
			return true
		case "/media/bad.srt":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("1\n00:00:00,000 --> 00:00:02,000\nNot VTT\n"))
			return true
		default:
			return false
		}
	}

	p := newProvider(f.Client())
	integration := f.integration(t, "app-password")
	posts := []integrations.PostDetails{{
		ID:      "p1",
		Message: "Demo with captions",
		Media: []integrations.MediaContent{{
			Type:   "video",
			Path:   f.URL + "/media/video.mp4",
			Alt:    "Product walkthrough",
			Width:  1080,
			Height: 1920,
			Captions: []integrations.CaptionTrack{{
				Language: "en",
				Path:     f.URL + "/media/en.vtt",
			}},
		}},
	}}

	if _, err := p.Post(context.Background(), integration.InternalID, "", posts, integration); err != nil {
		t.Fatalf("Post with WebVTT caption failed: %v", err)
	}
	if len(uploadedBlobTypes) != 1 || uploadedBlobTypes[0] != "text/vtt" {
		t.Fatalf("expected 1 text/vtt blob upload, got %v", uploadedBlobTypes)
	}
	if len(f.records) != 1 {
		t.Fatalf("expected 1 created record, got %d", len(f.records))
	}
	record := f.records[0]["record"].(map[string]any)
	embed := record["embed"].(map[string]any)
	if embed["alt"] != "Product walkthrough" {
		t.Fatalf("expected alt Product walkthrough, got %#v", embed["alt"])
	}
	captions, ok := embed["captions"].([]any)
	if !ok || len(captions) != 1 {
		t.Fatalf("expected 1 caption on video embed, got %#v", embed["captions"])
	}
	cap0 := captions[0].(map[string]any)
	if cap0["lang"] != "en" {
		t.Fatalf("expected caption lang en, got %#v", cap0["lang"])
	}
	fileRef := cap0["file"].(map[string]any)["ref"].(map[string]any)
	if fileRef["$link"] != "bafkcaption" {
		t.Fatalf("expected caption blob link bafkcaption, got %#v", fileRef)
	}
	ar, ok := embed["aspectRatio"].(map[string]any)
	if !ok || ar["width"].(float64) != 1080 || ar["height"].(float64) != 1920 {
		t.Fatalf("expected aspectRatio 1080x1920, got %#v", embed["aspectRatio"])
	}

	// Non-WebVTT caption track must be refused.
	badPosts := []integrations.PostDetails{{
		ID:      "p2",
		Message: "Bad caption",
		Media: []integrations.MediaContent{{
			Type: "video",
			Path: f.URL + "/media/video.mp4",
			Captions: []integrations.CaptionTrack{{
				Language: "en",
				Path:     f.URL + "/media/bad.srt",
			}},
		}},
	}}
	_, err := p.Post(context.Background(), integration.InternalID, "", badPosts, integration)
	if err == nil || !strings.Contains(err.Error(), "WebVTT") {
		t.Fatalf("expected WebVTT validation error, got %v", err)
	}

	// Oversized (>20 KB) WebVTT caption track must be refused.
	hugePosts := []integrations.PostDetails{{
		ID:      "p3",
		Message: "Oversized caption",
		Media: []integrations.MediaContent{{
			Type: "video",
			Path: f.URL + "/media/video.mp4",
			Captions: []integrations.CaptionTrack{{
				Language: "en",
				Path:     f.URL + "/media/huge.vtt",
			}},
		}},
	}}
	if _, err := p.Post(context.Background(), integration.InternalID, "", hugePosts, integration); err == nil {
		t.Fatal("expected error for >20 KB Bluesky WebVTT track")
	}

	// More than 20 caption tracks must be refused.
	tooMany := make([]integrations.CaptionTrack, 21)
	for i := range tooMany {
		tooMany[i] = integrations.CaptionTrack{Language: "en", Path: f.URL + "/media/en.vtt"}
	}
	manyPosts := []integrations.PostDetails{{
		ID:      "p4",
		Message: "Too many tracks",
		Media:   []integrations.MediaContent{{Type: "video", Path: f.URL + "/media/video.mp4", Captions: tooMany}},
	}}
	if _, err := p.Post(context.Background(), integration.InternalID, "", manyPosts, integration); err == nil || !strings.Contains(err.Error(), "20") {
		t.Fatalf("expected 20-track limit error, got %v", err)
	}
}
