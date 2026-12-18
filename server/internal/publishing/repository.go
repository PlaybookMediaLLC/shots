package publishing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/activity"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/approval"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdraft"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/creativevariant"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/crossaccountquote"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/postautomationrun"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/publicationattempt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/socialset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/socialtenantbinding"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacedeletion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/draftdoc"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/postoptions"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialidentity"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialplatform"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/telemetry"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/workspaceplan"
	"github.com/lucsky/cuid"
)

type Repository struct{ client *ent.Client }

func NewRepository(client *ent.Client) *Repository { return &Repository{client: client} }

func (r *Repository) Ping(ctx context.Context) error {
	ctx = ensureSystemViewer(ctx, "publishing:ping")
	_, err := r.client.ChannelConnection.Query().Limit(1).IDs(ctx)
	return err
}

func (r *Repository) Binding(ctx context.Context, organizationID string) (*ent.SocialTenantBinding, error) {
	ctx = ensureTenantViewer(ctx, organizationID, nil, "")
	binding, err := r.client.SocialTenantBinding.Query().Where(socialtenantbinding.ID(organizationID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrNotFound
	}
	return binding, err
}

func (r *Repository) CreateConnection(ctx context.Context, actor Actor, input CreateConnectionInput) (*ent.ChannelConnection, error) {
	ctx = ensureTenantViewer(ctx, actor.Organization, &actor, "")
	var connection *ent.ChannelConnection
	if err := database.WithTx(ctx, r.client, func(tx *ent.Tx) error {
		if found, err := workspaceplan.LockWorkspace(ctx, tx, actor.Organization); err != nil {
			return err
		} else if !found {
			return ErrNotFound
		}
		if err := workspaceplan.RequireChannel(ctx, tx.Client(), actor.Organization, input.ExternalAccountID); err != nil {
			return err
		}
		setID, err := targetSocialSet(ctx, tx, actor.Organization, input.Platform, input.SocialSetID)
		if err != nil {
			return err
		}
		connection, err = tx.ChannelConnection.Create().
			SetID(cuid.New()).
			SetOrganizationID(actor.Organization).
			SetProvider("social").
			SetExternalAccountID(input.ExternalAccountID).
			SetPlatform(input.Platform).
			SetProviderSettings(input.ProviderSettings).
			SetSecretReference(input.SecretReference).
			SetStatus(channelconnection.StatusACTIVE).
			SetNillableSocialSetID(setID).
			SetCreatedByUserID(actor.UserID).
			Save(ctx)
		if err != nil {
			if ent.IsConstraintError(err) {
				return ErrConflict
			}
			return err
		}
		if err := enableDefaultPlatform(ctx, tx, setID, input.Platform); err != nil {
			return err
		}
		if err := activity.Emit(ctx, tx, actor.Organization, "integration.connected", "channel_connection", connection.ID, actor.UserID, "connected:"+connection.ID, map[string]any{"ownerUserId": actor.UserID}); err != nil {
			return err
		}
		return appendAudit(ctx, tx, auditInput{
			Action: "post.connection_created", Actor: actor, EntityID: connection.ID,
			EntityType: "channel_connection", Organization: actor.Organization, Outcome: auditlog.OutcomeSUCCEEDED,
		})
	}); err != nil {
		return nil, err
	}
	return connection.Unwrap(), nil
}

// SetConnectionProfile records how the account shows on its platform.
func (r *Repository) SetConnectionProfile(ctx context.Context, id, name, handle, avatar string) (*ent.ChannelConnection, error) {
	ctx = ensureSystemViewer(ctx, "publishing:set-connection-profile")
	update := r.client.ChannelConnection.UpdateOneID(id)
	if name != "" {
		update.SetDisplayName(name)
	}
	if handle != "" {
		update.SetHandle(handle)
	}
	if avatar != "" {
		update.SetAvatarURL(avatar)
	}
	return update.Save(ctx)
}

func (r *Repository) ListConnections(ctx context.Context, organizationID string) ([]*ent.ChannelConnection, error) {
	ctx = ensureTenantViewer(ctx, organizationID, nil, "")
	return r.client.ChannelConnection.Query().
		Where(channelconnection.OrganizationID(organizationID)).
		Order(ent.Desc(channelconnection.FieldCreatedAt)).
		All(ctx)
}

func (r *Repository) CreateScheduledPost(ctx context.Context, actor Actor, input CreateScheduledPostInput) (CreateScheduledPostResult, error) {
	ctx = ensureTenantViewer(ctx, actor.Organization, &actor, "")
	existing, err := r.client.ScheduledPost.Query().Where(
		scheduledpost.OrganizationID(actor.Organization),
		scheduledpost.ChannelConnectionID(input.ChannelConnectionID),
		scheduledpost.IdempotencyKey(input.IdempotencyKey),
	).Only(ctx)
	if err == nil {
		return replayScheduledPost(existing, input)
	}
	if !ent.IsNotFound(err) {
		return CreateScheduledPostResult{}, err
	}

	if (input.VariantID == "") == (input.ContentDraftID == "") {
		return CreateScheduledPostResult{}, ErrNotEligible
	}

	conn, err := r.client.ChannelConnection.Query().Where(
		channelconnection.ID(input.ChannelConnectionID),
		channelconnection.OrganizationID(actor.Organization),
	).Select(channelconnection.FieldID, channelconnection.FieldProvider, channelconnection.FieldStatus).Only(ctx)
	if ent.IsNotFound(err) {
		return CreateScheduledPostResult{}, ErrNotFound
	}
	if err != nil {
		return CreateScheduledPostResult{}, err
	}
	connEligible := conn.Provider == "social" && conn.Status == channelconnection.StatusACTIVE

	if input.ContentDraftID != "" {
		sourceExists, err := r.client.ContentDraft.Query().Where(
			contentdraft.ID(input.ContentDraftID),
			contentdraft.OrganizationID(actor.Organization),
			contentdraft.StatusNEQ(contentdraft.StatusArchived),
		).Exist(ctx)
		if err != nil {
			return CreateScheduledPostResult{}, err
		}
		if !sourceExists {
			return CreateScheduledPostResult{}, ErrNotFound
		}
		if !connEligible {
			return CreateScheduledPostResult{}, ErrNotEligible
		}
	} else {
		var variantRows []struct {
			Status           string `sql:"status"`
			ApprovalApproved bool   `sql:"approval_approved"`
		}
		err := r.client.CreativeVariant.Query().Where(
			creativevariant.ID(input.VariantID),
			creativevariant.OrganizationID(actor.Organization),
		).Modify(func(s *entsql.Selector) {
			s.SelectExpr(
				entsql.Expr(s.C(creativevariant.FieldStatus)+" AS status"),
				entsql.Expr(`EXISTS (SELECT 1 FROM approval a WHERE a."variantId" = `+s.C(creativevariant.FieldID)+` AND a."organizationId" = `+s.C(creativevariant.FieldOrganizationID)+` AND a.status = 'APPROVED') AS approval_approved`),
			)
		}).Scan(ctx, &variantRows)
		if err != nil {
			return CreateScheduledPostResult{}, err
		}
		if len(variantRows) == 0 {
			return CreateScheduledPostResult{}, ErrNotFound
		}
		if !connEligible || variantRows[0].Status != string(creativevariant.StatusAPPROVED) || !variantRows[0].ApprovalApproved {
			return CreateScheduledPostResult{}, ErrNotEligible
		}
	}

	var (
		post               *ent.ScheduledPost
		errReplayScheduled = errors.New("scheduled post idempotency replay")
	)
	err = database.WithTx(ctx, r.client, func(tx *ent.Tx) error {
		var createErr error
		post, createErr = tx.ScheduledPost.Create().
			SetID(cuid.New()).
			SetOrganizationID(actor.Organization).
			SetNillableVariantID(nonEmpty(input.VariantID)).
			SetNillableContentDraftID(nonEmpty(input.ContentDraftID)).
			SetChannelConnectionID(input.ChannelConnectionID).
			SetScheduledFor(input.ScheduledFor.UTC()).
			SetStatus(scheduledpost.StatusSCHEDULED).
			SetCaption(input.Caption).
			SetIdempotencyKey(input.IdempotencyKey).
			SetNillableScheduledByUserID(input.ScheduledBy).
			Save(ctx)
		if createErr != nil {
			if ent.IsConstraintError(createErr) {
				return errReplayScheduled
			}
			return createErr
		}
		return recordPostActivity(ctx, tx, "post.scheduled", auditInput{
			Action: "post.scheduled", Actor: actor, EntityID: post.ID, EntityType: "scheduled_post",
			Organization: actor.Organization, Outcome: auditlog.OutcomeSUCCEEDED,
		})
	})
	if errors.Is(err, errReplayScheduled) {
		existing, findErr := r.client.ScheduledPost.Query().Where(
			scheduledpost.ChannelConnectionID(input.ChannelConnectionID),
			scheduledpost.IdempotencyKey(input.IdempotencyKey),
		).Only(ctx)
		if findErr == nil {
			return replayScheduledPost(existing, input)
		}
		return CreateScheduledPostResult{}, ErrConflict
	}
	if err != nil {
		return CreateScheduledPostResult{}, err
	}
	return CreateScheduledPostResult{Created: true, Post: post.Unwrap()}, nil
}

// replayScheduledPost returns the post a key first scheduled. A caller's key
// names its request, so a retry gets the first post even when it recomputed
// the time or edited the caption (it never posts twice).
func replayScheduledPost(post *ent.ScheduledPost, input CreateScheduledPostInput) (CreateScheduledPostResult, error) {
	// A content key names a request, not a post: once that post was cancelled
	// or failed, answering with it would queue nothing. The caller sends a key.
	settled := post.Status == scheduledpost.StatusCANCELLED || post.Status == scheduledpost.StatusFAILED
	if settled && strings.HasPrefix(input.IdempotencyKey, "content:") {
		return CreateScheduledPostResult{}, ErrConflict
	}
	return CreateScheduledPostResult{Created: false, Post: post}, nil
}

// platformOf is a loaded post's platform, or empty when its connection is gone.
func platformOf(post *ent.ScheduledPost) string {
	if post.Edges.ChannelConnection == nil {
		return ""
	}
	return post.Edges.ChannelConnection.Platform
}

const maxMessageLen = 500

// RedactProviderMessage keeps a provider's failure message for support while
// dropping what must not be stored (telemetry.Scrub: signed URLs, tokens,
// credentials), bounded in size. It is never shown raw to members.
func RedactProviderMessage(message string) string {
	message = strings.Join(strings.Fields(telemetry.Scrub(message)), " ")
	if runes := []rune(message); len(runes) > maxMessageLen {
		message = string(runes[:maxMessageLen]) + "…"
	}
	return message
}

// ContentIdempotencyKey names a schedule request by its content, so a retry
// sent without an Idempotency-Key replays instead of posting twice.
func ContentIdempotencyKey(input CreateScheduledPostInput) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{input.VariantID, input.ContentDraftID, input.ChannelConnectionID,
		strings.TrimSpace(input.Caption), input.ScheduledFor.UTC().Truncate(time.Millisecond).Format(time.RFC3339Nano)}, "\x00")))
	return "content:" + hex.EncodeToString(sum[:])
}

