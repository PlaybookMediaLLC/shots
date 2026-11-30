package videoprocessing

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/medialimits"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/mediavideo"
)

func TestVideoRecipeValidate(t *testing.T) {
	valid := &VideoRecipe{
		Segments:    []ClipSegment{{StartMs: 0, EndMs: 1500}, {StartMs: 2500, EndMs: 4000}},
		RotationDeg: 90,
		Crop:        &CropRect{X: 0.1, Y: 0.1, W: 0.8, H: 0.8},
		Reframe:     &ReframeSpec{TargetWidth: 1080, TargetHeight: 1920, Mode: "blur_pad", FocusX: 0.5, FocusY: 0.5, PadColor: "#112233"},
		Audio:       &AudioRecipe{GainDB: 3, FadeInMs: 200, FadeOutMs: 300, NormalizeLoudness: true},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid recipe to pass, got %v", err)
	}

	invalidCases := []struct {
		name   string
		recipe *VideoRecipe
	}{
		{"negative segment", &VideoRecipe{Segments: []ClipSegment{{StartMs: -1, EndMs: 1000}}}},
		{"empty segment", &VideoRecipe{Segments: []ClipSegment{{StartMs: 1000, EndMs: 1000}}}},
		{"bad rotation", &VideoRecipe{RotationDeg: 45}},
		{"crop out of bounds", &VideoRecipe{Crop: &CropRect{X: 0.5, Y: 0, W: 0.6, H: 1}}},
		{"bad reframe mode", &VideoRecipe{Reframe: &ReframeSpec{Mode: "stretch"}}},
		{"bad padColor", &VideoRecipe{Reframe: &ReframeSpec{Mode: "contain", PadColor: "red"}}},
		{"gain too high", &VideoRecipe{Audio: &AudioRecipe{GainDB: 30}}},
		{"negative fade", &VideoRecipe{Audio: &AudioRecipe{FadeInMs: -10}}},
	}
	for _, tc := range invalidCases {
		if err := tc.recipe.Validate(); err == nil {
			t.Errorf("%s: expected validation error, got nil", tc.name)
		}
	}
}

