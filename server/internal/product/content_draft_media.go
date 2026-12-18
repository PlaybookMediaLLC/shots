package product

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/medialimits"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/mediavideo"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/postoptions"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialidentity"
)

// Scheduling checks each post's media against its channel's published limits
// (medialimits.Destinations), so an unsupported combination is refused with a
// reason before it is queued, never dropped or left for the provider to
// reject. The composer reads the same rules.

var draftChannelLabels = map[string]string{
	"tiktok": "TikTok", "youtube": "YouTube", "x": "X", "linkedin": "LinkedIn", "instagram": "Instagram", "threads": "Threads", "bluesky": "Bluesky", "mastodon": "Mastodon",
	"facebook": "Facebook", "pinterest": "Pinterest", "gmb": "Google Business", "devto": "Dev.to", "hashnode": "Hashnode",
}

// draftMediaLimit is how many attachments one post on a channel takes.
func draftMediaLimit(channel string) int {
	return medialimits.Limits.Destinations[channel].MaxMedia
}

// clock writes a duration as minutes and seconds, such as 2:05.
func clock(ms int) string {
	seconds := (ms + 500) / 1000
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

// formatNames writes MIME types as people know them: JPEG, PNG, MP4.
func formatNames(types []string) string {
	names := make([]string, len(types))
	for i, value := range types {
		name := strings.ToUpper(strings.TrimPrefix(strings.TrimPrefix(value, "image/"), "video/"))
		names[i] = map[string]string{"QUICKTIME": "MOV", "JPEG": "JPEG"}[name]
		if names[i] == "" {
			names[i] = name
		}
	}
	return strings.Join(names, ", ")
}

// readMediaAssets pages a workspace's selected uploads or derivatives. A
// batch of 26 X galleries already exceeds the default Ent limit of 500.
// Keep ID order here. The target's own IDs determine attachment order.
func readMediaAssets(ctx context.Context, query *ent.AssetQuery) ([]*ent.Asset, error) {
	const size = 400
	query.Order(ent.Asc(asset.FieldID)).Limit(size)
	var all []*ent.Asset
	for {
		page := query.Clone()
		if len(all) > 0 {
			page.Where(asset.IDGT(all[len(all)-1].ID))
		}
		rows, err := page.All(ctx)
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
		if len(rows) < size {
			return all, nil
		}
	}
}

// loadDraftAssetsMap batch-loads uploaded workspace assets by ID so target,
// capability, and reply validators share the same rows.
func loadDraftAssetsMap(ctx context.Context, client *ent.Client, organizationID string, ids []string) (map[string]*ent.Asset, error) {
	byID := make(map[string]*ent.Asset, len(ids))
	if len(ids) == 0 {
		return byID, nil
	}
	rows, err := readMediaAssets(ctx, client.Asset.Query().Where(asset.IDIn(ids...), asset.OrganizationID(organizationID), asset.StatusEQ(asset.StatusUPLOADED)))
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		byID[row.ID] = row
	}
	return byID, nil
}

// draftMediaRowsFromMap returns a post's assets in order from a preloaded map.
func draftMediaRowsFromMap(ids []string, byID map[string]*ent.Asset) ([]*ent.Asset, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ordered := make([]*ent.Asset, 0, len(ids))
	for _, id := range ids {
		row := byID[id]
		if row == nil {
			return nil, invalid("Every attachment must be an uploaded asset of this workspace.")
		}
		ordered = append(ordered, row)
	}
	return ordered, nil
}

// draftMediaRows loads a post's assets in their order.
func draftMediaRows(ctx context.Context, client *ent.Client, organizationID string, ids []string) ([]*ent.Asset, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	byID, err := loadDraftAssetsMap(ctx, client, organizationID, ids)
	if err != nil {
		return nil, err
	}
	return draftMediaRowsFromMap(ids, byID)
}

// checkDraftMedia checks one post's attachments, in order, for a channel.
func checkDraftMedia(channel string, rows []*ent.Asset) error {
	rules, ok := medialimits.Limits.Destinations[channel]
	if !ok {
		return nil
	}
	if channel == "x" && socialidentity.XMixedMediaEnabled() {
		// Destination contains shared pointers. Do not change the global rules.
		gif, video := *rules.GIF, *rules.Video
		gif.Alone, video.Alone, rules.Mixed = false, false, true
		rules.GIF, rules.Video = &gif, &video
	}
	return checkMedia(draftChannelLabels[channel], rules, rows)
}

