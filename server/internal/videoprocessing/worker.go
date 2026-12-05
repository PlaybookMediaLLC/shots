package videoprocessing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/medialimits"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/mediavideo"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

const (
	TaskQueue    = "platform-video"
	WorkflowName = "video-transcode-v1"
	ActivityName = "video-transcode-run-v1"

	maxDurationSeconds = 7500 // ~2h05m hard ceiling to bound pathological timestamps
	heartbeatInterval  = 30 * time.Second
)

var sharedSafeHTTPClient = defaultSafeHTTPClient()

// TranscodeRequest carries ONLY short-lived presigned URLs and profile settings
// so the isolated video-worker holds zero database or provider credentials.
type TranscodeRequest struct {
	JobID          string                   `json:"jobId"`
	OrganizationID string                   `json:"organizationId"`
	SourceURL      string                   `json:"sourceUrl"`
	OutputPutURL   string                   `json:"outputPutUrl"`
	ProfileName    string                   `json:"profileName"`
	Profile        medialimits.VideoProfile `json:"profile"`
	Recipe         *VideoRecipe             `json:"recipe,omitempty"`
}

// TranscodeResult reports the produced derivative's verified size, dimensions,
// duration, container readiness, and elapsed time.
type TranscodeResult struct {
	OutputBytes int64 `json:"outputBytes"`
	ElapsedMs   int64 `json:"elapsedMs"`
	Width       int   `json:"width,omitempty"`
	Height      int   `json:"height,omitempty"`
	DurationMs  int   `json:"durationMs,omitempty"`
	Faststart   bool  `json:"faststart,omitempty"`
	HasAudio    bool  `json:"hasAudio,omitempty"`
}

// Activities executes sandboxed FFmpeg normalization against presigned URLs.
type Activities struct {
	FFmpegPath           string
	HTTP                 *http.Client
	Timeout              time.Duration
	AllowedHosts         []string
	AllowInsecureForTest bool
}

// Register binds VideoTranscodeWorkflowV1 and its activity to a Temporal worker.
func Register(w worker.Worker, act *Activities) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(act.Run, activity.RegisterOptions{Name: ActivityName})
}

// Workflow orchestrates one bounded, non-retrying-on-corrupt-media video transcode.
func Workflow(ctx workflow.Context, req TranscodeRequest) (TranscodeResult, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout:    10 * time.Minute,
		ScheduleToCloseTimeout: 30 * time.Minute,
		HeartbeatTimeout:       2 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:        5 * time.Second,
			MaximumInterval:        time.Minute,
			MaximumAttempts:        2,
			NonRetryableErrorTypes: []string{"VIDEO_PROCESSING_FAILED"},
		},
	})
	var res TranscodeResult
	err := workflow.ExecuteActivity(ctx, ActivityName, req).Get(ctx, &res)
	return res, err
}

// ffmpegArgs builds deterministic, sandboxed FFmpeg flags: local file protocol
// only, strict container demuxer whitelist, no stdin, single video+audio stream
// mapping, bounded duration, H.264 yuv420p + AAC-LC + faststart MP4.
func ffmpegArgs(inputPath, outputPath string, profile medialimits.VideoProfile) []string {
	p := resolveProfileParams(profile)
	// Scale down only if larger than maxEdge while keeping even dimensions required by yuv420p.
	scaleFilter := fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease,scale=trunc(iw/2)*2:trunc(ih/2)*2", p.maxEdge, p.maxEdge)
	args := append(sandboxPrefixArgs(),
		"-i", inputPath,
		"-map", "0:v:0",
		"-map", "0:a:0?",
		"-vf", scaleFilter,
	)
	return appendCommonOutputTail(args, profile, p, 0, true, outputPath)
}

