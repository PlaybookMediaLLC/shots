package upload

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Contract of the media normalization service (media-uploader schema/v1).
// The service knows nothing about the social API: URLs in, metadata out.

type MediaProcessorJob struct {
	Version   int                        `json:"version"`
	Type      string                     `json:"type"` // video | image
	Reference string                     `json:"reference"`
	Source    MediaProcessorSource       `json:"source"`
	Output    MediaProcessorOutput       `json:"output"`
	Thumbnail *MediaProcessorThumbnail   `json:"thumbnail,omitempty"`
	Rules     MediaProcessorRules        `json:"rules"`
	Limits    *MediaProcessorInputLimits `json:"limits,omitempty"`
}

type MediaProcessorSource struct {
	URL         string `json:"url"`
	ContentType string `json:"content_type,omitempty"`
}

type MediaProcessorOutput struct {
	URL         string `json:"url"`
	ContentType string `json:"content_type"`
}

type MediaProcessorThumbnail struct {
	URL              string   `json:"url"`
	TimestampSeconds *float64 `json:"timestamp_seconds,omitempty"`
	ContentType      string   `json:"content_type,omitempty"` // image/jpeg
}

type MediaProcessorRules struct {
	ShortSideMin int                       `json:"short_side_min"`
	ShortSideMax int                       `json:"short_side_max"`
	LongSideMax  int                       `json:"long_side_max"`
	Video        *MediaProcessorVideoRules `json:"video,omitempty"`
	Image        *MediaProcessorImageRules `json:"image,omitempty"`
}

type MediaProcessorVideoRules struct {
	Container        string `json:"container,omitempty"`   // mp4
	VideoCodec       string `json:"video_codec,omitempty"` // h264
	Profile          string `json:"profile,omitempty"`
	PixelFormat      string `json:"pixel_format,omitempty"`
	FPSMax           *int   `json:"fps_max,omitempty"`
	Quality          *int   `json:"quality,omitempty"`
	AudioCodec       string `json:"audio_codec,omitempty"`
	AudioBitrateKbps *int   `json:"audio_bitrate_kbps,omitempty"`
	AudioSampleRate  *int   `json:"audio_sample_rate,omitempty"`
	Faststart        *bool  `json:"faststart,omitempty"`
}

type MediaProcessorImageRules struct {
	JPEGQuality *int  `json:"jpeg_quality,omitempty"`
	KeepFormat  *bool `json:"keep_format,omitempty"`
}

type MediaProcessorInputLimits struct {
	MaxInputBytes      *int64 `json:"max_input_bytes,omitempty"`
	MaxDurationSeconds *int   `json:"max_duration_seconds,omitempty"`
	TimeoutSeconds     *int   `json:"timeout_seconds,omitempty"`
}

type MediaProcessorResult struct {
	Version   int                         `json:"version"`
	Reference string                      `json:"reference"`
	Status    string                      `json:"status"` // completed | unchanged | failed
	Actions   []string                    `json:"actions"`
	Output    *MediaProcessorResultOutput `json:"output,omitempty"`
	Thumbnail *MediaProcessorResultThumb  `json:"thumbnail,omitempty"`
	Failure   *ProcessorFailure           `json:"failure,omitempty"`
}

type MediaProcessorResultOutput struct {
	Width           int      `json:"width"`
	Height          int      `json:"height"`
	DurationSeconds *float64 `json:"duration_seconds,omitempty"`
	Bytes           int64    `json:"bytes"`
	ContentType     string   `json:"content_type"`
}

type MediaProcessorResultThumb struct {
	Width  int   `json:"width"`
	Height int   `json:"height"`
	Bytes  int64 `json:"bytes"`
}

// MediaProcessorStatus is pending, completed with a Result, or failed: the
// queue itself failed (crash, expired job), retryable by the caller.
type MediaProcessorStatus[Result any] struct {
	Status string  `json:"status"` // pending | completed | failed
	Result *Result `json:"result,omitempty"`
	Error  string  `json:"error,omitempty"`
}

// MediaProcessor is IMediaProcessor.
type MediaProcessor[Job, Result any] interface {
	Submit(ctx context.Context, job Job) (string, error)
	Status(ctx context.Context, jobID string) (MediaProcessorStatus[Result], error)
}

type ProcessorFailure struct {
	Code       string  `json:"code"`
	Message    string  `json:"message"`
	Retryable  bool    `json:"retryable"`
	StderrTail *string `json:"stderr_tail,omitempty"`
}

// runpodBaseURL is overridden in tests.
var runpodBaseURL = "https://api.runpod.ai/v2/"

// RunPodMediaProcessor talks to a RunPod Serverless endpoint. RunPod wraps
// every request as {input} and every result as {id, status, output}. The
// worker returns failures as a normal result with status "failed" inside, so
// a RunPod-level FAILED is only an unhandled crash. Every job type of the
// service shares that envelope, so the endpoint decides what the job and
// result look like.
type RunPodMediaProcessor[Job, Result any] struct {
	apiKey  string
	baseURL string
}

func NewRunPodMediaProcessor[Job, Result any](apiKey, endpointID string) *RunPodMediaProcessor[Job, Result] {
	return &RunPodMediaProcessor[Job, Result]{apiKey: apiKey, baseURL: runpodBaseURL + endpointID}
}

func (p *RunPodMediaProcessor[Job, Result]) request(ctx context.Context, method, path string, body any, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.baseURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Content-Type", "application/json")

	res, err := processorHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 10<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("RunPod %d: %s", res.StatusCode, truncate(string(data), 500))
	}
	return json.Unmarshal(data, out)
}

var processorHTTPClient = &http.Client{Timeout: 30 * time.Second}

// truncate is String.prototype.slice(0, n) (UTF-16 units approximated by
// runes).
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func (p *RunPodMediaProcessor[Job, Result]) Submit(ctx context.Context, job Job) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	if err := p.request(ctx, http.MethodPost, "/run", map[string]any{"input": job}, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("RunPod accepted the job without returning an id")
	}
	return out.ID, nil
}

func (p *RunPodMediaProcessor[Job, Result]) Status(ctx context.Context, jobID string) (MediaProcessorStatus[Result], error) {
	var out struct {
		Status string  `json:"status"`
		Output *Result `json:"output"`
		Error  any     `json:"error"`
	}
	if err := p.request(ctx, http.MethodGet, "/status/"+jobID, nil, &out); err != nil {
		return MediaProcessorStatus[Result]{}, err
	}
	switch out.Status {
	case "COMPLETED":
		return MediaProcessorStatus[Result]{Status: "completed", Result: out.Output}, nil
	case "FAILED", "CANCELLED", "TIMED_OUT":
		msg := out.Status
		if s, ok := out.Error.(string); ok && s != "" {
			msg = s
		} else if out.Error != nil && !ok {
			data, _ := json.Marshal(out.Error)
			msg = string(data)
		}
		return MediaProcessorStatus[Result]{Status: "failed", Error: msg}, nil
	}
	return MediaProcessorStatus[Result]{Status: "pending"}, nil
}
