package postoptions

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
)

// VideoCaptionTrack references a native subtitle/caption asset uploaded to the workspace.
type VideoCaptionTrack struct {
	AssetID  string `json:"assetId"`
	Language string `json:"language"`
	Name     string `json:"name,omitempty"`
}

// ValidateCaptionTracks checks a list of native caption tracks for valid language
// tags, track names, duplicates, and track count bounds.
func ValidateCaptionTracks(tracks []VideoCaptionTrack, maxTracks int, allowedLanguages []string, complete bool) error {
	if len(tracks) == 0 {
		return nil
	}
	if maxTracks > 0 && len(tracks) > maxTracks {
		return fmt.Errorf("attach up to %d caption tracks", maxTracks)
	}
	seen := map[string]bool{}
	for _, track := range tracks {
		lang := strings.TrimSpace(track.Language)
		name := strings.TrimSpace(track.Name)
		if complete && strings.TrimSpace(track.AssetID) == "" {
			return fmt.Errorf("each caption track must reference an uploaded subtitle asset")
		}
		if lang == "" || len(lang) > 16 || !validCaptionLang(lang) {
			return fmt.Errorf("choose a valid BCP-47 language code (such as en or es) for each caption track")
		}
		if len(allowedLanguages) > 0 {
			primary := strings.ToLower(strings.SplitN(lang, "-", 2)[0])
			if !slices.Contains(allowedLanguages, primary) {
				return fmt.Errorf("this destination only accepts %s caption tracks", strings.Join(allowedLanguages, ", "))
			}
		}
		if len([]rune(name)) > 150 {
			return fmt.Errorf("keep caption track names under 150 characters")
		}
		key := strings.ToLower(lang) + "|" + strings.ToLower(name)
		if seen[key] {
			return fmt.Errorf("use a distinct language or track name for each caption track")
		}
		seen[key] = true
	}
	return nil
}

func validCaptionLang(lang string) bool {
	parts := strings.Split(lang, "-")
	if len(parts) == 0 || len(parts) > 3 {
		return false
	}
	for i, part := range parts {
		if len(part) < 2 || len(part) > 8 {
			return false
		}
		for _, r := range part {
			if i == 0 && !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
				return false
			}
			if i > 0 && !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
				return false
			}
		}
	}
	return true
}

// YouTubeOptions preserves the creator's explicit upload metadata.
type YouTubeOptions struct {
	Title       string `json:"title"`
	Privacy     string `json:"privacy"`
	MadeForKids *bool  `json:"madeForKids,omitempty"`
	// Tags are snippet.tags; YouTube caps them together (YouTubeTagsLength).
	Tags []string `json:"tags,omitempty"`
	// ContainsSyntheticMedia is status.containsSyntheticMedia: realistic
	// altered or synthetic content.
	ContainsSyntheticMedia bool `json:"containsSyntheticMedia,omitempty"`
	// ThumbnailAssetID is set as the custom thumbnail once the video is live,
	// a follow-up of its own: its failure never fails the video.
	ThumbnailAssetID string `json:"thumbnailAssetId,omitempty"`
	// Captions are native subtitle tracks uploaded via YouTube Data API v3
	// captions.insert as a non-fatal follow-up once the video is live.
	Captions []VideoCaptionTrack `json:"captions,omitempty"`
}

// YouTubeTagsLimit is YouTube's cap on all of a video's tags together.
const YouTubeTagsLimit = 500

// YouTubeTagsLength counts tags as YouTube does: UTF-16 units, plus two for
// the quotes around a tag with a space, plus a comma between tags.
func YouTubeTagsLength(tags []string) int {
	total := max(len(tags)-1, 0)
	for _, tag := range tags {
		total += len(utf16.Encode([]rune(tag)))
		if strings.ContainsFunc(tag, unicode.IsSpace) {
			total += 2
		}
	}
	return total
}

// checkYouTubeTags checks a scheduled snapshot's tags only, so a draft saves
// while it is being edited: Go and the composer can read a tag's case and
// spaces differently, and a draft must never stop saving over it.
func checkYouTubeTags(tags []string, complete bool) error {
	if !complete {
		return nil
	}
	seen := map[string]bool{}
	for _, tag := range tags {
		key := strings.ToLower(tag)
		if strings.TrimSpace(tag) != tag || tag == "" || strings.ContainsAny(tag, "<>,") || seen[key] {
			return fmt.Errorf("YouTube tags are distinct words or phrases without commas or angle brackets")
		}
		seen[key] = true
	}
	if YouTubeTagsLength(tags) > YouTubeTagsLimit {
		return fmt.Errorf("keep YouTube tags under %d characters together", YouTubeTagsLimit)
	}
	return nil
}

// TikTokOptions contains the consent and controls required for direct video posts.
type TikTokOptions struct {
	// SendToApp sends the video to the TikTok app as a draft (the Content
	// Posting API's UPLOAD, under video.upload) for the person to finish and
	// post there. TikTok ignores the controls below then, so none is set.
	SendToApp         bool   `json:"sendToApp,omitempty"`
	CommercialContent bool   `json:"commercialContent,omitempty"`
	Privacy           string `json:"privacy"`
	AllowComments     bool   `json:"allowComments"`
	AllowDuet         bool   `json:"allowDuet"`
	AllowStitch       bool   `json:"allowStitch"`
	BrandOrganic      bool   `json:"brandOrganic"`
	BrandedContent    bool   `json:"brandedContent"`
	MadeWithAI        bool   `json:"madeWithAi"`
	Consent           bool   `json:"consent"`
	// CoverTimestampMs selects the video frame used as the TikTok Direct Post cover
	// (video_cover_timestamp_ms). Ignored/disallowed when SendToApp is true.
	CoverTimestampMs *int `json:"coverTimestampMs,omitempty"`
}

