package pinterest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/integrations"
)

func TestPinterestVideoPinUsesMediaThumbnailAndStripsSignedQuery(t *testing.T) {
	var (
		uploadedMultipart string
		pinCreateBody     map[string]any
		srvURL            string
	)
	p, server := setup(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/provider-media/clip.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("fake-mp4-video-data"))
		case r.URL.Path == "/v5/media" && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"media_id":          "vid-999",
				"upload_url":        srvURL + "/s3-upload",
				"upload_parameters": map[string]string{"key": "uploads/video"},
			})
		case r.URL.Path == "/s3-upload" && r.Method == http.MethodPost:
			raw, _ := io.ReadAll(r.Body)
			uploadedMultipart = string(raw)
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/v5/media/vid-999" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "succeeded"})
		case r.URL.Path == "/v5/pins" && r.Method == http.MethodPost:
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &pinCreateBody)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "pin-42"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusNotFound)
		}
	})
	srvURL = server.URL
	settings, _ := json.Marshal(map[string]any{"board": "123456", "title": "Release Demo"})
	pending, err := p.PostPending(context.Background(), "u1", "tok", []integrations.PostDetails{{
		ID:       "p1",
		Message:  "Check out the demo",
		Settings: settings,
		Media: []integrations.MediaContent{{
			Type:      "video",
			Path:      server.URL + "/provider-media/clip.mp4?token=secret-query-token",
			Thumbnail: server.URL + "/provider-media/cover.jpg?token=cover-tok",
		}},
	}}, nil)
	if err != nil {
		t.Fatalf("PostPending failed: %v", err)
	}
	if strings.Contains(uploadedMultipart, "secret-query-token") {
		t.Fatalf("signed query token leaked into S3 upload filename: %s", uploadedMultipart)
	}
	if !strings.Contains(uploadedMultipart, `filename="clip.mp4"`) {
		t.Fatalf("expected clean clip.mp4 filename, got: %s", uploadedMultipart)
	}
	// Run arm -> witness -> finalize handshake.
	armed, err := p.FinalizePost(context.Background(), "tok", pending[0].PendingData, nil)
	if err != nil || armed.Status != "pending" {
		t.Fatalf("arm step failed: %+v %v", armed, err)
	}
	checked, err := p.CheckPostStatus(context.Background(), "tok", armed.PendingData, nil)
	if err != nil || checked.Status != "ready" {
		t.Fatalf("check step failed: %+v %v", checked, err)
	}
	done, err := p.FinalizePost(context.Background(), "tok", checked.PendingData, nil)
	if err != nil || done.Status != "completed" || done.PostID != "pin-42" {
		t.Fatalf("finalize step failed: %+v %v", done, err)
	}
	ms := pinCreateBody["media_source"].(map[string]any)
	if ms["source_type"] != "video_id" || ms["media_id"] != "vid-999" || ms["cover_image_url"] != server.URL+"/provider-media/cover.jpg?token=cover-tok" {
		t.Fatalf("unexpected pin media_source: %+v", ms)
	}
}