func nonEmpty(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// isEligible checks the destination is active and, for a variant post, that
// the variant is approved. A content draft's approval is the product layer's:
// where a workspace requires one, drafts schedule only through its check.
func (r *Repository) isEligible(ctx context.Context, organizationID, variantID, connectionID string) (bool, error) {
	connectionExists, err := r.client.ChannelConnection.Query().Where(
		channelconnection.ID(connectionID),
		channelconnection.OrganizationID(organizationID),
		channelconnection.Provider("social"),
		channelconnection.StatusEQ(channelconnection.StatusACTIVE),
	).Exist(ctx)
	if err != nil || !connectionExists || variantID == "" {
		return connectionExists, err
	}
	return r.client.CreativeVariant.Query().Where(
		creativevariant.ID(variantID),
		creativevariant.OrganizationID(organizationID),
		creativevariant.StatusEQ(creativevariant.StatusAPPROVED),
		creativevariant.HasApprovalWith(approval.StatusEQ(approval.StatusAPPROVED)),
	).Exist(ctx)
}

// IsEligible rechecks the approved variant and active destination before a
// product campaign atomically links its post to a canonical scheduled post.
func (r *Repository) IsEligible(ctx context.Context, organizationID, variantID, connectionID string) (bool, error) {
	ctx = ensureTenantViewer(ctx, organizationID, nil, "")
	return r.isEligible(ctx, organizationID, variantID, connectionID)
}

// ListScheduledPosts reads the schedule, newest first, as viewer may see it:
// a person sees their own private sets; an API key (viewer "") sees none.
func (r *Repository) ListScheduledPosts(ctx context.Context, organizationID, viewer string, limit int) ([]*ent.ScheduledPost, error) {
	ctx = ensureTenantViewer(ctx, organizationID, nil, "")
	query := r.client.ScheduledPost.Query().Where(scheduledpost.OrganizationID(organizationID))
	if err := keepVisiblePosts(ctx, r.client, query, organizationID, viewer); err != nil {
		return nil, err
	}
	return query.WithChannelConnection().
		Order(ent.Desc(scheduledpost.FieldScheduledFor), ent.Desc(scheduledpost.FieldID)).
		Limit(limit).
		All(ctx)
}

// keepVisiblePosts limits query to posts outside the private sets viewer does
// not own, by the post's set and by its account's, which a campaign post
// without a set still has. An API key (viewer "") sees no private set.
func keepVisiblePosts(ctx context.Context, client *ent.Client, query *ent.ScheduledPostQuery, organizationID, viewer string) error {
	sets := client.SocialSet.Query().Where(socialset.OrganizationID(organizationID), socialset.VisibilityEQ(socialset.VisibilityPRIVATE))
	if viewer != "" {
		sets.Where(socialset.Or(socialset.OwnerUserIDIsNil(), socialset.OwnerUserIDNEQ(viewer)))
	}
	private, err := sets.IDs(ctx)
	if err != nil || len(private) == 0 {
		return err
	}
	query.Where(scheduledpost.Or(scheduledpost.SocialSetIDIsNil(), scheduledpost.SocialSetIDNotIn(private...)),
		scheduledpost.HasChannelConnectionWith(channelconnection.Or(channelconnection.SocialSetIDIsNil(), channelconnection.SocialSetIDNotIn(private...))))
	return nil
}

func (r *Repository) ListRecoverablePosts(ctx context.Context, since, dueBefore time.Time, limit int) ([]RecoverablePost, error) {
	return r.ListRecoverablePostsAfter(ctx, since, dueBefore, time.Time{}, "", limit)
}

func (r *Repository) ListRecoverablePostsAfter(ctx context.Context, since, dueBefore, afterScheduled time.Time, afterID string, limit int) ([]RecoverablePost, error) {
	ctx = ensureSystemViewer(ctx, "publishing:list-recoverable-posts")
	query := r.client.ScheduledPost.Query().Where(
		scheduledpost.StatusEQ(scheduledpost.StatusSCHEDULED),
		scheduledpost.ScheduledForGTE(since),
		scheduledpost.ScheduledForLTE(dueBefore),
	)
	if afterID != "" {
		query = query.Where(scheduledpost.Or(
			scheduledpost.ScheduledForGT(afterScheduled),
			scheduledpost.And(
				scheduledpost.ScheduledForEQ(afterScheduled),
				scheduledpost.IDGT(afterID),
			),
		))
	}
	posts, err := query.
		Select(scheduledpost.FieldID, scheduledpost.FieldOrganizationID, scheduledpost.FieldScheduledFor).
		Order(ent.Asc(scheduledpost.FieldScheduledFor), ent.Asc(scheduledpost.FieldID)).Limit(limit).All(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]RecoverablePost, 0, len(posts))
	for _, post := range posts {
		result = append(result, RecoverablePost{
			ID: post.ID, OrganizationID: post.OrganizationID, ScheduledFor: post.ScheduledFor,
		})
	}
	return result, nil
}

func (r *Repository) CancelScheduledPost(ctx context.Context, actor Actor, id string) (*ent.ScheduledPost, error) {
	ctx = ensureTenantViewer(ctx, actor.Organization, &actor, "")
	var post *ent.ScheduledPost
	if err := database.WithTx(ctx, r.client, func(tx *ent.Tx) error {
		query := tx.ScheduledPost.Query().Where(scheduledpost.ID(id), scheduledpost.OrganizationID(actor.Organization))
		if actor.Type != "SUPPORT" {
			viewer := ""
			if actor.Type == "USER" {
				viewer = actor.UserID
			}
			if err := keepVisiblePosts(ctx, tx.Client(), query, actor.Organization, viewer); err != nil {
				return err
			}
		}
		var err error
		post, err = query.Only(ctx)
		if ent.IsNotFound(err) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if post.Status == scheduledpost.StatusPUBLISHED || post.Status == scheduledpost.StatusSENT_TO_APP || post.Status == scheduledpost.StatusPROCESSING {
			return ErrInvalidState
		}
		if post.Status == scheduledpost.StatusCANCELLED {
			return nil
		}
		if post.ContentDraftID != nil {
			if err := LockPostDrafts(ctx, tx, actor.Organization, []string{post.ID}); err != nil {
				return err
			}
		}
		now := time.Now().UTC()
		updated, updateErr := tx.ScheduledPost.Update().Where(
			scheduledpost.ID(post.ID),
			scheduledpost.OrganizationID(actor.Organization),
			scheduledpost.StatusIn(scheduledpost.StatusDRAFT, scheduledpost.StatusSCHEDULED, scheduledpost.StatusFAILED),
		).SetStatus(scheduledpost.StatusCANCELLED).SetUpdatedAt(now).Save(ctx)
		if updateErr != nil {
			return updateErr
		}
		if updated != 1 {
			return ErrInvalidState
		}
		post.Status = scheduledpost.StatusCANCELLED
		post.UpdatedAt = now
		if err := recordPostActivity(ctx, tx, "post.cancelled", auditInput{
			Action: "post.cancelled", Actor: actor, EntityID: post.ID, EntityType: "scheduled_post",
			Organization: actor.Organization, Outcome: auditlog.OutcomeSUCCEEDED,
		}); err != nil {
			return err
		}
		if err := reopenCancelledDraft(ctx, tx, post); err != nil {
			return err
		}
		if err := CancelQuoteLinks(ctx, tx, post.OrganizationID, []string{post.ID}); err != nil {
			return err
		}
		return emitPublishGroupSummaryForPost(ctx, tx, post)
	}); err != nil {
		return nil, err
	}
	return post.Unwrap(), nil
}

// LockPostDrafts locks owning drafts by ID before a cancellation, swap,
// or move takes post locks. Confirmations acquire locks in the same order.
func LockPostDrafts(ctx context.Context, tx *ent.Tx, org string, postIDs []string) error {
	_, err := tx.PlatformExec(ctx, `SELECT id FROM content_draft WHERE "organizationId"=$1 AND id IN (
		SELECT "contentDraftId" FROM scheduled_post WHERE "organizationId"=$1 AND id=ANY($2::text[])
	) ORDER BY id FOR UPDATE`, org, postIDs)
	return err
}

// CancelLinkedQuoteChild stops only an unclaimed quote in the authorized
// profile. The caller atomically cancels the link and records the audit.
func CancelLinkedQuoteChild(ctx context.Context, tx *ent.Tx, quote *ent.CrossAccountQuote) error {
	if quote.ChildScheduledPostID == nil || quote.Status != crossaccountquote.StatusSCHEDULED {
		return ErrInvalidState
	}
	if err := LockPostDrafts(ctx, tx, quote.OrganizationID, []string{*quote.ChildScheduledPostID}); err != nil {
		return err
	}
	child, err := tx.ScheduledPost.UpdateOneID(*quote.ChildScheduledPostID).Where(
		scheduledpost.OrganizationID(quote.OrganizationID),
		scheduledpost.ChannelConnectionID(quote.QuoteChannelConnectionID),
		scheduledpost.SocialSetID(quote.QuoteSocialSetID),
		scheduledpost.StatusEQ(scheduledpost.StatusSCHEDULED),
	).SetStatus(scheduledpost.StatusCANCELLED).Save(ctx)
	if ent.IsNotFound(err) {
		return ErrInvalidState
	}
	if err != nil {
		return err
	}
	if err := reopenCancelledDraft(ctx, tx, child); err != nil {
		return err
	}
	return cancelPendingCrossAccountQuotes(ctx, tx, child.OrganizationID, child.ID, "Source quote was cancelled.")
}

