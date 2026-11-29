package videoprocessing

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/medialimits"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/mediavideo"
)

// ClipSegment represents one inclusive time range [StartMs, EndMs] to keep from
// the source video. Multiple segments are trimmed via input seeking and joined
// in order with synchronized audio/video timestamps.
type ClipSegment struct {
	StartMs int `json:"startMs"`
	EndMs   int `json:"endMs"`
}

// CropRect defines a normalized [0..1] crop region relative to source dimensions.
type CropRect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// ReframeSpec defines target aspect ratio / framing behavior without silent cropping.
type ReframeSpec struct {
	// TargetWidth and TargetHeight define the target canvas (even dimensions, <= maxEdge).
	TargetWidth  int `json:"targetWidth,omitempty"`
	TargetHeight int `json:"targetHeight,omitempty"`
	// Mode: "original" | "cover" | "contain" | "blur_pad"
	Mode     string  `json:"mode,omitempty"`
	FocusX   float64 `json:"focusX,omitempty"`   // 0..1, default 0.5
	FocusY   float64 `json:"focusY,omitempty"`   // 0..1, default 0.5
	PadColor string  `json:"padColor,omitempty"` // hex #RRGGBB for contain mode
}

// AudioRecipe controls volume, mute, fades, and loudness normalization.
type AudioRecipe struct {
	Mute              bool    `json:"mute,omitempty"`
	GainDB            float64 `json:"gainDb,omitempty"`            // -24..+18
	FadeInMs          int     `json:"fadeInMs,omitempty"`          // >= 0
	FadeOutMs         int     `json:"fadeOutMs,omitempty"`         // >= 0
	NormalizeLoudness bool    `json:"normalizeLoudness,omitempty"` // EBU R128 loudnorm
}

// VideoRecipe defines explicit, user-approved video edits and repurposing transforms
// executed by the isolated FFmpeg worker on a preserved source asset.
type VideoRecipe struct {
	Segments       []ClipSegment `json:"segments,omitempty"`
	RotationDeg    int           `json:"rotationDeg,omitempty"` // 0, 90, 180, 270
	Crop           *CropRect     `json:"crop,omitempty"`
	Reframe        *ReframeSpec  `json:"reframe,omitempty"`
	Audio          *AudioRecipe  `json:"audio,omitempty"`
	TargetBitrateK int           `json:"targetBitrateK,omitempty"`
	AvoidUpscale   bool          `json:"avoidUpscale,omitempty"`
}

// Validate checks a VideoRecipe's bounds before constructing FFmpeg filtergraphs.
func (r *VideoRecipe) Validate() error {
	if r == nil {
		return nil
	}
	if len(r.Segments) > 32 {
		return fmt.Errorf("at most 32 clip segments are supported")
	}
	for i, seg := range r.Segments {
		if seg.StartMs < 0 || seg.EndMs <= seg.StartMs {
			return fmt.Errorf("segment %d has invalid time bounds [%d, %d]", i, seg.StartMs, seg.EndMs)
		}
	}
	switch r.RotationDeg {
	case 0, 90, 180, 270:
	default:
		return fmt.Errorf("rotation must be 0, 90, 180, or 270 degrees")
	}
	if r.Crop != nil {
		if r.Crop.X < 0 || r.Crop.Y < 0 || r.Crop.W < 0.02 || r.Crop.H < 0.02 ||
			r.Crop.X+r.Crop.W > 1.0 || r.Crop.Y+r.Crop.H > 1.0 {
			return fmt.Errorf("crop rectangle must lie within [0, 1] with width/height >= 0.02")
		}
	}
	if r.Reframe != nil {
		switch r.Reframe.Mode {
		case "", "original", "cover", "contain", "blur_pad":
		default:
			return fmt.Errorf("unsupported reframe mode %q", r.Reframe.Mode)
		}
		if r.Reframe.TargetWidth < 0 || r.Reframe.TargetHeight < 0 ||
			r.Reframe.TargetWidth > 3840 || r.Reframe.TargetHeight > 3840 {
			return fmt.Errorf("reframe target dimensions out of bounds")
		}
		if r.Reframe.PadColor != "" && !validHexColor(r.Reframe.PadColor) {
			return fmt.Errorf("padColor must be a #RRGGBB hex color")
		}
	}
	if r.Audio != nil {
		if r.Audio.GainDB < -24 || r.Audio.GainDB > 18 {
			return fmt.Errorf("audio gain must be between -24 dB and +18 dB")
		}
		if r.Audio.FadeInMs < 0 || r.Audio.FadeOutMs < 0 {
			return fmt.Errorf("audio fades must be non-negative")
		}
	}
	if r.TargetBitrateK < 0 || r.TargetBitrateK > 50_000 {
		return fmt.Errorf("target bitrate out of bounds")
	}
	return nil
}

func validHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, c := range s[1:] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func evenDim(v int) int {
	if v < 2 {
		return 2
	}
	return v - (v % 2)
}

type resolvedProfile struct {
	maxEdge int
	crf     int
	audioK  int
	maxFPS  int
}

func resolveProfileParams(profile medialimits.VideoProfile) resolvedProfile {
	p := resolvedProfile{
		maxEdge: profile.MaxEdge,
		crf:     profile.CRF,
		audioK:  profile.AudioBitrateK,
		maxFPS:  profile.MaxFPS,
	}
	if p.maxEdge <= 0 {
		p.maxEdge = 1920
	}
	if p.crf <= 0 || p.crf > 35 {
		p.crf = 22
	}
	if p.audioK <= 0 {
		p.audioK = 160
	}
	if p.maxFPS <= 0 {
		p.maxFPS = 30
	}
	return p
}

func sandboxPrefixArgs() []string {
	return []string{
		"-y",
		"-nostdin",
		"-loglevel", "error",
		"-nostats",
		"-protocol_whitelist", "file",
		"-format_whitelist", "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm",
	}
}

func appendCommonOutputTail(args []string, profile medialimits.VideoProfile, p resolvedProfile, targetBitrateK int, includeAudio bool, outputPath string) []string {
	args = append(args,
		"-sn",
		"-dn",
		"-t", strconv.Itoa(maxDurationSeconds),
		"-fpsmax", strconv.Itoa(p.maxFPS),
		"-c:v", "libx264",
		"-preset", "medium",
		"-pix_fmt", "yuv420p",
	)
	if targetBitrateK > 0 {
		args = append(args,
			"-b:v", fmt.Sprintf("%dk", targetBitrateK),
			"-maxrate", fmt.Sprintf("%dk", targetBitrateK*3/2),
			"-bufsize", fmt.Sprintf("%dk", targetBitrateK*2),
		)
	} else {
		args = append(args, "-crf", strconv.Itoa(p.crf))
	}
	if includeAudio {
		args = append(args,
			"-c:a", "aac",
			"-b:a", fmt.Sprintf("%dk", p.audioK),
			"-ac", "2",
			"-ar", "48000",
		)
	} else {
		args = append(args, "-an")
	}
	args = append(args,
		"-movflags", "+faststart",
		"-map_metadata", "-1",
		"-max_muxing_queue_size", "1024",
		"-threads", "2",
	)
	if profile.MaxBytes > 0 {
		// Stop encoding immediately past MaxBytes+1 so oversized outputs still trip the explicit limit check.
		args = append(args, "-fs", strconv.FormatInt(int64(profile.MaxBytes)+1, 10))
	}
	return append(args, outputPath)
}

