package product

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/calendarmutation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaignasset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaignpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdraft"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/design"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/socialset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	automation "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/releaseautomation"
)

var errAutomationDraftDestination = invalid("Assign each capture workflow account to a shared social set in Publish settings, then retry the workflow.")

// Activation and execution must agree on accounts the service can use.
func (c *Configuration) automationDraftDestinations(ctx context.Context, client *ent.Client, org string, ids []string) ([]*ent.ChannelConnection, error) {
	connections, err := client.ChannelConnection.Query().Where(channelconnection.OrganizationID(org), channelconnection.IDIn(ids...), channelconnection.StatusEQ(channelconnection.StatusACTIVE)).All(ctx)
	if err != nil {
		return nil, err
	}
	if len(connections) != len(ids) {
		return nil, publishing.ErrNotFound
	}
	sets, err := c.visibleSocialSets(ctx, client, Actor{OrganizationID: org, Kind: "service"})
	if err != nil {
		return nil, err
	}
	for _, connection := range connections {
		if !slices.ContainsFunc(sets, func(set *ent.SocialSet) bool { return set.ID == optionalText(connection.SocialSetID) }) {
			return nil, errAutomationDraftDestination
		}
	}
	return connections, nil
}

// assetAspectClass classifies an image's orientation from its pixel dimensions.
func assetAspectClass(width, height *int) string {
	if width == nil || height == nil || *width <= 0 || *height <= 0 {
		return ""
	}
	w, h := *width, *height
	switch {
	case h*10 > w*11:
		return "portrait"
	case w*10 > h*11:
		return "landscape"
	default:
		return "square"
	}
}

// templateAspectClass maps known design templates to an aspect orientation as a
// fallback when rendered asset dimensions are absent.
func templateAspectClass(templateID string) string {
	switch templateID {
	case "layout-story-phone", "story-phone":
		return "portrait"
	case "layout-social-phone", "social-phone-card":
		return "square"
	default:
		return "landscape"
	}
}

// channelPreferredAspects orders aspect orientations for a Publish channel.
func channelPreferredAspects(channel string) []string {
	switch channel {
	case "instagram", "threads":
		return []string{"square", "portrait", "landscape"}
	case "tiktok", "pinterest":
		return []string{"portrait", "square", "landscape"}
	default:
		return []string{"landscape", "square", "portrait"}
	}
}

func automationCaptures(input automation.Outputs) []string {
	if len(input.CaptureAssetIDs) > 0 {
		return input.CaptureAssetIDs
	}
	if input.CaptureAssetID != "" {
		return []string{input.CaptureAssetID}
	}
	return nil
}

// pickDraftMediaForChannel returns the media IDs for one channel's draft:
// multi-capture runs attach one render per captured change; single-capture or
// render-only multi-template runs pick the render whose aspect fits the channel.
func pickDraftMediaForChannel(input automation.Outputs, channel string, aspectByAsset map[string]string) []string {
	captures := automationCaptures(input)
	if len(input.RenderedAssetIDs) == 0 {
		return captures
	}
	if len(captures) > 1 {
		return input.RenderedAssetIDs
	}
	if len(input.RenderedAssetIDs) == 1 {
		return input.RenderedAssetIDs
	}
	for _, want := range channelPreferredAspects(channel) {
		for _, id := range input.RenderedAssetIDs {
			if aspectByAsset[id] == want {
				return []string{id}
			}
		}
	}
	return input.RenderedAssetIDs[:1]
}

// automationDraftMedia returns default draft media without channel preferences
// (one render per captured change, or the first render for a single capture).
func automationDraftMedia(input automation.Outputs) []string {
	return pickDraftMediaForChannel(input, "", nil)
}

// automationDraftCandidateMedia is the full set of candidate assets that any
// channel's draft may attach (every rendered variant or capture).
func automationDraftCandidateMedia(input automation.Outputs) []string {
	if len(input.RenderedAssetIDs) > 0 {
		return input.RenderedAssetIDs
	}
	return automationCaptures(input)
}

