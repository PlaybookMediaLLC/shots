package product

import (
	"cmp"
	"context"
	"errors"
	"slices"

	entsql "entgo.io/ent/dialect/sql"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdraft"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/crossaccountquote"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/postdeletion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/socialset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialidentity"
	"github.com/lucsky/cuid"
)

// ListDraftQuotes returns only quotes whose source and destination the member may read.
func (c *Configuration) ListDraftQuotes(ctx context.Context, actor Actor, draftID string) ([]CrossAccountQuoteRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.authorizeContentDrafts(ctx, actor, false); err != nil {
		return nil, err
	}
	if _, err := visibleContentDraftMeta(ctx, c.client, actor, draftID); err != nil {
		return nil, err
	}
	ids, err := c.visibleSocialSetIDs(ctx, actor)
	if err != nil {
		return nil, err
	}
	query := c.client.CrossAccountQuote.Query().Where(crossaccountquote.OrganizationID(actor.OrganizationID),
		crossaccountquote.RootDraftID(draftID), crossaccountquote.StatusNEQ(crossaccountquote.StatusCANCELLED),
		crossaccountquote.QuoteSocialSetIDIn(ids...))
	rows, err := orderedQuotes(ctx, query, false)
	if err != nil {
		return nil, err
	}
	return quoteRecords(ctx, c.client, actor.OrganizationID, rows)
}

