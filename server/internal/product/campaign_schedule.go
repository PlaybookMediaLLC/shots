package product

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/approval"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaignpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/creativevariant"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/design"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/predicate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/lucsky/cuid"
)

type ScheduleCampaignPostInput struct {
	ChannelConnectionID string `json:"channelConnectionId"`
	// CreativeVariantID attaches an approved visual of this campaign's designs.
	CreativeVariantID *string    `json:"creativeVariantId"`
	ScheduledAt       *time.Time `json:"scheduledAt"`
}

// campaignChannelPlatforms lists the connection platforms that publish each
// campaign post channel. Other channels cannot be scheduled.
var campaignChannelPlatforms = map[string][]string{
	"x":         {"x", "twitter"},
	"linkedin":  {"linkedin", "linkedin-page"},
	"instagram": {"instagram", "instagram-standalone"},
	"threads":   {"threads"},
	"bluesky":   {"bluesky"},
	"mastodon":  {"mastodon"},
	"tiktok":    {"tiktok"},
	"youtube":   {"youtube"},
	"facebook":  {"facebook"},
	"pinterest": {"pinterest"},
}

// campaignChannelLimits mirrors bodyMax in CHANNEL_RULES (lib/launch/guards.ts):
// the copy plus the call to action, as posted. Other channels keep 3000.
var campaignChannelLimits = map[string]int{"x": 280, "linkedin": 3000, "instagram": 2200, "email": 5000, "changelog": 4000, "product_hunt": 260, "threads": 500, "bluesky": 300}

func campaignChannelLimit(channel string) int {
	if limit, ok := campaignChannelLimits[channel]; ok {
		return limit
	}
	return 3000
}

// campaignPostLength counts like the web: copy and call to action joined by a
// space, in UTF-16 code units (JavaScript's String.length).
func campaignPostLength(text, callToAction string) int {
	body := text
	if callToAction != "" {
		body += " " + callToAction
	}
	return len(utf16.Encode([]rune(body)))
}

type ScheduleCampaignPostResult struct {
	Post          CampaignPostItem   `json:"post"`
	ScheduledPost *ent.ScheduledPost `json:"-"`
}

func scheduledCampaignPostItem(post *ent.CampaignPost, scheduled *ent.ScheduledPost) CampaignPostItem {
	item := campaignPostItem(post)
	status := string(scheduled.Status)
	item.ScheduledPostStatus = &status
	return item
}

func nextCampaignPublishTime(now time.Time, timeZone, publishTime string) (time.Time, error) {
	zone, err := time.LoadLocation(timeZone)
	if err != nil {
		return time.Time{}, ErrInvalidInput
	}
	parsed, err := time.Parse("15:04", publishTime)
	if err != nil {
		return time.Time{}, ErrInvalidInput
	}
	local := now.In(zone)
	result := time.Date(local.Year(), local.Month(), local.Day(), parsed.Hour(), parsed.Minute(), 0, 0, zone)
	if !result.After(now) {
		result = time.Date(local.Year(), local.Month(), local.Day()+1, parsed.Hour(), parsed.Minute(), 0, 0, zone)
	}
	return result.UTC(), nil
}

type validatedCampaignSchedule struct {
	post        *ent.CampaignPost
	prior       *ent.ScheduledPost
	replay      *ScheduleCampaignPostResult
	variantID   string
	scheduledAt time.Time
}