// reopenCancelledDraft puts a draft back to a draft once every post from it is
// cancelled. A failed or live post keeps it scheduled: someone must still act.
func reopenCancelledDraft(ctx context.Context, tx *ent.Tx, post *ent.ScheduledPost) error {
	if post.ContentDraftID == nil {
		return nil
	}
	return ReopenCancelledDrafts(ctx, tx, post.OrganizationID, []string{*post.ContentDraftID})
}

// ReopenCancelledDrafts returns fully cancelled drafts to the editor.
// Callers hold the draft locks until the post and link changes commit.
func ReopenCancelledDrafts(ctx context.Context, tx *ent.Tx, org string, draftIDs []string) error {
	if len(draftIDs) == 0 {
		return nil
	}
	_, err := tx.ContentDraft.Update().Where(contentdraft.IDIn(draftIDs...), contentdraft.OrganizationID(org),
		contentdraft.StatusEQ(contentdraft.StatusScheduled),
		contentdraft.Not(contentdraft.HasScheduledPostsWith(scheduledpost.OrganizationID(org), scheduledpost.StatusNEQ(scheduledpost.StatusCANCELLED))),
	).SetStatus(contentdraft.StatusDraft).AddCalendarVersion(1).Save(ctx)
	return err
}

func (r *Repository) Claim(ctx context.Context, id, runID string, now time.Time) (bool, error) {
	ctx = ensureSystemViewer(ctx, "publishing:claim-post")
	count, err := r.client.ScheduledPost.Update().Where(
		scheduledpost.ID(id),
		scheduledpost.StatusEQ(scheduledpost.StatusSCHEDULED),
		scheduledpost.ScheduledForLTE(now),
	).SetStatus(scheduledpost.StatusPROCESSING).SetTriggerRunID(runID).Save(ctx)
	if err != nil || count == 1 {
		return count == 1, err
	}
	return r.client.ScheduledPost.Query().Where(
		scheduledpost.ID(id),
		scheduledpost.StatusEQ(scheduledpost.StatusPROCESSING),
		scheduledpost.TriggerRunIDEQ(runID),
	).Exist(ctx)
}

// PostScheduledFor is when a post is due, read again just before it is sent.
func (r *Repository) PostScheduledFor(ctx context.Context, organizationID, id string) (time.Time, error) {
	ctx = ensureTenantViewer(ctx, organizationID, nil, "")
	post, err := r.client.ScheduledPost.Query().Where(
		scheduledpost.ID(id), scheduledpost.OrganizationID(organizationID),
	).Select(scheduledpost.FieldScheduledFor, scheduledpost.FieldFailureCode).ForShare().Only(ctx)
	if err != nil {
		return time.Time{}, err
	}
	// Dispatch is authorized under the same row lock used by revocation.
	// A later withdrawal cannot recall an already admitted provider call.
	if post.FailureCode != nil && *post.FailureCode == FailureAccountUnavailable {
		return time.Time{}, ErrNotEligible
	}
	return post.ScheduledFor, nil
}

func (r *Repository) LoadPublishJob(ctx context.Context, id, runID string) (PublishJob, error) {
	ctx = ensureSystemViewer(ctx, "publishing:load-publish-job")
	post, err := r.client.ScheduledPost.Query().Where(
		scheduledpost.ID(id),
		scheduledpost.StatusEQ(scheduledpost.StatusPROCESSING),
		scheduledpost.TriggerRunIDEQ(runID),
	).
		WithChannelConnection().
		WithVariant(func(q *ent.CreativeVariantQuery) {
			q.WithApproval().WithSourceAsset()
		}).
		WithContentDraft(func(q *ent.ContentDraftQuery) {
			q.Select(contentdraft.FieldID, contentdraft.FieldOrganizationID, contentdraft.FieldReviewStatus)
		}).
		Only(ctx)
	if ent.IsNotFound(err) {
		return PublishJob{}, ErrNotFound
	}
	if err != nil {
		return PublishJob{}, err
	}
	connection, err := post.Edges.ChannelConnectionOrErr()
	if err != nil {
		return PublishJob{Post: post, WorkspaceActive: false, Ineligible: FailureAccountUnavailable}, nil
	}
	if post.ContentDraftID != nil {
		return r.loadDraftPublishJob(ctx, post, connection)
	}
	if post.VariantID == nil {
		return PublishJob{Post: post, Connection: connection, WorkspaceActive: false, Ineligible: FailureWorkspaceInactive}, nil
	}
	variant := post.Edges.Variant
	if variant == nil || variant.OrganizationID != post.OrganizationID {
		return PublishJob{Post: post, Connection: connection, WorkspaceActive: false, Ineligible: FailureWorkspaceInactive}, nil
	}
	approved := variant.Status == creativevariant.StatusAPPROVED
	if approvalEntity, edgeErr := variant.Edges.ApprovalOrErr(); edgeErr != nil || approvalEntity.Status != approval.StatusAPPROVED {
		approved = false
	}
	workspaceActive, err := r.workspaceActive(ctx, post.OrganizationID)
	if err != nil {
		return PublishJob{}, err
	}
	authorized, err := r.schedulerMayPublish(ctx, post, connection)
	if err != nil {
		return PublishJob{}, err
	}
	asset, err := variant.Edges.SourceAssetOrErr()
	if err != nil {
		reason := ineligibility(workspaceActive, connection, authorized, variantApproval(approved))
		if reason == "" {
			reason = FailureMediaUnavailable
		}
		return PublishJob{Post: post, Connection: connection, WorkspaceActive: false, Ineligible: reason}, nil
	}
	approved = approved && asset.OrganizationID == post.OrganizationID
	reason := ineligibility(workspaceActive, connection, authorized, variantApproval(approved))
	return PublishJob{
		AssetObjectKey: asset.ObjectKey, AssetMediaType: asset.MediaType,
		Assets:     []MediaAsset{{MediaType: asset.MediaType, ObjectKey: asset.ObjectKey}},
		Connection: connection, Post: post, WorkspaceActive: reason == "", Ineligible: reason,
	}, nil
}

// ineligibility is the first reason a job may not publish, or "". approval
// is the review's reason, or "" when the content may publish.
func ineligibility(workspaceActive bool, connection *ent.ChannelConnection, schedulerAuthorized bool, approval string) string {
	switch {
	case !workspaceActive:
		return FailureWorkspaceInactive
	case connection.Status != channelconnection.StatusACTIVE:
		return FailureAccountUnavailable
	case !schedulerAuthorized:
		return FailureSchedulerUnauthorized
	}
	return approval
}

// schedulerMayPublish rechecks, when a post is due, whoever queued it: a
// person must still be an active member whose role publishes, and own the
// account's set when that set is private (RFC 024); an API key
// ("api-key:<id>") must still be enabled and unexpired in this workspace, and
// never reaches a private set. A post that records neither, from before
// schedulers were recorded, publishes as it did.
func (r *Repository) schedulerMayPublish(ctx context.Context, post *ent.ScheduledPost, connection *ent.ChannelConnection) (bool, error) {
	if post.ScheduledByUserID == nil {
		return true, nil
	}
	scheduler := *post.ScheduledByUserID
	var err error
	if key, ok := strings.CutPrefix(scheduler, "api-key:"); ok {
		err = r.AuthorizeAPIKey(ctx, post.OrganizationID, key)
	} else {
		err = r.AuthorizePublishing(ForStartedRun(ctx), post.OrganizationID, scheduler, "")
	}
	if errors.Is(err, ErrForbidden) || errors.Is(err, ErrUnauthorized) {
		return false, nil
	}
	// The account's set, not the post's: a campaign post records none.
	if err != nil || connection.SocialSetID == nil {
		return err == nil, err
	}
	foreign, err := r.client.SocialSet.Query().Where(socialset.ID(*connection.SocialSetID), socialset.VisibilityEQ(socialset.VisibilityPRIVATE),
		socialset.Or(socialset.OwnerUserIDIsNil(), socialset.OwnerUserIDNEQ(scheduler))).Exist(ctx)
	return !foreign, err
}

// variantApproval is a campaign variant's review reason for ineligibility.
func variantApproval(approved bool) string {
	if approved {
		return ""
	}
	return FailureApprovalRequired
}

// draftSentBack reports whether a workspace that approves drafts has a
// reviewer's request for changes on this post's draft (RFC 013): a draft sent
// back after scheduling stops its queued posts. Approving a newer version or
// asking for review does not withdraw the approval the snapshot was queued with.
func (r *Repository) draftSentBack(ctx context.Context, post *ent.ScheduledPost) (bool, error) {
	settings, err := r.client.ContentDraftSettings.Get(ctx, post.OrganizationID)
	if ent.IsNotFound(err) {
		return false, nil
	}
	if err != nil || !settings.RequireApproval {
		return false, err
	}
	if draft := post.Edges.ContentDraft; draft != nil {
		return draft.ReviewStatus == contentdraft.ReviewStatusChangesRequested, nil
	}
	return r.client.ContentDraft.Query().Where(contentdraft.ID(*post.ContentDraftID),
		contentdraft.ReviewStatusEQ(contentdraft.ReviewStatusChangesRequested)).Exist(ctx)
}