// Preserve the list contracts after reading by ID in bounded pages. The
// scheduled-post view breaks ties by creation time. Other views keep ID order.
func orderedQuotes(ctx context.Context, query *ent.CrossAccountQuoteQuery, byCreation bool) ([]*ent.CrossAccountQuote, error) {
	var rows []*ent.CrossAccountQuote
	err := publishing.ForEachQuoteBatch(ctx, query, func(page []*ent.CrossAccountQuote) error {
		rows = append(rows, page...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(rows, func(a, b *ent.CrossAccountQuote) int {
		if a.DelayMinutes != b.DelayMinutes {
			return cmp.Compare(a.DelayMinutes, b.DelayMinutes)
		}
		if byCreation {
			return a.CreatedAt.Compare(b.CreatedAt)
		}
		return 0
	})
	return rows, nil
}

// quoteRecords loads publication references for waiting links in one
// query. Only include sources already scoped by the draft or scheduled post.
func quoteRecords(ctx context.Context, client *ent.Client, org string, rows []*ent.CrossAccountQuote) ([]CrossAccountQuoteRecord, error) {
	out := make([]CrossAccountQuoteRecord, 0, len(rows))
	ids := make([]string, 0)
	for _, row := range rows {
		item := crossAccountQuoteRecord(row)
		if row.Status == crossaccountquote.StatusWAITING && row.ChildScheduledPostID == nil {
			if row.RootScheduledPostID != "" {
				ids = append(ids, row.RootScheduledPostID)
			} else if row.ConfirmedByUserID == nil {
				item.Reconfirmation = &QuoteReconfirmation{}
			}
		}
		out = append(out, item)
	}
	if len(ids) == 0 {
		return out, nil
	}
	byID := make(map[string]*ent.ScheduledPost)
	for batch := range slices.Chunk(sortedUnique(ids), calendarPageSize) {
		posts, err := client.ScheduledPost.Query().Where(scheduledpost.OrganizationID(org), scheduledpost.IDIn(batch...), scheduledpost.DeletedAtIsNil()).
			Select(scheduledpost.FieldID, scheduledpost.FieldContentDraftID, scheduledpost.FieldChannelConnectionID, scheduledpost.FieldStatus, scheduledpost.FieldRemotePostID, scheduledpost.FieldThreadProgress).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, post := range posts {
			byID[post.ID] = post
		}

	}
	for i, q := range out {
		post := byID[q.RootScheduledPostID]
		if post == nil || rows[i].Status != crossaccountquote.StatusWAITING || rows[i].ChildScheduledPostID != nil ||
			optionalText(q.RootDraftID) != optionalText(post.ContentDraftID) || optionalText(q.RootChannelConnectionID) != post.ChannelConnectionID {
			continue
		}
		switch post.Status {
		case scheduledpost.StatusPUBLISHED:
			// An older worker may have recorded the receipt without consuming
			// the link. Require review of the exact receipt before release.
			out[i].Reconfirmation = quoteReconfirmation(q.Platform, post)
		case scheduledpost.StatusSCHEDULED, scheduledpost.StatusDRAFT:
			if rows[i].ConfirmedByUserID == nil {
				out[i].Reconfirmation = &QuoteReconfirmation{}
			}
		case scheduledpost.StatusPROCESSING, scheduledpost.StatusFAILED, scheduledpost.StatusCANCELLED,
			scheduledpost.StatusUNKNOWN_DELIVERY, scheduledpost.StatusSENT_TO_APP:
			continue
		}
	}
	return out, nil
}

func quoteReconfirmation(platform string, post *ent.ScheduledPost) *QuoteReconfirmation {
	result := &QuoteReconfirmation{Published: true}
	target, url := publishing.QuoteSource(platform, optionalText(post.RemotePostID), post.ThreadProgress)
	if socialidentity.ValidQuoteTarget(platform, target) {
		result.Target, result.URL = target, url
	}
	return result
}

// CreateDraftQuote binds the selected source account, even before a post is queued.
func (c *Configuration) CreateDraftQuote(ctx context.Context, actor Actor, draftID string, input CrossAccountQuoteInput) (*CrossAccountQuoteRecord, error) {
	if draftID == "" || input.RootChannelConnectionID == "" || len(input.RequestKey) < 8 || len(input.RequestKey) > 128 {
		return nil, invalid("Choose a source draft, account and request key.")
	}
	return c.createLinkedQuote(ctx, actor, draftID, "", input)
}

// A legacy or manually recovered link has already reserved quota. Confirm
// only this exact row, after rechecking the publisher and both profiles.
// A deletion request and a fresh confirmation or retry serialize on the same
// source post. A deletion plan must take effect before the provider responds.
func checkQuoteSource(ctx context.Context, tx *ent.Tx, source *ent.ScheduledPost) error {
	if source.DeletedAt != nil || source.Status != scheduledpost.StatusPUBLISHED {
		return conflict("The source post is no longer available.")
	}
	removing, err := tx.PostDeletion.Query().Where(postdeletion.OrganizationID(source.OrganizationID),
		postdeletion.ScheduledPostID(source.ID), postdeletion.Key("root")).Exist(ctx)
	if err != nil {
		return err
	}
	if removing {
		return conflict("The source post is being removed.")
	}
	return nil
}

func checkQuoteRetry(ctx context.Context, tx *ent.Tx, post *ent.ScheduledPost) (string, error) {
	// The persisted link also covers older posts with a URL in the caption.
	// A retry transfers its link to the replacement. Look through newer
	// snapshots of this draft too, even when deletion cancelled the latest.
	link, err := tx.CrossAccountQuote.Query().Where(crossaccountquote.OrganizationID(post.OrganizationID),
		crossaccountquote.QuoteChannelConnectionID(post.ChannelConnectionID), func(q *entsql.Selector) {
			child := entsql.Table(scheduledpost.Table)
			q.Join(child).On(child.C(scheduledpost.FieldID), q.C(crossaccountquote.FieldChildScheduledPostID)).
				Where(entsql.And(
					entsql.EQ(child.C(scheduledpost.FieldOrganizationID), post.OrganizationID),
					entsql.EQ(child.C(scheduledpost.FieldContentDraftID), *post.ContentDraftID),
					entsql.EQ(child.C(scheduledpost.FieldChannelConnectionID), post.ChannelConnectionID),
					entsql.GTE(child.C(scheduledpost.FieldCreatedAt), post.CreatedAt),
				))
		}).Select(crossaccountquote.FieldID, crossaccountquote.FieldRootScheduledPostID).Only(ctx)
	if ent.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	source, err := tx.ScheduledPost.Query().Where(scheduledpost.OrganizationID(post.OrganizationID), scheduledpost.ID(link.RootScheduledPostID)).
		Select(scheduledpost.FieldID, scheduledpost.FieldOrganizationID, scheduledpost.FieldStatus, scheduledpost.FieldDeletedAt).
		ForUpdate().Only(ctx)
	if err != nil {
		return "", err
	}
	if err := checkQuoteSource(ctx, tx, source); err != nil {
		return "", err
	}
	if err := publishing.LockPostDrafts(ctx, tx, post.OrganizationID, []string{post.ID}); err != nil {
		return "", err
	}
	current, err := tx.CrossAccountQuote.Query().Where(crossaccountquote.OrganizationID(post.OrganizationID),
		crossaccountquote.ID(link.ID), crossaccountquote.ChildScheduledPostID(post.ID),
		crossaccountquote.StatusEQ(crossaccountquote.StatusFAILED)).Exist(ctx)
	if err != nil {
		return "", err
	}
	if !current {
		return "", conflict("This quote was cancelled or replaced. Refresh the calendar.")
	}
	return link.ID, nil
}

// The locked source prevents a new receipt from replacing the reviewed one.
func reconfirmLinkedQuote(ctx context.Context, tx *ent.Tx, actor Actor, row *ent.CrossAccountQuote, post *ent.ScheduledPost, expected string) (*CrossAccountQuoteRecord, error) {
	live := post != nil && post.Status == scheduledpost.StatusPUBLISHED
	if live {
		if err := checkQuoteSource(ctx, tx, post); err != nil {
			return nil, err
		}
		actual := quoteReconfirmation(row.Platform, post)
		if expected == "" || expected != actual.Target {
			return nil, conflict("Verify the live source post and confirm this quote again.")
		}
	} else if expected != "" {
		return nil, conflict("The source changed. Reload the draft and review the quote again.")
	}
	if row.ConfirmedByUserID != nil && (!live || row.Status != crossaccountquote.StatusWAITING || row.ChildScheduledPostID != nil) {
		// An exact replay must never create another child, even after delivery.
		result := crossAccountQuoteRecord(row)
		return &result, nil
	}
	changed, err := tx.CrossAccountQuote.Update().Where(
		crossaccountquote.OrganizationID(actor.OrganizationID), crossaccountquote.ID(row.ID),
		crossaccountquote.StatusEQ(crossaccountquote.StatusWAITING),
		crossaccountquote.ChildScheduledPostIDIsNil()).
		SetConfirmedByUserID(actor.UserID).ClearFailureMessage().Save(ctx)
	if err != nil {
		return nil, err
	}
	if changed != 1 {
		return nil, publishing.ErrConflict
	}
	if live {
		if err = publishing.ScheduleConfirmedQuote(ctx, tx, post, row.ID); err != nil {
			return nil, err
		}
	}
	updated, err := tx.CrossAccountQuote.Get(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	if live && updated.Status != crossaccountquote.StatusSCHEDULED {
		return nil, conflict("The source or destination is no longer eligible. Review the connected accounts.")
	}
	if err = appendConfigurationAudit(ctx, tx, actor, "post.quote_reconfirmed", "cross_account_quote", row.ID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	result := crossAccountQuoteRecord(updated)
	return &result, nil
}

func (c *Configuration) createLinkedQuote(ctx context.Context, actor Actor, draftID, postID string, input CrossAccountQuoteInput) (*CrossAccountQuoteRecord, error) {
	ctx = ensureActorViewer(ctx, actor)
	if !actor.IsSession() || actor.UserID == "" {
		return nil, publishing.ErrForbidden
	}
	if err := c.authorizeScheduling(ctx, actor); err != nil {
		return nil, err
	}
	if input.DelayMinutes < 1 || input.DelayMinutes > 10080 {
		return nil, invalid("Choose a delay from one minute to seven days.")
	}
	if (input.ConfirmedTarget != "" && input.ReconfirmQuoteID == "") || len(input.ConfirmedTarget) > 2048 || len(input.ReconfirmQuoteID) > 128 {
		return nil, invalid("Choose the quote and its current source.")
	}
	if len(input.RequestKey) > 128 {
		return nil, invalid("The quote request key is too long.")
	}
	org := actor.OrganizationID
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	bound := c.withClient(tx.Client())
	// Always lock the source draft before its scheduled commitment.
	if postID != "" {
		hint, err := bound.visibleRootScheduledPost(ctx, actor, postID)
		if err != nil {
			return nil, err
		}
		if hint.ContentDraftID != nil {
			draftID = *hint.ContentDraftID
		}
		input.RootChannelConnectionID = hint.ChannelConnectionID
	}
	// Removal takes a profile before its queued posts. Lock both profiles
	// in ID order, then recheck membership when reading the active accounts.
	sets := tx.SocialSet.Query().Where(socialset.Or(
		socialset.ID(input.QuoteSocialSetID),
		socialset.HasChannelConnectionsWith(channelconnection.OrganizationID(org), channelconnection.ID(input.RootChannelConnectionID)),
	))
	for _, visible := range visibleSocialSetPredicate(actor) {
		sets.Where(visible)
	}
	locked, err := sets.Order(ent.Asc(socialset.FieldID)).ForShare().IDs(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(locked, input.QuoteSocialSetID) {
		return nil, notFound("Social set not found.")
	}
	var draft *ent.ContentDraft
	if draftID != "" {
		if _, err = tx.PlatformExec(ctx, `SELECT id FROM content_draft WHERE id=$1 AND "organizationId"=$2 FOR UPDATE`, draftID, org); err != nil {
			return nil, err
		}
		draft, err = visibleContentDraft(ctx, tx.Client(), actor, draftID)
		if err != nil {
			return nil, err
		}
		if draft.Status == contentdraft.StatusArchived || draft.SocialSetID == nil || !slices.Contains(draft.ChannelConnectionIds, input.RootChannelConnectionID) {
			return nil, conflict("Select a current destination of this draft.")
		}
	}
	account := func(id string) (*ent.ChannelConnection, error) {
		conn, e := tx.ChannelConnection.Query().Where(channelconnection.ID(id), channelconnection.OrganizationID(org), channelconnection.StatusEQ(channelconnection.StatusACTIVE)).Only(ctx)
		if ent.IsNotFound(e) {
			return nil, notFound("Quote account is unavailable.")
		}
		if e != nil {
			return nil, e
		}
		if conn.SocialSetID == nil {
			return nil, invalid("Choose an account from a publishing profile.")
		}
		if !slices.Contains(locked, *conn.SocialSetID) {
			return nil, notFound("Social set not found.")
		}
		return conn, nil
	}
	source, err := account(input.RootChannelConnectionID)
	if err != nil {
		return nil, err
	}
	dest, err := account(input.QuoteChannelConnectionID)
	if err != nil {
		return nil, err
	}
	if *dest.SocialSetID != input.QuoteSocialSetID || draft != nil && *source.SocialSetID != *draft.SocialSetID {
		return nil, notFound("The account does not belong to that profile.")
	}
	platform := draftPlatformChannels[dest.Platform]
	if draftPlatformChannels[source.Platform] != platform || !slices.Contains([]string{"x", "linkedin", "threads", "bluesky", "mastodon"}, platform) {
		return nil, invalid("Choose two accounts on the same supported platform.")
	}
	if platform == "threads" && !socialidentity.ThreadsQuotesEnabled() {
		return nil, conflict("Threads quotes are unavailable during the publishing update.")
	}
	if platform == "threads" && *source.SocialSetID != *dest.SocialSetID {
		return nil, invalid("Threads quotes must use the source profile.")
	}
	if platform == "x" && !socialidentity.XEnterpriseQuotesEnabled() {
		return nil, conflict("Native X quotes require Enterprise API access.")
	}
	caption, err := trimText(input.Caption, draftChannelLimits[platform], "quote caption")
	if err != nil || caption == "" {
		return nil, invalid("Write a quote within the destination’s text limit.")
	}
	if platform == "x" {
		if err := socialidentity.CheckXText(socialidentity.XStandardPostLimits("read-write", nil), caption, nil); err != nil {
			return nil, invalid(err.Error())
		}
	}
	if err := requireAllowedCopy(ctx, tx.Client(), org, dest.SocialSetID, caption); err != nil {
		return nil, err
	}
	var reconfirm *ent.CrossAccountQuote
	key := cuid.New()
	if input.RequestKey != "" || input.ReconfirmQuoteID != "" {
		key = calendarReceiptID(actor, "quote:"+input.RequestKey)[:32]
		if input.ReconfirmQuoteID != "" {
			key = input.ReconfirmQuoteID
		}
		existing, e := tx.CrossAccountQuote.Query().Where(crossaccountquote.ID(key), crossaccountquote.OrganizationID(org)).Only(ctx)
		if e == nil {
			if existing.Status == crossaccountquote.StatusCANCELLED {
				return nil, conflict("This quote was removed. Confirm again to schedule a new one.")
			}
			if optionalText(existing.RootDraftID) != draftID || optionalText(existing.RootChannelConnectionID) != source.ID ||
				existing.QuoteChannelConnectionID != dest.ID || existing.QuoteSocialSetID != *dest.SocialSetID ||
				existing.Platform != dest.Platform || existing.Caption != caption || existing.DelayMinutes != input.DelayMinutes ||
				postID != "" && existing.RootScheduledPostID != postID {
				return nil, publishing.ErrConflict
			}
			if input.ReconfirmQuoteID == "" {
				result := crossAccountQuoteRecord(existing)
				return &result, nil
			}
			reconfirm, postID = existing, existing.RootScheduledPostID
		} else if !ent.IsNotFound(e) {
			return nil, e
		} else if input.ReconfirmQuoteID != "" {
			return nil, publishing.ErrNotFound
		}
	}
	if postID == "" && reconfirm == nil {
		postID, err = tx.ScheduledPost.Query().Where(scheduledpost.OrganizationID(org), scheduledpost.ContentDraftID(draftID),
			scheduledpost.ChannelConnectionID(source.ID), scheduledpost.StatusIn(liveOrFailedStatuses...)).
			Order(ent.Desc(scheduledpost.FieldCreatedAt)).FirstID(ctx)
		if err != nil && !ent.IsNotFound(err) {
			return nil, err
		}
	}
	var post *ent.ScheduledPost
	if postID != "" {
		if _, err = tx.PlatformExec(ctx, `SELECT id FROM scheduled_post WHERE id=$1 AND "organizationId"=$2 FOR UPDATE`, postID, org); err != nil {
			return nil, err
		}
		post, err = bound.visibleRootScheduledPost(ctx, actor, postID)
		if err != nil {
			return nil, err
		}
		if post.DeletedAt != nil || post.ChannelConnectionID != source.ID || optionalText(post.ContentDraftID) != draftID {
			return nil, publishing.ErrConflict
		}
		if post.Status != scheduledpost.StatusDRAFT && post.Status != scheduledpost.StatusSCHEDULED && (reconfirm == nil || post.Status != scheduledpost.StatusPUBLISHED) {
			return nil, conflict("Only a draft or scheduled post can accept a delayed quote.")
		}
	}
	settings, err := bound.draftSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	if settings.RequireApproval {
		return nil, conflict("This workspace requires an independently reviewed draft. Create a quote after the source goes live.")
	}
	if reconfirm != nil {
		return reconfirmLinkedQuote(ctx, tx, actor, reconfirm, post, input.ConfirmedTarget)
	}
	refund, err := bound.ChargeMonthlyQuota(ctx, org, QuotaPosts, 1)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			refund()
		}
	}()
	create := tx.CrossAccountQuote.Create().SetID(key).SetOrganizationID(org).SetRootChannelConnectionID(source.ID).SetConfirmedByUserID(actor.UserID).SetQuoteSocialSetID(*dest.SocialSetID).SetQuoteChannelConnectionID(dest.ID).SetPlatform(dest.Platform).SetCaption(caption).SetDelayMinutes(input.DelayMinutes)
	if draftID != "" {
		create.SetRootDraftID(draftID)
	}
	if postID != "" {
		create.SetRootScheduledPostID(postID)
	}
	row, err := create.Save(ctx)
	if err != nil {
		return nil, err
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "post.quote_scheduled", "cross_account_quote", row.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	result := crossAccountQuoteRecord(row)
	return &result, nil
}

func (c *Configuration) DeleteDraftQuote(ctx context.Context, actor Actor, draftID, quoteID string) error {
	if draftID == "" {
		return invalid("Choose a source draft.")
	}
	return c.deleteLinkedQuote(ctx, actor, draftID, "", quoteID)
}

func (c *Configuration) deleteLinkedQuote(ctx context.Context, actor Actor, draftID, postID, quoteID string) error {
	ctx = ensureActorViewer(ctx, actor)
	if !actor.IsSession() {
		return publishing.ErrForbidden
	}
	if err := c.authorizeScheduling(ctx, actor); err != nil {
		return err
	}
	tx, err := c.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if draftID != "" {
		if _, err = visibleContentDraftMeta(ctx, tx.Client(), actor, draftID); err != nil {
			return err
		}
	} else if _, err = c.withClient(tx.Client()).visibleRootScheduledPost(ctx, actor, postID); err != nil {
		return err
	}
	q := tx.CrossAccountQuote.Query().Where(crossaccountquote.ID(quoteID), crossaccountquote.OrganizationID(actor.OrganizationID))
	if draftID != "" {
		q.Where(crossaccountquote.RootDraftID(draftID))
	} else {
		q.Where(crossaccountquote.RootScheduledPostID(postID))
	}
	row, err := q.Only(ctx)
	if ent.IsNotFound(err) {
		return publishing.ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err = visibleSocialSet(ctx, tx.Client(), actor, row.QuoteSocialSetID); err != nil {
		return err
	}
	// Keep the receipt after cancellation. A delayed replay of a confirmation
	// must never recreate a removed quote. Lock the child before the quote,
	// in the same order as the worker, and roll back if either one changed.
	cancel := tx.CrossAccountQuote.Update().Where(crossaccountquote.ID(row.ID),
		crossaccountquote.OrganizationID(actor.OrganizationID), crossaccountquote.StatusEQ(row.Status))
	if row.Status == crossaccountquote.StatusSCHEDULED && row.ChildScheduledPostID != nil {
		cancel.Where(crossaccountquote.ChildScheduledPostID(*row.ChildScheduledPostID))
		if err := publishing.CancelLinkedQuoteChild(ctx, tx, row); err != nil {
			if errors.Is(err, publishing.ErrInvalidState) {
				return conflict("This quote may already be live. Check the destination.")
			}
			return err
		}
	} else if row.Status != crossaccountquote.StatusWAITING {
		return conflict("This quote is no longer pending.")
	}
	n, err := cancel.SetStatus(crossaccountquote.StatusCANCELLED).Save(ctx)
	if err != nil {
		return err
	}
	if n != 1 {
		return conflict("The quote changed. Reload it before removing it.")
	}
	if err := appendConfigurationAudit(ctx, tx, actor, "post.quote_removed", "cross_account_quote", row.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// Preserve each pending caption as an ordinary, unscheduled draft when its source goes away.
func detachDraftQuotes(ctx context.Context, tx *ent.Tx, actor Actor, draftID string) error {
	query := tx.CrossAccountQuote.Query().Where(crossaccountquote.OrganizationID(actor.OrganizationID), crossaccountquote.RootDraftID(draftID))
	checked := false
	return publishing.ForEachPendingQuoteBatch(ctx, query, func(rows []*ent.CrossAccountQuote) error {
		if !checked {
			// A scheduled post prevents deletion, even after cancellation.
			inUse, err := tx.ScheduledPost.Query().Where(scheduledpost.OrganizationID(actor.OrganizationID), scheduledpost.ContentDraftID(draftID)).Exist(ctx)
			if err != nil {
				return err
			}
			if inUse {
				return conflict("This draft has scheduled posts. Archive it instead.")
			}
			checked = true
		}
		drafts := make([]*ent.ContentDraftCreate, 0, len(rows))
		for _, q := range rows {
			drafts = append(drafts, tx.ContentDraft.Create().
				SetID(cuid.New()).SetOrganizationID(actor.OrganizationID).SetSocialSetID(q.QuoteSocialSetID).
				SetTitle("Saved quote").SetPrimaryPlatform(draftPlatformChannels[q.Platform]).
				SetBody([]any{map[string]any{"type": "p", "children": []any{map[string]any{"text": q.Caption}}}}).
				SetPlainText(q.Caption).SetAssetIds([]string{}).SetChannelConnectionIds([]string{q.QuoteChannelConnectionID}).
				SetNillableCreatedByUserID(q.ConfirmedByUserID).SetNillableUpdatedByUserID(q.ConfirmedByUserID))
		}
		return tx.ContentDraft.CreateBulk(drafts...).Exec(ctx)
	})
}

// bindDraftQuotes runs in the transaction that writes the immutable post.
// A different destination never inherits the original account's quotes.
func bindDraftQuotes(ctx context.Context, tx *ent.Tx, post *ent.ScheduledPost, oldIDs []string) error {
	if post.ContentDraftID == nil {
		return nil
	}
	match := crossaccountquote.RootScheduledPostIDIsNil()
	if len(oldIDs) > 0 {
		match = crossaccountquote.Or(match, crossaccountquote.RootScheduledPostIDIn(oldIDs...))
	}
	_, err := tx.CrossAccountQuote.Update().Where(crossaccountquote.OrganizationID(post.OrganizationID), crossaccountquote.StatusEQ(crossaccountquote.StatusWAITING),
		crossaccountquote.RootDraftID(*post.ContentDraftID), crossaccountquote.RootChannelConnectionID(post.ChannelConnectionID), match).SetRootScheduledPostID(post.ID).Save(ctx)
	if err != nil {
		return err
	}
	// Legacy confirmations appended the source URL to the scheduled caption.
	// Compare the immutable snapshots so an edit to either the text or the
	// native target cannot inherit the previous publication's link.
	if len(oldIDs) == 0 || post.SocialSetID == nil {
		return nil
	}
	prior, err := tx.ScheduledPost.Query().Where(scheduledpost.OrganizationID(post.OrganizationID),
		scheduledpost.IDIn(oldIDs...), scheduledpost.ContentDraftID(*post.ContentDraftID),
		scheduledpost.ChannelConnectionID(post.ChannelConnectionID), scheduledpost.SocialSetID(*post.SocialSetID),
		scheduledpost.Caption(post.Caption)).Select(scheduledpost.FieldID, scheduledpost.FieldPublishOptions).All(ctx)
	if err != nil {
		return err
	}
	var matching []string
	for _, old := range prior {
		if old.PublishOptions.QuoteRemoteID == post.PublishOptions.QuoteRemoteID {
			matching = append(matching, old.ID)
		}
	}
	if len(matching) == 0 {
		return nil
	}
	update := tx.CrossAccountQuote.Update().Where(crossaccountquote.OrganizationID(post.OrganizationID),
		crossaccountquote.StatusIn(crossaccountquote.StatusSCHEDULED, crossaccountquote.StatusFAILED),
		crossaccountquote.ChildScheduledPostIDIn(matching...), crossaccountquote.QuoteChannelConnectionID(post.ChannelConnectionID),
		crossaccountquote.QuoteSocialSetID(*post.SocialSetID))
	if post.PublishOptions.QuoteRemoteID != "" {
		update.Where(crossaccountquote.Caption(post.Caption))
	}
	return update.SetChildScheduledPostID(post.ID).SetStatus(crossaccountquote.StatusSCHEDULED).ClearFailureMessage().Exec(ctx)
}

// CalendarQuote carries a relative delay until the source has a provider receipt.
type CalendarQuote struct {
	Platform     string `json:"platform"`
	SocialSetID  string `json:"socialSetId"`
	DelayMinutes int    `json:"delayMinutes"`
	ChildPostID  string `json:"childPostId,omitempty"`
}

// Both calendar views expose references only to profiles the viewer can see.
func (c *Configuration) visibleCalendarQuotes(actor Actor, visible []string) *ent.CrossAccountQuoteQuery {
	return c.client.CrossAccountQuote.Query().Where(crossaccountquote.OrganizationID(actor.OrganizationID),
		crossaccountquote.QuoteSocialSetIDIn(visible...)).
		Select(crossaccountquote.FieldRootScheduledPostID, crossaccountquote.FieldRootDraftID, crossaccountquote.FieldRootChannelConnectionID, crossaccountquote.FieldPlatform,
			crossaccountquote.FieldChildScheduledPostID, crossaccountquote.FieldQuoteSocialSetID, crossaccountquote.FieldDelayMinutes).CrossAccountQuoteQuery
}

func calendarQuote(q *ent.CrossAccountQuote) CalendarQuote {
	return CalendarQuote{Platform: q.Platform, SocialSetID: q.QuoteSocialSetID, DelayMinutes: q.DelayMinutes}
}

func (c *Configuration) attachPlannedQuotes(ctx context.Context, actor Actor, items []ContentDraftRecord, visible []string) error {
	if len(items) == 0 {
		return nil
	}
	byID := make(map[string]*ContentDraftRecord, len(items))
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
		byID[ids[i]] = &items[i]
	}
	for batch := range slices.Chunk(ids, calendarPageSize) {
		links, err := orderedQuotes(ctx, c.visibleCalendarQuotes(actor, visible).Where(crossaccountquote.RootDraftIDIn(batch...),
			crossaccountquote.RootScheduledPostIDIsNil(), crossaccountquote.StatusEQ(crossaccountquote.StatusWAITING)), false)
		if err != nil {
			return err
		}
		for _, q := range links {
			if draft := byID[optionalText(q.RootDraftID)]; draft != nil && slices.Contains(draft.ChannelConnectionIDs, optionalText(q.RootChannelConnectionID)) {
				draft.LinkedQuotes = append(draft.LinkedQuotes, calendarQuote(q))
			}
		}
	}
	return nil
}

func (c *Configuration) attachCalendarQuotes(ctx context.Context, actor Actor, items []CalendarPost, visible []string) error {
	byID := make(map[string]*CalendarPost, len(items))
	ids := make([]string, 0, len(items))
	for i := range items {
		if items[i].DraftID == "" {
			continue
		}
		id := items[i].ID
		byID[id] = &items[i]
		ids = append(ids, id)
	}
	if len(ids) == 0 || len(visible) == 0 {
		return nil
	}
	for batch := range slices.Chunk(ids, calendarPageSize) {
		links, err := orderedQuotes(ctx, c.visibleCalendarQuotes(actor, visible).Where(
			crossaccountquote.RootScheduledPostIDIn(batch...),
			crossaccountquote.StatusIn(crossaccountquote.StatusWAITING, crossaccountquote.StatusSCHEDULED, crossaccountquote.StatusPUBLISHED),
		), false)
		if err != nil {
			return err
		}
		for _, q := range links {
			root := byID[q.RootScheduledPostID]
			if root == nil {
				continue
			}
			link := calendarQuote(q)
			if child := byID[optionalText(q.ChildScheduledPostID)]; child != nil && optionalText(child.SocialSetID) == q.QuoteSocialSetID {
				link.ChildPostID = child.ID
			}
			root.LinkedQuotes = append(root.LinkedQuotes, link)
		}
	}
	return nil
}

// Unscheduling keeps the confirmation on the draft and removes its old clock.
func unbindDraftQuotes(ctx context.Context, tx *ent.Tx, org, draftID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := tx.CrossAccountQuote.Update().Where(crossaccountquote.OrganizationID(org), crossaccountquote.RootDraftID(draftID),
		crossaccountquote.RootScheduledPostIDIn(ids...), crossaccountquote.StatusEQ(crossaccountquote.StatusWAITING)).ClearRootScheduledPostID().Save(ctx)
	if err != nil {
		return err
	}
	// Any child that was moved already points to its replacement. Only retire
	// links still pointing to cancelled rows, including a calendar unschedule.
	_, err = tx.CrossAccountQuote.Update().Where(crossaccountquote.OrganizationID(org),
		crossaccountquote.ChildScheduledPostIDIn(ids...), crossaccountquote.StatusEQ(crossaccountquote.StatusSCHEDULED)).
		SetStatus(crossaccountquote.StatusCANCELLED).Save(ctx)
	return err
}
