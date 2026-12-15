package product

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdraft"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

// PublishQueuedContentDraftPost consumes one queued commitment and starts an
// immediate commitment with its exact snapshot. The old id is a concurrency
// token; a retry returns its successor even if the response was lost.
func (c *Configuration) PublishQueuedContentDraftPost(ctx context.Context, actor Actor, id string) (*MovedDraftPost, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeScheduling(ctx, actor); err != nil {
		return nil, err
	}
	if err := c.requireWorkspaceFeature(ctx, actor.OrganizationID, contentDraftFeature); err != nil {
		return nil, err
	}
	hint, err := c.client.ScheduledPost.Query().Where(
		scheduledpost.ID(id),
		scheduledpost.OrganizationID(actor.OrganizationID),
		scheduledpost.ContentDraftIDNotNil(),
	).Select(
		scheduledpost.FieldID,
		scheduledpost.FieldContentDraftID,
		scheduledpost.FieldChannelConnectionID,
		scheduledpost.FieldAssetIds,
		scheduledpost.FieldAssetID,
	).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	hintDraft, err := visibleContentDraft(ctx, c.client, actor, *hint.ContentDraftID)
	if err != nil {
		return nil, err
	}
	hintAssets := hint.AssetIds
	if len(hintAssets) == 0 && hint.AssetID != nil {
		hintAssets = []string{*hint.AssetID}
	}
	standings := c.prefetchAccountStandings(ctx, actor, hintDraft.SocialSetID, []ContentDraftScheduleTarget{{
		ChannelConnectionID: hint.ChannelConnectionID,
		AssetIDs:            hintAssets,
	}}, nil)
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Canonical lock order: content_draft before scheduled_post, preventing AB-BA
	// deadlocks with ScheduleContentDraft / cancelLiveDraftPosts.
	if _, err := tx.PlatformExec(ctx, `SELECT id FROM content_draft WHERE id=$1 AND "organizationId"=$2 FOR UPDATE`, *hint.ContentDraftID, actor.OrganizationID); err != nil {
		return nil, err
	}
	if _, err := tx.PlatformExec(ctx, `SELECT id FROM scheduled_post WHERE id=$1 AND "organizationId"=$2 FOR UPDATE`, hint.ID, actor.OrganizationID); err != nil {
		return nil, err
	}
	bound := c.withClient(tx.Client())
	post, err := bound.draftPostForRecovery(ctx, tx, actor, id)
	if err != nil {
		return nil, err
	}
	existing, err := tx.ScheduledPost.Query().Where(
		scheduledpost.OrganizationID(actor.OrganizationID),
		scheduledpost.ChannelConnectionID(post.ChannelConnectionID),
		scheduledpost.IdempotencyKey("publish-now:"+id),
	).Only(ctx)
	if err == nil {
		return &MovedDraftPost{Cancelled: id, Post: contentDraftPost(existing, post.Edges.ChannelConnection.Platform), Scheduled: existing}, tx.Commit()
	}
	if !ent.IsNotFound(err) {
		return nil, err
	}
	if post.Status != scheduledpost.StatusSCHEDULED {
		return nil, conflict("Only a queued post can publish now. Refresh to see its current state.")
	}
	draft, err := visibleContentDraft(ctx, tx.Client(), actor, *post.ContentDraftID)
	if err != nil {
		return nil, err
	}
	if draft.Status == contentdraft.StatusArchived {
		return nil, conflict("Restore this draft before publishing it.")
	}
	// Scheduling increments the draft version without changing the content,
	// and carries an approval of that version with it. Review must still
	// approve the version in this immutable commitment's key, or a later one
	// it was carried to unchanged.
	prefix := fmt.Sprintf("content-draft:%s:%s:v", draft.ID, post.ChannelConnectionID)
	version, err := strconv.Atoi(strings.Split(strings.TrimPrefix(post.IdempotencyKey, prefix), ":")[0])
	if err != nil || !strings.HasPrefix(post.IdempotencyKey, prefix) {
		return nil, conflict("Review and reschedule this legacy post before publishing now.")
	}
	approval := *draft
	approval.Version = version
	if draft.ApprovedVersion != nil && *draft.ApprovedVersion > version {
		carried, err := scheduledThrough(ctx, tx, draft.ID, version, *draft.ApprovedVersion)
		if err != nil {
			return nil, err
		}
		if carried {
			approval.Version = *draft.ApprovedVersion
		}
	}
	if err := bound.requireDraftApproval(ctx, &approval); err != nil {
		return nil, err
	}
	target := ContentDraftScheduleTarget{Caption: post.Caption, ChannelConnectionID: post.ChannelConnectionID, AssetIDs: post.AssetIds, Replies: post.Replies, Options: &post.PublishOptions}
	if target.AssetIDs == nil {
		target.AssetIDs = []string{}
	}
	if len(target.AssetIDs) == 0 && post.AssetID != nil {
		target.AssetIDs = []string{*post.AssetID}
	}
	if post.ReplyTo != nil {
		target.ReplyTo = *post.ReplyTo
	}
	if len(post.Poll.Options) > 0 {
		target.Poll = &post.Poll
	}
	if !post.AutoActions.Empty() {
		target.AutoActions = &post.AutoActions
	}
	if _, _, err := bound.draftTargetConnections(ctx, tx, draft, []ContentDraftScheduleTarget{target}, target.AssetIDs, standings); err != nil {
		return nil, err
	}
	captions := []string{post.Caption}
	for _, reply := range post.Replies {
		captions = append(captions, reply.Caption)
	}
	// The set the post was scheduled under (a legacy draft's default set too).
	if err := requireAllowedCopy(ctx, tx.Client(), actor.OrganizationID, post.SocialSetID, captions...); err != nil {
		return nil, err
	}
	result, err := replaceQueuedDraftPostAt(ctx, tx, actor, post, time.Now().UTC(), true)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}

// scheduledThrough reports whether every version bump of a draft from
// version `from` to `to` was a scheduling, which changes no content: each
// leaves posts keyed to the version it started from. An edit in between
// means a later approval approved other content than the queued snapshot.
func scheduledThrough(ctx context.Context, tx *ent.Tx, draftID string, from, to int) (bool, error) {
	prefix := "content-draft:" + draftID + ":"
	keys, err := tx.ScheduledPost.Query().Where(scheduledpost.ContentDraftID(draftID),
		scheduledpost.IdempotencyKeyHasPrefix(prefix)).Select(scheduledpost.FieldIdempotencyKey).Strings(ctx)
	if err != nil {
		return false, err
	}
	scheduled := map[int]bool{}
	for _, key := range keys {
		// content-draft:<draft>:<connection>:v<version>
		parts := strings.Split(strings.TrimPrefix(key, prefix), ":")
		if len(parts) > 1 && strings.HasPrefix(parts[1], "v") {
			if version, err := strconv.Atoi(parts[1][1:]); err == nil {
				scheduled[version] = true
			}
		}
	}
	for version := from; version < to; version++ {
		if !scheduled[version] {
			return false, nil
		}
	}
	return true, nil
}
