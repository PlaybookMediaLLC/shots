// Package quality implements Stage 1 deterministic pixel/perceptual quality
// analysis (blank-screen variance detection, 64-bit dHash, baseline diffing)
// and the calibrated 6-check binary VLM quality rubric.
package quality

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math/bits"
)

const (
	// BlankColorThreshold flags a screenshot as blank/flat when >=96% of sampled
	// pixels collapse to a single quantized color bucket.
	BlankColorThreshold = 0.96
)

// PixelReport captures zero-LLM-cost deterministic quality signals from a PNG.
type PixelReport struct {
	Width              int      `json:"width"`
	Height             int      `json:"height"`
	DominantColorRatio float64  `json:"dominantColorRatio"`
	BlankPass          bool     `json:"blankPass"`
	DHashHex           string   `json:"dHashHex"`
	BaselineDiffRatio  *float64 `json:"baselineDiffRatio,omitempty"`
}

// VLMRubric is the calibrated 6-check binary rubric (arXiv 2604.25235 / EMNLP
// 2026 WebRISE) evaluated strictly after the remote browser is closed.
type VLMRubric struct {
	AuthenticatedAppVisible  bool   `json:"authenticatedAppVisible"`
	NoErrorOrBotChallenge    bool   `json:"noErrorOrBotChallenge"`
	NoLoadingSkeleton        bool   `json:"noLoadingSkeleton"`
	ShowsTargetReleaseChange bool   `json:"showsTargetReleaseChange"`
	CleanUnclippedLayout     bool   `json:"cleanUnclippedLayout"`
	NoExposedSecretsOrPII    bool   `json:"noExposedSecretsOrPii"`
	Reason                   string `json:"reason,omitempty"`
}

// Passed reports whether every required binary check passed.
func (r VLMRubric) Passed() bool {
	return r.AuthenticatedAppVisible &&
		r.NoErrorOrBotChallenge &&
		r.NoLoadingSkeleton &&
		r.ShowsTargetReleaseChange &&
		r.CleanUnclippedLayout &&
		r.NoExposedSecretsOrPII
}

// FailureReasons lists stable machine-readable codes for any failed rubric checks.
func (r VLMRubric) FailureReasons() []string {
	var reasons []string
	if !r.AuthenticatedAppVisible {
		reasons = append(reasons, "not_authenticated_app")
	}
	if !r.NoErrorOrBotChallenge {
		reasons = append(reasons, "error_or_bot_challenge")
	}
	if !r.NoLoadingSkeleton {
		reasons = append(reasons, "loading_skeleton_visible")
	}
	if !r.ShowsTargetReleaseChange {
		reasons = append(reasons, "target_change_missing")
	}
	if !r.CleanUnclippedLayout {
		reasons = append(reasons, "clipped_or_broken_layout")
	}
	if !r.NoExposedSecretsOrPII {
		reasons = append(reasons, "exposed_pii_or_secret")
	}
	return reasons
}

const maxAnalyzePixels = 40_000_000

// AnalyzePNG decodes a captured screenshot, runs blank/flat-color detection,
// computes a 64-bit horizontal gradient dHash, and optionally computes the
// normalized Hamming distance against a prior baseline SurfaceCapture dHash.
func AnalyzePNG(raw []byte, baselineDHash string) (*PixelReport, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode image config: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxAnalyzePixels {
		return nil, errors.New("image dimensions out of bounds")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("empty image dimensions")
	}

	// Sample a 32x32 grid into 4-bit-per-channel color buckets to catch blank
	// white/black/solid-background or stuck challenge screens cheaply.
	const grid = 32
	buckets := make(map[uint16]int, 64)
	total := 0
	maxBucket := 0
	for gy := 0; gy < grid; gy++ {
		py := bounds.Min.Y + (gy*h)/grid
		for gx := 0; gx < grid; gx++ {
			px := bounds.Min.X + (gx*w)/grid
			r, g, b, _ := img.At(px, py).RGBA()
			key := uint16(((r >> 12) << 8) | ((g >> 12) << 4) | (b >> 12))
			buckets[key]++
			if buckets[key] > maxBucket {
				maxBucket = buckets[key]
			}
			total++
		}
	}
	dominant := float64(maxBucket) / float64(max(total, 1))

	// Compute 64-bit dHash (9x8 luma grid, 64 adjacent horizontal comparisons).
	dhash := computeDHash(img, bounds)
	dhashHex := fmt.Sprintf("%016x", dhash)

	report := &PixelReport{
		Width:              w,
		Height:             h,
		DominantColorRatio: dominant,
		BlankPass:          dominant < BlankColorThreshold,
		DHashHex:           dhashHex,
	}
	if baselineDHash != "" {
		if dist, err := DHashDiffRatio(baselineDHash, dhashHex); err == nil {
			report.BaselineDiffRatio = &dist
		}
	}
	return report, nil
}

func computeDHash(img image.Image, bounds image.Rectangle) uint64 {
	const cols, rows = 9, 8
	w, h := bounds.Dx(), bounds.Dy()
	var luma [rows][cols]uint32
	for y := 0; y < rows; y++ {
		y0 := bounds.Min.Y + (y*h)/rows
		y1 := max(y0+1, bounds.Min.Y+((y+1)*h)/rows)
		for x := 0; x < cols; x++ {
			x0 := bounds.Min.X + (x*w)/cols
			x1 := max(x0+1, bounds.Min.X+((x+1)*w)/cols)
			// Box average up to 4x4 sub-samples per cell for stable perceptual hashing.
			var sum, n uint64
			stepY := max(1, (y1-y0)/4)
			stepX := max(1, (x1-x0)/4)
			for sy := y0; sy < y1; sy += stepY {
				for sx := x0; sx < x1; sx += stepX {
					r, g, b, _ := img.At(sx, sy).RGBA()
					sum += (299*uint64(r) + 587*uint64(g) + 114*uint64(b)) / 1000
					n++
				}
			}
			luma[y][x] = uint32(sum / max(n, 1))
		}
	}
	var hash uint64
	var bit uint
	for y := 0; y < rows; y++ {
		for x := 0; x < cols-1; x++ {
			if luma[y][x] > luma[y][x+1] {
				hash |= 1 << bit
			}
			bit++
		}
	}
	return hash
}

// DHashDiffRatio returns the normalized Hamming distance [0.0, 1.0] between
// two 16-hex-character 64-bit dHashes.
func DHashDiffRatio(aHex, bHex string) (float64, error) {
	a, err := parseDHash(aHex)
	if err != nil {
		return 0, err
	}
	b, err := parseDHash(bHex)
	if err != nil {
		return 0, err
	}
	return float64(bits.OnesCount64(a^b)) / 64.0, nil
}

func parseDHash(s string) (uint64, error) {
	if len(s) != 16 {
		return 0, errors.New("invalid dhash length")
	}
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != 8 {
		return 0, errors.New("invalid dhash hex")
	}
	var v uint64
	for _, b := range raw {
		v = (v << 8) | uint64(b)
	}
	return v, nil
}
