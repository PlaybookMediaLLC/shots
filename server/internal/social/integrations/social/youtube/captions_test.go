package youtube

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestInsertCaptionUploadsMultipartTrack(t *testing.T) {
	var (
		gotAuth        string
		gotContentType string
		gotBody        string
		gotQuery       string
	)
	srt := "1\n00:00:00,000 --> 00:00:03,000\nWelcome to Shots\n"
	p, server := setup(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/captions.srt":
			w.Header().Set("Content-Type", "application/x-subrip")
			_, _ = w.Write([]byte(srt))
		case "/empty.srt":
			w.Header().Set("Content-Type", "application/x-subrip")
			w.WriteHeader(http.StatusOK)
		case "/missing.srt":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("not found"))
		case "/upload/youtube/v3/captions":
			gotAuth = r.Header.Get("Authorization")
			gotContentType = r.Header.Get("Content-Type")
			gotQuery = r.URL.RawQuery
			raw, _ := io.ReadAll(r.Body)
			gotBody = string(raw)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "cap-789"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusNotFound)
		}
	})

	id, err := p.InsertCaption(context.Background(), "yt-token", "vid-123", server.URL+"/captions.srt", "en", "")
	if err != nil {
		t.Fatalf("InsertCaption failed: %v", err)
	}
	if id != "cap-789" {
		t.Fatalf("expected caption id cap-789, got %q", id)
	}
	if gotAuth != "Bearer yt-token" || !strings.HasPrefix(gotContentType, "multipart/related; boundary=") {
		t.Fatalf("unexpected headers auth=%q content-type=%q", gotAuth, gotContentType)
	}
	if strings.Contains(gotContentType, "shots_youtube_caption_boundary") {
		t.Fatalf("expected random multipart boundary, got static boundary: %q", gotContentType)
	}
	if !strings.Contains(gotQuery, "part=snippet") || !strings.Contains(gotQuery, "uploadType=multipart") {
		t.Fatalf("unexpected query: %q", gotQuery)
	}
	if !strings.Contains(gotBody, `"videoId":"vid-123"`) || !strings.Contains(gotBody, `"language":"en"`) ||
		!strings.Contains(gotBody, `"name":"EN"`) || !strings.Contains(gotBody, "Welcome to Shots") {
		t.Fatalf("unexpected caption multipart payload: %s", gotBody)
	}

	if _, err := p.InsertCaption(context.Background(), "yt-token", "vid-123", server.URL+"/empty.srt", "en", "English"); err == nil {
		t.Fatal("expected error for 0-byte caption track")
	}
	if _, err := p.InsertCaption(context.Background(), "yt-token", "vid-123", server.URL+"/missing.srt", "en", "English"); err == nil {
		t.Fatal("expected error for 404 caption fetch")
	}
}
