package videoprocessing

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestMotionClipValidationAndFFmpegArgs(t *testing.T) {
	req := MotionClipRequest{
		JobID:          "job_1",
		OrganizationID: "org_1",
		FrameURLs:      []string{"https://r2.example.com/a.png", "https://r2.example.com/b.png"},
		OutputPutURL:   "https://r2.example.com/out.mp4",
		BackgroundHex:  "#1e293b",
		FocusBox:       &MotionFocusBox{X: 0.4, Y: 0.3, W: 0.2, H: 0.2},
		SecondsPerShot: 3.0,
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("expected valid request, got %v", err)
	}
	args := buildMotionClipFFmpegArgs([]string{"/tmp/f0.png", "/tmp/f1.png"}, "/tmp/out.mp4", req)
	joined := strings.Join(args, " ")
	for _, want := range []string{"-protocol_whitelist file", "zoompan=", "concat=n=2:v=1:a=0", "-pix_fmt yuv420p", "-movflags +faststart", "-map_metadata -1", "0x1e293b"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing expected FFmpeg flag %q in %s", want, joined)
		}
	}
	if strings.Count(joined, "-protocol_whitelist file") != 2 {
		t.Fatalf("expected -protocol_whitelist file before every input, got %s", joined)
	}
	if strings.Contains(joined, "-loop 1") {
		t.Fatalf("must not use -loop 1 with zoompan (causes frame multiplication): %s", joined)
	}

	// Reject malformed / non-finite / out-of-range requests.
	for _, bad := range []MotionClipRequest{
		{OutputPutURL: "https://r2.example.com/out.mp4"},
		{FrameURLs: []string{"https://r2.example.com/a.png"}, OutputPutURL: "https://r2.example.com/out.mp4", SecondsPerShot: math.NaN()},
		{FrameURLs: []string{"https://r2.example.com/a.png"}, OutputPutURL: "https://r2.example.com/out.mp4", SecondsPerShot: 12},
		{FrameURLs: []string{"https://r2.example.com/a.png"}, OutputPutURL: "https://r2.example.com/out.mp4", FocusBox: &MotionFocusBox{X: math.Inf(1), Y: 0.2, W: 0.2, H: 0.2}},
	} {
		if err := bad.Validate(); err == nil {
			t.Fatalf("expected invalid request %+v to fail validation", bad)
		}
	}
	if got := safeHexColor("javascript:alert(1)", "0x0f172a"); got != "0x0f172a" {
		t.Fatalf("unsafe hex color must fallback, got %q", got)
	}
}

func TestMotionClipRealFFmpegThreeFramesDuration(t *testing.T) {
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	ffprobeBin, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not installed")
	}
	dir := t.TempDir()
	colors := []color.RGBA{
		{R: 30, G: 64, B: 175, A: 255},
		{R: 16, G: 185, B: 129, A: 255},
		{R: 234, G: 88, B: 12, A: 255},
	}
	framePaths := make([]string, 0, len(colors))
	for i, c := range colors {
		img := image.NewRGBA(image.Rect(0, 0, 640, 360))
		for y := 0; y < 360; y++ {
			for x := 0; x < 640; x++ {
				img.SetRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "frame_"+strconv.Itoa(i)+".png")
		if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		framePaths = append(framePaths, p)
	}
	outPath := filepath.Join(dir, "clip.mp4")
	req := MotionClipRequest{
		JobID:          "job_3frame",
		OrganizationID: "org_1",
		FrameURLs:      []string{"https://r2.example.com/1.png", "https://r2.example.com/2.png", "https://r2.example.com/3.png"},
		OutputPutURL:   "https://r2.example.com/clip.mp4",
		FocusBox:       &MotionFocusBox{X: 0.3, Y: 0.3, W: 0.4, H: 0.4},
		SecondsPerShot: 1.0,
	}
	args := buildMotionClipFFmpegArgs(framePaths, outPath, req)
	if out, err := exec.CommandContext(context.Background(), ffmpegBin, args...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg failed: %v\n%s", err, out)
	}
	probeOut, err := exec.CommandContext(context.Background(), ffprobeBin, "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", outPath).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe failed: %v\n%s", err, probeOut)
	}
	dur, err := strconv.ParseFloat(strings.TrimSpace(string(probeOut)), 64)
	if err != nil {
		t.Fatalf("parse duration %q: %v", probeOut, err)
	}
	// 3 frames * 1.0s each -> duration must be ~3.0s (not 1s and not 90s!).
	if dur < 2.5 || dur > 3.6 {
		t.Fatalf("expected 3-frame motion clip duration ~3.0s, got %.2fs", dur)
	}
}
