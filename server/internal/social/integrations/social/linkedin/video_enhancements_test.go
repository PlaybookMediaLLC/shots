package linkedin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/integrations"
)

func TestLinkedInVideoMultipartThumbnailAndCaptions(t *testing.T) {
	t.Setenv("DISABLE_SSRF_PROTECTION", "true")
	var (
		initReq       map[string]any
		part1Bytes    []byte
		part2Bytes    []byte
		thumbReceived []byte
		thumbHeader   string
		captionBody   string
		finalizeReq   map[string]any
	)

	// Distinct byte contents per part ensure part 2 never re-uploads part 1.
	part1Expected := bytes.Repeat([]byte("A"), 512)
	part2Expected := bytes.Repeat([]byte("B"), 512)
	videoBytes := append(append([]byte{}, part1Expected...), part2Expected...)
	thumbBytes := []byte("fake-jpeg-thumbnail-bytes")
	srtBytes := []byte("1\n00:00:00,000 --> 00:00:02,000\nHello from Shots!\n")

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/media/video.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			if rng := r.Header.Get("Range"); rng != "" {
				if strings.HasPrefix(rng, "bytes=0-511") {
					w.Header().Set("Content-Range", "bytes 0-511/1024")
					w.WriteHeader(http.StatusPartialContent)
					_, _ = w.Write(videoBytes[0:512])
				} else {
					w.Header().Set("Content-Range", "bytes 512-1023/1024")
					w.WriteHeader(http.StatusPartialContent)
					_, _ = w.Write(videoBytes[512:1024])
				}
				return
			}
			w.Header().Set("Content-Length", "1024")
			_, _ = w.Write(videoBytes)
		case r.URL.Path == "/media/thumb.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(thumbBytes)
		case r.URL.Path == "/media/captions.srt":
			w.Header().Set("Content-Type", "application/x-subrip")
			_, _ = w.Write(srtBytes)
		case r.URL.Path == "/rest/videos" && r.URL.Query().Get("action") == "initializeUpload":
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &initReq)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": map[string]any{
					"video":              "urn:li:video:123",
					"uploadToken":        "tok-xyz",
					"thumbnailUploadUrl": server.URL + "/upload/thumb",
					"captionsUploadUrl":  server.URL + "/upload/captions",
					"uploadInstructions": []map[string]any{
						{"uploadUrl": server.URL + "/upload/part1", "firstByte": 0, "lastByte": 511},
						{"uploadUrl": server.URL + "/upload/part2", "firstByte": 512, "lastByte": 1023},
					},
				},
			})
		case r.URL.Path == "/upload/part1":
			part1Bytes, _ = io.ReadAll(r.Body)
			w.Header().Set("etag", `"etag-1"`)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/upload/part2":
			part2Bytes, _ = io.ReadAll(r.Body)
			w.Header().Set("etag", `"etag-2"`)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/upload/thumb":
			thumbHeader = r.Header.Get("media-type-family")
			thumbReceived, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusCreated)
		case r.URL.Path == "/upload/captions":
			raw, _ := io.ReadAll(r.Body)
			captionBody = string(raw)
			w.WriteHeader(http.StatusCreated)
		case r.URL.Path == "/rest/videos" && r.URL.Query().Get("action") == "finalizeUpload":
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &finalizeReq)
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	prevAPI := APIURL
	APIURL = server.URL
	defer func() { APIURL = prevAPI }()

	p := New()
	responses, err := p.PostPendingAs(context.Background(), "person-1", "token-1", []integrations.PostDetails{{
		ID:      "post-1",
		Message: "Demo video",
		Media: []integrations.MediaContent{{
			Type:      "video",
			Path:      server.URL + "/media/video.mp4",
			Thumbnail: server.URL + "/media/thumb.jpg",
			Captions:  []integrations.CaptionTrack{{Path: server.URL + "/media/captions.srt", Language: "en", Format: "srt"}},
		}},
	}}, Personal)
	if err != nil {
		t.Fatalf("PostPendingAs failed: %v", err)
	}
	if len(responses) != 1 || responses[0].Status != "pending" {
		t.Fatalf("unexpected responses: %+v", responses)
	}
	reqInner := initReq["initializeUploadRequest"].(map[string]any)
	if reqInner["uploadThumbnail"] != true || reqInner["uploadCaptions"] != true {
		t.Fatalf("expected uploadThumbnail & uploadCaptions true, got %+v", reqInner)
	}
	if !bytes.Equal(part1Bytes, part1Expected) || !bytes.Equal(part2Bytes, part2Expected) {
		t.Fatalf("part byte mismatch: len1=%d len2=%d", len(part1Bytes), len(part2Bytes))
	}
	if thumbHeader != "STILLIMAGE" || !bytes.Equal(thumbReceived, thumbBytes) {
		t.Fatalf("thumbnail upload mismatch: header=%q bytes=%q", thumbHeader, string(thumbReceived))
	}
	if !strings.Contains(captionBody, `"format":"SRT"`) || !strings.Contains(captionBody, "Hello from Shots!") {
		t.Fatalf("caption multipart body missing SRT metadata or content: %s", captionBody)
	}
	finInner := finalizeReq["finalizeUploadRequest"].(map[string]any)
	if finInner["uploadToken"] != "tok-xyz" {
		t.Fatalf("expected uploadToken tok-xyz in finalizeUploadRequest, got %+v", finInner)
	}
	parts := finInner["uploadedPartIds"].([]any)
	if len(parts) != 2 || parts[0] != `"etag-1"` || parts[1] != `"etag-2"` {
		t.Fatalf("expected ordered part etags, got %+v", parts)
	}
}

