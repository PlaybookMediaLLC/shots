package videoprocessing

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/medialimits"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
)

const (
	MotionActivityName = "video-motion-clip-run-v1"

	maxMotionFrames      = 6
	defaultMotionWidth   = 1920
	defaultMotionHeight  = 1080
	defaultMotionFPS     = 30
	maxMotionClipSeconds = 20
	maxMotionOutputBytes = 64 << 20
)

// MotionFocusBox defines a normalized (0..1) focus region to zoom/pan toward.
type MotionFocusBox struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// MotionClipRequest carries ONLY short-lived presigned PNG/JPG URLs and brand
// styling so the isolated video-worker holds zero DB or secret credentials.
type MotionClipRequest struct {
	JobID          string          `json:"jobId"`
	OrganizationID string          `json:"organizationId"`
	FrameURLs      []string        `json:"frameUrls"`
	OutputPutURL   string          `json:"outputPutUrl"`
	BackgroundHex  string          `json:"backgroundHex,omitempty"`
	FocusBox       *MotionFocusBox `json:"focusBox,omitempty"`
	SecondsPerShot float64         `json:"secondsPerShot,omitempty"`
	Width          int             `json:"width,omitempty"`
	Height         int             `json:"height,omitempty"`
}

func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// Validate checks bounds and colors before running FFmpeg.
func (r MotionClipRequest) Validate() error {
	if len(r.FrameURLs) == 0 || len(r.FrameURLs) > maxMotionFrames {
		return fmt.Errorf("motion clip requires 1-%d frame URLs", maxMotionFrames)
	}
	if strings.TrimSpace(r.OutputPutURL) == "" {
		return errors.New("motion clip requires outputPutUrl")
	}
	if !isFinite(r.SecondsPerShot) || (r.SecondsPerShot != 0 && (r.SecondsPerShot < 0.5 || r.SecondsPerShot > 6)) {
		return errors.New("secondsPerShot must be 0 (default) or between 0.5 and 6")
	}
	if r.FocusBox != nil {
		for _, v := range []float64{r.FocusBox.X, r.FocusBox.Y, r.FocusBox.W, r.FocusBox.H} {
			if !isFinite(v) || v < 0 || v > 1 {
				return errors.New("focusBox values must be finite numbers between 0 and 1")
			}
		}
	}
	if r.Width != 0 && (r.Width < 320 || r.Width > 1920 || r.Width%2 != 0) {
		return errors.New("width must be an even integer between 320 and 1920")
	}
	if r.Height != 0 && (r.Height < 320 || r.Height > 1920 || r.Height%2 != 0) {
		return errors.New("height must be an even integer between 320 and 1920")
	}
	return nil
}

// RegisterMotion binds the branded motion launch clip activity onto the
// isolated platform-video worker alongside standard video transcoding.
func RegisterMotion(w worker.Worker, act *Activities) {
	w.RegisterActivityWithOptions(act.RunMotionClip, activity.RegisterOptions{Name: MotionActivityName})
}

func safeHexColor(raw, fallback string) string {
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if len(trimmed) == 6 {
		valid := true
		for _, ch := range trimmed {
			if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
				valid = false
				break
			}
		}
		if valid {
			return "0x" + strings.ToLower(trimmed)
		}
	}
	return fallback
}

