package publishing

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/lucsky/cuid"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/crossaccountquote"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/postautomationrun"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/postdeletion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/postoptions"
)

// DeletionPart is one record to remove from the platform, in removal order:
// thread parts last first, then follow-up replies, reposts to undo, the root.
type DeletionPart struct {
	Key      string
	Kind     string // post or repost
	RemoteID string
	Status   string
}

// DeletionPlan is a published post's parts and the connection that removes them.
type DeletionPlan struct {
	OrganizationID  string
	PostID          string
	DestinationID   string
	Platform        string
	SecretReference string
	Parts           []DeletionPart
}

// PlanDeletion records a pending receipt for each part of a live post (once)
// and cancels its pending follow-ups, so none runs after the delete. A
// replayed plan keeps the receipts it finds, so the workflow plans again to
// catch a follow-up that landed during the first pass. Only a PUBLISHED post
// with a remote ID qualifies.
func (r *Repository) PlanDeletion(ctx context.Context, organizationID, postID, requestedBy string) (*DeletionPlan, error) {
	ctx = ensureTenantViewer(ctx, organizationID, nil, "")
	var plan *DeletionPlan
	err := database.WithTx(ctx, r.client, func(tx *ent.Tx) error {
		var err error
		plan, err = planDeletion(ctx, tx, organizationID, postID, requestedBy)
		return err
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

func planDeletion(ctx context.Context, tx *ent.Tx, organizationID, postID, requestedBy string) (*DeletionPlan, error) {
	post, err := tx.ScheduledPost.Query().
		Where(scheduledpost.ID(postID), scheduledpost.OrganizationID(organizationID)).
		ForUpdate().WithChannelConnection().Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	connection := post.Edges.ChannelConnection
	if post.Status != scheduledpost.StatusPUBLISHED || post.RemotePostID == nil || *post.RemotePostID == "" || connection == nil {
		return nil, ErrInvalidState
	}
	if err := cancelDependentQuotes(ctx, tx, organizationID, postID); err != nil {
		return nil, err
	}
	if _, err := tx.PostAutomationRun.Update().
		Where(postautomationrun.OrganizationID(organizationID), postautomationrun.ScheduledPostID(postID), postautomationrun.StatusEQ(postautomationrun.StatusPending)).
		SetStatus(postautomationrun.StatusCancelled).Save(ctx); err != nil {
		return nil, err
	}
	runs, err := tx.PostAutomationRun.Query().
		Where(postautomationrun.OrganizationID(organizationID), postautomationrun.ScheduledPostID(postID), postautomationrun.StatusEQ(postautomationrun.StatusDone)).
		Select(
			postautomationrun.FieldID,
			postautomationrun.FieldKind,
			postautomationrun.FieldKey,
			postautomationrun.FieldRemoteID,
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	parts := deletionParts(*post.RemotePostID, post.ThreadProgress.Receipts, runs)
	if len(parts) > 0 {
		builders := make([]*ent.PostDeletionCreate, 0, len(parts))
		for _, part := range parts {
			builders = append(builders, tx.PostDeletion.Create().
				SetID(cuid.New()).SetOrganizationID(organizationID).SetScheduledPostID(postID).
				SetKey(part.Key).SetKind(postdeletion.Kind(part.Kind)).SetRemoteID(part.RemoteID).
				SetRequestedBy(requestedBy))
		}
		if err := tx.PostDeletion.CreateBulk(builders...).
			OnConflictColumns(postdeletion.FieldScheduledPostID, postdeletion.FieldKey).
			DoNothing().
			Exec(ctx); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	rows, err := tx.PostDeletion.Query().
		Where(postdeletion.OrganizationID(organizationID), postdeletion.ScheduledPostID(postID)).
		Select(postdeletion.FieldKey, postdeletion.FieldStatus).
		All(ctx)
	if err != nil {
		return nil, err
	}
	status := make(map[string]string, len(rows))
	for _, row := range rows {
		status[row.Key] = string(row.Status)
	}
	for i := range parts {
		parts[i].Status = status[parts[i].Key]
	}
	return &DeletionPlan{
		// The social account, as the publish job names it, not the connection row.
		OrganizationID: organizationID, PostID: postID, DestinationID: connection.ExternalAccountID,
		Platform: connection.Platform, SecretReference: connection.SecretReference, Parts: parts,
	}, nil
}

// cancelDependentQuotes runs with the published source locked. Retain all
// delivery evidence and stop only jobs the worker has not yet claimed.
func cancelDependentQuotes(ctx context.Context, tx *ent.Tx, org, sourceID string) error {
	if err := cancelPendingCrossAccountQuotes(ctx, tx, org, sourceID, "Source post was removed."); err != nil {
		return err
	}
	children, err := tx.CrossAccountQuote.Query().Where(crossaccountquote.OrganizationID(org),
		crossaccountquote.RootScheduledPostID(sourceID), crossaccountquote.StatusEQ(crossaccountquote.StatusSCHEDULED),
		crossaccountquote.ChildScheduledPostIDNotNil()).Select(crossaccountquote.FieldChildScheduledPostID).Strings(ctx)
	if err != nil || len(children) == 0 {
		return err
	}
	if err := LockPostDrafts(ctx, tx, org, children); err != nil {
		return err
	}
	// A calendar move may have replaced a post while we waited for the
	// draft lock. Resolve the current links again in the conditional write.
	var cancelled, drafts []string
	err = tx.PlatformQuery(ctx, `UPDATE scheduled_post p SET status='CANCELLED', "updatedAt"=now()
		FROM cross_account_quote q WHERE q."organizationId"=$1 AND p."organizationId"=$1
		AND q."rootScheduledPostId"=$2 AND q.status='SCHEDULED' AND p.status='SCHEDULED'
		AND p.id=q."childScheduledPostId" AND p."channelConnectionId"=q."quoteChannelConnectionId"
		AND p."socialSetId"=q."quoteSocialSetId" RETURNING p.id, p."contentDraftId"`,
		[]any{org, sourceID}, func(row entsql.ColumnScanner) error {
			var id string
			var draft sql.NullString
			if err := row.Scan(&id, &draft); err != nil {
				return err
			}
			cancelled = append(cancelled, id)
			if draft.Valid {
				drafts = append(drafts, draft.String)
			}
			return nil
		})
	if err != nil {
		return err
	}
	if err := CancelQuoteLinks(ctx, tx, org, cancelled); err != nil {
		return err
	}
	return ReopenCancelledDrafts(ctx, tx, org, drafts)
}

// lockQuoteRecovery serializes a return to the queue with source deletion.
// A separate read after the source lock sees even a plan committed while we
// waited. A worker recovery can supply just the post ID, so resolve ownership
// from the child and require the source and link to belong to that tenant.
func lockQuoteRecovery(ctx context.Context, tx *ent.Tx, childID string) (bool, error) {
	var org, root string
	var removed bool
	err := tx.PlatformQuery(ctx, `SELECT source."organizationId", source.id, source."deletedAt" IS NOT NULL
        FROM scheduled_post child JOIN cross_account_quote q
          ON q."childScheduledPostId"=child.id AND q."organizationId"=child."organizationId"
          AND q."quoteSocialSetId"=child."socialSetId" AND q."quoteChannelConnectionId"=child."channelConnectionId"
        JOIN scheduled_post source ON source.id=q."rootScheduledPostId" AND source."organizationId"=q."organizationId"
        WHERE child.id=$1 FOR UPDATE OF source`, []any{childID}, func(row entsql.ColumnScanner) error {
		return row.Scan(&org, &root, &removed)
	})
	if err != nil || root == "" {
		return false, err
	}
	// Read consent after acquiring the source lock. A revocation may have
	// committed while recovery waited for that lock.
	if !removed {
		removed, err = tx.CrossAccountQuote.Query().Where(crossaccountquote.OrganizationID(org),
			crossaccountquote.RootScheduledPostID(root), crossaccountquote.ChildScheduledPostID(childID),
			crossaccountquote.StatusEQ(crossaccountquote.StatusCANCELLED)).Exist(ctx)
		if err != nil {
			return false, err
		}
	}
	if !removed {
		removed, err = tx.PostDeletion.Query().Where(postdeletion.OrganizationID(org),
			postdeletion.ScheduledPostID(root), postdeletion.Key("root")).Exist(ctx)
		if err != nil || !removed {
			return false, err
		}
	}
	return true, LockPostDrafts(ctx, tx, org, []string{childID})
}

// finishRemovedQuote runs only after a matching, unsubmitted worker claim
// was cancelled. Never discard or resubmit an attempt of unknown outcome.
func finishRemovedQuote(ctx context.Context, tx *ent.Tx, post *ent.ScheduledPost) error {
	if err := CancelQuoteLinks(ctx, tx, post.OrganizationID, []string{post.ID}); err != nil {
		return err
	}
	// The failure activity supplies only the post ID, tenant and run.
	child, err := tx.ScheduledPost.Query().Where(scheduledpost.OrganizationID(post.OrganizationID), scheduledpost.ID(post.ID)).
		Select(scheduledpost.FieldID, scheduledpost.FieldOrganizationID, scheduledpost.FieldContentDraftID).Only(ctx)
	if err != nil {
		return err
	}
	if err := reopenCancelledDraft(ctx, tx, child); err != nil {
		return err
	}
	return appendAudit(ctx, tx, auditInput{
		Action: "post.cancelled", Actor: serviceActor(post), EntityID: post.ID,
		EntityType: "scheduled_post", Organization: post.OrganizationID, Outcome: auditlog.OutcomeSUCCEEDED,
		Metadata: map[string]any{"reason": "source_removed"},
	})
}

// deletionParts orders what Shots published for a post. A repost that its
// removal already undid is skipped; the root goes last.
func deletionParts(rootID string, thread []postoptions.ThreadReceipt, runs []*ent.PostAutomationRun) []DeletionPart {
	var parts []DeletionPart
	receipts := append([]postoptions.ThreadReceipt(nil), thread...)
	sort.Slice(receipts, func(i, j int) bool { return receipts[i].Position > receipts[j].Position })
	for _, receipt := range receipts {
		if receipt.RemoteID != "" && receipt.RemoteID != rootID {
			parts = append(parts, DeletionPart{Key: "thread:" + strconv.Itoa(receipt.Position), Kind: "post", RemoteID: receipt.RemoteID})
		}
	}
	undone := map[string]bool{}
	for _, run := range runs {
		if run.Kind == postautomationrun.KindUnretweet {
			undone[strings.TrimPrefix(run.Key, "un")] = true
		}
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].Key < runs[j].Key })
	for _, run := range runs {
		switch run.Kind {
		case postautomationrun.KindFirstComment, postautomationrun.KindPlug, postautomationrun.KindQuote:
			if run.RemoteID != nil && *run.RemoteID != "" {
				parts = append(parts, DeletionPart{Key: run.Key, Kind: "post", RemoteID: *run.RemoteID})
			}
		case postautomationrun.KindRetweet, postautomationrun.KindRepostAtLikes:
			if !undone[run.Key] {
				parts = append(parts, DeletionPart{Key: "repost:" + run.Key, Kind: "repost", RemoteID: rootID})
			}
		}
	}
	return append(parts, DeletionPart{Key: "root", Kind: "post", RemoteID: rootID})
}

// RecordDeletion counts a try of a pending part and settles it with status
// unless that is pending. It changes only a pending receipt.
func (r *Repository) RecordDeletion(ctx context.Context, postID, key, status, failureCode string) error {
	ctx = ensureSystemViewer(ctx, "publishing:record-deletion")
	update := r.client.PostDeletion.Update().
		Where(postdeletion.ScheduledPostID(postID), postdeletion.Key(key), postdeletion.StatusEQ(postdeletion.StatusPending)).
		AddAttempts(1).SetStatus(postdeletion.Status(status))
	if failureCode != "" {
		update.SetFailureCode(failureCode)
	} else {
		update.ClearFailureCode()
	}
	_, err := update.Save(ctx)
	return err
}

// SettleDeletion marks the post deleted once its root part is done, and
// reports whether it is.
func (r *Repository) SettleDeletion(ctx context.Context, postID string) (bool, error) {
	ctx = ensureSystemViewer(ctx, "publishing:settle-deletion")
	root, err := r.client.PostDeletion.Query().
		Where(postdeletion.ScheduledPostID(postID), postdeletion.Key("root")).Only(ctx)
	if ent.IsNotFound(err) {
		return false, nil
	}
	if err != nil || root.Status != postdeletion.StatusDone {
		return false, err
	}
	_, err = r.client.ScheduledPost.Update().
		Where(scheduledpost.ID(postID), scheduledpost.DeletedAtIsNil()).
		SetDeletedAt(time.Now()).Save(ctx)
	return err == nil, err
}