func (a *Activities) resolvedAllowedHosts() []string {
	if len(a.AllowedHosts) > 0 {
		return a.AllowedHosts
	}
	raw := strings.TrimSpace(os.Getenv("VIDEO_WORKER_ALLOWED_HOSTS"))
	if raw == "" {
		return nil
	}
	var hosts []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.ToLower(strings.TrimSpace(part)); trimmed != "" {
			hosts = append(hosts, trimmed)
		}
	}
	return hosts
}

func isBlockedIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	return !publicnet.IsPublic(addr.Unmap())
}

func hostMatchesAllowlist(host string, allowed []string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	for _, entry := range allowed {
		e := strings.ToLower(strings.TrimSpace(entry))
		if e == "" {
			continue
		}
		if strings.HasPrefix(e, ".") {
			if strings.HasSuffix(h, e) && len(h) > len(e) {
				return true
			}
			continue
		}
		if h == e {
			return true
		}
	}
	return false
}

func validatePresignedURL(rawURL string, allowedHosts []string, allowInsecure bool) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return errors.New("malformed presigned URL")
	}
	if u.User != nil {
		return errors.New("presigned URL must not contain userinfo")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && (!allowInsecure || scheme != "http") {
		return fmt.Errorf("presigned URL scheme %q is not allowed", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("presigned URL missing hostname")
	}
	if len(allowedHosts) > 0 && !hostMatchesAllowlist(host, allowedHosts) {
		return fmt.Errorf("presigned URL host %q is not in allowed hosts", host)
	}
	if !allowInsecure {
		if ip := net.ParseIP(host); ip != nil && isBlockedIP(ip) {
			return fmt.Errorf("presigned URL IP %q is blocked", host)
		}
	}
	return nil
}

func defaultSafeHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("no IP addresses resolved for %q", host)
			}
			// Reject the entire host if any resolved address is non-public (blocks mixed-record rebinding).
			for _, ipAddr := range ips {
				if isBlockedIP(ipAddr.IP) {
					return nil, fmt.Errorf("blocked non-public IP %s for host %q", ipAddr.IP.String(), host)
				}
			}
			var lastErr error
			for _, ipAddr := range ips {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			return nil, lastErr
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          10,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func validateVideoMagicBytes(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var header [12]byte
	n, err := io.ReadFull(f, header[:])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return err
	}
	// ISO BMFF (MP4, MOV, M4V, 3GP): "ftyp" box tag at offset 4.
	if n >= 8 && string(header[4:8]) == "ftyp" {
		return nil
	}
	// EBML (WebM, Matroska): 0x1A 0x45 0xDF 0xA3 at offset 0.
	if n >= 4 && header[0] == 0x1a && header[1] == 0x45 && header[2] == 0xdf && header[3] == 0xa3 {
		return nil
	}
	return temporal.NewNonRetryableApplicationError("unsupported video container", "VIDEO_PROCESSING_FAILED", nil)
}

func redactHTTPError(op string, err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("%s failed: %w", op, urlErr.Err)
	}
	return fmt.Errorf("%s failed: %w", op, err)
}

func safeRecordHeartbeat(ctx context.Context, detail string) {
	defer func() {
		_ = recover()
	}()
	activity.RecordHeartbeat(ctx, detail)
}

func startHeartbeat(ctx context.Context) func() {
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				safeRecordHeartbeat(ctx, "processing")
			}
		}
	}()
	return func() { close(done) }
}