// buildMotionClipFFmpegArgs constructs a sandboxed FFmpeg filtergraph that pads
// each still image ONCE onto the workspace brand canvas, expands it via
// zoompan to exact shot duration at 30fps, concatenates all frames, and outputs
// H.264 yuv420p + faststart.
func buildMotionClipFFmpegArgs(framePaths []string, outputPath string, req MotionClipRequest) []string {
	width := req.Width
	if width == 0 {
		width = defaultMotionWidth
	}
	height := req.Height
	if height == 0 {
		height = defaultMotionHeight
	}
	secPerShot := req.SecondsPerShot
	if secPerShot <= 0 {
		secPerShot = 3.2
	}
	if len(framePaths) > 0 && secPerShot*float64(len(framePaths)) > float64(maxMotionClipSeconds) {
		secPerShot = float64(maxMotionClipSeconds) / float64(len(framePaths))
	}
	totalSec := math.Min(float64(maxMotionClipSeconds), secPerShot*float64(len(framePaths)))
	framesPerShot := max(15, int(math.Round(secPerShot*float64(defaultMotionFPS))))

	focusX, focusY := 0.5, 0.5
	zoomTarget := 1.12
	if req.FocusBox != nil && req.FocusBox.W > 0 && req.FocusBox.H > 0 {
		focusX = math.Max(0.15, math.Min(0.85, req.FocusBox.X+req.FocusBox.W/2))
		focusY = math.Max(0.15, math.Min(0.85, req.FocusBox.Y+req.FocusBox.H/2))
		if req.FocusBox.W*req.FocusBox.H < 0.25 {
			zoomTarget = 1.24
		}
	}
	bgColor := safeHexColor(req.BackgroundHex, "0x0f172a")

	args := []string{
		"-hide_banner",
		"-loglevel", "error",
		"-nostdin",
		"-y",
	}
	for _, fp := range framePaths {
		// -protocol_whitelist is per-input in FFmpeg; pass single-frame input so
		// scale/pad run once per image and zoompan expands it cleanly to d frames.
		args = append(args, "-protocol_whitelist", "file", "-i", fp)
	}

	var filters []string
	var concatInputs []string
	zoomRate := (zoomTarget - 1.0) / float64(framesPerShot)
	for i := range framePaths {
		innerW := int(math.Round(float64(width)*0.90)) &^ 1
		innerH := int(math.Round(float64(height)*0.88)) &^ 1
		zp := fmt.Sprintf(
			"[%d:v]scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:color=%s,setsar=1,"+
				"zoompan=z='min(%.3f,1+on*%.5f)':x='(iw-iw/zoom)*%.3f':y='(ih-ih/zoom)*%.3f':d=%d:s=%dx%d:fps=%d,format=yuv420p[v%d]",
			i, innerW, innerH, width, height, bgColor,
			zoomTarget, zoomRate, focusX, focusY, framesPerShot, width, height, defaultMotionFPS, i,
		)
		filters = append(filters, zp)
		concatInputs = append(concatInputs, fmt.Sprintf("[v%d]", i))
	}
	if len(framePaths) == 1 {
		filters = append(filters, "[v0]copy[vout]")
	} else {
		filters = append(filters, fmt.Sprintf("%sconcat=n=%d:v=1:a=0[vout]", strings.Join(concatInputs, ""), len(framePaths)))
	}

	args = append(args,
		"-filter_complex", strings.Join(filters, ";"),
		"-map", "[vout]",
		"-t", fmt.Sprintf("%.2f", totalSec),
		"-threads", "2",
		"-max_muxing_queue_size", "1024",
		"-map_metadata", "-1",
		"-fs", strconv.FormatInt(maxMotionOutputBytes+1, 10),
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-crf", "22",
		"-pix_fmt", "yuv420p",
		"-r", fmt.Sprintf("%d", defaultMotionFPS),
		"-movflags", "+faststart",
		"-an",
		outputPath,
	)
	return args
}

func validateImageMagicBytes(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var hdr [12]byte
	n, err := io.ReadFull(f, hdr[:])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", err
	}
	ext := ""
	switch {
	case n >= 8 && hdr[0] == 0x89 && hdr[1] == 'P' && hdr[2] == 'N' && hdr[3] == 'G':
		ext = ".png"
	case n >= 3 && hdr[0] == 0xff && hdr[1] == 0xd8 && hdr[2] == 0xff:
		ext = ".jpg"
	case n >= 12 && string(hdr[0:4]) == "RIFF" && string(hdr[8:12]) == "WEBP":
		ext = ".webp"
	default:
		return "", temporal.NewNonRetryableApplicationError("unsupported motion frame image format", "VIDEO_PROCESSING_FAILED", nil)
	}
	// Check decoded pixel count for PNG/JPEG to prevent decompression bombs in swscale.
	if ext == ".png" || ext == ".jpg" {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
		cfg, _, err := image.DecodeConfig(f)
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > int64(medialimits.Limits.ImagePixels) {
			return "", temporal.NewNonRetryableApplicationError("motion frame image dimensions exceed limits", "VIDEO_PROCESSING_FAILED", err)
		}
	}
	return ext, nil
}