// A captured campaign reaches Publish through the same draft owner as an
// editor export. The session-only editor handoff keeps its authorization.
func (c *Configuration) automationCampaignDrafts(ctx context.Context, actor Actor, input automation.Outputs) (automation.Outputs, error) {
	hasCapture := input.CaptureAssetID != "" || len(input.CaptureAssetIDs) > 0
	if !hasCapture && len(input.RenderedAssetIDs) == 0 {
		return input, nil
	}
	if input.CampaignID == "" || len(input.PostIDs) == 0 {
		return automation.Outputs{}, ErrInvalidInput
	}
	if err := c.authorizeRoles(ctx, actor, launchEditRoles...); err != nil {
		return automation.Outputs{}, err
	}
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return automation.Outputs{}, err
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return automation.Outputs{}, err
	}
	defer tx.Rollback()
	// This lock also serializes retries and the session's campaign mutations.
	if err := mutableCampaign(ctx, tx, actor, input.CampaignID); err != nil {
		return automation.Outputs{}, err
	}
	owner, err := tx.Campaign.Query().Where(campaign.ID(input.CampaignID), campaign.OrganizationID(actor.OrganizationID)).Only(ctx)
	if err != nil {
		return automation.Outputs{}, err
	}
	media := automationDraftCandidateMedia(input)
	linked, err := tx.CampaignAsset.Query().Where(campaignasset.OrganizationID(actor.OrganizationID), campaignasset.CampaignID(owner.ID), campaignasset.AssetIDIn(media...)).
		Select(campaignasset.FieldAssetID).Strings(ctx)
	if err != nil {
		return automation.Outputs{}, err
	}
	kinds, err := draftMediaKinds(ctx, tx.Asset, actor.OrganizationID, media)
	if err != nil {
		return automation.Outputs{}, err
	}
	for _, id := range media {
		if !slices.Contains(linked, id) || kinds[id] != "img" {
			if !hasCapture {
				// Render-only workflows without a capture_product node are not
				// guaranteed to have linked publish-ready assets or shared social
				// sets; skip Publish draft creation instead of failing review.
				return input, nil
			}
			return automation.Outputs{}, ErrCaptureRefused
		}
	}
	aspectByAsset := map[string]string{}
	if len(input.RenderedAssetIDs) > 1 {
		renderedAssets, err := tx.Asset.Query().Where(asset.OrganizationID(actor.OrganizationID), asset.IDIn(input.RenderedAssetIDs...)).
			Select(asset.FieldID, asset.FieldWidth, asset.FieldHeight).All(ctx)
		if err != nil {
			return automation.Outputs{}, err
		}
		for _, a := range renderedAssets {
			if cls := assetAspectClass(a.Width, a.Height); cls != "" {
				aspectByAsset[a.ID] = cls
			}
		}
		if len(aspectByAsset) < len(input.RenderedAssetIDs) {
			designs, err := tx.Design.Query().Where(design.OrganizationID(actor.OrganizationID), design.CampaignID(owner.ID), design.RenderedAssetIDIn(input.RenderedAssetIDs...)).
				Select(design.FieldRenderedAssetID, design.FieldTemplateID).All(ctx)
			if err != nil {
				return automation.Outputs{}, err
			}
			for _, d := range designs {
				if d.RenderedAssetID != nil && d.TemplateID != nil && aspectByAsset[*d.RenderedAssetID] == "" {
					aspectByAsset[*d.RenderedAssetID] = templateAspectClass(*d.TemplateID)
				}
			}
		}
	}
	connections, err := c.automationDraftDestinations(ctx, tx.Client(), actor.OrganizationID, input.DestinationIDs)
	if err != nil {
		if !hasCapture && (errors.Is(err, errAutomationDraftDestination) || errors.Is(err, publishing.ErrNotFound)) {
			return input, nil
		}
		return automation.Outputs{}, err
	}
	remaining := map[string][]*ent.ChannelConnection{}
	for _, id := range input.DestinationIDs {
		for _, connection := range connections {
			if connection.ID == id {
				remaining[draftPlatformChannels[connection.Platform]] = append(remaining[draftPlatformChannels[connection.Platform]], connection)
			}
		}
	}
	outputs := input
	outputs.DraftIDs = []string{}
	postsByID := make(map[string]*ent.CampaignPost, len(input.PostIDs))
	receiptsByID := make(map[string]*ent.CalendarMutation, len(input.PostIDs))
	recoveredDraftByID := make(map[string]*ent.ContentDraft)
	recoveredSetsByID := make(map[string]*ent.SocialSet)
	if len(input.PostIDs) > 0 {
		posts, err := tx.CampaignPost.Query().
			Where(campaignpost.IDIn(sortedUnique(input.PostIDs)...), campaignpost.OrganizationID(actor.OrganizationID), campaignpost.CampaignID(owner.ID)).
			All(ctx)
		if err != nil {
			return automation.Outputs{}, err
		}
		for _, p := range posts {
			postsByID[p.ID] = p
		}
		receiptIDs := make([]string, 0, len(input.PostIDs))
		for _, postID := range input.PostIDs {
			key := handoffID("automation:" + owner.ID + ":" + postID)
			receiptIDs = append(receiptIDs, calendarReceiptID(actor, key))
		}
		receipts, err := tx.CalendarMutation.Query().
			Where(calendarmutation.IDIn(sortedUnique(receiptIDs)...), calendarmutation.OrganizationID(actor.OrganizationID), calendarmutation.ActorID(actor.UserID)).
			All(ctx)
		if err != nil {
			return automation.Outputs{}, err
		}
		recoveredDraftIDs := make([]string, 0, len(receipts))
		for _, r := range receipts {
			receiptsByID[r.ID] = r
			if draftID, _ := r.Result["draftId"].(string); draftID != "" {
				recoveredDraftIDs = append(recoveredDraftIDs, draftID)
			}
		}
		if len(recoveredDraftIDs) > 0 {
			drafts, err := tx.ContentDraft.Query().
				Where(contentdraft.IDIn(sortedUnique(recoveredDraftIDs)...), contentdraft.OrganizationID(actor.OrganizationID)).
				Select(contentdraft.FieldID, contentdraft.FieldOrganizationID, contentdraft.FieldSocialSetID, contentdraft.FieldCampaignID, contentdraft.FieldCampaignPostID).
				All(ctx)
			if err != nil {
				return automation.Outputs{}, err
			}
			var setIDs []string
			for _, d := range drafts {
				recoveredDraftByID[d.ID] = d
				if d.SocialSetID != nil {
					setIDs = append(setIDs, *d.SocialSetID)
				}
			}
			if len(setIDs) > 0 {
				sets, err := tx.SocialSet.Query().
					Where(socialset.IDIn(sortedUnique(setIDs)...), socialset.OrganizationID(actor.OrganizationID)).
					All(ctx)
				if err != nil {
					return automation.Outputs{}, err
				}
				for _, s := range sets {
					recoveredSetsByID[s.ID] = s
				}
			}
		}
	}
	for _, id := range input.PostIDs {
		post := postsByID[id]
		if post == nil {
			return automation.Outputs{}, &ent.NotFoundError{}
		}
		channel := draftPlatformChannels[post.Channel]
		if channel == "" || len(remaining[channel]) == 0 {
			return automation.Outputs{}, invalid("A campaign post has no supported destination for its draft.")
		}
		connection := remaining[channel][0]
		remaining[channel] = remaining[channel][1:]
		key := handoffID("automation:" + owner.ID + ":" + post.ID)
		if receipt := receiptsByID[calendarReceiptID(actor, key)]; receipt != nil {
			draftID, _ := receipt.Result["draftId"].(string)
			saved := recoveredDraftByID[draftID]
			if saved == nil {
				return automation.Outputs{}, publishing.ErrNotFound
			}
			if saved.SocialSetID != nil {
				set := recoveredSetsByID[*saved.SocialSetID]
				if set == nil {
					return automation.Outputs{}, publishing.ErrNotFound
				}
				checkSet := set
				if set.DeletedAt != nil {
					copied := *set
					copied.DeletedAt = nil
					checkSet = &copied
				}
				if !socialSetVisible(checkSet, actor) {
					return automation.Outputs{}, publishing.ErrNotFound
				}
			}
			if optionalText(saved.CampaignID) != owner.ID || optionalText(saved.CampaignPostID) != post.ID {
				return automation.Outputs{}, ErrInvalidInput
			}
			// Recovery preserves all edits, including an archived or published draft.
			outputs.DraftIDs = append(outputs.DraftIDs, saved.ID)
			continue
		}
		if post.Status != campaignpost.StatusDRAFT && post.Status != campaignpost.StatusREADY_FOR_REVIEW {
			return automation.Outputs{}, conflict("Only campaign posts awaiting review can become new drafts.")
		}
		copy := strings.TrimSpace(post.Copy + "\n\n" + optionalText(post.CallToAction))
		channelMedia := pickDraftMediaForChannel(input, channel, aspectByAsset)
		attached := channelMedia[:min(len(channelMedia), max(1, draftMediaLimit(channel)))]
		draft, err := c.createContentDraft(ctx, tx, actor, ContentDraftInput{
			RequestKey: key, Title: owner.Name, PlainText: copy, PrimaryPlatform: channel,
			Body:     postBody([]PostPart{{Text: copy, AssetIDs: attached}}, kinds),
			AssetIDs: attached, SocialSetID: optionalText(connection.SocialSetID), ChannelConnectionIDs: []string{connection.ID},
			ReleaseID: optionalText(owner.ReleaseID), campaignID: owner.ID, campaignPostID: post.ID,
		})
		if err != nil {
			return automation.Outputs{}, err
		}
		outputs.DraftIDs = append(outputs.DraftIDs, draft.ID)
	}
	return outputs, tx.Commit()
}