// ValidateVideoOptions checks stored drafts permissively and scheduled snapshots completely.
func ValidateVideoOptions(channel string, youtube *YouTubeOptions, tiktok *TikTokOptions, complete bool) error {
	if youtube != nil && channel != "youtube" || tiktok != nil && channel != "tiktok" {
		return fmt.Errorf("video publishing settings belong to their selected platform")
	}
	if youtube != nil {
		length := len(utf16.Encode([]rune(strings.TrimSpace(youtube.Title))))
		if length > 100 || strings.ContainsAny(youtube.Title, "<>") || (youtube.Privacy != "" && !slices.Contains([]string{"public", "private", "unlisted"}, youtube.Privacy)) {
			return fmt.Errorf("choose a YouTube title of 2 to 100 characters without angle brackets and a valid privacy setting")
		}
		if err := checkYouTubeTags(youtube.Tags, complete); err != nil {
			return err
		}
		if err := ValidateCaptionTracks(youtube.Captions, 20, nil, complete); err != nil {
			return err
		}
		if complete && (length < 2 || youtube.Privacy == "" || youtube.MadeForKids == nil) {
			return fmt.Errorf("choose a YouTube title, privacy and audience before scheduling")
		}
	}
	if tiktok != nil && tiktok.SendToApp {
		if tiktok.CoverTimestampMs != nil || *tiktok != (TikTokOptions{SendToApp: true}) {
			return fmt.Errorf("a TikTok app draft takes its privacy, interactions and disclosures in the TikTok app")
		}
	} else if tiktok != nil {
		if tiktok.CoverTimestampMs != nil && *tiktok.CoverTimestampMs < 0 {
			return fmt.Errorf("choose a non-negative TikTok cover frame timestamp")
		}
		if tiktok.Privacy != "" && !slices.Contains([]string{"PUBLIC_TO_EVERYONE", "MUTUAL_FOLLOW_FRIENDS", "FOLLOWER_OF_CREATOR", "SELF_ONLY"}, tiktok.Privacy) {
			return fmt.Errorf("choose a permitted TikTok privacy setting")
		}
		if complete && tiktok.CommercialContent && !tiktok.BrandOrganic && !tiktok.BrandedContent {
			return fmt.Errorf("indicate whether this TikTok content promotes your brand or another brand")
		}
		if (tiktok.BrandOrganic || tiktok.BrandedContent) && !tiktok.CommercialContent {
			return fmt.Errorf("enable TikTok commercial content disclosure for promotional content")
		}
		if tiktok.BrandedContent && tiktok.Privacy == "SELF_ONLY" {
			return fmt.Errorf("branded TikTok content cannot be private")
		}
		if complete && (tiktok.Privacy == "" || !tiktok.Consent) {
			return fmt.Errorf("choose TikTok privacy and confirm publishing consent before scheduling")
		}
	}
	if complete && (channel == "youtube" && youtube == nil || channel == "tiktok" && tiktok == nil) {
		return fmt.Errorf("choose video publishing settings before scheduling")
	}
	return nil
}

// TikTokCreator contains current provider controls, never credentials.
type TikTokCreator struct {
	Nickname           string   `json:"nickname"`
	PrivacyLevels      []string `json:"privacyLevels"`
	MaxDurationSeconds int      `json:"maxDurationSeconds"`
	CommentDisabled    bool     `json:"commentDisabled"`
	DuetDisabled       bool     `json:"duetDisabled"`
	StitchDisabled     bool     `json:"stitchDisabled"`
}

// Check's refusals that need their own fix: a video outside the account's
// allowance, and creator permissions that are missing. A chosen privacy the
// account no longer offers is fixed in the post's options, like any other.
var (
	ErrVideoTooLong       = errors.New("video exceeds the TikTok account duration allowance or has no verified duration")
	ErrCreatorPermissions = errors.New("TikTok publishing permissions are unavailable; refresh the account before scheduling")
)

// Check refuses unavailable account controls and video media outside the creator's allowance.
func (c *TikTokCreator) Check(o *TikTokOptions, durationMs int) error {
	if err := c.CheckPhoto(o); err != nil {
		return err
	}
	if durationMs <= 0 || durationMs > c.MaxDurationSeconds*1000 {
		return ErrVideoTooLong
	}
	return nil
}

// CheckPhoto validates TikTok creator permissions, privacy, and interaction
// controls for photo carousel posts (which have no video duration).
func (c *TikTokCreator) CheckPhoto(o *TikTokOptions) error {
	if c == nil || o == nil || c.MaxDurationSeconds <= 0 {
		return ErrCreatorPermissions
	}
	// An app draft's privacy is chosen in TikTok.
	if !o.SendToApp && !slices.Contains(c.PrivacyLevels, o.Privacy) {
		return fmt.Errorf("the TikTok account no longer offers the chosen privacy")
	}
	if o.AllowComments && c.CommentDisabled || o.AllowDuet && c.DuetDisabled || o.AllowStitch && c.StitchDisabled {
		return fmt.Errorf("TikTok account settings do not permit the selected interactions")
	}
	return nil
}