// RunMotionClip downloads verified capture frames, renders a branded motion MP4
// clip via sandboxed FFmpeg, and uploads it via presigned PUT.
func (a *Activities) RunMotionClip(ctx context.Context, req MotionClipRequest) (TranscodeResult, error) {
	started := time.Now()
	timeout := a.Timeout
	if timeout <= 0 {
		timeout = 4 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	stopHeartbeat := startHeartbeat(runCtx)
	defer stopHeartbeat()

	if err := req.Validate(); err != nil {
		return TranscodeResult{}, temporal.NewNonRetryableApplicationError(err.Error(), "VIDEO_PROCESSING_FAILED", err)
	}
	allowedHosts := a.resolvedAllowedHosts()
	for _, raw := range req.FrameURLs {
		if err := validatePresignedURL(raw, allowedHosts, a.AllowInsecureForTest); err != nil {
			return TranscodeResult{}, temporal.NewNonRetryableApplicationError("invalid frame URL: "+err.Error(), "VIDEO_PROCESSING_FAILED", err)
		}
	}
	if err := validatePresignedURL(req.OutputPutURL, allowedHosts, a.AllowInsecureForTest); err != nil {
		return TranscodeResult{}, temporal.NewNonRetryableApplicationError("invalid output URL: "+err.Error(), "VIDEO_PROCESSING_FAILED", err)
	}

	dir, err := os.MkdirTemp("", "shots-motion-*")
	if err != nil {
		return TranscodeResult{}, err
	}
	defer os.RemoveAll(dir)

	client := a.HTTP
	if client == nil {
		client = sharedSafeHTTPClient
	}
	framePaths := make([]string, 0, len(req.FrameURLs))
	for i, frameURL := range req.FrameURLs {
		rawDest := filepath.Join(dir, fmt.Sprintf("frame_%02d.raw", i))
		if err := downloadFile(runCtx, client, frameURL, rawDest, int64(medialimits.Limits.PaidImageBytes)); err != nil {
			return TranscodeResult{}, err
		}
		ext, err := validateImageMagicBytes(rawDest)
		if err != nil {
			return TranscodeResult{}, err
		}
		dest := filepath.Join(dir, fmt.Sprintf("frame_%02d%s", i, ext))
		if err := os.Rename(rawDest, dest); err != nil {
			return TranscodeResult{}, err
		}
		framePaths = append(framePaths, dest)
	}

	safeRecordHeartbeat(runCtx, "rendering_motion_clip")
	outputPath := filepath.Join(dir, "launch_clip.mp4")
	bin := a.FFmpegPath
	if bin == "" {
		bin = "ffmpeg"
	}
	args := buildMotionClipFFmpegArgs(framePaths, outputPath, req)
	cmd := exec.CommandContext(runCtx, bin, args...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	cmd.Stdout = io.Discard
	var stderrBuf bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderrBuf, limit: 4096}
	if err := cmd.Run(); err != nil {
		if runCtx.Err() != nil {
			return TranscodeResult{}, runCtx.Err()
		}
		msg := strings.TrimSpace(stderrBuf.String())
		if msg != "" {
			return TranscodeResult{}, temporal.NewNonRetryableApplicationError(fmt.Sprintf("motion clip render failed: %v (%s)", err, msg), "VIDEO_PROCESSING_FAILED", err)
		}
		return TranscodeResult{}, temporal.NewNonRetryableApplicationError(fmt.Sprintf("motion clip render failed: %v", err), "VIDEO_PROCESSING_FAILED", err)
	}
	// Release downloaded frame disk space prior to uploading the rendered MP4.
	for _, fp := range framePaths {
		_ = os.Remove(fp)
	}

	stat, err := os.Stat(outputPath)
	if err != nil || stat.Size() == 0 {
		return TranscodeResult{}, temporal.NewNonRetryableApplicationError("motion clip output is empty", "VIDEO_PROCESSING_FAILED", err)
	}
	if stat.Size() > maxMotionOutputBytes {
		return TranscodeResult{}, temporal.NewNonRetryableApplicationError("motion clip output exceeds size cap", "VIDEO_PROCESSING_FAILED", nil)
	}
	outInfo, _ := probeMP4File(outputPath)

	safeRecordHeartbeat(runCtx, "uploading_motion_clip")
	if err := uploadFile(runCtx, client, req.OutputPutURL, outputPath, stat.Size()); err != nil {
		return TranscodeResult{}, err
	}
	return TranscodeResult{
		OutputBytes: stat.Size(),
		ElapsedMs:   time.Since(started).Milliseconds(),
		Width:       outInfo.Width,
		Height:      outInfo.Height,
		DurationMs:  outInfo.DurationMs,
		Faststart:   outInfo.Faststart,
		HasAudio:    false,
	}, nil
}

type limitedWriter struct {
	w     *bytes.Buffer
	limit int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.w.Len() < l.limit {
		remain := l.limit - l.w.Len()
		if len(p) > remain {
			l.w.Write(p[:remain])
		} else {
			l.w.Write(p)
		}
	}
	return len(p), nil
}