func TestLinkedInVideoRefusesMissingThumbnailURLOrNegativeByteRange(t *testing.T) {
	t.Setenv("DISABLE_SSRF_PROTECTION", "true")
	mode := "missing-thumb"
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/media/video.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			if r.Header.Get("Range") != "" {
				w.Header().Set("Content-Range", "bytes 0-15/16")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(bytes.Repeat([]byte("X"), 16))
				return
			}
			w.Header().Set("Content-Length", "16")
			_, _ = w.Write(bytes.Repeat([]byte("X"), 16))
		case r.URL.Path == "/upload/part1":
			w.Header().Set("etag", `"e1"`)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/rest/videos" && r.URL.Query().Get("action") == "initializeUpload":
			instructions := []map[string]any{{"uploadUrl": server.URL + "/upload/part1", "firstByte": 0, "lastByte": 15}}
			if mode == "negative-range" {
				instructions = []map[string]any{{"uploadUrl": server.URL + "/upload/part1", "firstByte": -5, "lastByte": 10}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": map[string]any{
					"video":              "urn:li:video:err",
					"uploadToken":        "tok",
					"uploadInstructions": instructions,
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	prevAPI := APIURL
	APIURL = server.URL
	defer func() { APIURL = prevAPI }()

	p := New()
	_, err := p.PostPendingAs(context.Background(), "person-1", "token-1", []integrations.PostDetails{{
		ID: "p1", Message: "Missing thumb URL",
		Media: []integrations.MediaContent{{Type: "video", Path: server.URL + "/media/video.mp4", Thumbnail: server.URL + "/media/thumb.jpg"}},
	}}, Personal)
	if err == nil || !strings.Contains(err.Error(), "thumbnail upload URL") {
		t.Fatalf("expected missing thumbnail upload URL refusal, got %v", err)
	}

	mode = "negative-range"
	_, err = p.PostPendingAs(context.Background(), "person-1", "token-1", []integrations.PostDetails{{
		ID: "p2", Message: "Negative byte range",
		Media: []integrations.MediaContent{{Type: "video", Path: server.URL + "/media/video.mp4"}},
	}}, Personal)
	if err == nil || !strings.Contains(err.Error(), "byte range") {
		t.Fatalf("expected invalid byte range refusal, got %v", err)
	}
}