// Run downloads the source via signed GET, verifies container magic bytes,
// transcodes in an isolated temp dir, verifies output bounds, and uploads via signed PUT.
func (a *Activities) Run(ctx context.Context, req TranscodeRequest) (TranscodeResult, error) {
	started := time.Now()
	timeout := a.Timeout
	if timeout <= 0 {
		// Align with Workflow's 10-minute StartToCloseTimeout, leaving a 30s grace window.
		timeout = 9*time.Minute + 30*time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	stopHeartbeat := startHeartbeat(runCtx)
	defer stopHeartbeat()

	allowedHosts := a.resolvedAllowedHosts()
	if err := req.Recipe.Validate(); err != nil {
		return TranscodeResult{}, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("invalid video recipe: %v", err),
			"VIDEO_PROCESSING_FAILED",
			err,
		)
	}
	if err := validatePresignedURL(req.SourceURL, allowedHosts, a.AllowInsecureForTest); err != nil {
		return TranscodeResult{}, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("invalid source URL: %v", err),
			"VIDEO_PROCESSING_FAILED",
			err,
		)
	}
	if err := validatePresignedURL(req.OutputPutURL, allowedHosts, a.AllowInsecureForTest); err != nil {
		return TranscodeResult{}, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("invalid output URL: %v", err),
			"VIDEO_PROCESSING_FAILED",
			err,
		)
	}

	dir, err := os.MkdirTemp("", "shots-video-*")
	if err != nil {
		return TranscodeResult{}, err
	}
	defer os.RemoveAll(dir)

	inputPath := filepath.Join(dir, "input.bin")
	outputPath := filepath.Join(dir, "output.mp4")

	client := a.HTTP
	if client == nil {
		client = sharedSafeHTTPClient
	}
	if err := downloadFile(runCtx, client, req.SourceURL, inputPath, int64(medialimits.Limits.VideoBytes)); err != nil {
		return TranscodeResult{}, err
	}
	if err := validateVideoMagicBytes(inputPath); err != nil {
		return TranscodeResult{}, err
	}
	safeRecordHeartbeat(runCtx, "transcoding")

	bin := a.FFmpegPath
	if bin == "" {
		bin = "ffmpeg"
	}
	var args []string
	if req.Recipe != nil {
		inInfo, probeErr := probeInputVideo(runCtx, bin, inputPath)
		if probeErr != nil {
			return TranscodeResult{}, temporal.NewNonRetryableApplicationError(
				fmt.Sprintf("could not inspect source video streams: %v", probeErr),
				"VIDEO_PROCESSING_FAILED",
				probeErr,
			)
		}
		args = buildRecipeFFmpegArgs(inputPath, outputPath, req.Profile, req.Recipe, inInfo)
	} else {
		args = ffmpegArgs(inputPath, outputPath, req.Profile)
	}
	stderrTail := newTailBuffer(8 << 10)
	cmd := exec.CommandContext(runCtx, bin, args...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	cmd.Stdout = io.Discard
	cmd.Stderr = stderrTail
	if err := cmd.Run(); err != nil {
		if runCtx.Err() != nil {
			// Worker shutdown or activity timeout is retryable; do not misclassify as corrupt media.
			return TranscodeResult{}, runCtx.Err()
		}
		detail := strings.TrimSpace(stderrTail.String())
		if detail != "" {
			return TranscodeResult{}, temporal.NewNonRetryableApplicationError(
				fmt.Sprintf("video transcode failed: %v: %s", err, detail),
				"VIDEO_PROCESSING_FAILED",
				err,
			)
		}
		return TranscodeResult{}, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("video transcode failed: %v", err),
			"VIDEO_PROCESSING_FAILED",
			err,
		)
	}

	// Reclaim input disk space immediately before uploading the derivative.
	_ = os.Remove(inputPath)

	stat, err := os.Stat(outputPath)
	if err != nil || stat.Size() == 0 {
		return TranscodeResult{}, temporal.NewNonRetryableApplicationError(
			"transcoded video output is empty",
			"VIDEO_PROCESSING_FAILED",
			err,
		)
	}
	if req.Profile.MaxBytes > 0 && stat.Size() > int64(req.Profile.MaxBytes) {
		return TranscodeResult{}, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("transcoded video exceeds destination limit (%d > %d bytes)", stat.Size(), req.Profile.MaxBytes),
			"VIDEO_PROCESSING_FAILED",
			nil,
		)
	}

	outInfo, _ := probeMP4File(outputPath)

	safeRecordHeartbeat(runCtx, "uploading")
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
		HasAudio:    outInfo.HasAudio,
	}, nil
}

