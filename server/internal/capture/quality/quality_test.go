package quality

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func makePNG(t *testing.T, draw func(x, y int) color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 160, 90))
	for y := 0; y < 90; y++ {
		for x := 0; x < 160; x++ {
			img.SetRGBA(x, y, draw(x, y))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAnalyzePNGBlankAndBaselineDiff(t *testing.T) {
	blank := makePNG(t, func(_, _ int) color.RGBA { return color.RGBA{255, 255, 255, 255} })
	rep, err := AnalyzePNG(blank, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.BlankPass {
		t.Fatalf("expected blank white screen to fail BlankPass, dominant=%.2f", rep.DominantColorRatio)
	}

	uiA := makePNG(t, func(x, y int) color.RGBA {
		if x < 40 {
			return color.RGBA{20, 30, 50, 255}
		}
		return color.RGBA{uint8((x * 255) / 160), uint8((y * 255) / 90), 220, 255}
	})
	repA, err := AnalyzePNG(uiA, "")
	if err != nil {
		t.Fatal(err)
	}
	if !repA.BlankPass || len(repA.DHashHex) != 16 {
		t.Fatalf("expected rich UI to pass BlankPass and compute 16-char dHash: %+v", repA)
	}

	// Identical UI should produce diffRatio == 0.
	repSame, err := AnalyzePNG(uiA, repA.DHashHex)
	if err != nil || repSame.BaselineDiffRatio == nil || *repSame.BaselineDiffRatio != 0 {
		t.Fatalf("expected zero diff for identical image: %+v err=%v", repSame, err)
	}

	// Inverted/different UI should show measurable perceptual diff.
	uiB := makePNG(t, func(x, y int) color.RGBA {
		return color.RGBA{uint8(255 - (x*255)/160), uint8(255 - (y*255)/90), 40, 255}
	})
	repB, err := AnalyzePNG(uiB, repA.DHashHex)
	if err != nil || repB.BaselineDiffRatio == nil || *repB.BaselineDiffRatio < 0.25 {
		t.Fatalf("expected substantial perceptual diff: %+v err=%v", repB, err)
	}
}

func TestVLMRubric(t *testing.T) {
	ok := VLMRubric{
		AuthenticatedAppVisible:  true,
		NoErrorOrBotChallenge:    true,
		NoLoadingSkeleton:        true,
		ShowsTargetReleaseChange: true,
		CleanUnclippedLayout:     true,
		NoExposedSecretsOrPII:    true,
	}
	if !ok.Passed() || len(ok.FailureReasons()) != 0 {
		t.Fatalf("expected rubric to pass: %+v", ok)
	}
	bad := ok
	bad.NoLoadingSkeleton = false
	bad.NoExposedSecretsOrPII = false
	if bad.Passed() || len(bad.FailureReasons()) != 2 {
		t.Fatalf("expected 2 failures, got %v", bad.FailureReasons())
	}
}

func TestAnalyzePNGRejectsCorruptAndDecompressionBombs(t *testing.T) {
	if _, err := AnalyzePNG(nil, ""); err == nil {
		t.Fatal("expected error for empty bytes")
	}
	if _, err := AnalyzePNG([]byte("not-a-png"), ""); err == nil {
		t.Fatal("expected error for corrupt PNG bytes")
	}
	// Craft a minimal valid PNG IHDR claiming 10000x5000 (50M pixels > 40M limit).
	base := makePNG(t, func(_, _ int) color.RGBA { return color.RGBA{10, 20, 30, 255} })
	// PNG signature (8 bytes) + IHDR length (4 bytes) + "IHDR" (4 bytes) = offset 16 for width/height.
	bomb := append([]byte(nil), base...)
	bomb[16], bomb[17], bomb[18], bomb[19] = 0x00, 0x00, 0x27, 0x10 // width = 10000
	bomb[20], bomb[21], bomb[22], bomb[23] = 0x00, 0x00, 0x13, 0x88 // height = 5000
	if _, err := AnalyzePNG(bomb, ""); err == nil {
		t.Fatal("expected oversized PNG dimensions to be rejected before decoding")
	}
}