// checkStoryMedia checks a story's attachment against its destination's story rules.
func checkStoryMedia(channel string, rows []*ent.Asset) error {
	rules := medialimits.Limits.Destinations[channel].Story
	if rules == nil {
		return invalid(draftChannelLabels[channel] + " takes no stories.")
	}
	return checkMedia(storyLabel(channel), *rules, rows)
}

// storyLabel names a channel's story as the composer does: "An Instagram story".
func storyLabel(channel string) string {
	label := draftChannelLabels[channel]
	if strings.ContainsAny(label[:1], "AEIOU") {
		return "An " + label + " story"
	}
	return "A " + label + " story"
}

// plural is a noun for a count: "1 attachment", "4 attachments".
func plural(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}

// checkMedia checks attachments, in order, against one set of rules.
func checkMedia(label string, rules medialimits.Destination, rows []*ent.Asset) error {
	if len(rows) == 0 {
		if rules.RequiresMedia {
			switch {
			case len(rules.Images) == 0:
				return conflict(label + " needs one video. Add one to the post.")
			case rules.Video == nil:
				return conflict(label + " needs an image. Add one to the post.")
			}
			return conflict(label + " needs at least one image or video. Add one to the post.")
		}
		return nil
	}
	if len(rows) > rules.MaxMedia {
		return invalid(fmt.Sprintf("%s takes up to %d %s in one post; this one has %d. Remove some, or schedule them as separate posts.", label, rules.MaxMedia, plural(rules.MaxMedia, "attachment"), len(rows)))
	}
	images, gifs, videos := 0, 0, 0
	for i, row := range rows {
		item := fmt.Sprintf("Attachment %d", i+1)
		switch {
		case row.MediaType == "image/gif":
			if rules.GIF == nil {
				return conflict(fmt.Sprintf("%s can't show a GIF's animation. Upload %s as an MP4 video, or remove it from the %s post.", label, strings.ToLower(item), label))
			}
			if row.Bytes > rules.GIF.MaxBytes {
				return conflict(fmt.Sprintf("%s takes GIFs up to %d MB; %s is %.1f MB.", label, rules.GIF.MaxBytes/1_000_000, strings.ToLower(item), float64(row.Bytes)/1_000_000))
			}
			gifs++
		case strings.HasPrefix(row.MediaType, "image/"):
			if !slices.Contains(rules.Images, row.MediaType) {
				return conflict(fmt.Sprintf("%s takes %s images; %s is %s.", label, formatNames(rules.Images), strings.ToLower(item), formatNames([]string{row.MediaType})))
			}
			if rules.ImageMaxBytes > 0 && row.Bytes > rules.ImageMaxBytes {
				return conflict(fmt.Sprintf("%s takes images up to %d MB; %s is %.1f MB.", label, rules.ImageMaxBytes>>20, strings.ToLower(item), float64(row.Bytes)/(1<<20)))
			}
			if row.Width != nil && row.Height != nil {
				if *row.Width < rules.MinImageWidth {
					return conflict(fmt.Sprintf("%s needs images at least %d pixels wide; %s is %d.", label, rules.MinImageWidth, strings.ToLower(item), *row.Width))
				}
				if ratio := float64(*row.Width) / float64(*row.Height); rules.Aspect != nil && (ratio < rules.Aspect.Min-0.005 || ratio > rules.Aspect.Max+0.005) {
					return conflict(fmt.Sprintf("%s takes images from 4:5 portrait to 1.91:1 landscape; %s is %d×%d. Crop it before scheduling.", label, strings.ToLower(item), *row.Width, *row.Height))
				}
			}
			images++
		case strings.HasPrefix(row.MediaType, "video/"):
			video := rules.Video
			if video == nil {
				return conflict(label + " doesn't take video here.")
			}
			if !slices.Contains(video.Formats, row.MediaType) {
				return conflict(fmt.Sprintf("%s takes %s video; %s is %s. Export it as MP4.", label, formatNames(video.Formats), strings.ToLower(item), formatNames([]string{row.MediaType})))
			}
			effectiveMaxBytes := video.MaxBytes
			if medialimits.Limits.VideoBytes > 0 && effectiveMaxBytes > medialimits.Limits.VideoBytes {
				effectiveMaxBytes = medialimits.Limits.VideoBytes
			}
			if row.Bytes > effectiveMaxBytes {
				return conflict(fmt.Sprintf("%s takes videos up to %d MB; %s is %d MB.", label, effectiveMaxBytes/1_000_000, strings.ToLower(item), row.Bytes/1_000_000))
			}
			if video.MinMs > 0 || video.MaxMs > 0 {
				if row.DurationMs == nil || *row.DurationMs == 0 {
					return conflict(fmt.Sprintf("Shots couldn't read the length of %s. Export it again as MP4 and upload it.", strings.ToLower(item)))
				}
				if duration := *row.DurationMs; duration < video.MinMs || video.MaxMs > 0 && duration > video.MaxMs {
					span := fmt.Sprintf("from %s to %s long", clock(video.MinMs), clock(video.MaxMs))
					if video.MaxMs == 0 {
						span = "at least " + clock(video.MinMs) + " long"
					} else if video.MinMs == 0 {
						span = "up to " + clock(video.MaxMs) + " long"
					}
					return conflict(fmt.Sprintf("%s takes videos %s; %s is %s. Trim it, or choose another destination.", label, span, strings.ToLower(item), clock(duration)))
				}
			}
			videos++
		case row.MediaType == "application/pdf":
			return conflict("A PDF goes to LinkedIn as a document. Use the document option instead of attaching it.")
		default:
			return conflict(fmt.Sprintf("%s can't publish %s files.", label, row.MediaType))
		}
	}
	if len(rows) > 1 && (gifs > 0 && rules.GIF.Alone || videos > 0 && rules.Video.Alone) {
		return conflict(fmt.Sprintf("%s posts a video or GIF on its own. Move the other attachments to a separate post.", label))
	}
	if rules.MaxGIFs > 0 && gifs > rules.MaxGIFs {
		return conflict(fmt.Sprintf("%s takes at most %d %s per post.", label, rules.MaxGIFs, plural(rules.MaxGIFs, "GIF")))
	}
	if rules.MaxVideos > 0 && videos > rules.MaxVideos {
		return conflict(fmt.Sprintf("%s takes at most %d %s per post.", label, rules.MaxVideos, plural(rules.MaxVideos, "video")))
	}
	if !rules.Mixed && videos > 0 && images+gifs > 0 {
		return conflict(label + " can't mix images and video in one post.")
	}
	return nil
}

