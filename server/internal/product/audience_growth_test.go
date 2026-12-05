package product

import (
	"testing"
	"time"
)

func TestValidateHTTPURL(t *testing.T) {
	okCases := []string{
		"https://shots.playbookmedia.io/changelog",
		"http://example.com/path?a=1",
	}
	for _, raw := range okCases {
		parsed, err := validateHTTPURL(raw)
		if err != nil {
			t.Fatalf("expected %q to be valid, got %v", raw, err)
		}
		if parsed.Host == "" {
			t.Fatalf("expected non-empty host for %q", raw)
		}
	}

	badCases := []string{
		"",
		"javascript:alert(1)",
		"ftp://example.com/file",
		"https:///missing-host",
		"data:text/html,hi",
	}
	for _, raw := range badCases {
		if _, err := validateHTTPURL(raw); err == nil {
			t.Fatalf("expected %q to fail validation", raw)
		}
	}
}

func TestComputeNextWeeklyRun(t *testing.T) {
	// Wednesday 2026-12-02 10:00 UTC
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	// Target Friday (5) at 09:00 UTC -> 2 days later
	next := computeNextWeeklyRun(now, 5, "09:00", "UTC")
	want := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Fatalf("got %v, want %v", next, want)
	}

	// Same day but earlier time (08:00) -> rolls to next week
	nextWeek := computeNextWeeklyRun(now, 3, "08:00", "UTC")
	wantNextWeek := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	if !nextWeek.Equal(wantNextWeek) {
		t.Fatalf("got %v, want %v", nextWeek, wantNextWeek)
	}
}

func TestRelevanceForText(t *testing.T) {
	high := relevanceForText("go temporal ent", "How we scaled Go with Ent and Temporal workers", 20)
	low := relevanceForText("go temporal ent", "Best sourdough bread recipes", 0)
	if high <= low {
		t.Fatalf("expected matching technical text (%d) to outrank unrelated text (%d)", high, low)
	}
	if high > 100 {
		t.Fatalf("expected capped score <= 100, got %d", high)
	}
}

func TestComputeVoiceDNA(t *testing.T) {
	samples := []voiceScoredPost{
		{text: "We cut API latency from 420ms to 38ms. Here is the exact query plan.", score: 120},
		{text: "I stopped writing vague changelogs. Now every PR creates a visual proof card.", score: 95},
		{text: "How we fixed flaky webhooks: idempotency keys + exponential backoff.", score: 80},
	}
	dna := computeVoiceDNA(samples)
	if dna.MedianWords <= 0 {
		t.Fatalf("expected positive MedianWords, got %+v", dna)
	}
	if dna.PerspectiveRatio == "" {
		t.Fatalf("expected PerspectiveRatio to be populated")
	}
	if len(dna.NeverSays) == 0 {
		t.Fatalf("expected NeverSays to include anti-slop guardrails")
	}
}