// loadDraftPublishJob publishes a content draft's post: its caption was
// snapshotted when it was scheduled, and its media is the post's own assets,
// if any. A draft post without an asset publishes as text.
func (r *Repository) loadDraftPublishJob(ctx context.Context, post *ent.ScheduledPost, connection *ent.ChannelConnection) (PublishJob, error) {
	inactive := PublishJob{Post: post, Connection: connection, WorkspaceActive: false, Ineligible: FailureMediaUnavailable}
	draft := post.Edges.ContentDraft
	if draft == nil || draft.OrganizationID != post.OrganizationID {
		return PublishJob{Post: post, Connection: connection, WorkspaceActive: false, Ineligible: FailureWorkspaceInactive}, nil
	}
	// An ineligible post is cancelled for that reason, whatever its media.
	workspaceActive, err := r.workspaceActive(ctx, post.OrganizationID)
	if err != nil {
		return PublishJob{}, err
	}
	sentBack, err := r.draftSentBack(ctx, post)
	if err != nil {
		return PublishJob{}, err
	}
	approval := ""
	if sentBack {
		approval = FailureChangesRequested
	}
	authorized, err := r.schedulerMayPublish(ctx, post, connection)
	if err != nil {
		return PublishJob{}, err
	}
	if reason := ineligibility(workspaceActive, connection, authorized, approval); reason != "" {
		return PublishJob{Post: post, Connection: connection, WorkspaceActive: false, Ineligible: reason}, nil
	}
	job := PublishJob{Connection: connection, Post: post, WorkspaceActive: true}
	ids := post.AssetIds
	if len(ids) == 0 && post.AssetID != nil {
		ids = []string{*post.AssetID}
	}
	options := post.PublishOptions
	optionAssetIDs := []string{options.DocumentAssetID, options.ArticleCoverAssetID, postoptions.CoverAssetForOptions(&options)}
	captionTracks := postoptions.CaptionTracksForOptions(&options)
	allAssetIDs := make([]string, 0, len(ids)+len(optionAssetIDs)+len(captionTracks))
	allAssetIDs = append(allAssetIDs, ids...)
	allAssetIDs = append(allAssetIDs, optionAssetIDs...)
	for _, track := range captionTracks {
		allAssetIDs = append(allAssetIDs, track.AssetID)
	}
	for _, reply := range post.Replies {
		allAssetIDs = append(allAssetIDs, reply.AssetIDs...)
	}
	mediaByID, err := r.loadDraftMediaMap(ctx, post.OrganizationID, allAssetIDs)
	if err != nil {
		return inactive, err
	}
	resolveMedia := func(wanted []string) ([]MediaAsset, bool) {
		out := make([]MediaAsset, 0, len(wanted))
		for _, id := range wanted {
			m, ok := mediaByID[id]
			if !ok {
				return nil, true
			}
			out = append(out, m)
		}
		return out, false
	}
	// A missing image cancels the post rather than publishing it without one.
	assets, missing := resolveMedia(ids)
	if missing {
		return inactive, nil
	}
	job.Assets = assets
	job.AutoActions, job.Poll, job.Options = post.AutoActions, post.Poll, post.PublishOptions
	if post.ReplyTo != nil {
		job.ReplyTo = *post.ReplyTo
	}
	// A document or cover that was deleted cancels the post too. A YouTube
	// thumbnail or caption track does not: they run as follow-ups so their
	// absence never blocks publishing the video itself.
	thumbnail := options.YouTube != nil && options.YouTube.ThumbnailAssetID != ""
	for _, id := range optionAssetIDs {
		if id == "" {
			continue
		}
		m, ok := mediaByID[id]
		if !ok {
			if thumbnail && id == options.YouTube.ThumbnailAssetID {
				continue
			}
			return inactive, nil
		}
		if id == options.DocumentAssetID {
			job.Document = &m
		} else {
			job.Cover = &m
		}
	}
	ytCaptions := options.YouTube != nil && len(options.YouTube.Captions) > 0
	for _, track := range captionTracks {
		if track.AssetID == "" {
			continue
		}
		m, ok := mediaByID[track.AssetID]
		if !ok {
			if ytCaptions {
				continue
			}
			return inactive, nil
		}
		job.Captions = append(job.Captions, CaptionAsset{
			MediaAsset: m,
			Language:   track.Language,
			Name:       track.Name,
		})
	}
	for _, reply := range post.Replies {
		media, missing := resolveMedia(reply.AssetIDs)
		if missing {
			return inactive, nil
		}
		job.Replies = append(job.Replies, PublishReply{Assets: media, Caption: reply.Caption, Options: reply.Options, Poll: reply.Poll})
	}
	if len(job.Assets) > 0 {
		job.AssetObjectKey, job.AssetMediaType = job.Assets[0].ObjectKey, job.Assets[0].MediaType
	}
	return job, nil
}

// RecordThread keeps how far a published post's thread got.
func (r *Repository) RecordThread(ctx context.Context, postID string, progress postoptions.ThreadProgress) error {
	ctx = ensureSystemViewer(ctx, "publishing:record-thread")
	return r.client.ScheduledPost.UpdateOneID(postID).SetThreadProgress(progress).Exec(ctx)
}

// loadDraftMediaMap loads all distinct uploaded assets for a draft post in one
// query so multi-image threads never trigger N+1 asset lookups.
func (r *Repository) loadDraftMediaMap(ctx context.Context, organizationID string, ids []string) (map[string]MediaAsset, error) {
	unique := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			unique = append(unique, id)
		}
	}
	result := make(map[string]MediaAsset, len(unique))
	if len(unique) == 0 {
		return result, nil
	}
	rows, err := r.client.Asset.Query().
		Where(asset.IDIn(unique...), asset.OrganizationID(organizationID), asset.StatusEQ(asset.StatusUPLOADED)).
		Select(asset.FieldID, asset.FieldAltText, asset.FieldWidth, asset.FieldHeight, asset.FieldDurationMs, asset.FieldMediaType, asset.FieldObjectKey).
		All(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		alt := ""
		if row.AltText != nil {
			alt = *row.AltText
		}
		width, height := 0, 0
		if row.Width != nil {
			width = *row.Width
		}
		if row.Height != nil {
			height = *row.Height
		}
		result[row.ID] = MediaAsset{
			DurationMs: row.DurationMs,
			Width:      width,
			Height:     height,
			AssetID:    row.ID,
			Alt:        alt,
			MediaType:  row.MediaType,
			ObjectKey:  row.ObjectKey,
		}
	}
	return result, nil
}

// workspaceActive reports whether the workspace is not being deleted.
func (r *Repository) workspaceActive(ctx context.Context, organizationID string) (bool, error) {
	deletion, err := r.client.WorkspaceDeletion.Query().Where(
		workspacedeletion.OrganizationID(organizationID),
	).Only(ctx)
	if ent.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return deletion.Status == workspacedeletion.StatusCANCELLED, nil
}

func (r *Repository) StartAttempt(ctx context.Context, post *ent.ScheduledPost, runID string, attemptNumber int) (Attempt, error) {
	ctx = ensureSystemViewer(ctx, "publishing:start-attempt")
	var result Attempt
	if err := database.WithTx(ctx, r.client, func(tx *ent.Tx) error {
		owned, err := tx.ScheduledPost.Update().Where(
			scheduledpost.Or(scheduledpost.FailureCodeIsNil(), scheduledpost.FailureCodeNEQ(FailureAccountUnavailable)),
			scheduledpost.ID(post.ID),
			scheduledpost.StatusEQ(scheduledpost.StatusPROCESSING),
			scheduledpost.TriggerRunIDEQ(runID),
		).SetUpdatedAt(time.Now().UTC()).Save(ctx)
		if err != nil {
			return err
		}
		if owned != 1 {
			return ErrInvalidState
		}
		// A retried start finds this run's open attempt. A run that took over a
		// post an earlier run attempted numbers after those attempts, so their
		// outcomes are never reused or overwritten.
		attempts, err := tx.PublicationAttempt.Query().
			Where(publicationattempt.ScheduledPostID(post.ID)).
			Select(
				publicationattempt.FieldID,
				publicationattempt.FieldAttemptNumber,
				publicationattempt.FieldCompletedAt,
			).
			All(ctx)
		if err != nil {
			return err
		}
		number := attemptNumber
		for _, existing := range attempts {
			if existing.CompletedAt == nil {
				result = Attempt{ID: existing.ID, Number: existing.AttemptNumber}
				return nil
			}
			number = max(number, existing.AttemptNumber+1)
		}
		attempt, err := tx.PublicationAttempt.Create().
			SetID(cuid.New()).
			SetOrganizationID(post.OrganizationID).
			SetScheduledPostID(post.ID).
			SetAttemptNumber(number).
			Save(ctx)
		if err != nil {
			return err
		}
		result = Attempt{ID: attempt.ID, Number: attempt.AttemptNumber}
		return nil
	}); err != nil {
		return Attempt{}, err
	}
	return result, nil
}

// FailUnknown records that the provider may have published the post. It
// closes the post's open attempt, whose number may follow an earlier run's.
func (r *Repository) FailUnknown(ctx context.Context, postID, runID string, _ int, providerMessage string) error {
	ctx = ensureSystemViewer(ctx, "publishing:fail-unknown")
	return database.WithTx(ctx, r.client, func(tx *ent.Tx) error {
		post, err := tx.ScheduledPost.Query().Where(scheduledpost.ID(postID)).Only(ctx)
		if ent.IsNotFound(err) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if post.Status == scheduledpost.StatusPUBLISHED || post.Status == scheduledpost.StatusSENT_TO_APP || post.Status == scheduledpost.StatusFAILED || post.Status == scheduledpost.StatusCANCELLED || post.Status == scheduledpost.StatusUNKNOWN_DELIVERY {
			return nil
		}
		updated, err := tx.ScheduledPost.Update().Where(
			scheduledpost.ID(postID),
			scheduledpost.StatusEQ(scheduledpost.StatusPROCESSING),
			scheduledpost.TriggerRunIDEQ(runID),
		).SetStatus(scheduledpost.StatusUNKNOWN_DELIVERY).SetFailureCode(FailureUnknownDelivery).Save(ctx)
		if err != nil || updated != 1 {
			if err == nil {
				err = ErrInvalidState
			}
			return err
		}
		updatedAttempts, err := tx.PublicationAttempt.Update().Where(
			publicationattempt.ScheduledPostID(postID),
			publicationattempt.CompletedAtIsNil(),
		).SetCompletedAt(time.Now().UTC()).SetOutcome(publicationattempt.OutcomeFAILED).SetFailureCode("UNKNOWN_DELIVERY").
			SetNillableProviderMessage(nonEmpty(RedactProviderMessage(providerMessage))).Save(ctx)
		if err != nil || updatedAttempts != 1 {
			if err == nil {
				err = ErrInvalidState
			}
			return err
		}
		if err := recordPostActivity(ctx, tx, "post.publish_recovery_required", auditInput{
			Action: "post.publish_recovery_required", Actor: serviceActor(post), EntityID: post.ID,
			EntityType: "scheduled_post", Organization: post.OrganizationID, Outcome: auditlog.OutcomeFAILED,
			Metadata: map[string]any{"failureCode": "UNKNOWN_DELIVERY"},
		}); err != nil {
			return err
		}
		if err := EmitPostCompleted(ctx, tx, post.OrganizationID, post.ID, "unknown_delivery", "", FailureUnknownDelivery); err != nil {
			return err
		}
		// Pending quotes cannot dispatch without a confirmed receipt. Leave them
		// attached for the user's explicit reconciliation of an uncertain result.
		if err := syncChildCrossAccountQuoteStatus(ctx, tx, post.OrganizationID, post.ID, crossaccountquote.StatusFAILED, FailureUnknownDelivery); err != nil {
			return err
		}
		return emitPublishGroupSummaryForPost(ctx, tx, post)
	})
}

