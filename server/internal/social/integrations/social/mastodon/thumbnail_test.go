package mastodon

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/temporalx"
)

func TestUploadFileWithThumbnailSendsThumbnailPart(t *testing.T) {
	t.Setenv("DISABLE_SSRF_PROTECTION", "true")

	expectedThumb := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10}
	var gotFile, gotDesc string
	var gotThumb []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files/demo.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("MP4BYTES"))
		case "/files/thumb.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(expectedThumb)
		case "/files/empty.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.WriteHeader(http.StatusOK)
		case "/files/missing.jpg":
			w.WriteHeader(http.StatusNotFound)
		case "/api/v1/media":
			body, _ := io.ReadAll(r.Body)
			if int64(len(body)) != r.ContentLength {
				t.Errorf("Content-Length mismatch: header=%d actual=%d", r.ContentLength, len(body))
				w.WriteHeader(400)
				return
			}
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("ParseMultipartForm: %v", err)
				w.WriteHeader(400)
				return
			}
			f, _, err := r.FormFile("file")
			if err != nil {
				t.Errorf("missing file part: %v", err)
				w.WriteHeader(400)
				return
			}
			fb, _ := io.ReadAll(f)
			gotFile = string(fb)

			tf, _, err := r.FormFile("thumbnail")
			if err != nil {
				t.Errorf("missing thumbnail part: %v", err)
				w.WriteHeader(400)
				return
			}
			gotThumb, _ = io.ReadAll(tf)
			gotDesc = r.FormValue("description")

			w.WriteHeader(202)
			_, _ = w.Write([]byte(`{"id":"m-video-1"}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	p := New()
	id, err := p.UploadFileWithThumbnail(
		context.Background(),
		srv.URL,
		srv.URL+"/files/demo.mp4",
		"tok",
		"Demo clip",
		srv.URL+"/files/thumb.jpg",
	)
	if err != nil {
		t.Fatalf("UploadFileWithThumbnail failed: %v", err)
	}
	if id != "m-video-1" {
		t.Fatalf("expected media id m-video-1, got %q", id)
	}
	if gotFile != "MP4BYTES" {
		t.Fatalf("expected file bytes MP4BYTES, got %q", gotFile)
	}
	if !bytes.Equal(gotThumb, expectedThumb) || gotDesc != "Demo clip" {
		t.Fatalf("unexpected thumbnail=%x or desc=%q", gotThumb, gotDesc)
	}

	// Permanent 404 or 0-byte thumbnail must fail immediately as non-retryable BadBody.
	for _, path := range []string{"/files/missing.jpg", "/files/empty.jpg"} {
		_, err := p.UploadFileWithThumbnail(context.Background(), srv.URL, srv.URL+"/files/demo.mp4", "tok", "Demo", srv.URL+path)
		if err == nil || temporalx.FailureType(err) != temporalx.TypeBadBody {
			t.Fatalf("%s: expected non-retryable BadBody, got %v (type=%s)", path, err, temporalx.FailureType(err))
		}
	}
}

func TestStreamingUploadClientClearsShortTimeoutWithoutMutatingBase(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		time.Sleep(80 * time.Millisecond)
		w.WriteHeader(202)
		_, _ = w.Write([]byte(`{"id":"m-slow-1"}`))
	}))
	defer srv.Close()

	calledRedirect := false
	custom := &http.Client{
		Transport: srv.Client().Transport,
		Timeout:   25 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			calledRedirect = true
			return http.ErrUseLastResponse
		},
	}
	client := streamingUploadClient(custom)
	if client.Timeout != 0 {
		t.Fatalf("expected streaming client Timeout=0, got %v", client.Timeout)
	}
	if custom.Timeout != 25*time.Millisecond {
		t.Fatalf("expected original custom.Timeout to remain 25ms, got %v", custom.Timeout)
	}
	if client.CheckRedirect == nil {
		t.Fatal("expected CheckRedirect to be preserved")
	}
	_ = client.CheckRedirect(nil, nil)
	if !calledRedirect {
		t.Fatal("expected copied CheckRedirect to be called")
	}

	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/api/v1/media", strings.NewReader("SLOWMP4"))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("expected streaming upload to outlive short Client.Timeout, got %v", err)
	}
	res.Body.Close()
	if res.StatusCode != 202 {
		t.Fatalf("expected 202, got %d", res.StatusCode)
	}
}