// checkOptionMedia checks what a post's options need of its media: one video
// for Instagram's reel settings, a photo or a reel to tag accounts on, a
// required cover image for Pinterest video pins, a cover or thumbnail its
// destination takes, and native caption tracks against destination rules.
func checkOptionMedia(channel string, options *postoptions.PublishOptions, rows []*ent.Asset, uploadedAssets map[string]*ent.Asset) error {
	singleVideo := len(rows) == 1 && strings.HasPrefix(rows[0].MediaType, "video/")
	if channel == "pinterest" && singleVideo {
		if options == nil || options.Pinterest == nil || options.Pinterest.CoverAssetID == "" {
			return conflict("Pinterest video pins require a cover image. Add a JPEG or PNG cover before scheduling.")
		}
	}
	if options == nil {
		return nil
	}
	if ig := options.Instagram; ig != nil {
		photo := slices.ContainsFunc(rows, func(row *ent.Asset) bool { return strings.HasPrefix(row.MediaType, "image/") })
		if ig.Reel() && !singleVideo {
			return invalid("A cover, grid setting or trial is for a reel. Post one video, or turn them off.")
		}
		if len(ig.UserTags) > 0 && !singleVideo && !photo {
			return invalid("Tag accounts on a photo or a reel.")
		}
	}
	if options.Pinterest != nil && options.Pinterest.CoverAssetID != "" && !singleVideo {
		return invalid("A Pinterest cover image is only for a video pin.")
	}
	if (options.VideoThumbnailAssetID != "" || options.VideoCaptionAssetID != "") && !singleVideo {
		return invalid("LinkedIn video thumbnails and caption tracks require a single video attachment.")
	}
	if options.MastodonThumbnailAssetID != "" && !singleVideo {
		return invalid("A Mastodon video thumbnail requires a single video attachment.")
	}
	if len(options.BlueskyCaptions) > 0 && !singleVideo {
		return invalid("Bluesky caption tracks require a single video attachment.")
	}
	if options.TikTok != nil && options.TikTok.CoverTimestampMs != nil && singleVideo && rows[0].DurationMs != nil && *rows[0].DurationMs > 0 {
		if *options.TikTok.CoverTimestampMs > *rows[0].DurationMs {
			return conflict("TikTok cover timestamp exceeds the video duration. Choose an earlier frame.")
		}
	}
	if id := postoptions.CoverAssetForOptions(options); id != "" {
		covers, err := draftMediaRowsFromMap([]string{id}, uploadedAssets)
		if err != nil {
			return err
		}
		if err := checkCover(channel, covers[0]); err != nil {
			return err
		}
	}
	if tracks := postoptions.CaptionTracksForOptions(options); len(tracks) > 0 {
		ids := make([]string, len(tracks))
		for i, track := range tracks {
			ids[i] = track.AssetID
		}
		captionRows, err := draftMediaRowsFromMap(ids, uploadedAssets)
		if err != nil {
			return err
		}
		if err := checkCaptions(channel, tracks, captionRows); err != nil {
			return err
		}
	}
	return nil
}

