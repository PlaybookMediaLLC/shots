package product

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdraft"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdrafttag"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/predicate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/release"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/socialset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacesettings"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/modifiers"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/paging"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/draftdoc"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialplatform"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/webhooks"
	"github.com/lucsky/cuid"
)

// Content drafts (RFC 013): posts written by hand in the document editor.
// Reading needs any workspace role; writing needs the roles that edit
// artifacts. Every operation is plan-gated by contentDraftFeature.
const (
	contentDraftFeature       = "content:drafts"
	contentDraftTitleLimit    = 200
	contentDraftBodyLimit     = 1 << 20
	contentDraftTextLimit     = 100_000
	contentDraftAssetLimit    = 20
	contentDraftIndexLimit    = (1 + contentDraftReplyLimit) * contentDraftAssetLimit
	contentDraftChannelLimit  = 10
	contentDraftThreadsLimit  = 256 << 10
	contentDraftUntitledTitle = "Untitled draft"
)

var (
	contentDraftEditRoles = []string{"owner", "admin", "creator"}
	// The same shape the HTTP layer accepts for path IDs: a cuid or a UUID.
	contentDraftRefPattern = regexp.MustCompile(`^(?:[a-z0-9]{10,32}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)
)

// ContentDraftVersionConflictError refuses a write made against an older
// version. Current is the version the draft is at now.
type ContentDraftVersionConflictError struct{ Current int }

func (e *ContentDraftVersionConflictError) Error() string {
	return fmt.Sprintf("This draft was saved elsewhere since you opened it; it is now at version %d.", e.Current)
}

func (e *ContentDraftVersionConflictError) Unwrap() error { return publishing.ErrConflict }

// ContentDraftRecord is a draft as the API returns it. The collaboration
// state is not part of it.
type ContentDraftRecord struct {
	CollabGeneration     int               `json:"collabGeneration"`
	AssetIDs             []string          `json:"assetIds"`
	Body                 []any             `json:"body"`
	ChannelConnectionIDs []string          `json:"channelConnectionIds"`
	CreatedAt            time.Time         `json:"createdAt"`
	CreatedByUserID      *string           `json:"createdByUserId"`
	ChannelText          map[string]string `json:"channelText"`
	Discussions          map[string]any    `json:"discussions"`
	ID                   string            `json:"id"`
	OrganizationID       string            `json:"organizationId"`
	PlainText            string            `json:"plainText"`
	Status               string            `json:"status"`
	Title                string            `json:"title"`
	UpdatedAt            time.Time         `json:"updatedAt"`
	UpdatedByUserID      *string           `json:"updatedByUserId"`
	CalendarVersion      int               `json:"calendarVersion"`
	Version              int               `json:"version"`
	// Review before scheduling: none, pending, approved or changes_requested;
	// approval holds for ApprovedVersion only.
	ApprovedVersion  *int                `json:"approvedVersion"`
	ReviewNote       *string             `json:"reviewNote"`
	ReviewStatus     string              `json:"reviewStatus"`
	ReviewedByUserID *string             `json:"reviewedByUserId"`
	ShareToken       *string             `json:"shareToken"`
	GuestComments    []map[string]string `json:"guestComments"`
	// PublishedPosts counts the draft's live posts (lists only).
	PublishedPosts int `json:"publishedPosts"`
	// AttentionAt and LastPublishedAt date the newest post that needs someone
	// and the newest live post (lists only).
	AttentionAt     *time.Time `json:"attentionAt"`
	LastPublishedAt *time.Time `json:"lastPublishedAt"`
	// The draft's social set and what it copied from the set's defaults when
	// it was created (RFC 024); later changes to the set leave these alone.
	SuppressSlackOnPublish bool              `json:"suppressSlackOnPublish"`
	Engagement             schema.Engagement `json:"engagement"`
	NaturalPostingTime     bool              `json:"naturalPostingTime"`
	PlannedFor             *time.Time        `json:"plannedFor"`
	PrimaryPlatform        *string           `json:"primaryPlatform"`
	SocialSetID            *string           `json:"socialSetId"`
	// Write (RFC 025): the draft's kind and target, platform versions,
	// article, internal scratchpad, tags of its set, pin and plan zone.
	Article *draftdoc.Article `json:"article"`
	// CampaignID names the campaign an edited campaign visual was published
	// from, so the draft can lead back to it.
	CampaignID *string `json:"campaignId"`
	// CampaignPostID and ReleaseID name the campaign post and the release the
	// draft was made from, when it was.
	CampaignPostID   *string                   `json:"campaignPostId"`
	ReleaseID        *string                   `json:"releaseId"`
	Kind             string                    `json:"kind"`
	PinnedAt         *time.Time                `json:"pinnedAt"`
	PlanTimeZone     *string                   `json:"planTimeZone"`
	PlatformVersions draftdoc.PlatformVersions `json:"platformVersions"`
	Scratchpad       string                    `json:"scratchpad"`
	SourceDraftID    *string                   `json:"sourceDraftId"`
	// SourceVoiceRevisionID is the voice transcript revision the draft was
	// made from; the revision may since have been redacted or deleted.
	SourceVoiceRevisionID *string             `json:"sourceVoiceRevisionId"`
	TagIDs                []string            `json:"tagIds"`
	Target                *draftdoc.Target    `json:"target"`
	LinkedQuotes          []CalendarQuote     `json:"linkedQuotes,omitempty"`
	TargetPreview         *DraftTargetPreview `json:"targetPreview,omitempty"`
	// SourceVoiceRemoved is set when that voice revision is gone, redacted or
	// on a deleted note, for "source removed" (reads only).
	SourceVoiceRemoved bool `json:"sourceVoiceRemoved"`
	// Lists only: posts waiting to go out, the next scheduled one's time, and
	// posts that failed or whose outcome is unknown, which need attention.
	AttentionPosts int `json:"attentionPosts"`
	// CheckPosts are the attention posts whose outcome is unknown.
	CheckPosts int        `json:"checkPosts"`
	NextPostAt *time.Time `json:"nextPostAt"`
	// PublishingPosts are the queued posts that are publishing now.
	PublishingPosts int `json:"publishingPosts"`
	QueuedPosts     int `json:"queuedPosts"`
	// SentToAppPosts went to an app as drafts (a TikTok app draft), for the
	// person to finish there; they are never published (lists only).
	SentToAppPosts int `json:"sentToAppPosts"`
}

// ContentDraftViewCounts summarizes how many drafts sit in each lifecycle view
// for the active workspace/social-set scope (returned on first-page queries).
type ContentDraftViewCounts struct {
	All       int `json:"all"`
	Drafts    int `json:"drafts"`
	Scheduled int `json:"scheduled"`
	InReview  int `json:"inReview"`
	Posted    int `json:"posted"`
	Failed    int `json:"failed"`
	Archived  int `json:"archived"`
}

// ContentDraftPage is one page of a workspace's drafts in the asked order.
// Pinned drafts come first, in Pinned, on the first page only.
type ContentDraftPage struct {
	Counts      *ContentDraftViewCounts `json:"counts,omitempty"`
	FailedCount int                     `json:"failedCount"`
	Items       []ContentDraftRecord    `json:"items"`
	NextCursor  *string                 `json:"nextCursor"`
	Pinned      []ContentDraftRecord    `json:"pinned"`
}

// ContentDraftListQuery filters a draft list. Status is empty for every
// status except archived. View, when set, is a lifecycle tab: drafts (not
// yet live, and nothing needs someone), scheduled (has an active scheduled or
// publishing post), in_review (awaiting team approval), posted (something went
// live), failed (a post needs someone), or archived. Sort is updated_desc
// (the default), updated_asc, created_desc, created_asc, or scheduled_asc.
type ContentDraftListQuery struct {
	Cursor      string
	Kind        string
	Limit       int
	Search      string
	SocialSetID string
	Sort        string
	Status      string
	TagID       string
	View        string
	// ConnectionID, From and To filter by destination and time: see draftPostsMatch.
	ConnectionID string
	From, To     *time.Time
}

// ContentDraftInput is a new draft. Every field is optional.
type ContentDraftInput struct {
	// ImportKey is an optional actor-bound receipt for retried batch imports.
	ImportKey            string            `json:"importKey"`
	RequestKey           string            `json:"requestKey"`
	AssetIDs             []string          `json:"assetIds"`
	Body                 []any             `json:"body"`
	ChannelConnectionIDs []string          `json:"channelConnectionIds"`
	ChannelText          map[string]string `json:"channelText"`
	Discussions          map[string]any    `json:"discussions"`
	PlainText            string            `json:"plainText"`
	Title                string            `json:"title"`
	// SocialSetID is the set the draft belongs to; empty is the workspace's
	// default set. Without ChannelConnectionIDs the draft starts with the
	// set's default platforms.
	SocialSetID string `json:"socialSetId"`
	// Write (RFC 025): the kind and its target, the platform the body is
	// written for (the set's primary when empty), versions, tags of the set.
	Article          *draftdoc.Article          `json:"article"`
	Kind             string                     `json:"kind"`
	PlatformVersions *draftdoc.PlatformVersions `json:"platformVersions"`
	PrimaryPlatform  string                     `json:"primaryPlatform"`
	Scratchpad       string                     `json:"scratchpad"`
	TagIDs           []string                   `json:"tagIds"`
	Target           *draftdoc.Target           `json:"target"`
	// ReleaseID is the workspace release the draft is made from (its
	// screenshots and summary); it must exist in the workspace. Omitted when
	// empty, so request fingerprints from before the field still match.
	ReleaseID string `json:"releaseId,omitempty"`
	// campaignID is the campaign an edited visual was published from. It is
	// unexported on purpose: only the campaign handoffs set it, after
	// checking the caller's role on that campaign, so a plain draft create
	// cannot claim one. campaignPostID is that campaign's post whose copy the
	// draft took, checked there to belong to it.
	campaignID     string
	campaignPostID string
	// sourceVoiceRevisionID is the voice transcript revision the draft is
	// made from. Unexported for the same reason: only the voice paths set it,
	// after loading the revision through its owner's note.
	sourceVoiceRevisionID string
}

// ContentDraftUpdate changes the fields it sets, based on BaseVersion.
// Status may move between draft and archived; scheduled is set by scheduling.
type ContentDraftUpdate struct {
	// CollabGeneration identifies a live editor projection. Omit for an external body replacement.
	CollabGeneration     *int               `json:"collabGeneration"`
	AssetIDs             *[]string          `json:"assetIds"`
	BaseVersion          int                `json:"baseVersion"`
	BaseCalendarVersion  int                `json:"baseCalendarVersion"`
	Body                 *[]any             `json:"body"`
	ChannelConnectionIDs *[]string          `json:"channelConnectionIds"`
	ChannelText          *map[string]string `json:"channelText"`
	Discussions          *map[string]any    `json:"discussions"`
	PlainText            *string            `json:"plainText"`
	Status               *string            `json:"status"`
	Title                *string            `json:"title"`
	// The draft's own choices, which start as copies of its set's defaults.
	NaturalPostingTime *bool   `json:"naturalPostingTime"`
	PrimaryPlatform    *string `json:"primaryPlatform"`
	// PlannedFor is RFC 3339, or empty to clear.
	PlannedFor *string `json:"plannedFor"`
	// Write (RFC 025): content that bumps the version like the body.
	Article          *draftdoc.Article          `json:"article"`
	PlatformVersions *draftdoc.PlatformVersions `json:"platformVersions"`
	Target           *draftdoc.Target           `json:"target"`
}

func contentDraftRecord(row *ent.ContentDraft) ContentDraftRecord {
	return ContentDraftRecord{CollabGeneration: row.CollabGeneration, AssetIDs: nonNilStrings(row.AssetIds), Body: nonNilBody(row.Body),
		ChannelConnectionIDs: nonNilStrings(row.ChannelConnectionIds), CreatedAt: row.CreatedAt,
		CreatedByUserID: row.CreatedByUserID, ChannelText: nonNilChannelText(row.ChannelText), Discussions: nonNilDiscussions(row.Discussions), ID: row.ID, OrganizationID: row.OrganizationID, PlainText: row.PlainText,
		Status: string(row.Status), Title: row.Title, UpdatedAt: row.UpdatedAt, UpdatedByUserID: row.UpdatedByUserID,
		Version: row.Version, CalendarVersion: row.CalendarVersion, ApprovedVersion: row.ApprovedVersion, ReviewNote: row.ReviewNote,
		ReviewStatus: string(row.ReviewStatus), ReviewedByUserID: row.ReviewedByUserID, ShareToken: row.ShareToken,
		GuestComments: nonNilComments(row.GuestComments), Engagement: row.Engagement,
		NaturalPostingTime: row.NaturalPostingTime, SuppressSlackOnPublish: row.SuppressSlackOnPublish, PlannedFor: row.PlannedFor, PrimaryPlatform: row.PrimaryPlatform,
		SocialSetID: row.SocialSetID, Article: row.Article, Kind: string(row.Kind), PinnedAt: row.PinnedAt,
		PlanTimeZone: row.PlanTimeZone, PlatformVersions: nonNilVersions(row.PlatformVersions), Scratchpad: row.Scratchpad,
		SourceDraftID: row.SourceDraftID, SourceVoiceRevisionID: row.SourceVoiceRevisionID, TagIDs: nonNilStrings(row.TagIds), Target: row.Target,
		CampaignID: row.CampaignID, CampaignPostID: row.CampaignPostID, ReleaseID: row.ReleaseID}
}

func nonNilVersions(doc draftdoc.PlatformVersions) draftdoc.PlatformVersions {
	if doc.Versions == nil {
		doc.Versions = []draftdoc.PlatformVersion{}
	}
	if doc.SchemaVersion == 0 {
		doc.SchemaVersion = draftdoc.SchemaVersion
	}
	return doc
}

func nonNilBody(body []any) []any {
	if body == nil {
		return []any{}
	}
	return body
}

func nonNilDiscussions(discussions map[string]any) map[string]any {
	if discussions == nil {
		return map[string]any{}
	}
	return discussions
}

func nonNilChannelText(text map[string]string) map[string]string {
	if text == nil {
		return map[string]string{}
	}
	return text
}

// contentDraftChannelText checks per-channel text: a draft channel each, and
// within contentDraftTextLimit. Empty text is dropped (the body applies).
func contentDraftChannelText(text map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for channel, value := range text {
		if _, ok := draftChannelLimits[channel]; !ok {
			return nil, invalid("Channel text is for a draft channel: x, linkedin, instagram, threads, bluesky or mastodon.")
		}
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if len(value) > contentDraftTextLimit {
			return nil, invalid("Keep each channel's text under the draft's text limit.")
		}
		out[channel] = value
	}
	return out, nil
}

// contentDraftDiscussions bounds the comment threads kept with a draft.
func contentDraftDiscussions(discussions map[string]any) (map[string]any, error) {
	if discussions == nil {
		return map[string]any{}, nil
	}
	encoded, err := json.Marshal(discussions)
	if err != nil || len(encoded) > contentDraftThreadsLimit {
		return nil, invalid("Keep the draft's comments under 256 KB.")
	}
	return discussions, nil
}

func contentDraftTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return contentDraftUntitledTitle, nil
	}
	if utf8.RuneCountInString(title) > contentDraftTitleLimit {
		return "", invalid(fmt.Sprintf("Use a title of up to %d characters.", contentDraftTitleLimit))
	}
	return title, nil
}

func contentDraftBody(body []any) ([]any, error) {
	if body == nil {
		return []any{}, nil
	}
	encoded, err := json.Marshal(body)
	if err != nil || len(encoded) > contentDraftBodyLimit {
		return nil, invalid("Keep the draft under 1 MB.")
	}
	return body, nil
}

func contentDraftText(text string) (string, error) {
	if utf8.RuneCountInString(text) > contentDraftTextLimit {
		return "", invalid("The draft's text is too long.")
	}
	return text, nil
}

// uniqueIDs drops duplicates, keeping the first occurrence's order.
func uniqueIDs(ids []string, limit int, what string) ([]string, error) {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !contentDraftRefPattern.MatchString(id) {
			return nil, invalid(fmt.Sprintf("Every %s must be a valid ID.", what))
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) > limit {
		return nil, invalid(fmt.Sprintf("Attach at most %d %ss.", limit, what))
	}
	return out, nil
}

// A draft indexes media across posts and manual platform versions. Raw lists
// without matching editor blocks still represent a single post.
func indexedDraftAssets(ctx context.Context, tx *ent.Tx, org string, ids []string, body []any, versions draftdoc.PlatformVersions) ([]string, error) {
	ids, err := uniqueIDs(ids, contentDraftIndexLimit, "asset")
	if err != nil {
		return nil, err
	}
	if err := validateDraftMediaPlacement(ids, body, versions); err != nil {
		return nil, err
	}
	return uploadedDraftAssets(ctx, tx, org, ids)
}

// A sparse PATCH may change the post boundaries without changing the index.
// Check the resulting document even when there are no new uploads to look up.
func validateDraftMediaPlacement(ids []string, body []any, versions draftdoc.PlatformVersions) error {
	placed := make(map[string]bool, len(ids))
	check := func(blocks []any) error {
		start := 0
		for i := 0; i <= len(blocks); i++ {
			if i < len(blocks) {
				block, _ := blocks[i].(map[string]any)
				if block["type"] != "post_break" {
					continue
				}
			}
			media := assetsInBody(blocks[start:i])
			if len(media) > contentDraftAssetLimit {
				return invalid(fmt.Sprintf("Attach at most %d assets to each post.", contentDraftAssetLimit))
			}
			for _, id := range media {
				placed[id] = true
			}
			start = i + 1
		}
		return nil
	}
	if err := check(body); err != nil {
		return err
	}
	for _, version := range versions.Versions {
		if err := check(version.Body); err != nil {
			return err
		}
	}
	if len(ids) > contentDraftAssetLimit {
		for _, id := range ids {
			if !placed[id] {
				return invalid(fmt.Sprintf("Attach at most %d assets to a post. Place additional assets in replies.", contentDraftAssetLimit))
			}
		}
	}
	return nil
}

func contentDraftAssets(ctx context.Context, tx *ent.Tx, organizationID string, ids []string) ([]string, error) {
	ids, err := uniqueIDs(ids, contentDraftAssetLimit, "asset")
	if err != nil {
		return nil, err
	}
	return uploadedDraftAssets(ctx, tx, organizationID, ids)
}

// uploadedDraftAssets checks unique IDs against the workspace's completed uploads.
func uploadedDraftAssets(ctx context.Context, tx *ent.Tx, organizationID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return ids, nil
	}
	count, err := tx.Asset.Query().Where(asset.IDIn(ids...), asset.OrganizationID(organizationID),
		asset.StatusEQ(asset.StatusUPLOADED)).Count(ctx)
	if err != nil {
		return nil, err
	}
	if count != len(ids) {
		return nil, invalid("Every image must be an uploaded asset of this workspace.")
	}
	return ids, nil
}

// contentDraftChannels checks that every channel is a connection of this
// workspace and, for a draft in a social set, an account of that set.
func contentDraftChannels(ctx context.Context, tx *ent.Tx, organizationID string, socialSetID *string, ids []string) ([]string, error) {
	ids, err := uniqueIDs(ids, contentDraftChannelLimit, "channel")
	if err != nil || len(ids) == 0 {
		return ids, err
	}
	query := tx.ChannelConnection.Query().Where(channelconnection.IDIn(ids...), channelconnection.OrganizationID(organizationID))
	if socialSetID != nil {
		query.Where(channelconnection.SocialSetID(*socialSetID))
	}
	count, err := query.Count(ctx)
	if err != nil {
		return nil, err
	}
	if count != len(ids) {
		if socialSetID != nil {
			return nil, invalid("Every channel must be an account of the draft's social set.")
		}
		return nil, invalid("Every channel must be a connection of this workspace.")
	}
	return ids, nil
}

// contentDraftVisible reports whether actor may see draft: a draft in no set
// (written before RFC 024) is the workspace's, otherwise it follows its set.
func contentDraftVisible(ctx context.Context, client *ent.Client, actor Actor, draft *ent.ContentDraft) (bool, error) {
	if draft.SocialSetID == nil {
		return true, nil
	}
	set, err := client.SocialSet.Query().Where(socialset.ID(*draft.SocialSetID), socialset.OrganizationID(actor.OrganizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if set.DeletedAt != nil {
		// A deleted set's archived drafts stay readable to whoever could see the set.
		copied := *set
		copied.DeletedAt = nil
		return socialSetVisible(&copied, actor), nil
	}
	return socialSetVisible(set, actor), nil
}

// contentDraftRecordFields selects every column contentDraftRecord reads while
// excluding the up-to-5 MiB binary collabState blob (which only LoadCollabState
// reads).
var contentDraftRecordFields = []string{
	contentdraft.FieldID,
	contentdraft.FieldOrganizationID,
	contentdraft.FieldTitle,
	contentdraft.FieldBody,
	contentdraft.FieldPlainText,
	contentdraft.FieldAssetIds,
	contentdraft.FieldChannelConnectionIds,
	contentdraft.FieldDiscussions,
	contentdraft.FieldChannelText,
	contentdraft.FieldStatus,
	contentdraft.FieldReviewStatus,
	contentdraft.FieldApprovedVersion,
	contentdraft.FieldReviewedByUserID,
	contentdraft.FieldReviewNote,
	contentdraft.FieldShareToken,
	contentdraft.FieldGuestComments,
	contentdraft.FieldCalendarVersion,
	contentdraft.FieldVersion,
	contentdraft.FieldSocialSetID,
	contentdraft.FieldPrimaryPlatform,
	contentdraft.FieldNaturalPostingTime,
	contentdraft.FieldProcessVideosOnServer,
	contentdraft.FieldEngagement,
	contentdraft.FieldPlannedFor,
	contentdraft.FieldKind,
	contentdraft.FieldTarget,
	contentdraft.FieldPlatformVersions,
	contentdraft.FieldArticle,
	contentdraft.FieldScratchpad,
	contentdraft.FieldSuppressSlackOnPublish,
	contentdraft.FieldTagIds,
	contentdraft.FieldPinnedAt,
	contentdraft.FieldPlanTimeZone,
	contentdraft.FieldSourceDraftID,
	contentdraft.FieldSourceVoiceRevisionID,
	contentdraft.FieldCampaignID,
	contentdraft.FieldReleaseID,
	contentdraft.FieldCampaignPostID,
	contentdraft.FieldCollabGeneration,
	contentdraft.FieldCreatedByUserID,
	contentdraft.FieldUpdatedByUserID,
	contentdraft.FieldCreatedAt,
	contentdraft.FieldUpdatedAt,
}

// visibleContentDraft loads a draft of the workspace that actor may see without
// fetching the binary Yjs collabState blob; any other draft, including one in
// someone else's private set, is not found.
func visibleContentDraft(ctx context.Context, client *ent.Client, actor Actor, id string) (*ent.ContentDraft, error) {
	draft, err := client.ContentDraft.Query().
		Where(contentdraft.ID(id), contentdraft.OrganizationID(actor.OrganizationID)).
		Select(contentDraftRecordFields...).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	visible, err := contentDraftVisible(ctx, client, actor, draft)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, publishing.ErrNotFound
	}
	return draft, nil
}

// visibleContentDraftMeta verifies visibility and returns only the lightweight
// identity/generation columns without fetching body, discussions, or collabState.
func visibleContentDraftMeta(ctx context.Context, client *ent.Client, actor Actor, id string) (*ent.ContentDraft, error) {
	draft, err := client.ContentDraft.Query().
		Where(contentdraft.ID(id), contentdraft.OrganizationID(actor.OrganizationID)).
		Select(
			contentdraft.FieldID,
			contentdraft.FieldOrganizationID,
			contentdraft.FieldSocialSetID,
			contentdraft.FieldCollabGeneration,
		).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	visible, err := contentDraftVisible(ctx, client, actor, draft)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, publishing.ErrNotFound
	}
	return draft, nil
}

// draftVisibilityPredicate keeps drafts in no set or in a set actor sees.
func (c *Configuration) draftVisibilityPredicate(ctx context.Context, actor Actor) (predicate.ContentDraft, error) {
	ids, err := c.visibleSocialSetIDs(ctx, actor)
	if err != nil {
		return nil, err
	}
	return draftsVisibleIn(ids), nil
}

func draftsVisibleIn(ids []string) predicate.ContentDraft {
	return contentdraft.Or(contentdraft.SocialSetIDIsNil(), contentdraft.SocialSetIDIn(ids...))
}

// draftDefaults resolves a new draft's set and the defaults it copies: its
// set's default platforms that have an active account, in order, the primary
// platform among them, natural posting times and engagement defaults.
func (c *Configuration) draftDefaults(ctx context.Context, tx *ent.Tx, actor Actor, socialSetID string) (*ent.SocialSet, []string, *string, error) {
	var set *ent.SocialSet
	var err error
	if socialSetID == "" {
		if set, err = c.defaultSocialSet(ctx, actor.OrganizationID); err != nil {
			return nil, nil, nil, err
		}
		if !socialSetVisible(set, actor) {
			return nil, nil, nil, notFound("Social set not found.")
		}
	} else if set, err = visibleSocialSet(ctx, tx.Client(), actor, socialSetID); err != nil {
		return nil, nil, nil, err
	}
	connections, err := tx.ChannelConnection.Query().Where(channelconnection.SocialSetID(set.ID),
		channelconnection.StatusEQ(channelconnection.StatusACTIVE)).All(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	byPlatform := map[string]string{}
	for _, connection := range connections {
		byPlatform[socialplatform.Canonical(connection.Platform)] = connection.ID
	}
	channels := []string{}
	var primary *string
	for _, platform := range set.DefaultPlatforms {
		if id, ok := byPlatform[platform]; ok {
			channels = append(channels, id)
			if primary == nil || (set.PrimaryPlatform != nil && *set.PrimaryPlatform == platform) {
				value := platform
				primary = &value
			}
		}
	}
	return set, channels, primary, nil
}

// authorizeContentDrafts checks the role and the plan for a draft operation.
func (c *Configuration) authorizeContentDrafts(ctx context.Context, actor Actor, write bool) error {
	var err error
	if write {
		err = c.authorizeRoles(ctx, actor, contentDraftEditRoles...)
	} else {
		err = c.AuthorizeRead(ctx, actor)
	}
	if err != nil {
		return err
	}
	return c.requireWorkspaceFeature(ctx, actor.OrganizationID, contentDraftFeature)
}

// loadDraft reads a draft of the actor's workspace that the actor may see:
// one in another workspace or in someone else's private set is not found.
func (c *Configuration) loadDraft(ctx context.Context, actor Actor, id string) (*ent.ContentDraft, error) {
	return visibleContentDraft(ctx, c.client, actor, id)
}

// primaryAmong keeps preferred as a new draft's main platform when it is one
// of the platforms the draft publishes to, and otherwise takes X, then the
// first of them. With nothing chosen, preferred stands.
func primaryAmong(preferred string, platforms []string) string {
	if len(platforms) == 0 || slices.Contains(platforms, preferred) {
		return preferred
	}
	if slices.Contains(platforms, "x") {
		return "x"
	}
	for _, platform := range platforms {
		if platform != "" {
			return platform
		}
	}
	return preferred
}

// draftPrimary is the platform a draft's body is written for: its own, or X
// for a draft whose set had no default platform.
func draftPrimary(row *ent.ContentDraft) string {
	if row.PrimaryPlatform != nil && draftPlatformChannels[*row.PrimaryPlatform] != "" {
		return draftPlatformChannels[*row.PrimaryPlatform]
	}
	return "x"
}

// sameString reports whether two optional strings are equal.
func sameString(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// draftTagIDs checks tag ids against the draft's set. Tags are behind the
// draft-tags experiment.
func (c *Configuration) draftTagIDs(ctx context.Context, tx *ent.Tx, actor Actor, setID string, ids []string) ([]string, error) {
	ids, err := uniqueIDs(ids, contentDraftTagLimit, "tag")
	if err != nil || len(ids) == 0 {
		return ids, err
	}
	if err := c.requireExperiment(ctx, actor, ExperimentDraftTags); err != nil {
		return nil, err
	}
	count, err := tx.ContentDraftTag.Query().Where(contentdrafttag.IDIn(ids...), contentdrafttag.OrganizationID(actor.OrganizationID),
		contentdrafttag.SocialSetID(setID)).Count(ctx)
	if err != nil {
		return nil, err
	}
	if count != len(ids) {
		return nil, invalid("Every tag must belong to the draft's social set.")
	}
	return ids, nil
}

func (c *Configuration) CreateContentDraft(ctx context.Context, actor Actor, input ContentDraftInput) (*ContentDraftRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	var result *ContentDraftRecord
	if err := database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		if input.ReleaseID != "" {
			if _, err := tx.PlatformExec(ctx, `SELECT id FROM organization WHERE id=$1 FOR KEY SHARE`, actor.OrganizationID); err != nil {
				return err
			}
		}
		var err error
		result, err = c.createContentDraft(ctx, tx, actor, input)
		return err
	}); err != nil {
		return nil, err
	}
	return result, nil
}

// createContentDraft creates a draft in tx, so a caller can hold its own locks
// until the draft commits. The caller has authorized the actor.
func (c *Configuration) createContentDraft(ctx context.Context, tx *ent.Tx, actor Actor, input ContentDraftInput) (*ContentDraftRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	title, err := contentDraftTitle(input.Title)
	if err != nil {
		return nil, err
	}
	body, err := contentDraftBody(input.Body)
	if err != nil {
		return nil, err
	}
	text, err := contentDraftText(input.PlainText)
	if err != nil {
		return nil, err
	}
	discussions, err := contentDraftDiscussions(input.Discussions)
	if err != nil {
		return nil, err
	}
	channelText, err := contentDraftChannelText(input.ChannelText)
	if err != nil {
		return nil, err
	}
	scratchpad, err := draftScratchpad(input.Scratchpad)
	if err != nil {
		return nil, err
	}
	kind := input.Kind
	if kind == "" {
		kind = "standard"
	}
	receipt, fingerprint, err := draftImportIdentity(actor, input)
	if err != nil {
		return nil, err
	}
	if receipt != "" {
		if _, err := tx.PlatformExec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, receipt); err != nil {
			return nil, err
		}
		saved, err := tx.PlatformDraftImport.Get(ctx, receipt)
		if err == nil {
			if saved.Fingerprint != fingerprint {
				return nil, conflict("This import key was already used for different content.")
			}
			row, err := visibleContentDraft(ctx, tx.Client(), actor, saved.DraftID)
			if err != nil {
				return nil, err
			}
			result := contentDraftRecord(row)
			return &result, nil
		}
		if !ent.IsNotFound(err) {
			return nil, err
		}
	}
	replay, creationHash, err := beginDraftCreation(ctx, tx, actor, input)
	if err != nil {
		return nil, err
	}
	if replay != nil {
		return replay, nil
	}
	target, err := draftTarget(kind, input.Target)
	if err != nil {
		return nil, err
	}
	if kind == "repurpose" {
		if err := seedRepurposedDraft(ctx, tx, actor, &input, target); err != nil {
			return nil, err
		}
		if body, err = contentDraftBody(input.Body); err != nil {
			return nil, err
		}
		if text, err = contentDraftText(input.PlainText); err != nil {
			return nil, err
		}
		if title, err = contentDraftTitle(input.Title); err != nil {
			return nil, err
		}
	}
	set, defaults, defaultPrimary, err := c.draftDefaults(ctx, tx, actor, input.SocialSetID)
	if err != nil {
		return nil, err
	}
	var chosen []string
	if input.ChannelConnectionIDs != nil {
		if chosen, err = contentDraftChannels(ctx, tx, actor.OrganizationID, &set.ID, input.ChannelConnectionIDs); err != nil {
			return nil, err
		}
	}
	primary := input.PrimaryPlatform
	if primary == "" {
		primary = "x"
		// A set names a platform; the body is written for its channel.
		if defaultPrimary != nil && draftPlatformChannels[*defaultPrimary] != "" {
			primary = draftPlatformChannels[*defaultPrimary]
		}
		// Accounts chosen for this draft outrank the set's default: the body is
		// written for one of the platforms it publishes to, never a switched-off one.
		if len(chosen) > 0 {
			connections, err := tx.ChannelConnection.Query().Where(channelconnection.IDIn(chosen...), channelconnection.OrganizationID(actor.OrganizationID)).All(ctx)
			if err != nil {
				return nil, err
			}
			platforms := make([]string, 0, len(chosen))
			for _, id := range chosen {
				for _, connection := range connections {
					if connection.ID == id {
						platforms = append(platforms, draftPlatformChannels[socialplatform.Canonical(connection.Platform)])
					}
				}
			}
			primary = primaryAmong(primary, platforms)
		}
		if kind == "reply" || kind == "article" {
			primary = "x"
		}
		if kind == "quote" {
			target, err := draftTarget(kind, input.Target)
			if err != nil {
				return nil, err
			}
			primary = target.Platform
		}
	}
	if err := draftKindChannel(kind, primary); err != nil {
		return nil, err
	}
	if err := draftTargetChannel(kind, primary, target); err != nil {
		return nil, err
	}
	article, err := draftArticle(kind, input.Article)
	if err != nil {
		return nil, err
	}
	versions := draftdoc.PlatformVersions{}
	if input.PlatformVersions != nil {
		versions = *input.PlatformVersions
	}
	if versions, err = draftPlatformVersions(versions, primary); err != nil {
		return nil, err
	}
	assets, err := indexedDraftAssets(ctx, tx, actor.OrganizationID, input.AssetIDs, body, versions)
	if err != nil {
		return nil, err
	}
	if _, err := contentDraftAssets(ctx, tx, actor.OrganizationID, versionDocumentAssets(versions)); err != nil {
		return nil, err
	}
	channels := defaults
	if kind == "substack" {
		if len(chosen) != 0 {
			return nil, invalid("Publish Substack Notes manually on Substack.")
		}
		channels = []string{}
	} else if input.ChannelConnectionIDs != nil {
		channels = chosen
	} else if kind == "article" || kind == "reply" || kind == "quote" {
		// These kinds publish only on their primary platform.
		channels = slices.DeleteFunc(slices.Clone(channels), func(id string) bool {
			connection, err := tx.ChannelConnection.Get(ctx, id)
			return err != nil || draftPlatformChannels[connection.Platform] != primary
		})
	}
	tags, err := c.draftTagIDs(ctx, tx, actor, set.ID, input.TagIDs)
	if err != nil {
		return nil, err
	}
	draftID := cuid.New()
	if err = recordDiscussionActivity(ctx, tx, actor, &ent.ContentDraft{ID: draftID, Discussions: map[string]any{}}, discussions); err != nil {
		return nil, err
	}
	processVideos := true
	ws, wsErr := tx.WorkspaceSettings.Query().Where(workspacesettings.ID(actor.OrganizationID)).Only(ctx)
	if wsErr != nil && !ent.IsNotFound(wsErr) {
		return nil, wsErr
	}
	if ws != nil {
		processVideos = ws.ProcessVideosOnServer
	}
	create := tx.ContentDraft.Create().SetID(draftID).SetOrganizationID(actor.OrganizationID).SetTitle(title).
		SetBody(body).SetPlainText(text).SetAssetIds(assets).SetChannelConnectionIds(channels).SetDiscussions(discussions).SetChannelText(channelText).
		SetSocialSetID(set.ID).SetNaturalPostingTime(set.NaturalPostingTimes).
		SetProcessVideosOnServer(processVideos).
		SetEngagement(set.EngagementDefaults).
		SetKind(contentdraft.Kind(kind)).SetPlatformVersions(versions).SetScratchpad(scratchpad).SetTagIds(tags).
		SetNillableCreatedByUserID(projectActor(actor)).SetNillableUpdatedByUserID(projectActor(actor))
	if kind != "substack" {
		create.SetPrimaryPlatform(primary)
	}
	if input.campaignID != "" {
		create.SetCampaignID(input.campaignID)
	}
	if input.campaignPostID != "" {
		create.SetCampaignPostID(input.campaignPostID)
	}
	if input.ReleaseID != "" {
		known, err := tx.Release.Query().Where(release.ID(input.ReleaseID), release.OrganizationID(actor.OrganizationID)).Exist(ctx)
		if err != nil {
			return nil, err
		}
		if !known {
			return nil, publishing.ErrNotFound
		}
		// Existing campaign work keeps its original release association after a merge.
		fromCampaign := false
		if input.campaignID != "" {
			owner, err := tx.Campaign.Query().Where(campaign.ID(input.campaignID), campaign.OrganizationID(actor.OrganizationID)).Only(ctx)
			if err != nil {
				return nil, err
			}
			fromCampaign = optionalText(owner.ReleaseID) == input.ReleaseID
		}
		if !fromCampaign {
			if err := requireCanonicalRelease(ctx, tx.Client(), actor.OrganizationID, input.ReleaseID); err != nil {
				return nil, err
			}
		}
		create.SetReleaseID(input.ReleaseID)
	}
	if input.sourceVoiceRevisionID != "" {
		create.SetSourceVoiceRevisionID(input.sourceVoiceRevisionID)
	}
	if target != nil {
		create.SetTarget(target)
		if kind == "repurpose" && target.SourceDraftID != "" {
			create.SetSourceDraftID(target.SourceDraftID)
		}
	}
	if article != nil {
		create.SetArticle(article)
	}
	row, err := create.Save(ctx)
	if err != nil {
		return nil, err
	}
	if receipt != "" {
		if _, err := tx.PlatformDraftImport.Create().SetID(receipt).SetOrganizationID(actor.OrganizationID).SetDraftID(row.ID).SetFingerprint(fingerprint).Save(ctx); err != nil {
			return nil, err
		}
	}
	if err := rememberDraftMentions(ctx, tx, row); err != nil {
		return nil, err
	}
	creation := map[string]any{"kind": kind, "socialSetId": set.ID}
	if input.campaignID != "" {
		creation["campaignId"] = input.campaignID
	}
	if input.campaignPostID != "" {
		creation["campaignPostId"] = input.campaignPostID
	}
	if input.ReleaseID != "" {
		creation["releaseId"] = input.ReleaseID
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "product.content_draft_created", "content_draft", row.ID, creation); err != nil {
		return nil, err
	}
	if err := emitDraftEvent(ctx, tx, row, webhooks.DraftCreated, nil); err != nil {
		return nil, err
	}
	if input.RequestKey != "" {
		if _, err = tx.CalendarMutation.Create().SetID(calendarReceiptID(actor, input.RequestKey)).SetOrganizationID(actor.OrganizationID).SetActorID(actor.UserID).SetInputHash(creationHash).SetResult(map[string]any{"draftId": row.ID}).Save(ctx); err != nil {
			return nil, err
		}
	}
	result := contentDraftRecord(row.Unwrap())
	return &result, nil
}

func (c *Configuration) GetContentDraft(ctx context.Context, actor Actor, id string) (*ContentDraftRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	row, err := visibleContentDraft(ctx, c.client, actor, id)
	if err != nil {
		return nil, err
	}
	removed, err := c.voiceSourcesRemoved(ctx, actor.OrganizationID, []*ent.ContentDraft{row})
	if err != nil {
		return nil, err
	}
	result := contentDraftRecord(row)
	result.TargetPreview, err = c.draftTargetPreview(ctx, actor, row)
	if err != nil {
		return nil, err
	}
	result.SourceVoiceRemoved = row.SourceVoiceRevisionID != nil && removed[*row.SourceVoiceRevisionID]
	return &result, nil
}

// contentDraftOrder is a list's sort: the field, and newest or oldest first.
type contentDraftOrder struct {
	field     string
	desc      bool
	scheduled bool
}

var (
	contentDraftOrders = map[string]contentDraftOrder{
		"":              {field: contentdraft.FieldUpdatedAt, desc: true},
		"updated_desc":  {field: contentdraft.FieldUpdatedAt, desc: true},
		"updated_asc":   {field: contentdraft.FieldUpdatedAt, desc: false},
		"created_desc":  {field: contentdraft.FieldCreatedAt, desc: true},
		"created_asc":   {field: contentdraft.FieldCreatedAt, desc: false},
		"scheduled_asc": {scheduled: true},
	}
	unscheduledSentinelTime = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
)

// writeNextScheduledSQL writes a correlated subquery computing a draft's earliest
// active SCHEDULED/PROCESSING scheduledFor UTC timestamp (or a far-future sentinel when none).
func writeNextScheduledSQL(b *sql.Builder, s *sql.Selector, orgID string) {
	posts := sql.Table(scheduledpost.Table)
	sub := sql.Dialect(s.Dialect()).Select(sql.Min(posts.C(scheduledpost.FieldScheduledFor))).
		From(posts).
		Where(sql.And(
			sql.ColumnsEQ(posts.C(scheduledpost.FieldContentDraftID), s.C(contentdraft.FieldID)),
			sql.EQ(posts.C(scheduledpost.FieldOrganizationID), orgID),
			sql.In(posts.C(scheduledpost.FieldStatus), "SCHEDULED", "PROCESSING"),
		))
	b.WriteString("COALESCE((")
	b.Join(sub)
	b.WriteString("), ")
	b.Arg(unscheduledSentinelTime.UTC())
	b.WriteString("::timestamp)")
}

// draftPostExists matches drafts with a tenant-scoped post in one of the statuses.
func draftPostExists(orgID string, statuses ...string) predicate.ContentDraft {
	return func(s *sql.Selector) {
		posts := sql.Table(scheduledpost.Table)
		values := make([]any, 0, len(statuses))
		for _, status := range statuses {
			values = append(values, status)
		}
		s.Where(sql.Exists(sql.Dialect(s.Dialect()).Select(posts.C(scheduledpost.FieldID)).From(posts).Where(sql.And(
			sql.EQ(posts.C(scheduledpost.FieldOrganizationID), orgID),
			sql.ColumnsEQ(posts.C(scheduledpost.FieldContentDraftID), s.C(contentdraft.FieldID)),
			sql.In(posts.C(scheduledpost.FieldStatus), values...)))))
	}
}

func liveOrFailedStatusArgs() []any {
	args := make([]any, 0, len(liveOrFailedStatuses))
	for _, status := range liveOrFailedStatuses {
		args = append(args, string(status))
	}
	return args
}

// postNeedsAttentionSQL returns the SQL predicate identifying a scheduled_post row
// requiring user action: UNKNOWN_DELIVERY, or FAILED with no newer live/failed post
// for the same draft and channel connection within the organization.
func postNeedsAttentionSQL(dialect, orgID string, posts *sql.SelectTable, newerAlias string) *sql.Predicate {
	newer := sql.Table(scheduledpost.Table).As(newerAlias)
	current := liveOrFailedStatusArgs()
	replaced := sql.Exists(sql.Dialect(dialect).Select(newer.C(scheduledpost.FieldID)).From(newer).Where(sql.And(
		sql.EQ(newer.C(scheduledpost.FieldOrganizationID), orgID),
		sql.ColumnsEQ(newer.C(scheduledpost.FieldContentDraftID), posts.C(scheduledpost.FieldContentDraftID)),
		sql.ColumnsEQ(newer.C(scheduledpost.FieldChannelConnectionID), posts.C(scheduledpost.FieldChannelConnectionID)),
		sql.In(newer.C(scheduledpost.FieldStatus), current...),
		sql.ColumnsGT(newer.C(scheduledpost.FieldCreatedAt), posts.C(scheduledpost.FieldCreatedAt)),
	)))
	return sql.Or(
		sql.EQ(posts.C(scheduledpost.FieldStatus), "UNKNOWN_DELIVERY"),
		sql.And(sql.EQ(posts.C(scheduledpost.FieldStatus), "FAILED"), sql.Not(replaced)),
	)
}

// draftNeedsAttention matches a draft with a post someone must act on: its
// outcome is unknown, or it failed and no newer post to its destination
// replaced it. replacedFailures applies the same rule to loaded posts.
func draftNeedsAttention(orgID string) predicate.ContentDraft {
	return func(s *sql.Selector) {
		posts := sql.Table(scheduledpost.Table).As("attention_post")
		s.Where(sql.Exists(sql.Dialect(s.Dialect()).Select(posts.C(scheduledpost.FieldID)).From(posts).Where(sql.And(
			sql.EQ(posts.C(scheduledpost.FieldOrganizationID), orgID),
			sql.ColumnsEQ(posts.C(scheduledpost.FieldContentDraftID), s.C(contentdraft.FieldID)),
			postNeedsAttentionSQL(s.Dialect(), orgID, posts, "newer_post"),
		))))
	}
}

// draftViewPredicates resolves a lifecycle view name into its Ent predicates.
func draftViewPredicates(orgID, view string) ([]predicate.ContentDraft, error) {
	switch view {
	case "":
		return nil, nil
	case "drafts":
		return []predicate.ContentDraft{
			contentdraft.StatusNEQ(contentdraft.StatusArchived),
			contentdraft.Not(draftPostExists(orgID, "PUBLISHED", "SENT_TO_APP")),
			contentdraft.Not(draftNeedsAttention(orgID)),
		}, nil
	case "scheduled":
		return []predicate.ContentDraft{
			contentdraft.StatusNEQ(contentdraft.StatusArchived),
			draftPostExists(orgID, "SCHEDULED", "PROCESSING"),
		}, nil
	case "in_review":
		return []predicate.ContentDraft{
			contentdraft.StatusNEQ(contentdraft.StatusArchived),
			contentdraft.ReviewStatusEQ(contentdraft.ReviewStatusPending),
		}, nil
	case "posted":
		// A post sent to an app left Shots too; the person finishes it there.
		return []predicate.ContentDraft{
			contentdraft.StatusNEQ(contentdraft.StatusArchived),
			draftPostExists(orgID, "PUBLISHED", "SENT_TO_APP"),
		}, nil
	case "failed":
		return []predicate.ContentDraft{
			contentdraft.StatusNEQ(contentdraft.StatusArchived),
			draftNeedsAttention(orgID),
		}, nil
	case "archived":
		return []predicate.ContentDraft{contentdraft.StatusEQ(contentdraft.StatusArchived)}, nil
	default:
		return nil, invalid("A view is drafts, scheduled, in_review, posted, failed, or archived.")
	}
}

// countContentDraftViews computes all seven lifecycle counts for the scoped
// workspace/social-set in a single SQL query using FILTER aggregates and one
// tenant-scoped LEFT JOIN over scheduled_post.
func (c *Configuration) countContentDraftViews(ctx context.Context, orgID string, setFilter predicate.ContentDraft) (ContentDraftViewCounts, error) {
	type countRow struct {
		All       int `sql:"all_count"`
		Drafts    int `sql:"drafts_count"`
		Scheduled int `sql:"scheduled_count"`
		InReview  int `sql:"in_review_count"`
		Posted    int `sql:"posted_count"`
		Failed    int `sql:"failed_count"`
		Archived  int `sql:"archived_count"`
	}
	joinFlags := predicate.ContentDraft(func(s *sql.Selector) {
		posts := sql.Table(scheduledpost.Table).As("sp_flag")
		current := liveOrFailedStatusArgs()
		attention := postNeedsAttentionSQL(s.Dialect(), orgID, posts, "sp_newer")
		flags := sql.Dialect(s.Dialect()).
			Select(posts.C(scheduledpost.FieldContentDraftID)).
			AppendSelectExpr(
				sql.ExprFunc(func(b *sql.Builder) {
					b.WriteString("BOOL_OR(")
					b.Join(sql.In(posts.C(scheduledpost.FieldStatus), "PUBLISHED", "SENT_TO_APP"))
					b.WriteString(") AS has_posted")
				}),
				sql.ExprFunc(func(b *sql.Builder) {
					b.WriteString("BOOL_OR(")
					b.Join(sql.In(posts.C(scheduledpost.FieldStatus), "SCHEDULED", "PROCESSING"))
					b.WriteString(") AS has_scheduled")
				}),
				sql.ExprFunc(func(b *sql.Builder) {
					b.WriteString("BOOL_OR(")
					b.Join(attention)
					b.WriteString(") AS has_attention")
				}),
			).
			From(posts).
			Where(sql.And(
				sql.EQ(posts.C(scheduledpost.FieldOrganizationID), orgID),
				sql.NotNull(posts.C(scheduledpost.FieldContentDraftID)),
				sql.In(posts.C(scheduledpost.FieldStatus), current...),
			)).
			GroupBy(posts.C(scheduledpost.FieldContentDraftID)).
			As("draft_post_flags")
		s.LeftJoin(flags).On(s.C(contentdraft.FieldID), flags.C(scheduledpost.FieldContentDraftID))
	})
	joinedFlag := func(alias, col string, wantTrue bool) modifiers.FilterCondition {
		return func(_ *sql.Selector) (string, error) {
			if wantTrue {
				return fmt.Sprintf("COALESCE(%s.%s, FALSE)", alias, col), nil
			}
			return fmt.Sprintf("NOT COALESCE(%s.%s, FALSE)", alias, col), nil
		}
	}
	notArchived := modifiers.FilterNEQ(contentdraft.FieldStatus, string(contentdraft.StatusArchived))
	var rows []countRow
	err := c.client.ContentDraft.Query().
		Where(contentdraft.OrganizationID(orgID), setFilter, joinFlags).
		Aggregate(
			ent.As(modifiers.ConditionalCountWhere(notArchived), "all_count"),
			ent.As(modifiers.ConditionalCountWhere(modifiers.FilterAnd(
				notArchived,
				joinedFlag("draft_post_flags", "has_posted", false),
				joinedFlag("draft_post_flags", "has_attention", false),
			)), "drafts_count"),
			ent.As(modifiers.ConditionalCountWhere(modifiers.FilterAnd(
				notArchived,
				joinedFlag("draft_post_flags", "has_scheduled", true),
			)), "scheduled_count"),
			ent.As(modifiers.ConditionalCountWhere(modifiers.FilterAnd(
				notArchived,
				modifiers.FilterEQ(contentdraft.FieldReviewStatus, string(contentdraft.ReviewStatusPending)),
			)), "in_review_count"),
			ent.As(modifiers.ConditionalCountWhere(modifiers.FilterAnd(
				notArchived,
				joinedFlag("draft_post_flags", "has_posted", true),
			)), "posted_count"),
			ent.As(modifiers.ConditionalCountWhere(modifiers.FilterAnd(
				notArchived,
				joinedFlag("draft_post_flags", "has_attention", true),
			)), "failed_count"),
			ent.As(modifiers.ConditionalCountEQ(contentdraft.FieldStatus, string(contentdraft.StatusArchived)), "archived_count"),
		).
		Scan(ctx, &rows)
	if err != nil {
		return ContentDraftViewCounts{}, err
	}
	if len(rows) == 0 {
		return ContentDraftViewCounts{}, nil
	}
	return ContentDraftViewCounts{
		All:       rows[0].All,
		Drafts:    rows[0].Drafts,
		Scheduled: rows[0].Scheduled,
		InReview:  rows[0].InReview,
		Posted:    rows[0].Posted,
		Failed:    rows[0].Failed,
		Archived:  rows[0].Archived,
	}, nil
}

// draftPostsMatch matches a draft when one live post meets every criterion:
// a draft with an X post last week and a LinkedIn post today does not match
// "X, today". A draft with no live post matches on what it intends instead,
// its destinations and planned time. Time is [From, To) on the instant the
// calendar places a post at (PlanWorkspace's `at`): when it went out, else its
// slot, else its time. A retry or natural offset moves scheduledFor past the
// slot, sometimes past midnight, so scheduledFor alone could name another day.
func draftPostsMatch(org string, query ContentDraftListQuery) predicate.ContentDraft {
	return func(s *sql.Selector) {
		live := func(criteria bool) *sql.Predicate {
			posts := sql.Table(scheduledpost.Table)
			where := []*sql.Predicate{
				sql.ColumnsEQ(posts.C(scheduledpost.FieldContentDraftID), s.C(contentdraft.FieldID)),
				sql.EQ(posts.C(scheduledpost.FieldOrganizationID), org),
				sql.In(posts.C(scheduledpost.FieldStatus), "PUBLISHED", "SENT_TO_APP", "SCHEDULED", "PROCESSING", "FAILED", "UNKNOWN_DELIVERY"),
			}
			if criteria && query.ConnectionID != "" {
				where = append(where, sql.EQ(posts.C(scheduledpost.FieldChannelConnectionID), query.ConnectionID))
			}
			// publishedAt is timestamptz and the others UTC timestamps: compare as UTC timestamps,
			// whatever the session's time zone.
			at := "COALESCE(" + posts.C(scheduledpost.FieldPublishedAt) + " AT TIME ZONE 'UTC', " + posts.C(scheduledpost.FieldSlotAt) + ", " + posts.C(scheduledpost.FieldScheduledFor) + ")"
			if criteria && query.From != nil {
				where = append(where, sql.GTE(at, query.From.UTC()))
			}
			if criteria && query.To != nil {
				where = append(where, sql.LT(at, query.To.UTC()))
			}
			return sql.Exists(sql.Select(posts.C(scheduledpost.FieldID)).From(posts).Where(sql.And(where...)))
		}
		intent := []*sql.Predicate{sql.Not(live(false))}
		if query.ConnectionID != "" {
			intent = append(intent, sqljson.ValueContains(s.C(contentdraft.FieldChannelConnectionIds), query.ConnectionID))
		}
		if query.From != nil {
			intent = append(intent, sql.GTE(s.C(contentdraft.FieldPlannedFor), *query.From))
		}
		if query.To != nil {
			intent = append(intent, sql.LT(s.C(contentdraft.FieldPlannedFor), *query.To))
		}
		s.Where(sql.Or(live(true), sql.And(intent...)))
	}
}

// draftListFilters turns a list query into predicates plus the resolved social-set visibility predicate.
func (c *Configuration) draftListFilters(ctx context.Context, actor Actor, query ContentDraftListQuery) ([]predicate.ContentDraft, predicate.ContentDraft, error) {
	filters := []predicate.ContentDraft{contentdraft.OrganizationID(actor.OrganizationID)}
	var sets predicate.ContentDraft
	var err error
	if query.SocialSetID != "" {
		sets, err = c.draftSetFilter(ctx, actor, query.SocialSetID)
	} else {
		sets, err = c.draftVisibilityPredicate(ctx, actor)
	}
	if err != nil {
		return nil, nil, err
	}
	filters = append(filters, sets)
	switch query.Status {
	case "":
		if query.View == "" {
			filters = append(filters, contentdraft.StatusNEQ(contentdraft.StatusArchived))
		}
	case "draft", "scheduled", "archived":
		filters = append(filters, contentdraft.StatusEQ(contentdraft.Status(query.Status)))
	default:
		return nil, nil, invalid("Filter by draft, scheduled, or archived.")
	}
	viewFilters, err := draftViewPredicates(actor.OrganizationID, query.View)
	if err != nil {
		return nil, nil, err
	}
	filters = append(filters, viewFilters...)
	if query.ConnectionID != "" && !contentDraftRefPattern.MatchString(query.ConnectionID) {
		return nil, nil, invalid("Filter by a valid account.")
	}
	if query.From != nil && query.To != nil && !query.To.After(*query.From) {
		return nil, nil, invalid("Choose an end date after the start date.")
	}
	if query.ConnectionID != "" || query.From != nil || query.To != nil {
		filters = append(filters, draftPostsMatch(actor.OrganizationID, query))
	}
	if query.Kind != "" {
		if _, ok := draftKindChannels[query.Kind]; !ok {
			return nil, nil, invalid("Filter by a draft kind.")
		}
		filters = append(filters, contentdraft.KindEQ(contentdraft.Kind(query.Kind)))
	}
	if search := strings.TrimSpace(query.Search); search != "" {
		if utf8.RuneCountInString(search) > 200 {
			return nil, nil, invalid("Search for at most 200 characters.")
		}
		filters = append(filters, contentdraft.Or(contentdraft.TitleContainsFold(search), contentdraft.PlainTextContainsFold(search),
			contentdraft.ScratchpadContainsFold(search)))
	}
	if query.TagID != "" {
		if !contentDraftRefPattern.MatchString(query.TagID) {
			return nil, nil, invalid("Filter by a valid tag.")
		}
		tag := query.TagID
		filters = append(filters, func(s *sql.Selector) {
			s.Where(sqljson.ValueContains(s.C(contentdraft.FieldTagIds), tag))
		})
	}
	return filters, sets, nil
}

func (c *Configuration) ListContentDrafts(ctx context.Context, actor Actor, query ContentDraftListQuery) (*ContentDraftPage, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	if query.Limit < 1 || query.Limit > 100 {
		query.Limit = 24
	}
	order, ok := contentDraftOrders[query.Sort]
	if !ok {
		return nil, invalid("Sort by updated_desc, updated_asc, created_desc, created_asc, or scheduled_asc.")
	}
	sortField := order.field
	sortDir := paging.Asc
	if order.scheduled {
		sortField = "scheduled_asc"
	} else if order.desc {
		sortDir = paging.Desc
	}
	req, err := (paging.PageRequest{
		Limit:        query.Limit,
		DefaultLimit: 24,
		MaxLimit:     100,
		After:        query.Cursor,
		SortField:    sortField,
		SortDir:      sortDir,
	}).Normalize()
	if err != nil {
		return nil, invalid("The page cursor is not valid.")
	}
	codec := paging.DefaultCodecFromEnv()
	filters, setFilter, err := c.draftListFilters(ctx, actor, query)
	if err != nil {
		return nil, err
	}
	page := &ContentDraftPage{Items: []ContentDraftRecord{}, Pinned: []ContentDraftRecord{}}
	var (
		pinned []*ent.ContentDraft
		found  []*ent.ContentDraft
		counts ContentDraftViewCounts
	)
	var cursorPred func(*sql.Selector)
	if query.Cursor != "" {
		cursor, err := codec.DecodeOrResolve(query.Cursor, sortField, sortDir, func(id string) (paging.CursorKey, error) {
			row, err := c.client.ContentDraft.Query().
				Where(contentdraft.ID(id), contentdraft.OrganizationID(actor.OrganizationID)).
				Select(
					contentdraft.FieldID,
					contentdraft.FieldOrganizationID,
					contentdraft.FieldSocialSetID,
					contentdraft.FieldCreatedAt,
					contentdraft.FieldUpdatedAt,
				).Only(ctx)
			if ent.IsNotFound(err) {
				return paging.CursorKey{}, publishing.ErrNotFound
			}
			if err != nil {
				return paging.CursorKey{}, err
			}
			visible, err := contentDraftVisible(ctx, c.client, actor, row)
			if err != nil {
				return paging.CursorKey{}, err
			}
			if !visible {
				return paging.CursorKey{}, publishing.ErrNotFound
			}
			if order.scheduled {
				nextAt := unscheduledSentinelTime
				earliest, err := c.client.ScheduledPost.Query().
					Where(
						scheduledpost.OrganizationID(actor.OrganizationID),
						scheduledpost.ContentDraftID(row.ID),
						scheduledpost.StatusIn(scheduledpost.StatusSCHEDULED, scheduledpost.StatusPROCESSING),
					).
					Select(scheduledpost.FieldScheduledFor).
					Order(ent.Asc(scheduledpost.FieldScheduledFor)).
					First(ctx)
				if err != nil && !ent.IsNotFound(err) {
					return paging.CursorKey{}, err
				}
				if earliest != nil {
					nextAt = earliest.ScheduledFor
				}
				return paging.NewTimeKey(nextAt, row.ID), nil
			}
			if order.field == contentdraft.FieldCreatedAt {
				return paging.NewTimeKey(row.CreatedAt, row.ID), nil
			}
			return paging.NewTimeKey(row.UpdatedAt, row.ID), nil
		})
		if err != nil && errors.Is(err, paging.ErrInvalidCursor) && !isVersionedCursorToken(query.Cursor) {
			if at, id, legacyErr := decodeTimeCursor(query.Cursor); legacyErr == nil {
				cursor = paging.Cursor{
					SortField: sortField,
					SortDir:   sortDir,
					Key:       paging.NewTimeKey(at, id),
					Legacy:    true,
				}
				err = nil
			}
		}
		if err != nil {
			if errors.Is(err, paging.ErrInvalidCursor) {
				return nil, invalid("The page cursor is not valid.")
			}
			return nil, err
		}
		if cursor.Key.Kind != paging.KindTime {
			return nil, invalid("The page cursor is not valid.")
		}
		if order.scheduled {
			orgID := actor.OrganizationID
			atUTC := cursor.Key.Time.UTC()
			id := cursor.Key.ID
			cursorPred = func(s *sql.Selector) {
				s.Where(sql.P(func(b *sql.Builder) {
					b.WriteString("(")
					writeNextScheduledSQL(b, s, orgID)
					b.WriteString(", ")
					b.Ident(s.C(contentdraft.FieldID))
					b.WriteString(") > (")
					b.Arg(atUTC)
					b.WriteString("::timestamp, ")
					b.Arg(id)
					b.WriteString(")")
				}))
			}
		} else {
			cursorPred = paging.KeysetPredicate(order.field, contentdraft.FieldID, sortDir, cursor.Key, false)
		}
	}
	// Make independent copies of the shared filters prefix before concurrent appends.
	pageFilters := append(append([]predicate.ContentDraft(nil), filters...), contentdraft.PinnedAtIsNil())
	tasks := []func(context.Context) error{
		func(ctx context.Context) error {
			rows := c.client.ContentDraft.Query().Where(pageFilters...).Select(contentDraftRecordFields...)
			if cursorPred != nil {
				rows.Where(cursorPred)
			}
			var err error
			if order.scheduled {
				orgID := actor.OrganizationID
				found, err = rows.Order(
					func(s *sql.Selector) {
						s.OrderExpr(sql.ExprFunc(func(b *sql.Builder) {
							writeNextScheduledSQL(b, s, orgID)
							b.WriteString(" ASC")
						}))
					},
					ent.Asc(contentdraft.FieldID),
				).Limit(req.FetchLimit()).All(ctx)
			} else {
				found, err = rows.Order(paging.OrderBy(order.field, contentdraft.FieldID, sortDir, false)).Limit(req.FetchLimit()).All(ctx)
			}
			return err
		},
	}
	if query.Cursor == "" {
		pinnedFilters := append(append([]predicate.ContentDraft(nil), filters...), contentdraft.PinnedAtNotNil())
		tasks = append(tasks, func(ctx context.Context) error {
			var err error
			pinned, err = c.client.ContentDraft.Query().Where(pinnedFilters...).
				Select(contentDraftRecordFields...).
				Order(paging.OrderBy(contentdraft.FieldPinnedAt, contentdraft.FieldID, paging.Desc, false)).Limit(50).All(ctx)
			return err
		})
		tasks = append(tasks, func(ctx context.Context) error {
			var err error
			counts, err = c.countContentDraftViews(ctx, actor.OrganizationID, setFilter)
			return err
		})
	}
	if err := runParallel(ctx, len(tasks), tasks...); err != nil {
		return nil, err
	}
	if query.Cursor == "" {
		page.Counts = &counts
		page.FailedCount = counts.Failed
	}
	fetched := found
	pageRows := found
	if len(pageRows) > req.Limit {
		pageRows = pageRows[:req.Limit]
	}
	all := append(append([]*ent.ContentDraft{}, pinned...), pageRows...)
	summaries, nextActiveByDraft, err := c.draftPostSummaries(ctx, actor, all)
	if err != nil {
		return nil, err
	}
	paged, err := paging.BuildPage(codec, req, fetched, func(row *ent.ContentDraft) paging.CursorKey {
		var value time.Time
		if order.scheduled {
			if nextAt, ok := nextActiveByDraft[row.ID]; ok {
				value = nextAt
			} else {
				value = unscheduledSentinelTime
			}
		} else if order.field == contentdraft.FieldCreatedAt {
			value = row.CreatedAt
		} else {
			value = row.UpdatedAt
		}
		return paging.NewTimeKey(value, row.ID)
	}, nil)
	if err != nil {
		return nil, err
	}
	for _, row := range pinned {
		page.Pinned = append(page.Pinned, summaries(row))
	}
	for _, row := range paged.Items {
		page.Items = append(page.Items, summaries(row))
	}
	page.NextCursor = paged.NextCursor
	return page, nil
}

// draftPostSummaries reads the posts of listed drafts once, for each row's
// live, queued and attention counts, next post time, and earliest active
// (SCHEDULED or PROCESSING) timestamp used by scheduled_asc cursor pagination.
func (c *Configuration) draftPostSummaries(ctx context.Context, actor Actor, rows []*ent.ContentDraft) (func(*ent.ContentDraft) ContentDraftRecord, map[string]time.Time, error) {
	if len(rows) == 0 {
		return func(row *ent.ContentDraft) ContentDraftRecord { return contentDraftRecord(row) }, map[string]time.Time{}, nil
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	posts, err := c.client.ScheduledPost.Query().Where(scheduledpost.ContentDraftIDIn(ids...),
		scheduledpost.OrganizationID(actor.OrganizationID), scheduledpost.StatusIn(liveOrFailedStatuses...)).
		Select(
			scheduledpost.FieldID,
			scheduledpost.FieldContentDraftID,
			scheduledpost.FieldChannelConnectionID,
			scheduledpost.FieldStatus,
			scheduledpost.FieldPublishedAt,
			scheduledpost.FieldScheduledFor,
			scheduledpost.FieldUpdatedAt,
			scheduledpost.FieldCreatedAt,
		).All(ctx)
	if err != nil {
		return nil, nil, err
	}
	removed, err := c.voiceSourcesRemoved(ctx, actor.OrganizationID, rows)
	if err != nil {
		return nil, nil, err
	}
	type summary struct {
		attention, check, published, publishing, queued, sentToApp int
		next, nextActive, attentionAt, lastPublished               *time.Time
	}
	byDraft := map[string]*summary{}
	// A failure needs attention only while it is its destination's newest
	// post: a retry is a new post, so the failure it replaced is history. An
	// unconfirmed post always counts: it may be live until someone checks.
	replaced := replacedFailures(posts)
	for _, post := range posts {
		item := byDraft[*post.ContentDraftID]
		if item == nil {
			item = &summary{}
			byDraft[*post.ContentDraftID] = item
		}
		switch post.Status {
		case scheduledpost.StatusPUBLISHED:
			item.published++
			if post.PublishedAt != nil && (item.lastPublished == nil || post.PublishedAt.After(*item.lastPublished)) {
				item.lastPublished = post.PublishedAt
			}
		case scheduledpost.StatusSENT_TO_APP:
			item.sentToApp++
		case scheduledpost.StatusPROCESSING:
			item.queued++
			item.publishing++
			if item.nextActive == nil || post.ScheduledFor.Before(*item.nextActive) {
				at := post.ScheduledFor
				item.nextActive = &at
			}
		case scheduledpost.StatusSCHEDULED:
			item.queued++
			if item.next == nil || post.ScheduledFor.Before(*item.next) {
				at := post.ScheduledFor
				item.next = &at
			}
			if item.nextActive == nil || post.ScheduledFor.Before(*item.nextActive) {
				at := post.ScheduledFor
				item.nextActive = &at
			}
		case scheduledpost.StatusUNKNOWN_DELIVERY:
			item.attention++
			item.check++
			if item.attentionAt == nil || post.UpdatedAt.After(*item.attentionAt) {
				at := post.UpdatedAt
				item.attentionAt = &at
			}
		default:
			if !replaced[post.ID] {
				item.attention++
				if item.attentionAt == nil || post.UpdatedAt.After(*item.attentionAt) {
					at := post.UpdatedAt
					item.attentionAt = &at
				}
			}
		}
	}
	nextActiveByDraft := make(map[string]time.Time, len(byDraft))
	for id, item := range byDraft {
		if item.nextActive != nil {
			nextActiveByDraft[id] = *item.nextActive
		}
	}
	return func(row *ent.ContentDraft) ContentDraftRecord {
		record := contentDraftRecord(row)
		record.SourceVoiceRemoved = row.SourceVoiceRevisionID != nil && removed[*row.SourceVoiceRevisionID]
		if item := byDraft[row.ID]; item != nil {
			record.AttentionPosts, record.CheckPosts, record.PublishedPosts, record.QueuedPosts, record.NextPostAt = item.attention, item.check, item.published, item.queued, item.next
			record.PublishingPosts, record.SentToAppPosts = item.publishing, item.sentToApp
			record.AttentionAt, record.LastPublishedAt = item.attentionAt, item.lastPublished
		}
		return record
	}, nextActiveByDraft, nil
}

func encodeTimeCursor(at time.Time, id string) string {
	encoded, _ := json.Marshal(projectCursor{ID: id, Value: at.UTC().Format(time.RFC3339Nano)})
	return base64.RawURLEncoding.EncodeToString(encoded)
}

func decodeTimeCursor(raw string) (time.Time, string, error) {
	var cursor projectCursor
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || json.Unmarshal(decoded, &cursor) != nil || cursor.ID == "" {
		return time.Time{}, "", invalid("The page cursor is not valid.")
	}
	at, err := time.Parse(time.RFC3339Nano, cursor.Value)
	if err != nil {
		return time.Time{}, "", invalid("The page cursor is not valid.")
	}
	return at, cursor.ID, nil
}

// applyContentDraftUpdate validates the fields an update sets onto the update builder.
func (c *Configuration) applyContentDraftUpdate(ctx context.Context, tx *ent.Tx, actor Actor, current *ent.ContentDraft,
	update *ent.ContentDraftUpdate, input ContentDraftUpdate) error {
	if input.PlannedFor != nil {
		if input.BaseCalendarVersion < 1 || input.BaseCalendarVersion != current.CalendarVersion {
			return conflict("The calendar changed. Reload before updating the date.")
		}
		if err := ensureDraftCanPlan(ctx, tx.Client(), current.ID); err != nil {
			return err
		}
		update.Where(contentdraft.CalendarVersion(input.BaseCalendarVersion))
		if current.Status != contentdraft.StatusDraft {
			return conflict("Unschedule or duplicate this content before planning it.")
		}
		update.AddCalendarVersion(1)
		if *input.PlannedFor == "" {
			update.ClearPlannedFor().ClearPlanTimeZone()
		} else {
			if err := ensurePlanningDestinations(ctx, tx.Client(), current); err != nil {
				return err
			}
			at, err := time.Parse(time.RFC3339, *input.PlannedFor)
			if err != nil || !at.After(time.Now()) {
				return invalid("Plan the draft for a future date and time.")
			}
			update.SetPlannedFor(at.UTC()).SetPlanTimeZone("UTC")
		}
	}
	if input.NaturalPostingTime != nil {
		update.SetNaturalPostingTime(*input.NaturalPostingTime)
	}
	if input.Title != nil {
		title, err := contentDraftTitle(*input.Title)
		if err != nil {
			return err
		}
		update.SetTitle(title)
	}
	body := current.Body
	if input.Body != nil {
		checked, err := contentDraftBody(*input.Body)
		if err != nil {
			return err
		}
		body = checked
		if input.CollabGeneration != nil {
			if *input.CollabGeneration != current.CollabGeneration {
				return conflict("The draft body was replaced. Reload it before saving.")
			}
		} else if !sameJSON(body, current.Body) {
			update.ClearCollabState().AddCollabGeneration(1)
		}
		update.SetBody(body)
	}
	if input.PlainText != nil {
		text, err := contentDraftText(*input.PlainText)
		if err != nil {
			return err
		}
		update.SetPlainText(text)
	}
	primary := draftPrimary(current)
	if input.PrimaryPlatform != nil {
		if *input.PrimaryPlatform == "" {
			update.ClearPrimaryPlatform()
			primary = "x"
		} else {
			if _, ok := draftPlatformChannels[*input.PrimaryPlatform]; !ok {
				return invalid("The primary platform is a draft platform.")
			}
			primary = *input.PrimaryPlatform
			update.SetPrimaryPlatform(primary)
		}
		if err := draftKindChannel(string(current.Kind), primary); err != nil {
			return err
		}
	}
	versions := current.PlatformVersions
	if input.PlatformVersions != nil {
		versions = *input.PlatformVersions
	}
	if input.PlatformVersions != nil || input.PrimaryPlatform != nil {
		checked, err := draftPlatformVersions(versions, primary)
		if err != nil {
			return err
		}
		if _, err := contentDraftAssets(ctx, tx, actor.OrganizationID, versionDocumentAssets(checked)); err != nil {
			return err
		}
		versions = checked
		update.SetPlatformVersions(versions)
	}
	if input.Target != nil {
		target, err := draftUpdateTarget(string(current.Kind), current.Target, input.Target)
		if err != nil {
			return err
		}
		if err := draftTargetChannel(string(current.Kind), primary, target); err != nil {
			return err
		}
		if target == nil {
			update.ClearTarget()
		} else {
			update.SetTarget(target)
		}
	}
	if input.Article != nil {
		article, err := draftArticle(string(current.Kind), input.Article)
		if err != nil {
			return err
		}
		if article != nil && article.CoverAssetID != "" {
			if _, err := contentDraftAssets(ctx, tx, actor.OrganizationID, []string{article.CoverAssetID}); err != nil {
				return err
			}
		}
		update.SetArticle(article)
	}
	if input.AssetIDs != nil {
		assets, err := indexedDraftAssets(ctx, tx, actor.OrganizationID, *input.AssetIDs, body, versions)
		if err != nil {
			return err
		}
		update.SetAssetIds(assets)
	} else if input.Body != nil || input.PlatformVersions != nil || input.PrimaryPlatform != nil {
		if err := validateDraftMediaPlacement(current.AssetIds, body, versions); err != nil {
			return err
		}
	}
	if input.ChannelConnectionIDs != nil {
		if current.Kind == contentdraft.KindSubstack && len(*input.ChannelConnectionIDs) != 0 {
			return invalid("Publish Substack Notes manually on Substack.")
		}
		channels, err := contentDraftChannels(ctx, tx, actor.OrganizationID, current.SocialSetID, *input.ChannelConnectionIDs)
		if err != nil {
			return err
		}
		update.SetChannelConnectionIds(channels)
	}
	if input.Discussions != nil {
		discussions, err := contentDraftDiscussions(*input.Discussions)
		if err != nil {
			return err
		}
		update.SetDiscussions(discussions)
	}
	if input.ChannelText != nil {
		channelText, err := contentDraftChannelText(*input.ChannelText)
		if err != nil {
			return err
		}
		update.SetChannelText(channelText)
	}
	if input.Status != nil {
		if *input.Status != "draft" && *input.Status != "archived" {
			return invalid("A draft can be set to draft or archived; scheduling sets scheduled.")
		}
		if *input.Status == "draft" {
			committed, err := hasDraftPublicationCommitment(ctx, tx.Client(), current.ID)
			if err != nil {
				return err
			}
			if committed {
				if current.Status != contentdraft.StatusArchived {
					return conflict("Unschedule active publications or duplicate published content before planning it.")
				}
				// Restore visibility without relabelling a retained publication as
				// uncommitted content. Planning commands keep their own guard.
				update.SetStatus(contentdraft.StatusScheduled)
				return nil
			}
		}
		update.SetStatus(contentdraft.Status(*input.Status))
	}
	return nil
}

func (c *Configuration) UpdateContentDraft(ctx context.Context, actor Actor, id string, input ContentDraftUpdate) (*ContentDraftRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return nil, err
	}
	if input.BaseVersion < 1 {
		return nil, invalid("baseVersion is required.")
	}
	var (
		previous *ent.ContentDraft
		row      *ent.ContentDraft
	)
	if err := database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		if _, err := tx.PlatformExec(ctx, `SELECT id FROM content_draft WHERE id=$1 AND "organizationId"=$2 FOR UPDATE`, id, actor.OrganizationID); err != nil {
			return err
		}
		var err error
		previous, err = visibleContentDraft(ctx, tx.Client(), actor, id)
		if err != nil {
			return err
		}
		if input.Discussions != nil {
			if _, err := contentDraftDiscussions(*input.Discussions); err != nil {
				return err
			}
			kept, err := keepOthersComments(ctx, tx, actor, previous.Discussions, *input.Discussions)
			if err != nil {
				return err
			}
			input.Discussions = &kept
			if err = recordDiscussionActivity(ctx, tx, actor, previous, *input.Discussions); err != nil {
				return err
			}
		}
		// The version check and the write are one statement, so two writers based
		// on the same version can never both succeed.
		update := tx.ContentDraft.Update().Where(contentdraft.ID(id), contentdraft.OrganizationID(actor.OrganizationID),
			contentdraft.Version(input.BaseVersion)).AddVersion(1).SetNillableUpdatedByUserID(projectActor(actor))
		if err := c.applyContentDraftUpdate(ctx, tx, actor, previous, update, input); err != nil {
			return err
		}
		count, err := update.Save(ctx)
		if err != nil {
			return err
		}
		if count == 0 {
			return contentDraftMiss(ctx, tx, actor, id)
		}
		updated, err := tx.ContentDraft.Get(ctx, id)
		if err != nil {
			return err
		}
		if input.Body != nil || input.PlatformVersions != nil {
			if err := rememberDraftMentions(ctx, tx, updated); err != nil {
				return err
			}
		}
		if err := recordContentDraftRevision(ctx, tx, actor, updated, false, "edit"); err != nil {
			return err
		}
		if err := appendConfigurationAudit(ctx, tx, actor, "product.content_draft_updated", "content_draft", id,
			draftChangeMetadata(previous, updated)); err != nil {
			return err
		}
		if err := emitDraftChanges(ctx, tx, previous, updated); err != nil {
			return err
		}
		row = updated.Unwrap()
		return nil
	}); err != nil {
		return nil, err
	}
	if row.CollabGeneration != previous.CollabGeneration {
		// The body was replaced: the live room of the old generation closes.
		c.collabAccessChanged(ctx, actor.OrganizationID)
	}
	result := contentDraftRecord(row)
	return &result, nil
}

// draftChangeMetadata names what an update changed, for the activity
// timeline: never the text itself.
func draftChangeMetadata(before, after *ent.ContentDraft) map[string]any {
	changed := []string{}
	if before.Title != after.Title {
		changed = append(changed, "title")
	}
	if before.PlainText != after.PlainText || !sameJSON(before.Body, after.Body) || !sameJSON(before.ChannelText, after.ChannelText) {
		changed = append(changed, "content")
	}
	if !slices.Equal(before.AssetIds, after.AssetIds) {
		changed = append(changed, "media")
	}
	if before.NaturalPostingTime != after.NaturalPostingTime || !sameJSON(before.Engagement, after.Engagement) {
		changed = append(changed, "publishing_options")
	}
	if !slices.Equal(before.ChannelConnectionIds, after.ChannelConnectionIds) {
		changed = append(changed, "destinations")
	}
	if !sameJSON(before.PlatformVersions, after.PlatformVersions) || !sameString(before.PrimaryPlatform, after.PrimaryPlatform) {
		changed = append(changed, "platform_versions")
	}
	if before.Status != after.Status {
		changed = append(changed, "status:"+string(after.Status))
	}
	if !sameJSON(before.Target, after.Target) || !sameJSON(before.Article, after.Article) {
		changed = append(changed, "details")
	}
	return map[string]any{"version": after.Version, "changed": changed}
}

// sameJSON reports whether two values encode alike.
func sameJSON(a, b any) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}

// contentDraftMiss explains a guarded write that touched no row: the draft is
// not in this workspace, or it moved past the version the writer had.
func contentDraftMiss(ctx context.Context, tx *ent.Tx, actor Actor, id string) error {
	current, err := tx.ContentDraft.Query().Where(contentdraft.ID(id), contentdraft.OrganizationID(actor.OrganizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return publishing.ErrNotFound
	}
	if err != nil {
		return err
	}
	return &ContentDraftVersionConflictError{Current: current.Version}
}

func (c *Configuration) DeleteContentDraft(ctx context.Context, actor Actor, id string) error {
	ctx = ensureActorViewer(ctx, actor)
	return c.DeleteContentDraftAtVersion(ctx, actor, id, 0, 0)
}

// DeleteContentDraftAtVersion rejects stale calendar detail panels before deleting content.
func (c *Configuration) DeleteContentDraftAtVersion(ctx context.Context, actor Actor, id string, version, calendarVersion int) error {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, true); err != nil {
		return err
	}
	if _, err := c.loadDraft(ctx, actor, id); err != nil {
		return err
	}
	if err := database.WithTx(ctx, c.client, func(tx *ent.Tx) error {
		if _, err := tx.PlatformExec(ctx, `SELECT id FROM content_draft WHERE id=$1 AND "organizationId"=$2 FOR UPDATE`, id, actor.OrganizationID); err != nil {
			return err
		}
		existing, err := visibleContentDraft(ctx, tx.Client(), actor, id)
		if err != nil {
			return err
		}
		if version > 0 && (existing.Version != version || existing.CalendarVersion != calendarVersion) {
			return conflict("This draft changed. Reload before deleting.")
		}
		if err := detachDraftQuotes(ctx, tx, actor, id); err != nil {
			return err
		}
		count, err := tx.ContentDraft.Delete().Where(contentdraft.ID(id), contentdraft.OrganizationID(actor.OrganizationID)).Exec(ctx)
		if ent.IsConstraintError(err) {
			// Its scheduled posts keep the draft they came from.
			return conflict("This draft has scheduled posts. Archive it instead.")
		}
		if err != nil {
			return err
		}
		if count == 0 {
			return publishing.ErrNotFound
		}
		if err := appendConfigurationAudit(ctx, tx, actor, "product.content_draft_deleted", "content_draft", id); err != nil {
			return err
		}
		return emitDraftEvent(ctx, tx, existing, webhooks.DraftDeleted, nil)
	}); err != nil {
		return err
	}
	c.collabAccessChanged(ctx, actor.OrganizationID)
	return nil
}

// liveOrFailedStatuses are the post statuses a draft's state reads: a
// cancelled post (or one never queued) is not one of its outcomes.
var liveOrFailedStatuses = []scheduledpost.Status{scheduledpost.StatusPUBLISHED, scheduledpost.StatusSENT_TO_APP, scheduledpost.StatusSCHEDULED,
	scheduledpost.StatusPROCESSING, scheduledpost.StatusFAILED, scheduledpost.StatusUNKNOWN_DELIVERY}

// replacedFailures names the failed posts that a newer post to the same
// destination replaced: a retry or a new schedule. They are history, not
// failures that need attention. posts must include each destination's newer
// posts, in any order; the web's currentPosts reads the same rule.
func replacedFailures(posts []*ent.ScheduledPost) map[string]bool {
	newest := map[[2]string]time.Time{}
	for _, post := range posts {
		if post.ContentDraftID == nil {
			continue
		}
		key := [2]string{*post.ContentDraftID, post.ChannelConnectionID}
		if post.CreatedAt.After(newest[key]) {
			newest[key] = post.CreatedAt
		}
	}
	replaced := map[string]bool{}
	for _, post := range posts {
		if post.Status == scheduledpost.StatusFAILED && post.ContentDraftID != nil &&
			newest[[2]string{*post.ContentDraftID, post.ChannelConnectionID}].After(post.CreatedAt) {
			replaced[post.ID] = true
		}
	}
	return replaced
}