func (c *Configuration) validateScheduleCampaignPost(ctx context.Context, db *ent.Client, actor Actor,
	campaignID, postID string, input ScheduleCampaignPostInput) (*validatedCampaignSchedule, error) {
	post, err := db.CampaignPost.Query().Where(campaignpost.ID(postID), campaignpost.CampaignID(campaignID),
		campaignpost.OrganizationID(actor.OrganizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	// A cancelled or failed scheduled post can be replaced. UNKNOWN_DELIVERY
	// may have reached the channel, so it is never replaced.
	var prior *ent.ScheduledPost
	if post.Status == campaignpost.StatusSCHEDULED && post.ScheduledPostID != nil {
		scheduled, err := db.ScheduledPost.Query().Where(scheduledpost.ID(*post.ScheduledPostID),
			scheduledpost.OrganizationID(actor.OrganizationID)).Only(ctx)
		if err != nil {
			return nil, err
		}
		switch scheduled.Status {
		case scheduledpost.StatusCANCELLED, scheduledpost.StatusFAILED:
			prior = scheduled
		case scheduledpost.StatusUNKNOWN_DELIVERY:
			return nil, conflict("This post may already be live. Check the channel before scheduling it again.")
		default:
			if scheduled.ChannelConnectionID != input.ChannelConnectionID {
				return nil, publishing.ErrConflict
			}
			return &validatedCampaignSchedule{
				replay: &ScheduleCampaignPostResult{Post: scheduledCampaignPostItem(post, scheduled), ScheduledPost: scheduled},
			}, nil
		}
	}
	if (prior == nil && post.Status != campaignpost.StatusAPPROVED) || strings.TrimSpace(post.Copy) == "" {
		return nil, publishing.ErrConflict
	}
	if length, limit := campaignPostLength(post.Copy, optionalText(post.CallToAction)), campaignChannelLimit(post.Channel); length > limit {
		return nil, conflict(fmt.Sprintf("This %s post is %d characters with the call to action; the limit is %d.", post.Channel, length, limit))
	}
	// The term list may have changed since the copy was approved.
	baseTerms, err := loadWorkspaceProhibitedTerms(ctx, db, actor.OrganizationID)
	if err != nil {
		return nil, err
	}
	copyTexts := []string{optionalText(post.Title), post.Copy, optionalText(post.CallToAction)}
	if err := requireAllowedCopyTerms(baseTerms, copyTexts...); err != nil {
		return nil, err
	}
	variantID := post.CreativeVariantID
	variantApproved := false
	if input.CreativeVariantID != nil {
		variant, err := db.CreativeVariant.Query().Where(creativevariant.ID(*input.CreativeVariantID),
			creativevariant.OrganizationID(actor.OrganizationID), creativevariant.StatusEQ(creativevariant.StatusAPPROVED),
			creativevariant.DesignIDNotNil()).Only(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
		owned := false
		if variant != nil {
			owned, err = db.Design.Query().Where(design.ID(*variant.DesignID), design.CampaignID(campaignID),
				design.OrganizationID(actor.OrganizationID)).Exist(ctx)
			if err != nil {
				return nil, err
			}
		}
		if !owned {
			return nil, publishing.ErrNotFound
		}
		variantID = &variant.ID
		variantApproved = true
	}
	if variantID == nil {
		return nil, conflict("Approve a visual for this post before scheduling it.")
	}
	connection, err := db.ChannelConnection.Query().Where(channelconnection.ID(input.ChannelConnectionID),
		channelconnection.OrganizationID(actor.OrganizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotEligible
	}
	if err != nil {
		return nil, err
	}
	if err := requireSharedAccount(ctx, db, actor, connection); err != nil {
		return nil, err
	}
	if !slices.Contains(campaignChannelPlatforms[post.Channel], connection.Platform) {
		return nil, conflict("This channel cannot publish a " + post.Channel + " post.")
	}
	// The account's social set adds the phrases its voice avoids.
	if connection.SocialSetID != nil && *connection.SocialSetID != "" {
		terms, err := appendSocialSetProhibitedTerms(ctx, db, actor.OrganizationID, baseTerms, connection.SocialSetID)
		if err != nil {
			return nil, err
		}
		if err := requireAllowedCopyTerms(terms, copyTexts...); err != nil {
			return nil, err
		}
	}
	scheduledAt := time.Time{}
	if input.ScheduledAt != nil {
		scheduledAt = input.ScheduledAt.UTC()
	} else {
		settings, err := db.WorkspaceSettings.Get(ctx, actor.OrganizationID)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
		zone, publishTime := "UTC", "09:00"
		if settings != nil {
			zone, publishTime = settings.TimeZone, settings.DefaultPublishTime
		}
		scheduledAt, err = nextCampaignPublishTime(time.Now(), zone, publishTime)
		if err != nil {
			return nil, err
		}
	}
	if !scheduledAt.After(time.Now()) {
		return nil, ErrInvalidInput
	}
	if connection.Provider != "social" || connection.Status != channelconnection.StatusACTIVE {
		return nil, publishing.ErrNotEligible
	}
	var eligible bool
	if variantApproved {
		eligible, err = db.Approval.Query().Where(
			approval.VariantID(*variantID),
			approval.StatusEQ(approval.StatusAPPROVED),
		).Exist(ctx)
	} else {
		eligible, err = db.CreativeVariant.Query().Where(
			creativevariant.ID(*variantID),
			creativevariant.OrganizationID(actor.OrganizationID),
			creativevariant.StatusEQ(creativevariant.StatusAPPROVED),
			creativevariant.HasApprovalWith(approval.StatusEQ(approval.StatusAPPROVED)),
		).Exist(ctx)
	}
	if err != nil {
		return nil, err
	}
	if !eligible {
		return nil, publishing.ErrNotEligible
	}
	return &validatedCampaignSchedule{
		post:        post,
		prior:       prior,
		variantID:   *variantID,
		scheduledAt: scheduledAt,
	}, nil
}

func (c *Configuration) ScheduleCampaignPost(ctx context.Context, actor Actor, campaignID, postID string,
	input ScheduleCampaignPostInput) (*ScheduleCampaignPostResult, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeScheduling(ctx, actor); err != nil {
		return nil, err
	}
	if input.ChannelConnectionID == "" {
		return nil, ErrInvalidInput
	}
	camp, err := c.client.Campaign.Query().Where(campaign.ID(campaignID), campaign.OrganizationID(actor.OrganizationID)).
		Select(campaign.FieldStatus).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if camp.Status == campaign.StatusARCHIVED {
		return nil, conflict("Restore this archived campaign before making changes.")
	}
	// Validate copy, eligibility, and idempotent replay before charging monthly
	// quota so rejected requests and active replays never hit the meter, and
	// charge quota outside any DB transaction so Redis latency cannot hold a
	// Postgres connection or campaign row lock.
	validated, err := c.validateScheduleCampaignPost(ctx, c.client, actor, campaignID, postID, input)
	if err != nil {
		return nil, err
	}
	if validated.replay != nil {
		return validated.replay, nil
	}
	refund, err := c.ChargeMonthlyQuota(ctx, actor.OrganizationID, QuotaPosts, 1)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			refund()
		}
	}()
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := mutableCampaign(ctx, tx, actor, campaignID); err != nil {
		return nil, err
	}
	validated, err = c.validateScheduleCampaignPost(ctx, tx.Client(), actor, campaignID, postID, input)
	if err != nil {
		return nil, err
	}
	if validated.replay != nil {
		validated.replay.ScheduledPost = validated.replay.ScheduledPost.Unwrap()
		return validated.replay, nil
	}
	key, guard := "campaign-post:"+postID, []predicate.CampaignPost{
		campaignpost.StatusEQ(campaignpost.StatusAPPROVED), campaignpost.ScheduledPostIDIsNil()}
	if validated.prior != nil {
		key += ":" + validated.prior.ID
		guard = []predicate.CampaignPost{campaignpost.StatusEQ(campaignpost.StatusSCHEDULED), campaignpost.ScheduledPostID(validated.prior.ID)}
	}
	scheduled, err := tx.ScheduledPost.Create().SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).
		SetVariantID(validated.variantID).SetChannelConnectionID(input.ChannelConnectionID).
		SetScheduledFor(validated.scheduledAt).SetStatus(scheduledpost.StatusSCHEDULED).
		SetCaption(validated.post.Copy).SetIdempotencyKey(key).SetNillableScheduledByUserID(schedulerID(actor)).Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			return nil, publishing.ErrConflict
		}
		return nil, err
	}
	count, err := tx.CampaignPost.Update().Where(campaignpost.ID(postID), campaignpost.CampaignID(campaignID),
		campaignpost.OrganizationID(actor.OrganizationID)).Where(guard...).SetStatus(campaignpost.StatusSCHEDULED).
		SetScheduledAt(validated.scheduledAt).SetScheduledPostID(scheduled.ID).SetCreativeVariantID(validated.variantID).Save(ctx)
	if err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, publishing.ErrConflict
	}
	for _, event := range []struct {
		action, entityType, entityID string
		metadata                     map[string]any
	}{
		{"post.scheduled", "scheduled_post", scheduled.ID, nil},
		{"product.campaign_post_scheduled", "campaign_post", postID,
			map[string]any{"campaignId": campaignID, "scheduledPostId": scheduled.ID}},
	} {
		if err := appendConfigurationAudit(ctx, tx, actor, event.action, event.entityType, event.entityID, event.metadata); err != nil {
			return nil, err
		}
	}
	updated, err := tx.CampaignPost.Get(ctx, postID)
	if err != nil {
		return nil, err
	}
	result := &ScheduleCampaignPostResult{Post: scheduledCampaignPostItem(updated, scheduled), ScheduledPost: scheduled}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	result.ScheduledPost = scheduled.Unwrap()
	return result, nil
}