// checkCover checks a cover or thumbnail against its destination's rules.
func checkCover(channel string, cover *ent.Asset) error {
	label, rules := draftChannelLabels[channel], medialimits.Limits.Destinations[channel].Cover
	if rules == nil {
		return invalid(label + " takes no custom cover.")
	}
	if !slices.Contains(rules.Formats, cover.MediaType) || cover.Bytes > rules.MaxBytes {
		return conflict(fmt.Sprintf("%s takes a %s cover of up to %.0f MB. Choose another image.", label, formatNames(rules.Formats), float64(rules.MaxBytes)/1_000_000))
	}
	return nil
}

// checkCaptions checks native subtitle tracks against the destination's API rules.
func checkCaptions(channel string, tracks []postoptions.VideoCaptionTrack, rows []*ent.Asset) error {
	label, rules := draftChannelLabels[channel], medialimits.Limits.Destinations[channel].Captions
	if rules == nil {
		return invalid(label + " does not accept native caption tracks via its publishing API. Use burned-in captions instead.")
	}
	if err := postoptions.ValidateCaptionTracks(tracks, rules.MaxTracks, rules.Languages, true); err != nil {
		return invalid(err.Error())
	}
	for i, row := range rows {
		if !slices.Contains(rules.Formats, row.MediaType) {
			return conflict(fmt.Sprintf("%s takes %s caption tracks; track %d is %s.", label, strings.Join(rules.Extensions, ", "), i+1, row.MediaType))
		}
		if rules.MaxBytes > 0 && row.Bytes > rules.MaxBytes {
			return conflict(fmt.Sprintf("%s caption tracks must be at most %d KB; track %d is %d KB.", label, rules.MaxBytes/1000, i+1, (row.Bytes+999)/1000))
		}
	}
	return nil
}

// probeDraftVideos reads the length of each referenced video uploaded before
// uploads recorded it, so scheduling can check it. It runs before the schedule
// transaction; a video whose container is unreadable stays unknown and is refused.
func (c *Configuration) probeDraftVideos(ctx context.Context, organizationID string, targets []ContentDraftScheduleTarget, fallback []string) error {
	ids := slices.Clone(fallback)
	for _, target := range targets {
		ids = append(ids, target.AssetIDs...)
		for _, reply := range target.Replies {
			ids = append(ids, reply.AssetIDs...)
		}
	}
	if len(ids) == 0 || c.objects == nil {
		return nil
	}
	rows, err := readMediaAssets(ctx, c.client.Asset.Query().Where(asset.IDIn(sortedUnique(ids)...), asset.OrganizationID(organizationID), asset.StatusEQ(asset.StatusUPLOADED),
		asset.MediaTypeIn("video/mp4", "video/quicktime"), asset.DurationMsIsNil()))
	if err != nil {
		return err
	}
	for _, row := range rows {
		object, err := c.openObject(ctx, row.ObjectKey)
		if err != nil {
			return conflict("Media storage is unavailable. Retry before scheduling.")
		}
		info, err := mediavideo.Probe(object)
		object.Close()
		if err != nil {
			continue
		}
		if err := c.client.Asset.UpdateOneID(row.ID).Where(asset.OrganizationID(organizationID)).SetWidth(info.Width).SetHeight(info.Height).
			SetDurationMs(info.DurationMs).SetCodecs(strings.Join(info.Codecs, ",")).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

func derefInt(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}