// buildRecipeFFmpegArgs builds sandboxed FFmpeg arguments honoring both the
// destination VideoProfile and any explicit VideoRecipe (per-segment input seeking,
// rotate, crop, cover/contain/blur_pad reframe with focal point, avoidUpscale,
// and audio gain/mute/fades/loudnorm).
func buildRecipeFFmpegArgs(inputPath, outputPath string, profile medialimits.VideoProfile, recipe *VideoRecipe, inInfo mediavideo.Info) []string {
	if recipe == nil {
		return ffmpegArgs(inputPath, outputPath, profile)
	}
	p := resolveProfileParams(profile)
	args := sandboxPrefixArgs()

	var filters []string
	videoLabel := "0:v:0"
	audioLabel := "0:a:0"
	muteAudio := recipe.Audio != nil && recipe.Audio.Mute
	includeAudio := inInfo.HasAudio && !muteAudio

	// 1. Trim / Split / Join using per-segment fast input seeking (-ss/-to before -i)
	// so skipped ranges jump via the container index instead of decoding from t=0
	// or buffering uncompressed frames across fanned-out trim branches.
	totalDurationSec := float64(inInfo.DurationMs) / 1000.0
	if len(recipe.Segments) > 0 {
		totalDurationSec = 0
		var concatInputs []string
		for i, seg := range recipe.Segments {
			startSec := float64(seg.StartMs) / 1000.0
			endSec := float64(seg.EndMs) / 1000.0
			totalDurationSec += endSec - startSec
			args = append(args,
				"-ss", fmt.Sprintf("%.3f", startSec),
				"-to", fmt.Sprintf("%.3f", endSec),
				"-i", inputPath,
			)
			vOut := fmt.Sprintf("vseg%d", i)
			filters = append(filters, fmt.Sprintf("[%d:v:0]setpts=PTS-STARTPTS[%s]", i, vOut))
			concatInputs = append(concatInputs, "["+vOut+"]")
			if includeAudio {
				aOut := fmt.Sprintf("aseg%d", i)
				filters = append(filters, fmt.Sprintf("[%d:a:0]asetpts=PTS-STARTPTS[%s]", i, aOut))
				concatInputs = append(concatInputs, "["+aOut+"]")
			}
		}
		if len(recipe.Segments) == 1 {
			videoLabel = "vseg0"
			if includeAudio {
				audioLabel = "aseg0"
			}
		} else if includeAudio {
			filters = append(filters, fmt.Sprintf("%sconcat=n=%d:v=1:a=1[vcat][acat]", strings.Join(concatInputs, ""), len(recipe.Segments)))
			videoLabel, audioLabel = "vcat", "acat"
		} else {
			filters = append(filters, fmt.Sprintf("%sconcat=n=%d:v=1:a=0[vcat]", strings.Join(concatInputs, ""), len(recipe.Segments)))
			videoLabel = "vcat"
		}
	} else {
		args = append(args, "-i", inputPath)
	}

	// Effective source dimensions after rotation & crop (used when AvoidUpscale is enabled).
	srcW, srcH := inInfo.Width, inInfo.Height
	if recipe.RotationDeg == 90 || recipe.RotationDeg == 270 {
		srcW, srcH = srcH, srcW
	}
	if recipe.Crop != nil && srcW > 0 && srcH > 0 {
		srcW = evenDim(int(math.Round(float64(srcW) * recipe.Crop.W)))
		srcH = evenDim(int(math.Round(float64(srcH) * recipe.Crop.H)))
	}

	// 2. Video spatial chain: rotation -> crop -> reframe/scale.
	var vChain []string
	switch recipe.RotationDeg {
	case 90:
		vChain = append(vChain, "transpose=1")
	case 180:
		vChain = append(vChain, "transpose=1,transpose=1")
	case 270:
		vChain = append(vChain, "transpose=2")
	}
	if recipe.Crop != nil {
		vChain = append(vChain, fmt.Sprintf(
			"crop=max(2\\,min(iw-trunc(iw*%.6f)\\,trunc(iw*%.6f/2)*2)):max(2\\,min(ih-trunc(ih*%.6f)\\,trunc(ih*%.6f/2)*2)):trunc(iw*%.6f):trunc(ih*%.6f)",
			recipe.Crop.X, recipe.Crop.W, recipe.Crop.Y, recipe.Crop.H, recipe.Crop.X, recipe.Crop.Y,
		))
	}

	reframe := recipe.Reframe
	if reframe != nil && reframe.Mode != "" && reframe.Mode != "original" && reframe.TargetWidth > 0 && reframe.TargetHeight > 0 {
		tw := evenDim(min(reframe.TargetWidth, p.maxEdge))
		th := evenDim(min(reframe.TargetHeight, p.maxEdge))
		if recipe.AvoidUpscale && srcW > 0 && srcH > 0 {
			srcLong := max(srcW, srcH)
			tgtLong := max(tw, th)
			if tgtLong > srcLong {
				scale := float64(srcLong) / float64(tgtLong)
				tw = evenDim(int(math.Floor(float64(tw) * scale)))
				th = evenDim(int(math.Floor(float64(th) * scale)))
			}
		}
		fx := reframe.FocusX
		fy := reframe.FocusY
		if fx <= 0 && fy <= 0 {
			fx, fy = 0.5, 0.5
		}
		fx = math.Max(0, math.Min(1, fx))
		fy = math.Max(0, math.Min(1, fy))

		preLabel := videoLabel
		if len(vChain) > 0 {
			filters = append(filters, fmt.Sprintf("[%s]%s[vpre]", videoLabel, strings.Join(vChain, ",")))
			preLabel = "vpre"
		}
		switch reframe.Mode {
		case "cover":
			filters = append(filters, fmt.Sprintf(
				"[%s]scale=%d:%d:force_original_aspect_ratio=increase,crop=%d:%d:trunc((iw-%d)*%.4f):trunc((ih-%d)*%.4f),setsar=1[vout]",
				preLabel, tw, th, tw, th, tw, fx, th, fy,
			))
		case "contain":
			padColor := "0x000000"
			if reframe.PadColor != "" {
				padColor = "0x" + strings.TrimPrefix(reframe.PadColor, "#")
			}
			filters = append(filters, fmt.Sprintf(
				"[%s]scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:color=%s,setsar=1[vout]",
				preLabel, tw, th, tw, th, padColor,
			))
		case "blur_pad":
			// Blur at 1/8 scale then bilinearly upscale (~50x faster than full-res gblur).
			bw := evenDim(max(16, tw/8))
			bh := evenDim(max(16, th/8))
			filters = append(filters, fmt.Sprintf(
				"[%s]split=2[vbg][vfg];[vbg]scale=%d:%d:force_original_aspect_ratio=increase,crop=%d:%d,gblur=sigma=3,scale=%d:%d:flags=bilinear[bgblur];[vfg]scale=%d:%d:force_original_aspect_ratio=decrease[fgscaled];[bgblur][fgscaled]overlay=(W-w)/2:(H-h)/2,setsar=1[vout]",
				preLabel, bw, bh, bw, bh, tw, th, tw, th,
			))
		}
		videoLabel = "vout"
	} else {
		// Scale down only (never upscale) keeping even yuv420p dimensions.
		vChain = append(vChain, fmt.Sprintf(
			"scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease,scale=trunc(iw/2)*2:trunc(ih/2)*2",
			p.maxEdge, p.maxEdge,
		))
		filters = append(filters, fmt.Sprintf("[%s]%s[vout]", videoLabel, strings.Join(vChain, ",")))
		videoLabel = "vout"
	}

	// 3. Audio chain: gain, loudness normalization, fades.
	if includeAudio && recipe.Audio != nil {
		var aChain []string
		if math.Abs(recipe.Audio.GainDB) > 0.05 {
			aChain = append(aChain, fmt.Sprintf("volume=%.2fdB", recipe.Audio.GainDB))
		}
		if recipe.Audio.NormalizeLoudness {
			aChain = append(aChain, "loudnorm=I=-16:TP=-1.5:LRA=11")
		}
		if recipe.Audio.FadeInMs > 0 {
			aChain = append(aChain, fmt.Sprintf("afade=t=in:st=0:d=%.3f", float64(recipe.Audio.FadeInMs)/1000.0))
		}
		if recipe.Audio.FadeOutMs > 0 && totalDurationSec > 0 {
			fadeOutSec := float64(recipe.Audio.FadeOutMs) / 1000.0
			startOut := math.Max(0, totalDurationSec-fadeOutSec)
			aChain = append(aChain, fmt.Sprintf("afade=t=out:st=%.3f:d=%.3f", startOut, fadeOutSec))
		}
		if len(aChain) > 0 {
			filters = append(filters, fmt.Sprintf("[%s]%s[aout]", audioLabel, strings.Join(aChain, ",")))
			audioLabel = "aout"
		}
	}

	args = append(args, "-filter_complex", strings.Join(filters, ";"))
	args = append(args, "-map", "["+videoLabel+"]")
	if includeAudio {
		if audioLabel == "0:a:0" {
			args = append(args, "-map", "0:a:0?")
		} else {
			args = append(args, "-map", "["+audioLabel+"]")
		}
	}
	return appendCommonOutputTail(args, profile, p, recipe.TargetBitrateK, includeAudio, outputPath)
}