func (r *Repository) Complete(ctx context.Context, post *ent.ScheduledPost, attempt Attempt, providerPostID, runID string) error {
	ctx = ensureSystemViewer(ctx, "publishing:complete-post")
	return database.WithTx(ctx, r.client, func(tx *ent.Tx) error {
		// Load every column needed for completion, summary, webhooks, and quotes once.
		live, err := tx.ScheduledPost.Query().Where(scheduledpost.ID(post.ID)).
			Select(
				scheduledpost.FieldID,
				scheduledpost.FieldOrganizationID,
				scheduledpost.FieldContentDraftID,
				scheduledpost.FieldVariantID,
				scheduledpost.FieldSocialSetID,
				scheduledpost.FieldPublishGroupID,
				scheduledpost.FieldChannelConnectionID,
				scheduledpost.FieldScheduledByUserID,
				scheduledpost.FieldPublishOptions,
				scheduledpost.FieldThreadProgress,
			).
			WithChannelConnection(func(q *ent.ChannelConnectionQuery) {
				q.Select(
					channelconnection.FieldID,
					channelconnection.FieldPlatform,
					channelconnection.FieldDisplayName,
					channelconnection.FieldHandle,
					channelconnection.FieldSocialSetID,
				)
			}).Only(ctx)
		if err != nil {
			return err
		}
		// A TikTok app draft reached the person's TikTok app, where they finish
		// and post it: delivered, never published from here.
		inApp := live.PublishOptions.TikTok != nil && live.PublishOptions.TikTok.SendToApp
		// Match the profile-before-post order of account removal. Pending
		// links are fixed while the source is processing. A concurrent removal
		// must settle before we read consent and active accounts below.
		if _, err := tx.PlatformExec(ctx, `SELECT s.id FROM social_set s
			WHERE s."organizationId"=$1 AND EXISTS (
				SELECT 1 FROM cross_account_quote q
				WHERE q."organizationId"=$1 AND q."rootScheduledPostId"=$2
				  AND q.status=$3 AND q."confirmedByUserId" IS NOT NULL
				  AND (s.id=q."quoteSocialSetId" OR s.id=$4)
			) ORDER BY s.id FOR SHARE`, live.OrganizationID, live.ID, crossaccountquote.StatusWAITING, live.SocialSetID); err != nil {
			return err
		}
		status, event := scheduledpost.StatusPUBLISHED, "post.published"
		update := tx.ScheduledPost.Update().Where(
			scheduledpost.ID(post.ID),
			scheduledpost.StatusEQ(scheduledpost.StatusPROCESSING),
			scheduledpost.TriggerRunIDEQ(runID),
		).ClearFailureCode().SetRemotePostID(providerPostID)
		if inApp {
			status, event = scheduledpost.StatusSENT_TO_APP, "post.sent_to_app"
		} else {
			// Keep the exact receipt time for linked quotes without a second read.
			publishedAt := time.Now().UTC().Truncate(time.Microsecond)
			live.PublishedAt = &publishedAt
			update.SetPublishedAt(publishedAt)
		}
		updated, err := update.SetStatus(status).Save(ctx)
		if err != nil || updated != 1 {
			if err != nil {
				return err
			}
			published, queryErr := tx.ScheduledPost.Query().Where(
				scheduledpost.ID(post.ID), scheduledpost.StatusEQ(status),
			).Exist(ctx)
			if queryErr != nil {
				return queryErr
			}
			completed, queryErr := tx.PublicationAttempt.Query().Where(
				publicationattempt.ID(attempt.ID),
				publicationattempt.OutcomeEQ(publicationattempt.OutcomeSUCCEEDED),
				publicationattempt.ProviderPostID(providerPostID),
				publicationattempt.CompletedAtNotNil(),
			).Exist(ctx)
			if queryErr != nil {
				return queryErr
			}
			if published && completed {
				return nil
			}
			return ErrInvalidState
		}
		if _, err = tx.PublicationAttempt.UpdateOneID(attempt.ID).
			SetCompletedAt(time.Now()).SetOutcome(publicationattempt.OutcomeSUCCEEDED).SetProviderPostID(providerPostID).
			SetNillableRemoteURL(postoptions.PostURL(platformOf(live), &providerPostID, live.ThreadProgress)).Save(ctx); err != nil {
			return err
		}
		if err := recordPostActivity(ctx, tx, event, auditInput{
			Action: event, Actor: serviceActor(post), EntityID: post.ID,
			EntityType: "scheduled_post", Organization: post.OrganizationID, Outcome: auditlog.OutcomeSUCCEEDED,
			Metadata: map[string]any{"providerPostId": providerPostID},
		}); err != nil {
			return err
		}
		if err := emitPublishGroupSummaryForPost(ctx, tx, live); err != nil {
			return err
		}
		subscribed, err := hasEnabledWebhookSubscription(ctx, tx, live.OrganizationID)
		if err != nil {
			return err
		}
		if inApp {
			if !subscribed {
				return nil
			}
			return emitPostCompletedLoaded(ctx, tx, live, nil, false, "sent_to_app", providerPostID, "")
		}
		if subscribed {
			var draftSocialSetID *string
			draftLoaded := false
			if live.ContentDraftID != nil {
				draft, err := emitDraftPublishedLoaded(ctx, tx, live, providerPostID)
				if err != nil {
					return err
				}
				if draft != nil {
					draftSocialSetID = draft.SocialSetID
					draftLoaded = true
				}
			}
			if err := emitPostCompletedLoaded(ctx, tx, live, draftSocialSetID, draftLoaded, "published", providerPostID, ""); err != nil {
				return err
			}
		}
		if err := syncChildCrossAccountQuoteStatus(ctx, tx, live.OrganizationID, live.ID, crossaccountquote.StatusPUBLISHED, ""); err != nil {
			return err
		}
		return schedulePendingCrossAccountQuotes(ctx, tx, live, providerPostID, "")
	})
}

// CancelQuoteLinks retires the incoming links and pending follow-ups of
// posts cancelled in this transaction. Claimed and live children are retained.
func CancelQuoteLinks(ctx context.Context, tx *ent.Tx, org string, postIDs []string) error {
	if len(postIDs) == 0 {
		return nil
	}
	_, err := tx.CrossAccountQuote.Update().Where(crossaccountquote.OrganizationID(org),
		crossaccountquote.Or(
			crossaccountquote.And(crossaccountquote.RootScheduledPostIDIn(postIDs...), crossaccountquote.StatusEQ(crossaccountquote.StatusWAITING)),
			crossaccountquote.And(crossaccountquote.ChildScheduledPostIDIn(postIDs...), crossaccountquote.StatusIn(crossaccountquote.StatusSCHEDULED, crossaccountquote.StatusFAILED)),
		)).SetStatus(crossaccountquote.StatusCANCELLED).SetFailureMessage("Post was cancelled.").Save(ctx)
	return err
}

func cancelPendingCrossAccountQuotes(ctx context.Context, tx *ent.Tx, organizationID, rootPostID, reason string) error {
	update := tx.CrossAccountQuote.Update().Where(
		crossaccountquote.OrganizationID(organizationID),
		crossaccountquote.RootScheduledPostID(rootPostID),
		crossaccountquote.StatusEQ(crossaccountquote.StatusWAITING),
	).SetStatus(crossaccountquote.StatusCANCELLED)
	if strings.TrimSpace(reason) != "" {
		update = update.SetFailureMessage(reason)
	}
	_, err := update.Save(ctx)
	return err
}

func syncChildCrossAccountQuoteStatus(ctx context.Context, tx *ent.Tx, organizationID, childPostID string, status crossaccountquote.Status, failureMessage string) error {
	update := tx.CrossAccountQuote.Update().Where(
		crossaccountquote.OrganizationID(organizationID),
		crossaccountquote.ChildScheduledPostID(childPostID),
		crossaccountquote.StatusIn(crossaccountquote.StatusSCHEDULED, crossaccountquote.StatusFAILED),
	).SetStatus(status)
	if strings.TrimSpace(failureMessage) != "" {
		update = update.SetFailureMessage(failureMessage)
	} else {
		update = update.ClearFailureMessage()
	}
	_, err := update.Save(ctx)
	return err
}

// ReconcileLinkedQuotes keeps the incoming link accurate. A human's report
// about the source cannot authorize a follow-up from a different account.
func ReconcileLinkedQuotes(ctx context.Context, tx *ent.Tx, post *ent.ScheduledPost) error {
	if post.Status == scheduledpost.StatusFAILED {
		return syncChildCrossAccountQuoteStatus(ctx, tx, post.OrganizationID, post.ID, crossaccountquote.StatusFAILED, FailureNotLive)
	}
	if post.Status != scheduledpost.StatusPUBLISHED {
		return ErrInvalidState
	}
	if err := syncChildCrossAccountQuoteStatus(ctx, tx, post.OrganizationID, post.ID, crossaccountquote.StatusPUBLISHED, ""); err != nil {
		return err
	}
	_, err := tx.CrossAccountQuote.Update().Where(crossaccountquote.OrganizationID(post.OrganizationID),
		crossaccountquote.RootScheduledPostID(post.ID), crossaccountquote.StatusEQ(crossaccountquote.StatusWAITING)).
		ClearConfirmedByUserID().SetFailureMessage("The source was marked live manually. Check the post and confirm the follow-up again.").Save(ctx)
	return err
}