func probeMP4File(path string) (mediavideo.Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return mediavideo.Info{}, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return mediavideo.Info{}, err
	}
	return mediavideo.ProbeRange(stat.Size(), func(start, end int64) ([]byte, error) {
		length := end - start + 1
		if length <= 0 {
			return nil, nil
		}
		buf := make([]byte, length)
		n, readErr := f.ReadAt(buf, start)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return nil, readErr
		}
		return buf[:n], nil
	})
}

func probeInputVideo(ctx context.Context, ffmpegBin, path string) (mediavideo.Info, error) {
	if info, err := probeMP4File(path); err == nil {
		return info, nil
	}
	ffprobeBin := "ffprobe"
	if dir := filepath.Dir(ffmpegBin); dir != "." && dir != "" {
		candidate := filepath.Join(dir, "ffprobe")
		if _, err := os.Stat(candidate); err == nil {
			ffprobeBin = candidate
		}
	}
	cmd := exec.CommandContext(ctx, ffprobeBin,
		"-v", "error",
		"-protocol_whitelist", "file",
		"-show_entries", "stream=codec_type,width,height:format=duration",
		"-of", "json",
		path,
	)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		return mediavideo.Info{}, err
	}
	var parsed struct {
		Streams []struct {
			CodecType string `json:"codec_type"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return mediavideo.Info{}, err
	}
	var info mediavideo.Info
	for _, s := range parsed.Streams {
		switch s.CodecType {
		case "video":
			info.HasVideo = true
			if info.Width == 0 && s.Width > 0 && s.Height > 0 {
				info.Width = s.Width
				info.Height = s.Height
			}
		case "audio":
			info.HasAudio = true
		}
	}
	if durSec, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64); err == nil && durSec > 0 {
		info.DurationMs = int(math.Round(durSec * 1000))
	}
	if !info.HasVideo {
		return mediavideo.Info{}, errors.New("input file contains no video stream")
	}
	return info, nil
}

func downloadFile(ctx context.Context, client *http.Client, rawURL, dest string, limit int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return redactHTTPError("build source download request", err)
	}
	res, err := client.Do(req)
	if err != nil {
		return redactHTTPError("download source", err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("download source returned %d", res.StatusCode)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(f, io.LimitReader(res.Body, limit+1))
	if copyErr != nil {
		_ = f.Close()
		return copyErr
	}
	if n > limit {
		_ = f.Close()
		return temporal.NewNonRetryableApplicationError("source video exceeds maximum size", "VIDEO_PROCESSING_FAILED", nil)
	}
	return f.Close()
}

// tailBuffer keeps at most cap bytes of the most recent writes for bounded
// error diagnostics without letting noisy subprocess output grow unbounded.
type tailBuffer struct {
	cap int
	buf []byte
}

func newTailBuffer(capacity int) *tailBuffer {
	return &tailBuffer{cap: capacity}
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.cap <= 0 || n == 0 {
		return n, nil
	}
	if n >= b.cap {
		b.buf = append(b.buf[:0], p[n-b.cap:]...)
		return n, nil
	}
	if excess := len(b.buf) + n - b.cap; excess > 0 {
		copy(b.buf, b.buf[excess:])
		b.buf = b.buf[:len(b.buf)-excess]
	}
	b.buf = append(b.buf, p...)
	return n, nil
}

func (b *tailBuffer) String() string {
	return string(b.buf)
}

func uploadFile(ctx context.Context, client *http.Client, rawURL, src string, size int64) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, rawURL, f)
	if err != nil {
		return redactHTTPError("build derivative upload request", err)
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "video/mp4")
	req.Header.Set("If-None-Match", "*")
	res, err := client.Do(req)
	if err != nil {
		return redactHTTPError("upload derivative", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		_ = res.Body.Close()
	}()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("upload derivative returned %d", res.StatusCode)
	}
	return nil
}
