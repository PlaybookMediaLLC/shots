package medialimits

import "testing"

func TestPlanAndTypeLimits(t *testing.T) {
	for _, plan := range []string{"pro", "business", "enterprise"} {
		if UploadBytes("image/png", plan) != 20000000 {
			t.Fatal(plan)
		}
	}
	if UploadBytes("image/jpeg", "free") != 5000000 || UploadBytes("image/gif", "unknown") != 5000000 {
		t.Fatal("free image limit")
	}
	if UploadBytes("application/pdf", "pro") != 100_000_000 || UploadBytes("video/mp4", "pro") != 512<<20 {
		t.Fatal("document/video limit")
	}
}

// Every draft channel has media rules with a source, and a video limit never
// exceeds what Shots accepts for upload.
func TestDestinationsAreComplete(t *testing.T) {
	for _, channel := range []string{"x", "linkedin", "instagram", "threads", "bluesky", "mastodon", "facebook", "pinterest", "gmb"} {
		rules, ok := Limits.Destinations[channel]
		if !ok || rules.MaxMedia < 1 || len(rules.Images) == 0 || len(rules.Docs) == 0 || rules.VerifiedOn == "" {
			t.Fatalf("%s: %+v", channel, rules)
		}
		if rules.Video != nil && (len(rules.Video.Formats) == 0 || rules.Video.MaxBytes < 1 || rules.Video.MaxMs != 0 && rules.Video.MaxMs < rules.Video.MinMs) {
			t.Fatalf("%s video: %+v", channel, rules.Video)
		}
	}
	if tiktok, ok := Limits.Destinations["tiktok"]; !ok || tiktok.MaxMedia != 35 || !tiktok.RequiresMedia || tiktok.Mixed || len(tiktok.Images) == 0 || tiktok.Video == nil || !tiktok.Video.Alone || len(tiktok.Docs) == 0 || tiktok.VerifiedOn == "" {
		t.Fatalf("tiktok: %+v", tiktok)
	}
	if yt, ok := Limits.Destinations["youtube"]; !ok || yt.MaxMedia != 1 || !yt.RequiresMedia || yt.Video == nil || len(yt.Docs) == 0 || yt.VerifiedOn == "" {
		t.Fatalf("youtube: %+v", yt)
	}
	// Pinterest supports video pins with a required cover image; Google Business explicitly does not.
	if pin := Limits.Destinations["pinterest"]; pin.Video == nil || !pin.Video.RequiresCover || pin.Cover == nil {
		t.Fatalf("pinterest video+cover rules missing: %+v", pin)
	}
	if gmb := Limits.Destinations["gmb"]; gmb.Video != nil {
		t.Fatalf("google business must not advertise unsupported video publishing: %+v", gmb.Video)
	}
	// Native caption rules match official provider API constraints.
	if li := Limits.Destinations["linkedin"]; li.Captions == nil || li.Captions.MaxTracks != 1 || len(li.Captions.Languages) != 1 || li.Captions.Languages[0] != "en" || li.Cover == nil {
		t.Fatalf("linkedin captions/cover rules: %+v", li)
	}
	if yt := Limits.Destinations["youtube"]; yt.Captions == nil || yt.Captions.MaxTracks < 1 || yt.Cover == nil {
		t.Fatalf("youtube captions/cover rules: %+v", yt)
	}
	if bsky := Limits.Destinations["bluesky"]; bsky.Captions == nil || bsky.Captions.MaxBytes != 20000 || bsky.Captions.MaxTracks != 20 {
		t.Fatalf("bluesky captions rules: %+v", bsky)
	}
	// Placement-specific encoding profiles are defined for all video-capable destinations
	// and never exceed Shots' ingestion ceiling (Limits.VideoBytes).
	for _, profile := range []string{"standard", "instagram", "instagram-story", "x", "tiktok", "youtube", "youtube-short", "linkedin", "mastodon", "facebook", "facebook-story", "threads", "bluesky", "pinterest"} {
		p, ok := Limits.VideoProfiles[profile]
		if !ok || p.MaxBytes < 1 || p.MaxBytes > Limits.VideoBytes || p.MaxEdge < 1 || p.VideoCodec == "" {
			t.Fatalf("video profile %q incomplete or exceeds Shots ingestion ceiling: %+v", profile, p)
		}
	}
	// X's per-tier limits feed every verified X account; a zero would refuse all X video.
	if x := Limits.Destinations["x"].Video.Accounts; x.Standard.MaxMs < 1 || x.Standard.MaxBytes < 1 || x.Premium.MaxMs < x.Standard.MaxMs || x.Premium.MaxBytes < x.Standard.MaxBytes {
		t.Fatalf("x account video tiers: %+v", x)
	}
}