// permittedQuoteAuthors rechecks the original scheduler at the receipt boundary.
// Read the current profiles together. A person can confirm several quotes from
// different profiles, but needs only one membership lookup for the whole batch.
func permittedQuoteAuthors(ctx context.Context, tx *ent.Tx, live *ent.ScheduledPost, source *ent.ChannelConnection, quotes []*ent.CrossAccountQuote) (map[string]bool, error) {
	if source == nil || source.SocialSetID == nil || live.SocialSetID != nil && *live.SocialSetID != *source.SocialSetID {
		return nil, nil
	}
	ids := []string{*source.SocialSetID}
	for _, q := range quotes {
		ids = append(ids, q.QuoteSocialSetID)
	}
	sets, err := tx.SocialSet.Query().Where(socialset.OrganizationID(live.OrganizationID),
		socialset.IDIn(ids...), socialset.DeletedAtIsNil()).
		Select(socialset.FieldID, socialset.FieldVisibility, socialset.FieldOwnerUserID).All(ctx)
	if err != nil {
		return nil, err
	}
	profiles := make(map[string]*ent.SocialSet, len(sets))
	for _, set := range sets {
		profiles[set.ID] = set
	}
	visible := func(id, user string) bool {
		set := profiles[id]
		return set != nil && (set.Visibility == socialset.VisibilityWORKSPACE || set.OwnerUserID != nil && *set.OwnerUserID == user)
	}
	auth := NewRepository(tx.Client())
	publishers := make(map[string]bool)
	permitted := make(map[string]bool, len(quotes))
	for _, q := range quotes {
		if q.ConfirmedByUserID == nil || *q.ConfirmedByUserID == "" {
			continue
		}
		user := *q.ConfirmedByUserID
		if !visible(*source.SocialSetID, user) || !visible(q.QuoteSocialSetID, user) {
			continue
		}
		if _, known := publishers[user]; !known {
			err := auth.AuthorizePublishing(ForStartedRun(ctx), live.OrganizationID, user, "")
			if err != nil && !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrUnauthorized) {
				return nil, err
			}
			publishers[user] = err == nil
		}
		permitted[q.ID] = publishers[user]
	}
	return permitted, nil
}

// QuoteSource returns the native quote identifier and the public reference
// shown to the publisher. Mastodon resolves a URL on the sender's instance.
func QuoteSource(platform, remote string, progress postoptions.ThreadProgress) (string, string) {
	target, publicURL := strings.TrimSpace(remote), ""
	if url := postoptions.PostURL(socialplatform.Canonical(platform), &remote, progress); url != nil && strings.HasPrefix(*url, "https://") {
		publicURL = *url
		if socialplatform.Canonical(platform) == "mastodon" {
			target = publicURL
		}
	}
	return target, publicURL
}

// ScheduleConfirmedQuote releases just the reviewed link on a recovered source.
func ScheduleConfirmedQuote(ctx context.Context, tx *ent.Tx, live *ent.ScheduledPost, quoteID string) error {
	if quoteID == "" || live.Status != scheduledpost.StatusPUBLISHED || live.RemotePostID == nil || live.DeletedAt != nil {
		return ErrInvalidState
	}
	return schedulePendingCrossAccountQuotes(ctx, tx, live, *live.RemotePostID, quoteID)
}

// RecoveryActivities.DispatchDue picks up each confirmed child at
// publishedAt + delayMinutes, independent of workflow replay.
func schedulePendingCrossAccountQuotes(ctx context.Context, tx *ent.Tx, live *ent.ScheduledPost, providerPostID, onlyID string) error {
	query := tx.CrossAccountQuote.Query().Where(crossaccountquote.OrganizationID(live.OrganizationID),
		crossaccountquote.RootScheduledPostID(live.ID), crossaccountquote.ConfirmedByUserIDNotNil())
	// Leave these links waiting for explicit receipt review across a rollout.
	if !socialidentity.ThreadsQuotesEnabled() {
		query.Where(crossaccountquote.PlatformNEQ("threads"))
	}
	if onlyID != "" {
		query.Where(crossaccountquote.ID(onlyID))
	}
	return ForEachPendingQuoteBatch(ctx, query, func(quotes []*ent.CrossAccountQuote) error {
		return scheduleQuoteBatch(ctx, tx, live, providerPostID, quotes, onlyID != "")
	})
}

// ForEachPendingQuoteBatch locks an organization's scoped links in ID order.
// Callers hold the source lock. A cursor works both when the callback changes
// the pending status and when it leaves the links for a cascading delete.
func ForEachPendingQuoteBatch(ctx context.Context, query *ent.CrossAccountQuoteQuery, visit func([]*ent.CrossAccountQuote) error) error {
	query.Where(crossaccountquote.StatusEQ(crossaccountquote.StatusWAITING)).ForUpdate()
	return ForEachQuoteBatch(ctx, query, visit)
}

// ForEachQuoteBatch visits every matching link by ID. Callers scope the
// query to the authorized sources and choose whether the rows need locks.
func ForEachQuoteBatch(ctx context.Context, query *ent.CrossAccountQuoteQuery, visit func([]*ent.CrossAccountQuote) error) error {
	// Leave room for the source in profile lookups and keep both bulk inserts
	// well below PostgreSQL's parameter limit.
	const size = 400
	query.Order(ent.Asc(crossaccountquote.FieldID)).Limit(size)
	var after string
	for {
		page := query.Clone()
		if after != "" {
			page.Where(crossaccountquote.IDGT(after))
		}
		quotes, err := page.All(ctx)
		if err != nil || len(quotes) == 0 {
			return err
		}
		if err := visit(quotes); err != nil {
			return err
		}
		if len(quotes) < size {
			return nil
		}
		after = quotes[len(quotes)-1].ID
	}
}