func TestActivitiesRunWithRealFFmpegRecipes(t *testing.T) {
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed in PATH")
	}

	// Synthesize a real 4-second 640x360 30fps H.264 + AAC source MP4.
	tmpDir := t.TempDir()
	srcPath := filepath.Join(tmpDir, "source.mp4")
	gen := exec.Command(ffmpegBin,
		"-y", "-nostdin", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=duration=4:size=640x360:rate=30",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=4",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast",
		"-c:a", "aac", "-b:a", "96k",
		"-movflags", "+faststart",
		srcPath,
	)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("failed to generate synthetic source video: %v (%s)", err, string(out))
	}
	srcBytes, err := os.ReadFile(srcPath)
	if err != nil {
		t.Fatal(err)
	}

	var uploaded []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(srcBytes)
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			uploaded = body
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	acts := &Activities{
		FFmpegPath:           ffmpegBin,
		HTTP:                 srv.Client(),
		AllowInsecureForTest: true,
	}

	t.Run("trim and join two segments preserves AV sync and faststart", func(t *testing.T) {
		uploaded = nil
		res, err := acts.Run(context.Background(), TranscodeRequest{
			JobID:        "job-trim-join",
			SourceURL:    srv.URL + "/source.mp4",
			OutputPutURL: srv.URL + "/out.mp4",
			Profile:      medialimits.VideoProfile{MaxBytes: 10_000_000, MaxEdge: 1280, MaxFPS: 30, CRF: 28, AudioBitrateK: 96},
			Recipe: &VideoRecipe{
				Segments: []ClipSegment{{StartMs: 0, EndMs: 1000}, {StartMs: 2500, EndMs: 3500}},
			},
		})
		if err != nil {
			t.Fatalf("trim+join transcode failed: %v", err)
		}
		if res.DurationMs < 1800 || res.DurationMs > 2300 {
			t.Fatalf("expected ~2000ms joined duration, got %dms", res.DurationMs)
		}
		if !res.Faststart || !res.HasAudio {
			t.Fatalf("expected Faststart=true and HasAudio=true, got %+v", res)
		}
		info, err := mediavideo.Probe(bytes.NewReader(uploaded))
		if err != nil {
			t.Fatalf("probing uploaded mp4 failed: %v", err)
		}
		if !info.Faststart || !info.HasAudio || !info.HasVideo {
			t.Fatalf("uploaded mp4 probe mismatch: %+v", info)
		}
	})

	t.Run("9:16 blur_pad reframe with gain and audio fades", func(t *testing.T) {
		uploaded = nil
		res, err := acts.Run(context.Background(), TranscodeRequest{
			JobID:        "job-blur-pad",
			SourceURL:    srv.URL + "/source.mp4",
			OutputPutURL: srv.URL + "/out.mp4",
			Profile:      medialimits.VideoProfile{MaxBytes: 10_000_000, MaxEdge: 1920, MaxFPS: 30, CRF: 28, AudioBitrateK: 96},
			Recipe: &VideoRecipe{
				Segments: []ClipSegment{{StartMs: 0, EndMs: 1500}},
				Reframe:  &ReframeSpec{TargetWidth: 360, TargetHeight: 640, Mode: "blur_pad"},
				Audio:    &AudioRecipe{GainDB: 2.0, FadeInMs: 200, FadeOutMs: 200},
			},
		})
		if err != nil {
			t.Fatalf("blur_pad transcode failed: %v", err)
		}
		if res.Width != 360 || res.Height != 640 {
			t.Fatalf("expected 360x640 vertical output, got %dx%d", res.Width, res.Height)
		}
		if !res.Faststart || !res.HasAudio {
			t.Fatalf("expected Faststart=true and HasAudio=true, got %+v", res)
		}
	})

	t.Run("mute, rotate 90deg, and 1:1 cover reframe removes audio cleanly", func(t *testing.T) {
		uploaded = nil
		res, err := acts.Run(context.Background(), TranscodeRequest{
			JobID:        "job-mute-square",
			SourceURL:    srv.URL + "/source.mp4",
			OutputPutURL: srv.URL + "/out.mp4",
			Profile:      medialimits.VideoProfile{MaxBytes: 10_000_000, MaxEdge: 1080, MaxFPS: 30, CRF: 28},
			Recipe: &VideoRecipe{
				Segments:    []ClipSegment{{StartMs: 0, EndMs: 1000}},
				RotationDeg: 90,
				Reframe:     &ReframeSpec{TargetWidth: 400, TargetHeight: 400, Mode: "cover", FocusX: 0.25, FocusY: 0.5},
				Audio:       &AudioRecipe{Mute: true},
			},
		})
		if err != nil {
			t.Fatalf("mute+rotate+cover transcode failed: %v", err)
		}
		if res.Width != 400 || res.Height != 400 {
			t.Fatalf("expected 400x400 output, got %dx%d", res.Width, res.Height)
		}
		if res.HasAudio {
			t.Fatalf("expected HasAudio=false after Mute=true, got %+v", res)
		}
	})

	t.Run("contain with crop, target bitrate, and avoidUpscale caps dimensions to source", func(t *testing.T) {
		uploaded = nil
		res, err := acts.Run(context.Background(), TranscodeRequest{
			JobID:        "job-contain-crop",
			SourceURL:    srv.URL + "/source.mp4",
			OutputPutURL: srv.URL + "/out.mp4",
			Profile:      medialimits.VideoProfile{MaxBytes: 10_000_000, MaxEdge: 1920, MaxFPS: 30, CRF: 28, AudioBitrateK: 96},
			Recipe: &VideoRecipe{
				Segments:       []ClipSegment{{StartMs: 0, EndMs: 1000}},
				Crop:           &CropRect{X: 0.1, Y: 0.1, W: 0.8, H: 0.8},
				Reframe:        &ReframeSpec{TargetWidth: 1080, TargetHeight: 1920, Mode: "contain", PadColor: "#112233"},
				TargetBitrateK: 600,
				AvoidUpscale:   true,
			},
		})
		if err != nil {
			t.Fatalf("contain+crop+avoidUpscale transcode failed: %v", err)
		}
		// Source is 640x360; after 0.8 crop (512x288), AvoidUpscale caps longest edge at 512 (not 1920).
		if max(res.Width, res.Height) > 512 {
			t.Fatalf("expected AvoidUpscale to keep longest edge <= 512, got %dx%d", res.Width, res.Height)
		}
		if !res.Faststart || !res.HasAudio {
			t.Fatalf("expected Faststart=true and HasAudio=true, got %+v", res)
		}
	})

	t.Run("WebM with audio preserves audio via ffprobe fallback", func(t *testing.T) {
		webmPath := filepath.Join(tmpDir, "source.webm")
		genWebm := exec.Command(ffmpegBin,
			"-y", "-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "testsrc=duration=1.5:size=320x240:rate=24",
			"-f", "lavfi", "-i", "sine=frequency=440:duration=1.5",
			"-c:v", "libvpx", "-c:a", "libopus",
			webmPath,
		)
		if out, err := genWebm.CombinedOutput(); err != nil {
			t.Skipf("libvpx/libopus unavailable for WebM fixture: %v (%s)", err, string(out))
		}
		webmBytes, err := os.ReadFile(webmPath)
		if err != nil {
			t.Fatal(err)
		}
		webmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				w.Header().Set("Content-Type", "video/webm")
				_, _ = w.Write(webmBytes)
			case http.MethodPut:
				_, _ = io.ReadAll(r.Body)
				w.WriteHeader(http.StatusOK)
			}
		}))
		defer webmSrv.Close()
		webmActs := &Activities{FFmpegPath: ffmpegBin, HTTP: webmSrv.Client(), AllowInsecureForTest: true}
		res, err := webmActs.Run(context.Background(), TranscodeRequest{
			JobID:        "job-webm-audio",
			SourceURL:    webmSrv.URL + "/source.webm",
			OutputPutURL: webmSrv.URL + "/out.mp4",
			Profile:      medialimits.VideoProfile{MaxBytes: 10_000_000, MaxEdge: 1280, MaxFPS: 30, CRF: 28, AudioBitrateK: 96},
			Recipe: &VideoRecipe{
				Audio: &AudioRecipe{GainDB: 1.0, FadeOutMs: 200},
			},
		})
		if err != nil {
			t.Fatalf("WebM recipe transcode failed: %v", err)
		}
		if !res.HasAudio || !res.Faststart {
			t.Fatalf("WebM audio was stripped or faststart missing: %+v", res)
		}
	})

	t.Run("audio-less MP4 succeeds without audio stream", func(t *testing.T) {
		silentPath := filepath.Join(tmpDir, "silent.mp4")
		genSilent := exec.Command(ffmpegBin,
			"-y", "-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "testsrc=duration=1.5:size=320x240:rate=24",
			"-c:v", "libx264", "-pix_fmt", "yuv420p", "-an",
			silentPath,
		)
		if out, err := genSilent.CombinedOutput(); err != nil {
			t.Fatalf("failed to create silent MP4: %v (%s)", err, string(out))
		}
		silentBytes, err := os.ReadFile(silentPath)
		if err != nil {
			t.Fatal(err)
		}
		silentSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				w.Header().Set("Content-Type", "video/mp4")
				_, _ = w.Write(silentBytes)
			case http.MethodPut:
				_, _ = io.ReadAll(r.Body)
				w.WriteHeader(http.StatusOK)
			}
		}))
		defer silentSrv.Close()
		silentActs := &Activities{FFmpegPath: ffmpegBin, HTTP: silentSrv.Client(), AllowInsecureForTest: true}
		res, err := silentActs.Run(context.Background(), TranscodeRequest{
			JobID:        "job-silent-mp4",
			SourceURL:    silentSrv.URL + "/silent.mp4",
			OutputPutURL: silentSrv.URL + "/out.mp4",
			Profile:      medialimits.VideoProfile{MaxBytes: 10_000_000, MaxEdge: 1280, MaxFPS: 30, CRF: 28},
			Recipe: &VideoRecipe{
				Segments: []ClipSegment{{StartMs: 0, EndMs: 1000}},
				Audio:    &AudioRecipe{GainDB: 2.0},
			},
		})
		if err != nil {
			t.Fatalf("silent MP4 recipe transcode failed: %v", err)
		}
		if res.HasAudio {
			t.Fatalf("expected HasAudio=false on silent source, got %+v", res)
		}
	})
}