func scheduleQuoteBatch(ctx context.Context, tx *ent.Tx, live *ent.ScheduledPost, providerPostID string, quotes []*ent.CrossAccountQuote, reconfirmed bool) error {
	settings, err := tx.ContentDraftSettings.Get(ctx, live.OrganizationID)
	if err != nil && !ent.IsNotFound(err) {
		return err
	}
	ids := make([]string, 1, len(quotes)+1)
	ids[0] = live.ChannelConnectionID
	for _, quote := range quotes {
		ids = append(ids, quote.QuoteChannelConnectionID)
	}
	connections, err := tx.ChannelConnection.Query().Where(channelconnection.IDIn(ids...),
		channelconnection.OrganizationID(live.OrganizationID), channelconnection.StatusEQ(channelconnection.StatusACTIVE)).
		Select(channelconnection.FieldID, channelconnection.FieldSocialSetID, channelconnection.FieldPlatform).All(ctx)
	if err != nil {
		return err
	}
	active := make(map[string]*ent.ChannelConnection, len(connections))
	for _, conn := range connections {
		active[conn.ID] = conn
	}
	permitted, err := permittedQuoteAuthors(ctx, tx, live, active[live.ChannelConnectionID], quotes)
	if err != nil {
		return err
	}
	target, publicURL := QuoteSource(platformOf(live), providerPostID, live.ThreadProgress)
	publishedAt := live.PublishedAt
	now := time.Now().UTC()

	failures := make(map[string][]string)
	draftBuilders := make([]*ent.ContentDraftCreate, 0, len(quotes))
	postBuilders := make([]*ent.ScheduledPostCreate, 0, len(quotes))
	quoteIDs := make([]string, 0, len(quotes))
	childPostIDs := make([]string, 0, len(quotes))
	for _, q := range quotes {
		author := q.ConfirmedByUserID

		reason := ""
		switch {
		case settings != nil && settings.RequireApproval:
			reason = "This quote requires separate approval."
		case publishedAt == nil || !socialidentity.ValidQuoteTarget(q.Platform, target) || !socialidentity.ValidQuoteTarget(platformOf(live), target):
			reason = "The source post has no confirmed publication receipt."
		case (q.Platform == "x" || q.Platform == "twitter") && !socialidentity.XEnterpriseQuotesEnabled():
			reason = "X quote access is no longer available."
		case author == nil || *author == "":
			reason = "Confirm this quote again to identify its scheduler."
		case !permitted[q.ID]:
			reason = "The person who confirmed this quote no longer has access to both profiles."
		case q.RootChannelConnectionID != nil && *q.RootChannelConnectionID != live.ChannelConnectionID:
			reason = "The source account changed."
		case q.Platform == "threads" && (live.SocialSetID == nil || *live.SocialSetID != q.QuoteSocialSetID):
			reason = "A Threads quote must stay in its original profile."
		default:
			conn := active[q.QuoteChannelConnectionID]
			if conn == nil || conn.SocialSetID == nil || *conn.SocialSetID != q.QuoteSocialSetID || conn.Platform != q.Platform {
				reason = "The quote destination changed or disconnected."
			}
		}
		if reason != "" {
			failures[reason] = append(failures[reason], q.ID)
			continue
		}
		caption := strings.TrimSpace(q.Caption)
		dueAt := publishedAt.Add(time.Duration(q.DelayMinutes) * time.Minute)
		// The review explicitly allows immediate publication after the delay.
		// Automatic receipts and worker replays never reset a missed window.
		if reconfirmed && dueAt.Before(now) {
			dueAt = now
		}
		primary := socialplatform.Canonical(q.Platform)
		draftID, childPostID := cuid.New(), cuid.New()
		draftBuilders = append(draftBuilders, tx.ContentDraft.Create().
			SetID(draftID).
			SetOrganizationID(live.OrganizationID).
			SetSocialSetID(q.QuoteSocialSetID).
			SetTitle("Scheduled quote").SetKind(contentdraft.KindQuote).SetPrimaryPlatform(primary).
			SetTarget(&draftdoc.Target{Kind: "quote", Platform: primary, RemoteID: target, URL: publicURL}).
			SetBody([]any{map[string]any{"type": "p", "children": []any{map[string]any{"text": caption}}}}).
			SetPlainText(caption).
			SetAssetIds([]string{}).
			SetChannelConnectionIds([]string{q.QuoteChannelConnectionID}).
			SetStatus(contentdraft.StatusScheduled).
			SetNillableCreatedByUserID(author).SetNillableUpdatedByUserID(author))
		postBuilders = append(postBuilders, tx.ScheduledPost.Create().
			SetID(childPostID).
			SetOrganizationID(live.OrganizationID).
			SetContentDraftID(draftID).
			SetSocialSetID(q.QuoteSocialSetID).
			SetChannelConnectionID(q.QuoteChannelConnectionID).
			SetNillableScheduledByUserID(author).SetPublishOptions(postoptions.PublishOptions{QuoteRemoteID: target}).
			SetCaption(caption).
			SetScheduledFor(dueAt).
			SetStatus(scheduledpost.StatusSCHEDULED).
			SetIdempotencyKey("cross_quote_"+q.ID).
			SetXLinksStrippedCount(0).
			SetCreatedAt(now).
			SetUpdatedAt(now))
		quoteIDs = append(quoteIDs, q.ID)
		childPostIDs = append(childPostIDs, childPostID)
	}
	// Batch rejected links by reason, independent of the number of destinations.
	for message, rejected := range failures {
		if _, err := tx.CrossAccountQuote.Update().Where(
			crossaccountquote.OrganizationID(live.OrganizationID),
			crossaccountquote.RootScheduledPostID(live.ID),
			crossaccountquote.IDIn(rejected...),
			crossaccountquote.StatusEQ(crossaccountquote.StatusWAITING),
		).SetStatus(crossaccountquote.StatusFAILED).SetFailureMessage(message).Save(ctx); err != nil {
			return err
		}
	}
	if len(quoteIDs) == 0 {
		return nil
	}
	if err := tx.ContentDraft.CreateBulk(draftBuilders...).Exec(ctx); err != nil {
		return err
	}
	if err := tx.ScheduledPost.CreateBulk(postBuilders...).Exec(ctx); err != nil {
		return err
	}
	result, err := tx.PlatformExec(ctx, `UPDATE cross_account_quote q
		SET status = 'SCHEDULED', "childScheduledPostId" = v.child_post_id, "updatedAt" = $1
		FROM unnest($2::text[], $3::text[]) AS v(quote_id, child_post_id)
		WHERE q.id = v.quote_id AND q."organizationId" = $4 AND q."rootScheduledPostId" = $5
		  AND q.status = 'WAITING' AND q."confirmedByUserId" IS NOT NULL AND q."childScheduledPostId" IS NULL`,
		now, quoteIDs, childPostIDs, live.OrganizationID, live.ID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != int64(len(quoteIDs)) {
		return ErrConflict
	}
	return nil
}

func (r *Repository) Fail(ctx context.Context, post *ent.ScheduledPost, attempt Attempt, failureCode string, retryAt *time.Time, runID string) error {
	ctx = ensureSystemViewer(ctx, "publishing:fail-post")
	return database.WithTx(ctx, r.client, func(tx *ent.Tx) error {
		postUpdate := tx.ScheduledPost.Update().Where(
			scheduledpost.ID(post.ID),
			scheduledpost.StatusEQ(scheduledpost.StatusPROCESSING),
			scheduledpost.TriggerRunIDEQ(runID),
		)
		status := scheduledpost.StatusFAILED
		if retryAt != nil {
			removed, err := lockQuoteRecovery(ctx, tx, post.ID)
			if err != nil {
				return err
			}
			postUpdate.ClearTriggerRunID()
			if removed {
				status = scheduledpost.StatusCANCELLED
			} else {
				status = scheduledpost.StatusSCHEDULED
				postUpdate.SetScheduledFor(retryAt.UTC())
			}
		} else {
			postUpdate.SetFailureCode(failureCode)
		}
		updated, err := postUpdate.SetStatus(status).Save(ctx)
		if err != nil || updated != 1 {
			if err != nil {
				return err
			}
			postMatches, queryErr := tx.ScheduledPost.Query().Where(
				scheduledpost.ID(post.ID), scheduledpost.StatusEQ(status),
			).Exist(ctx)
			if queryErr != nil {
				return queryErr
			}
			attemptMatches, queryErr := tx.PublicationAttempt.Query().Where(
				publicationattempt.ID(attempt.ID),
				publicationattempt.OutcomeEQ(publicationattempt.OutcomeFAILED),
				publicationattempt.FailureCode(failureCode),
				publicationattempt.CompletedAtNotNil(),
			).Exist(ctx)
			if queryErr != nil {
				return queryErr
			}
			if postMatches && attemptMatches {
				return nil
			}
			return ErrInvalidState
		}
		if _, err = tx.PublicationAttempt.UpdateOneID(attempt.ID).
			SetCompletedAt(time.Now()).SetOutcome(publicationattempt.OutcomeFAILED).SetFailureCode(failureCode).
			SetNillableProviderMessage(nonEmpty(RedactProviderMessage(attempt.ProviderMessage))).Save(ctx); err != nil {
			return err
		}
		if status == scheduledpost.StatusCANCELLED {
			return finishRemovedQuote(ctx, tx, post)
		}
		retry := status == scheduledpost.StatusSCHEDULED
		failed := auditInput{
			Action: "post.publish_failed", Actor: serviceActor(post), EntityID: post.ID,
			EntityType: "scheduled_post", Organization: post.OrganizationID, Outcome: auditlog.OutcomeFAILED,
			Metadata: map[string]any{"failureCode": failureCode, "retry": retry},
		}
		// An automatic retry needs no one yet: only the attempt that gives up alerts.
		if retry {
			err = appendAudit(ctx, tx, failed)
		} else {
			err = recordPostActivity(ctx, tx, "post.publish_failed", failed)
		}
		if err != nil {
			return err
		}
		if !retry {
			if err := EmitPostCompleted(ctx, tx, post.OrganizationID, post.ID, "failed", "", failureCode); err != nil {
				return err
			}
			if err := cancelPendingCrossAccountQuotes(ctx, tx, post.OrganizationID, post.ID, "Root post failed to publish."); err != nil {
				return err
			}
			if err := syncChildCrossAccountQuoteStatus(ctx, tx, post.OrganizationID, post.ID, crossaccountquote.StatusFAILED, failureCode); err != nil {
				return err
			}
			if err := emitPublishGroupSummary(ctx, tx, post.OrganizationID, post.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// CancelIneligible cancels a claimed post that may no longer publish; reason
// is one of the Failure codes, kept on the post for the person to act on.
func (r *Repository) CancelIneligible(ctx context.Context, post *ent.ScheduledPost, reason, runID string) error {
	ctx = ensureSystemViewer(ctx, "publishing:cancel-ineligible")
	return database.WithTx(ctx, r.client, func(tx *ent.Tx) error {
		updated, err := tx.ScheduledPost.Update().Where(
			scheduledpost.ID(post.ID),
			scheduledpost.StatusEQ(scheduledpost.StatusPROCESSING),
			scheduledpost.TriggerRunIDEQ(runID),
		).SetStatus(scheduledpost.StatusCANCELLED).SetFailureCode(reason).Save(ctx)
		if err != nil || updated == 0 {
			if err == nil {
				err = ErrInvalidState
			}
			return err
		}
		if err := recordPostActivity(ctx, tx, "post.cancelled", auditInput{
			Action: "post.cancelled", Actor: serviceActor(post), EntityID: post.ID,
			EntityType: "scheduled_post", Organization: post.OrganizationID, Outcome: auditlog.OutcomeSUCCEEDED,
			Metadata: map[string]any{"reason": reason},
		}); err != nil {
			return err
		}
		if err := cancelPendingCrossAccountQuotes(ctx, tx, post.OrganizationID, post.ID, "Root post was ineligible to publish."); err != nil {
			return err
		}
		if err := syncChildCrossAccountQuoteStatus(ctx, tx, post.OrganizationID, post.ID, crossaccountquote.StatusCANCELLED, reason); err != nil {
			return err
		}
		return emitPublishGroupSummary(ctx, tx, post.OrganizationID, post.ID)
	})
}

// FailUnsent fails a claimed post that was never sent to its provider: its
// media is gone, or it missed its late publication window. Nothing reached
// the provider, so a person may retry or reschedule it.
func (r *Repository) FailUnsent(ctx context.Context, post *ent.ScheduledPost, code, runID string) error {
	ctx = ensureSystemViewer(ctx, "publishing:fail-unsent")
	return database.WithTx(ctx, r.client, func(tx *ent.Tx) error {
		updated, err := tx.ScheduledPost.Update().Where(
			scheduledpost.ID(post.ID),
			scheduledpost.StatusEQ(scheduledpost.StatusPROCESSING),
			scheduledpost.TriggerRunIDEQ(runID),
		).SetStatus(scheduledpost.StatusFAILED).SetFailureCode(code).Save(ctx)
		if err != nil || updated == 0 {
			if err == nil {
				err = ErrInvalidState
			}
			return err
		}
		if err := recordPostActivity(ctx, tx, "post.publish_failed", auditInput{
			Action: "post.publish_failed", Actor: serviceActor(post), EntityID: post.ID,
			EntityType: "scheduled_post", Organization: post.OrganizationID, Outcome: auditlog.OutcomeFAILED,
			Metadata: map[string]any{"failureCode": code, "sent": false},
		}); err != nil {
			return err
		}
		completedStatus := "failed"
		if code == FailureMissedWindow {
			completedStatus = "missed_window"
		}
		if err := EmitPostCompleted(ctx, tx, post.OrganizationID, post.ID, completedStatus, "", code); err != nil {
			return err
		}
		if err := cancelPendingCrossAccountQuotes(ctx, tx, post.OrganizationID, post.ID, "Root post was not sent."); err != nil {
			return err
		}
		if err := syncChildCrossAccountQuoteStatus(ctx, tx, post.OrganizationID, post.ID, crossaccountquote.StatusFAILED, code); err != nil {
			return err
		}
		return emitPublishGroupSummary(ctx, tx, post.OrganizationID, post.ID)
	})
}

// ListStalledPosts lists claimed posts that have made no progress since
// before, for the sweep that checks whether their workflow still runs. The
// sample is random, so posts whose workflows still run (and are skipped)
// cannot keep the sweep from reaching the rest.
func (r *Repository) ListStalledPosts(ctx context.Context, before time.Time, limit int) ([]StalledPost, error) {
	ctx = ensureSystemViewer(ctx, "publishing:list-stalled-posts")
	posts, err := r.client.ScheduledPost.Query().Where(scheduledpost.StatusEQ(scheduledpost.StatusPROCESSING),
		scheduledpost.UpdatedAtLT(before), scheduledpost.TriggerRunIDNotNil()).
		Select(scheduledpost.FieldID, scheduledpost.FieldOrganizationID, scheduledpost.FieldTriggerRunID).
		Order(func(s *entsql.Selector) { s.OrderExpr(entsql.Expr("random()")) }).Limit(limit).All(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]StalledPost, 0, len(posts))
	for _, post := range posts {
		result = append(result, StalledPost{ID: post.ID, OrganizationID: post.OrganizationID, RunID: *post.TriggerRunID})
	}
	return result, nil
}

// ReleaseStalled settles a claimed post whose workflow stopped without
// recording an outcome. An attempt without an outcome may have reached the
// provider, so the post becomes UNKNOWN_DELIVERY for a person to reconcile;
// without one nothing was sent, so it is queued again for the dispatcher.
// A removed source cancels an unsent quote. A post that moved on reports "".
func (r *Repository) ReleaseStalled(ctx context.Context, postID, runID string) (string, error) {
	ctx = ensureSystemViewer(ctx, "publishing:release-stalled")
	var outcome string
	if err := database.WithTx(ctx, r.client, func(tx *ent.Tx) error {
		removed, err := lockQuoteRecovery(ctx, tx, postID)
		if err != nil {
			return err
		}
		post, err := tx.ScheduledPost.Query().
			Where(scheduledpost.ID(postID)).
			ForUpdate().
			WithNamedAttempts("open", func(q *ent.PublicationAttemptQuery) {
				q.Where(publicationattempt.CompletedAtIsNil()).
					Order(ent.Desc(publicationattempt.FieldAttemptNumber)).
					Limit(1)
			}).
			Only(ctx)
		if ent.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if post.Status != scheduledpost.StatusPROCESSING || post.TriggerRunID == nil || *post.TriggerRunID != runID {
			return nil
		}
		var open *ent.PublicationAttempt
		if openAttempts, edgeErr := post.NamedAttempts("open"); edgeErr == nil && len(openAttempts) > 0 {
			open = openAttempts[0]
		}
		action := "post.publish_requeued"
		outcome = "requeued"
		update := tx.ScheduledPost.UpdateOneID(postID)
		if open != nil {
			outcome, action = "unknown_delivery", "post.publish_recovery_required"
			update.SetStatus(scheduledpost.StatusUNKNOWN_DELIVERY).SetFailureCode(FailureUnknownDelivery)
			if err := tx.PublicationAttempt.UpdateOneID(open.ID).SetCompletedAt(time.Now().UTC()).
				SetOutcome(publicationattempt.OutcomeFAILED).SetFailureCode(FailureUnknownDelivery).Exec(ctx); err != nil {
				return err
			}
		} else if removed {
			outcome = "cancelled"
			update.SetStatus(scheduledpost.StatusCANCELLED).ClearTriggerRunID()
		} else {
			update.SetStatus(scheduledpost.StatusSCHEDULED).ClearTriggerRunID()
		}
		if err := update.Exec(ctx); err != nil {
			return err
		}
		if outcome == "cancelled" {
			return finishRemovedQuote(ctx, tx, post)
		}
		audit := auditInput{
			Action: action, Actor: serviceActor(post), EntityID: post.ID,
			EntityType: "scheduled_post", Organization: post.OrganizationID, Outcome: auditlog.OutcomeFAILED,
			Metadata: map[string]any{"reason": "workflow_stopped"},
		}
		// Only a post that may be live needs a person; a requeue is audit only.
		if open != nil {
			if err := recordPostActivity(ctx, tx, action, audit); err != nil {
				return err
			}
			if err := emitPublishGroupSummaryForPost(ctx, tx, post); err != nil {
				return err
			}
			if err := syncChildCrossAccountQuoteStatus(ctx, tx, post.OrganizationID, post.ID, crossaccountquote.StatusFAILED, FailureUnknownDelivery); err != nil {
				return err
			}
			return EmitPostCompleted(ctx, tx, post.OrganizationID, post.ID, "unknown_delivery", "", FailureUnknownDelivery)
		}
		return AppendAudit(ctx, tx, audit)
	}); err != nil {
		return "", err
	}
	return outcome, nil
}

func serviceActor(post *ent.ScheduledPost) Actor {
	requestID := post.ID
	if post.TriggerRunID != nil && *post.TriggerRunID != "" {
		requestID = *post.TriggerRunID
	}
	return Actor{Display: "publishing-orchestrator", Organization: post.OrganizationID, RequestID: requestID, Source: "workflow", Type: "SERVICE"}
}

func ProviderFailureCode(status int, unknown bool) string {
	if unknown {
		return "UNKNOWN_DELIVERY"
	}
	if status == 0 {
		return "NETWORK"
	}
	return strconv.Itoa(status)
}

var secretReferencePattern = regexp.MustCompile(`^SOCIAL_(?:API_KEY|OAUTH_TOKEN)(?:_[A-Z0-9_]+)?$`)

func IsSecretReference(value string) bool {
	return secretReferencePattern.MatchString(value)
}

// PlanAutomations records a pending receipt for each follow-up not yet
// recorded and returns every one's status by key; a replayed plan keeps the
// receipts it finds.
func (r *Repository) PlanAutomations(ctx context.Context, organizationID, postID string, receipts []AutomationReceipt) (map[string]string, error) {
	ctx = ensureTenantViewer(ctx, organizationID, nil, "")
	var statuses map[string]string
	if err := database.WithTx(ctx, r.client, func(tx *ent.Tx) error {
		// A move either sees these pending receipts, or finishes before this plan.
		lockedConns, err := tx.ChannelConnection.Query().
			Where(
				channelconnection.OrganizationID(organizationID),
				channelconnection.HasScheduledPostsWith(
					scheduledpost.ID(postID),
					scheduledpost.OrganizationID(organizationID),
				),
			).
			Select(channelconnection.FieldID, channelconnection.FieldSocialSetID).
			ForUpdate().
			All(ctx)
		if err != nil {
			return err
		}
		post, err := tx.ScheduledPost.Query().
			Where(scheduledpost.ID(postID), scheduledpost.OrganizationID(organizationID)).
			Select(scheduledpost.FieldID, scheduledpost.FieldSocialSetID, scheduledpost.FieldChannelConnectionID).
			Only(ctx)
		if err != nil {
			return err
		}
		var connection *ent.ChannelConnection
		for _, c := range lockedConns {
			if c.ID == post.ChannelConnectionID {
				connection = c
				break
			}
		}
		if connection == nil {
			return ErrNotFound
		}
		sameProfile := post.SocialSetID == nil && connection.SocialSetID == nil ||
			post.SocialSetID != nil && connection.SocialSetID != nil && *post.SocialSetID == *connection.SocialSetID
		if !sameProfile {
			// A moved account must not acquire new work from its former profile.
			statuses = map[string]string{}
			return nil
		}
		rows, err := tx.PostAutomationRun.Query().
			Where(postautomationrun.ScheduledPostID(postID), postautomationrun.OrganizationID(organizationID)).
			Select(postautomationrun.FieldKey, postautomationrun.FieldStatus).
			All(ctx)
		if err != nil {
			return err
		}
		statuses = make(map[string]string, len(rows)+len(receipts))
		for _, row := range rows {
			statuses[row.Key] = string(row.Status)
		}
		builders := make([]*ent.PostAutomationRunCreate, 0, len(receipts))
		for _, receipt := range receipts {
			if _, exists := statuses[receipt.Key]; exists {
				continue
			}
			builders = append(builders, tx.PostAutomationRun.Create().
				SetID(cuid.New()).SetOrganizationID(organizationID).SetScheduledPostID(postID).
				SetKey(receipt.Key).SetKind(postautomationrun.Kind(receipt.Kind)).SetDueAt(receipt.DueAt))
			statuses[receipt.Key] = string(postautomationrun.StatusPending)
		}
		if len(builders) > 0 {
			if err := tx.PostAutomationRun.CreateBulk(builders...).Exec(ctx); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return statuses, nil
}

// AutomationReceipt is a follow-up's status and what it posted; a missing
// receipt reads as skipped, so a step without one never acts.
func (r *Repository) AutomationReceipt(ctx context.Context, postID, key string) (string, string, error) {
	ctx = ensureSystemViewer(ctx, "publishing:automation-receipt")
	row, err := r.client.PostAutomationRun.Query().
		Where(postautomationrun.ScheduledPostID(postID), postautomationrun.Key(key)).Only(ctx)
	if ent.IsNotFound(err) {
		return string(postautomationrun.StatusSkipped), "", nil
	}
	if err != nil {
		return "", "", err
	}
	remoteID := ""
	if row.RemoteID != nil {
		remoteID = *row.RemoteID
	}
	return string(row.Status), remoteID, nil
}

// RecordAutomation counts a try of a pending follow-up and settles it with
// status unless that is pending. It changes only a pending receipt (false:
// settled meanwhile, nothing changed), except that a step that acted is
// recorded done even if it was cancelled while in flight: the receipt says
// what is on the platform.
func (r *Repository) RecordAutomation(ctx context.Context, postID, key, status, remoteID, failureCode, providerMessage string) (bool, error) {
	ctx = ensureSystemViewer(ctx, "publishing:record-automation")
	open := []postautomationrun.Status{postautomationrun.StatusPending}
	if status == string(postautomationrun.StatusDone) {
		open = append(open, postautomationrun.StatusCancelled)
	}
	update := r.client.PostAutomationRun.Update().
		Where(postautomationrun.ScheduledPostID(postID), postautomationrun.Key(key), postautomationrun.StatusIn(open...)).
		AddAttempts(1).SetStatus(postautomationrun.Status(status))
	if remoteID != "" {
		update.SetRemoteID(remoteID)
	}
	if failureCode != "" {
		update.SetFailureCode(failureCode)
	}
	if providerMessage != "" {
		update.SetProviderMessage(RedactProviderMessage(providerMessage))
	}
	changed, err := update.Save(ctx)
	return changed > 0, err
}

// RecordXLinkOutcome records stripped-link counts on the scheduled post and
// its open publication attempt, plus whether an X link add-on slot was used.
func (r *Repository) RecordXLinkOutcome(ctx context.Context, scheduledPostID string, linksStripped int, quotaConsumed bool) error {
	ctx = ensureSystemViewer(ctx, "publishing:record-x-link-outcome")
	if scheduledPostID == "" || (linksStripped <= 0 && !quotaConsumed) {
		return nil
	}
	if linksStripped > 0 {
		if err := r.client.ScheduledPost.Update().
			Where(scheduledpost.ID(scheduledPostID)).
			AddXLinksStrippedCount(linksStripped).
			Exec(ctx); err != nil {
			return err
		}
	}
	attemptUpdate := r.client.PublicationAttempt.Update().
		Where(publicationattempt.ScheduledPostID(scheduledPostID), publicationattempt.CompletedAtIsNil())
	if linksStripped > 0 {
		attemptUpdate.AddLinksStrippedCount(linksStripped)
	}
	if quotaConsumed {
		attemptUpdate.SetXLinkQuotaConsumed(true)
	}
	return attemptUpdate.Exec(ctx)
}
