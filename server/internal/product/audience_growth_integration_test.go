package product

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/audiencesubscriber"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdraft"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/voicetranscriptrevision"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/weeklydigestconfig"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacedeletion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/google/uuid"
	"github.com/lucsky/cuid"
)

// TestAudienceGrowthIsolationAttributionDigestAndBroadcast verifies the core
// security, tenant/private-set isolation, attribution, weekly proof digest,
// public profile opt-out, cross-account quote eligibility, and atomic email
// broadcast guarantees against PostgreSQL.
func TestAudienceGrowthIsolationAttributionDigestAndBroadcast(t *testing.T) {
	w := newTestWorkspace(t)
	ctx, repo := w.ctx, w.repo.WithMonthlyMeter(&recordingMonthlyMeter{})
	subscribe(t, ctx, repo, w.org, "pro")

	// Add a second workspace member (admin) to verify PRIVATE SocialSet isolation even against admins.
	peerUserID := "peer_" + w.id
	peerSessionID := "peer_sess_" + w.id
	w.exec(t, `INSERT INTO "user" (id,name,email,"emailVerified","createdAt","updatedAt") VALUES ($1,'Peer Builder',$2,true,now(),now())`, peerUserID, "peer-"+w.id+"@example.test")
	w.exec(t, `INSERT INTO session (id,"expiresAt",token,"createdAt","updatedAt","userId","activeOrganizationId") VALUES ($1,now()+interval '1 hour',$2,now(),now(),$3,$4)`, peerSessionID, "peer-tok-"+w.id, peerUserID, w.org)
	w.exec(t, `INSERT INTO member (id,"organizationId","userId",role,"createdAt") VALUES ($1,$2,$3,'admin',now())`, "peer_mem_"+w.id, w.org, peerUserID)
	t.Cleanup(func() {
		_, _ = w.db.SQL.ExecContext(ctx, `DELETE FROM "user" WHERE id=$1`, peerUserID)
	})
	peer := Actor{OrganizationID: w.org, UserID: peerUserID, SessionID: peerSessionID, RequestID: "req-peer-" + w.id}

	// 1. PRIVATE SocialSet isolation across SwipeItems and EngagementTopics.
	privateSet, err := repo.CreateSocialSet(ctx, w.owner, SocialSetInput{Name: "Owner Private", Visibility: "PRIVATE"})
	if err != nil {
		t.Fatalf("CreateSocialSet(PRIVATE): %v", err)
	}
	privateSwipe, err := repo.CreateSwipeItem(ctx, w.owner, SwipeItemInput{
		SocialSetID: &privateSet.ID,
		Title:       "Private founder swipe",
		Content:     "Confidential launch hook idea",
	})
	if err != nil {
		t.Fatalf("CreateSwipeItem(private): %v", err)
	}
	privateTopic, err := repo.CreateEngagementTopic(ctx, w.owner, EngagementTopicInput{
		SocialSetID: &privateSet.ID,
		Query:       "private-topic-" + w.id,
		Sources:     []string{"hn"},
	})
	if err != nil {
		t.Fatalf("CreateEngagementTopic(private): %v", err)
	}
	peerSwipes, err := repo.ListSwipeItems(ctx, peer, "", 50)
	if err != nil {
		t.Fatalf("peer ListSwipeItems: %v", err)
	}
	for _, item := range peerSwipes {
		if item.ID == privateSwipe.ID {
			t.Fatalf("peer could see owner's PRIVATE social set swipe item %s", item.ID)
		}
	}
	if err := repo.DeleteSwipeItem(ctx, peer, privateSwipe.ID); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("peer DeleteSwipeItem on PRIVATE set: got %v, want ErrNotFound", err)
	}
	peerTopics, err := repo.ListEngagementTopics(ctx, peer)
	if err != nil {
		t.Fatalf("peer ListEngagementTopics: %v", err)
	}
	for _, topic := range peerTopics {
		if topic.ID == privateTopic.ID {
			t.Fatalf("peer could see owner's PRIVATE social set engagement topic %s", topic.ID)
		}
	}
	if err := repo.DeleteEngagementTopic(ctx, peer, privateTopic.ID); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("peer DeleteEngagementTopic on PRIVATE set: got %v, want ErrNotFound", err)
	}

	// 2. Partial UpdateContentPillar preserves Description when Description is omitted.
	origDesc := "Concrete architecture breakdowns with production benchmarks"
	sharePct := 35
	pillar, err := repo.CreateContentPillar(ctx, w.owner, privateSet.ID, ContentPillarInput{
		Name:           "Engineering Deep Dives",
		Description:    &origDesc,
		TargetSharePct: &sharePct,
	})
	if err != nil {
		t.Fatalf("CreateContentPillar: %v", err)
	}
	updatedPillar, err := repo.UpdateContentPillar(ctx, w.owner, privateSet.ID, pillar.ID, ContentPillarInput{
		Name: "Deep Engineering",
	})
	if err != nil || updatedPillar.Name != "Deep Engineering" || updatedPillar.Description != origDesc {
		t.Fatalf("UpdateContentPillar partial = %+v, err=%v (want description %q preserved)", updatedPillar, err, origDesc)
	}

	// 3. Short links: cross-tenant FK rejection, click counter increment, and SQL GROUP BY attribution.
	other := newTestWorkspace(t)
	subscribe(t, other.ctx, other.repo, other.org, "pro")
	foreignDraft, err := other.repo.CreateContentDraft(other.ctx, other.owner, ContentDraftInput{Title: "Other Tenant Draft"})
	if err != nil {
		t.Fatalf("foreign draft: %v", err)
	}
	if _, err := repo.CreateShortLink(ctx, w.owner, CreateShortLinkInput{
		DestinationURL: "https://example.com/pricing",
		DraftID:        &foreignDraft.ID,
	}); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("CreateShortLink accepted cross-tenant draftId: got %v, want ErrNotFound", err)
	}
	utmSource := "x"
	link, err := repo.CreateShortLink(ctx, w.owner, CreateShortLinkInput{
		DestinationURL: "https://example.com/changelog",
		UTMSource:      &utmSource,
	})
	if err != nil {
		t.Fatalf("CreateShortLink: %v", err)
	}
	dest, err := repo.ResolveShortLinkClick(ctx, link.Code)
	if err != nil || !strings.Contains(dest, "utm_source=x") {
		t.Fatalf("ResolveShortLinkClick = %q, %v", dest, err)
	}
	if err := repo.RecordAttributionEvent(ctx, w.org, AttributionEventInput{
		Source:        "widget",
		UTMSource:     &utmSource,
		ShortLinkCode: &link.Code,
	}); err != nil {
		t.Fatalf("RecordAttributionEvent: %v", err)
	}
	summary, err := repo.GetAttributionSummary(ctx, w.owner, 30)
	if err != nil || summary.TotalClicks < 1 || summary.AttributedSignups < 1 || len(summary.SignupsBySource) == 0 {
		t.Fatalf("GetAttributionSummary = %+v, %v", summary, err)
	}

	// 4. Public Profile Subscribe: opt-out non-resurrection.
	sets, err := repo.ListSocialSets(ctx, w.owner)
	if err != nil || len(sets.Items) == 0 {
		t.Fatalf("ListSocialSets: %v", err)
	}
	publicSet := sets.Items[0]
	if _, err := w.db.Client.SocialSet.UpdateOneID(publicSet.ID).
		SetPublicProfile(true).
		SetPublicEmailCapture(true).
		Save(testFixtureCtx(ctx)); err != nil {
		t.Fatalf("enable public profile capture: %v", err)
	}
	subscriberEmail := "reader-" + w.id + "@example.test"
	if _, err := repo.SubscribePublicProfile(ctx, publicSet.PublicSlug, subscriberEmail, nil); err != nil {
		t.Fatalf("SubscribePublicProfile: %v", err)
	}
	if _, err := w.db.Client.AudienceSubscriber.Update().
		Where(audiencesubscriber.OrganizationID(w.org), audiencesubscriber.Email(subscriberEmail)).
		SetUnsubscribedAt(time.Now().UTC()).
		Save(testFixtureCtx(ctx)); err != nil {
		t.Fatalf("unsubscribe fixture: %v", err)
	}
	if _, err := repo.SubscribePublicProfile(ctx, publicSet.PublicSlug, subscriberEmail, nil); err != nil {
		t.Fatalf("SubscribePublicProfile(unsubscribed): %v", err)
	}
	memberRow, err := w.db.Client.AudienceSubscriber.Query().
		Where(audiencesubscriber.OrganizationID(w.org), audiencesubscriber.Email(subscriberEmail)).
		Only(testFixtureCtx(ctx))
	if err != nil || memberRow.UnsubscribedAt == nil {
		t.Fatalf("public subscribe resurrected unsubscribed subscriber: unsubscribedAt=%v err=%v", memberRow.UnsubscribedAt, err)
	}

	// 5. Atomic Email Broadcast: rejects 0 active subscribers with ErrConflict, creates UUID Release, replays idempotently.
	broadcastInput := ScheduleBroadcastInput{
		Subject:        "Ship log week 48",
		BodyMarkdown:   "We shipped faster Postgres migrations and cleaner proof digests.",
		IdempotencyKey: "broadcast-" + w.id,
	}
	if _, err := repo.ScheduleEmailBroadcast(ctx, w.owner, broadcastInput); !errors.Is(err, publishing.ErrConflict) {
		t.Fatalf("ScheduleEmailBroadcast with 0 active subscribers: got %v, want ErrConflict", err)
	}
	if _, err := repo.SubscribePublicProfile(ctx, publicSet.PublicSlug, "active-"+w.id+"@example.test", nil); err != nil {
		t.Fatalf("SubscribePublicProfile(active): %v", err)
	}
	scheduled, err := repo.ScheduleEmailBroadcast(ctx, w.owner, broadcastInput)
	if err != nil || !scheduled.Created || scheduled.Announcement.ID == "" || scheduled.Announcement.Status != "SCHEDULED" {
		t.Fatalf("ScheduleEmailBroadcast = %+v, %v", scheduled, err)
	}
	replayed, err := repo.ScheduleEmailBroadcast(ctx, w.owner, broadcastInput)
	if err != nil || replayed.Created || replayed.Announcement.ID != scheduled.Announcement.ID {
		t.Fatalf("ScheduleEmailBroadcast replay = %+v, %v", replayed, err)
	}
	listed, err := repo.ListAnnouncements(ctx, w.owner, 10)
	if err != nil || len(listed) == 0 || listed[0].ReleaseDocument == nil || listed[0].ReleaseDocument.Release.Title != broadcastInput.Subject {
		t.Fatalf("ListAnnouncements after broadcast = %+v, %v", listed, err)
	}
	if _, uuidErr := uuid.Parse(listed[0].ReleaseDocument.Release.ID); uuidErr != nil {
		t.Fatalf("broadcast Release.ID %q is not a valid UUID: %v", listed[0].ReleaseDocument.Release.ID, uuidErr)
	}

	// 6. CrossAccountQuote lifecycle: root publish materializes child post, LoadPublishJob marks child eligible!
	addCred := socialCredentialFixture(t, ctx, w.db.SQL, w.org)
	t.Setenv("PLATFORM_X_ENTERPRISE_QUOTES_ENABLED", "true")
	addCred("brand-x-"+w.id, "x")
	addCred("founder-x-"+w.id, "x")
	pubActor := publishing.Actor{Organization: w.org, UserID: w.owner.UserID, Type: "USER"}
	brandConn, err := repo.auth.CreateConnection(ctx, pubActor, publishing.CreateConnectionInput{
		ExternalAccountID: "brand-x-" + w.id, Platform: "x", SecretReference: "SOCIAL_API_KEY", ProviderSettings: map[string]any{},
	})
	if err != nil {
		t.Fatalf("brandConn: %v", err)
	}
	founderConn, err := repo.auth.CreateConnection(ctx, pubActor, publishing.CreateConnectionInput{
		ExternalAccountID: "founder-x-" + w.id, Platform: "x", SecretReference: "SOCIAL_API_KEY", ProviderSettings: map[string]any{},
	})
	if err != nil {
		t.Fatalf("founderConn: %v", err)
	}
	if _, err := w.db.Client.ChannelConnection.UpdateOneID(founderConn.ID).SetSocialSetID(privateSet.ID).Save(testFixtureCtx(ctx)); err != nil {
		t.Fatalf("assign founderConn to privateSet: %v", err)
	}
	rootDraft, err := repo.CreateContentDraft(ctx, w.owner, ContentDraftInput{Title: "Launch root"})
	if err != nil {
		t.Fatalf("rootDraft: %v", err)
	}
	beforeInput := CrossAccountQuoteInput{
		RootChannelConnectionID: brandConn.ID, QuoteSocialSetID: privateSet.ID, QuoteChannelConnectionID: founderConn.ID, Caption: "Waiting for the release", DelayMinutes: 30, RequestKey: "before-" + w.id,
	}
	if _, err := repo.CreateDraftQuote(ctx, peer, rootDraft.ID, beforeInput); err == nil {
		t.Fatal("another member scheduled into a private profile")
	}
	before, err := repo.CreateDraftQuote(ctx, w.owner, rootDraft.ID, beforeInput)
	if err != nil || before.RootScheduledPostID != "" {
		t.Fatalf("before scheduling: %+v %v", before, err)
	}
	retry, err := repo.CreateDraftQuote(ctx, w.owner, rootDraft.ID, beforeInput)
	if err != nil || retry.ID != before.ID {
		t.Fatalf("confirmation replay: %+v %v", retry, err)
	}
	collision := beforeInput
	collision.Caption = "unconfirmed edit"
	if _, err := repo.CreateDraftQuote(ctx, w.owner, rootDraft.ID, collision); !errors.Is(err, publishing.ErrConflict) {
		t.Fatalf("confirmation overwrite: %v", err)
	}
	doomed, err := repo.CreateContentDraft(ctx, w.owner, ContentDraftInput{Title: "Discarded launch"})
	if err != nil {
		t.Fatal(err)
	}
	saved := beforeInput
	saved.RequestKey = "saved-" + w.id
	saved.Caption = "A post on its own"
	if _, err := repo.CreateDraftQuote(ctx, w.owner, doomed.ID, saved); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteContentDraft(ctx, w.owner, doomed.ID); err != nil {
		t.Fatal(err)
	}
	retained, err := w.db.Client.ContentDraft.Query().Where(contentdraft.OrganizationID(w.org), contentdraft.SocialSetID(privateSet.ID), contentdraft.PlainText(saved.Caption)).Only(testFixtureCtx(ctx))
	if err != nil || retained.Status != contentdraft.StatusDraft || retained.Target != nil {
		t.Fatalf("lost detached quote: %+v %v", retained, err)
	}
	planAt := time.Now().Add(time.Hour)
	rootDraft, err = repo.PlanContentDraft(ctx, w.owner, rootDraft.ID, ContentDraftPlanInput{
		PlannedFor: &planAt, TimeZone: "UTC", BaseCalendarVersion: rootDraft.CalendarVersion,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, viewer := range []struct {
		actor Actor
		count int
	}{{w.owner, 1}, {peer, 0}} {
		items, err := repo.ListPlannedContentDrafts(ctx, viewer.actor, planAt.Add(-time.Minute), planAt.Add(time.Minute), "")
		if err != nil || len(items) != 1 || items[0].ID != rootDraft.ID || len(items[0].LinkedQuotes) != viewer.count {
			t.Fatalf("planned quote visibility: %+v %v", items, err)
		}
		if viewer.count > 0 {
			link := items[0].LinkedQuotes[0]
			if link.ChildPostID != "" || link.SocialSetID != privateSet.ID || link.DelayMinutes != before.DelayMinutes || link.Platform != "x" {
				t.Fatalf("wrong prelaunch link: %+v", link)
			}
		}
	}
	rootSchedule, err := repo.ScheduleContentDraft(ctx, w.owner, rootDraft.ID, ScheduleContentDraftInput{
		Version: rootDraft.Version, BaseCalendarVersion: rootDraft.CalendarVersion,
		ScheduledFor: time.Now().Add(time.Hour),
		Queue:        true,
		Targets:      []ContentDraftScheduleTarget{{ChannelConnectionID: brandConn.ID, Caption: "We just shipped v2.4!"}},
	})
	if err != nil || len(rootSchedule.Scheduled) != 1 {
		t.Fatalf("rootSchedule = %+v, %v", rootSchedule, err)
	}
	rootPostID := rootSchedule.Scheduled[0].ID
	pending, err := repo.ListDraftQuotes(ctx, w.owner, rootDraft.ID)
	if err != nil || len(pending) != 1 || pending[0].RootScheduledPostID != rootPostID {
		t.Fatalf("pending quote not linked: %+v %v", pending, err)
	}
	// Calendar links use the same per-profile visibility as the editor.
	for _, viewer := range []struct {
		actor Actor
		count int
	}{{w.owner, 1}, {peer, 0}} {
		items, e := repo.ListContentDraftPostsBetween(ctx, viewer.actor, time.Now().Add(-time.Hour), time.Now().AddDate(0, 1, 0), "")
		if e != nil {
			t.Fatal(e)
		}
		found := false
		for _, item := range items {
			if item.ID != rootPostID {
				continue
			}
			found = true
			if len(item.LinkedQuotes) != viewer.count {
				t.Fatalf("quote visibility: %+v", item.LinkedQuotes)
			}
		}
		if !found {
			t.Fatalf("missing shared source post for %s", viewer.actor.UserID)
		}
	}
	moved, err := repo.MoveContentDraftPost(ctx, w.owner, rootPostID, time.Now().Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	rootPostID = moved.Post.ID
	pending, err = repo.ListDraftQuotes(ctx, w.owner, rootDraft.ID)
	if err != nil || len(pending) != 1 || pending[0].RootScheduledPostID != rootPostID {
		t.Fatalf("moved root lost quote: %+v %v", pending, err)
	}
	if err := repo.DeleteDraftQuote(ctx, peer, rootDraft.ID, before.ID); err == nil {
		t.Fatal("shared draft reader cancelled a private quote")
	}
	if err := repo.DeleteDraftQuote(ctx, w.owner, rootDraft.ID, before.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateDraftQuote(ctx, w.owner, rootDraft.ID, beforeInput); !errors.Is(err, publishing.ErrConflict) {
		t.Fatalf("replayed confirmation after removal must stay cancelled: %v", err)
	}
	if pending, err := repo.ListDraftQuotes(ctx, w.owner, rootDraft.ID); err != nil || len(pending) != 0 {
		t.Fatalf("removed quote still listed: %+v %v", pending, err)
	}
	if pending, err := repo.ListCrossAccountQuotes(ctx, w.owner, rootPostID); err != nil || len(pending) != 0 {
		t.Fatalf("removed quote still listed under scheduled post: %+v %v", pending, err)
	}
	cancelInput := beforeInput
	cancelInput.RequestKey = "cancel-child-" + w.id
	toCancel, err := repo.CreateDraftQuote(ctx, w.owner, rootDraft.ID, cancelInput)
	if err != nil {
		t.Fatal(err)
	}
	quoteRec, err := repo.CreateCrossAccountQuote(ctx, w.owner, rootPostID, CrossAccountQuoteInput{
		QuoteSocialSetID:         privateSet.ID,
		QuoteChannelConnectionID: founderConn.ID,
		Caption:                  "Here is why we built this for solo devs:",
		DelayMinutes:             15,
	})
	if err != nil {
		t.Fatalf("CreateCrossAccountQuote: %v", err)
	}
	// An admin who loses publishing access must not create a scheduled child,
	// even when the source publishes successfully under a different account.
	peerQuote, err := repo.CreateCrossAccountQuote(ctx, peer, rootPostID, CrossAccountQuoteInput{
		QuoteSocialSetID: *rootDraft.SocialSetID, QuoteChannelConnectionID: brandConn.ID,
		Caption: "Separate admin's endorsement", DelayMinutes: 10,
	})
	if err != nil {
		t.Fatalf("peer quote: %v", err)
	}
	w.exec(t, `UPDATE member SET role='viewer' WHERE "organizationId"=$1 AND "userId"=$2`, w.org, peerUserID)
	store := publishing.NewRepository(w.db.Client)
	rootRow, err := w.db.Client.ScheduledPost.Get(testFixtureCtx(ctx), rootPostID)
	if err != nil {
		t.Fatalf("load rootRow: %v", err)
	}
	rootRunID := "run-root-" + w.id
	if claimed, err := store.Claim(ctx, rootPostID, rootRunID, rootRow.ScheduledFor.Add(time.Minute)); err != nil || !claimed {
		t.Fatalf("claim root post: claimed=%v err=%v", claimed, err)
	}
	rootRow, err = w.db.Client.ScheduledPost.Get(testFixtureCtx(ctx), rootPostID)
	if err != nil {
		t.Fatalf("reload rootRow: %v", err)
	}
	att, err := store.StartAttempt(ctx, rootRow, rootRunID, 1)
	if err != nil {
		t.Fatalf("StartAttempt root: %v", err)
	}
	if err := store.Complete(ctx, rootRow, att, "19000000000000999", rootRunID); err != nil {
		t.Fatalf("Complete root: %v", err)
	}
	revoked, err := w.db.Client.CrossAccountQuote.Get(testFixtureCtx(ctx), peerQuote.ID)
	if err != nil || revoked.Status != "FAILED" || revoked.ChildScheduledPostID != nil {
		t.Fatalf("scheduled for a revoked author: %+v %v", revoked, err)
	}
	w.exec(t, `UPDATE member SET role='admin' WHERE "organizationId"=$1 AND "userId"=$2`, w.org, peerUserID)
	cancelRow, err := w.db.Client.CrossAccountQuote.Get(testFixtureCtx(ctx), toCancel.ID)
	if err != nil || cancelRow.ChildScheduledPostID == nil {
		t.Fatalf("no second child to cancel: %+v %v", cancelRow, err)
	}
	if err := repo.DeleteCrossAccountQuote(ctx, w.owner, rootPostID, toCancel.ID); err != nil {
		t.Fatal(err)
	}
	cancelled, err := w.db.Client.ScheduledPost.Get(testFixtureCtx(ctx), *cancelRow.ChildScheduledPostID)
	if err != nil || cancelled.Status != scheduledpost.StatusCANCELLED || cancelled.ContentDraftID == nil {
		t.Fatalf("scheduled quote still eligible: %+v %v", cancelled, err)
	}
	reopened, err := w.db.Client.ContentDraft.Get(testFixtureCtx(ctx), *cancelled.ContentDraftID)
	if err != nil || reopened.Status != contentdraft.StatusDraft || reopened.PlainText != cancelInput.Caption {
		t.Fatalf("cancelled quote did not return to drafts: %+v %v", reopened, err)
	}
	updatedQuote, err := w.db.Client.CrossAccountQuote.Get(testFixtureCtx(ctx), quoteRec.ID)
	if err != nil || updatedQuote.ChildScheduledPostID == nil || updatedQuote.Status != "SCHEDULED" {
		t.Fatalf("quote after root complete = %+v, %v", updatedQuote, err)
	}
	childPostID := *updatedQuote.ChildScheduledPostID
	childRow, err := w.db.Client.ScheduledPost.Get(testFixtureCtx(ctx), childPostID)
	if err != nil {
		t.Fatalf("load childRow: %v", err)
	}
	if childRow.PublishOptions.QuoteRemoteID != "19000000000000999" || childRow.Caption != quoteRec.Caption || childRow.ScheduledByUserID == nil || *childRow.ScheduledByUserID != w.owner.UserID {
		t.Fatalf("missing native quote or wrong scheduler: %+v", childRow)
	}
	// The publishedAt column records microseconds and scheduledFor records milliseconds.
	rootPublished, err := w.db.Client.ScheduledPost.Get(testFixtureCtx(ctx), rootPostID)
	if err != nil || rootPublished.PublishedAt == nil || !childRow.ScheduledFor.Equal(rootPublished.PublishedAt.Add(15*time.Minute).Round(time.Millisecond)) {
		t.Fatalf("quote clock did not follow the receipt: published=%v, due=%v delay=%v err=%v", rootPublished.PublishedAt, childRow.ScheduledFor, updatedQuote.DelayMinutes, err)
	}
	childRunID := "run-child-" + w.id
	if claimed, err := store.Claim(ctx, childPostID, childRunID, childRow.ScheduledFor.Add(time.Minute)); err != nil || !claimed {
		t.Fatalf("claim child quote post: claimed=%v err=%v", claimed, err)
	}
	if err := repo.DeleteDraftQuote(ctx, w.owner, rootDraft.ID, quoteRec.ID); !errors.Is(err, publishing.ErrConflict) {
		t.Fatalf("claimed child must not be cancelled: %v", err)
	}
	childJob, err := store.LoadPublishJob(ctx, childPostID, childRunID)
	if err != nil || !childJob.WorkspaceActive || childJob.Ineligible != "" {
		t.Fatalf("LoadPublishJob for materialized cross-account quote = %+v, %v", childJob, err)
	}
	childRow, err = w.db.Client.ScheduledPost.Get(testFixtureCtx(ctx), childPostID)
	if err != nil {
		t.Fatalf("reload childRow: %v", err)
	}
	childAtt, err := store.StartAttempt(ctx, childRow, childRunID, 1)
	if err != nil {
		t.Fatalf("StartAttempt child: %v", err)
	}
	if err := store.Complete(ctx, childRow, childAtt, "tweet_quote_1000", childRunID); err != nil {
		t.Fatalf("Complete child: %v", err)
	}
	finalQuote, err := w.db.Client.CrossAccountQuote.Get(testFixtureCtx(ctx), quoteRec.ID)
	if err != nil || finalQuote.Status != "PUBLISHED" {
		t.Fatalf("quote after child complete = %+v, %v", finalQuote, err)
	}

	// 7. Weekly Proof Digest + RunDueWeeklyDigests: creates real drafts without leaking private VoiceNotes, and honors anti-pileup SKIPPED.
	if _, err := w.db.Client.Release.Create().
		SetID(uuid.NewString()).
		SetOrganizationID(w.org).
		SetTitle("v2.4 Engine").
		SetBenefitStatement("Shipped deterministic proof digest").
		SetDescription("Real release proof signal").
		SetCreatedByUserID(w.owner.UserID).
		Save(testFixtureCtx(ctx)); err != nil {
		t.Fatalf("create release fixture: %v", err)
	}
	noteID := cuid.New()
	revID := cuid.New()
	if _, err := w.db.Client.VoiceNote.Create().
		SetID(noteID).
		SetOrganizationID(w.org).
		SetOwnerUserID(w.owner.UserID).
		SetClientNoteID("cn_" + w.id).
		SetRecordedAt(time.Now().UTC()).
		SetRecordedTimeZone("UTC").
		Save(testFixtureCtx(ctx)); err != nil {
		t.Fatalf("create voice_note fixture: %v", err)
	}
	if _, err := w.db.Client.VoiceTranscriptRevision.Create().
		SetID(revID).
		SetOrganizationID(w.org).
		SetNoteID(noteID).
		SetClientRevisionID("cr_" + w.id).
		SetOrigin(voicetranscriptrevision.OriginUserEdit).
		SetText("TOP_SECRET_PRIVATE_VOICE_NOTE").
		SetCreatedByUserID(w.owner.UserID).
		Save(testFixtureCtx(ctx)); err != nil {
		t.Fatalf("create voice_transcript_revision fixture: %v", err)
	}
	if _, err := w.db.Client.VoiceNote.UpdateOneID(noteID).SetCurrentTranscriptRevisionID(revID).Save(testFixtureCtx(ctx)); err != nil {
		t.Fatalf("link transcript revision: %v", err)
	}

	enabled := true
	postsPerWeek := 2
	includeReleases := true
	includeVoice := true
	channels := []string{"x", "linkedin"}
	if _, err := repo.UpsertWeeklyDigestConfig(ctx, w.owner, publicSet.ID, WeeklyDigestConfigInput{
		Enabled:           &enabled,
		PostsPerWeek:      &postsPerWeek,
		IncludeReleases:   &includeReleases,
		IncludeVoiceNotes: &includeVoice,
		Channels:          &channels,
	}); err != nil {
		t.Fatalf("UpsertWeeklyDigestConfig: %v", err)
	}
	past := time.Now().UTC().Add(-10 * time.Minute)
	if _, err := w.db.Client.WeeklyDigestConfig.Update().
		Where(weeklydigestconfig.SocialSetID(publicSet.ID)).
		SetNextRunAt(past).
		Save(testFixtureCtx(ctx)); err != nil {
		t.Fatalf("set nextRunAt past: %v", err)
	}
	ran, err := repo.RunDueWeeklyDigests(ctx)
	if err != nil || ran < 1 {
		t.Fatalf("RunDueWeeklyDigests = %d, %v", ran, err)
	}
	digestDrafts, err := w.db.Client.ContentDraft.Query().
		Where(contentdraft.OrganizationID(w.org), contentdraft.SocialSetID(publicSet.ID)).
		All(testFixtureCtx(ctx))
	if err != nil || len(digestDrafts) == 0 {
		t.Fatalf("expected RunDueWeeklyDigests to create review drafts, got %d err=%v", len(digestDrafts), err)
	}
	for _, d := range digestDrafts {
		if strings.Contains(d.Title, "TOP_SECRET_PRIVATE_VOICE_NOTE") || strings.Contains(d.PlainText, "TOP_SECRET_PRIVATE_VOICE_NOTE") {
			t.Fatalf("background digest leaked private VoiceNote into draft %s", d.ID)
		}
	}

	// Anti-pileup guard: simulate previous week's unreviewed READY_FOR_REVIEW batch; next week auto-run must return SKIPPED.
	w.exec(t, `UPDATE weekly_digest_run SET "isoWeek" = 1 WHERE "organizationId" = $1 AND "socialSetId" = $2`, w.org, publicSet.ID)
	skipRec, err := repo.RunWeeklyProofDigest(ctx, w.owner, publicSet.ID, false)
	if err != nil || skipRec.Status != "SKIPPED" {
		t.Fatalf("expected anti-pileup SKIPPED run, got %+v, err=%v", skipRec, err)
	}

	// Verify WorkspaceDeletion blocks public profile subscription.
	if _, err := w.db.Client.WorkspaceDeletion.Create().
		SetID(cuid.New()).
		SetOrganizationID(w.org).
		SetRequestedByUserID(w.owner.UserID).
		SetStatus(workspacedeletion.StatusPENDING).
		SetScheduledFor(time.Now().UTC().Add(7 * 24 * time.Hour)).
		Save(testFixtureCtx(ctx)); err != nil {
		t.Fatalf("create workspace_deletion fixture: %v", err)
	}
	if _, err := repo.SubscribePublicProfile(ctx, publicSet.PublicSlug, "blocked-"+w.id+"@example.test", nil); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("SubscribePublicProfile on deleting workspace: got %v, want ErrNotFound", err)
	}

	// Ensure unused scheduledpost import stays referenced cleanly.
	_ = scheduledpost.StatusPUBLISHED
}

func TestLinkedQuoteUsesOneDatabaseConnection(t *testing.T) {
	w := newDedicatedTestWorkspace(t)
	meter := &recordingMonthlyMeter{}
	repo := w.repo.WithMonthlyMeter(meter)
	subscribe(t, w.ctx, repo, w.org, "pro")
	addCredential := socialCredentialFixture(t, w.ctx, w.db.SQL, w.org)
	externalID := "quote-" + w.id
	addCredential(externalID, "linkedin")
	connection, err := repo.auth.CreateConnection(w.ctx, publishing.Actor{Organization: w.org, UserID: w.owner.UserID, Type: "USER"},
		publishing.CreateConnectionInput{ExternalAccountID: externalID, Platform: "linkedin", SecretReference: "SOCIAL_API_KEY", ProviderSettings: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := repo.CreateContentDraft(w.ctx, w.owner, ContentDraftInput{Title: "Announcement", ChannelConnectionIDs: []string{connection.ID}})
	if err != nil || draft.SocialSetID == nil {
		t.Fatalf("source draft: %v", err)
	}
	input := CrossAccountQuoteInput{
		RootChannelConnectionID: connection.ID, QuoteSocialSetID: *draft.SocialSetID, QuoteChannelConnectionID: connection.ID,
		Caption: "From the team", DelayMinutes: 30, RequestKey: "confirm-" + w.id,
	}

	w.db.SQL.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
	defer cancel()
	first, err := repo.CreateDraftQuote(ctx, w.owner, draft.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := repo.CreateDraftQuote(ctx, w.owner, draft.ID, input)
	if err != nil || retry.ID != first.ID {
		t.Fatalf("confirmation replay: %+v %v", retry, err)
	}
	links, err := repo.ListDraftQuotes(ctx, w.owner, draft.ID)
	if err != nil || len(links) != 1 || links[0].ID != first.ID {
		t.Fatalf("saved quotes: %+v %v", links, err)
	}
	if used := meter.used[monthlyMeterKey(QuotaPosts, w.org, time.Now().UTC())]; used != 1 {
		t.Fatalf("confirmation consumed %d posts, want one", used)
	}
}

func TestCalendarProfileBeyondDefaultLimit(t *testing.T) {
	w := newDedicatedTestWorkspace(t)
	subscribe(t, w.ctx, w.repo, w.org, "pro")
	set, err := w.repo.CreateSocialSet(w.ctx, w.owner, SocialSetInput{Name: "Recent"})
	if err != nil {
		t.Fatal(err)
	}
	w.exec(t, `INSERT INTO social_set(id,"organizationId",name,"publicSlug","createdAt","updatedAt")
        SELECT $1::text||n,$2,'Older '||n,$1::text||n, now()-interval '1 day',now() FROM generate_series(1,501) n`, w.id, w.org)
	from := time.Now().UTC()
	due, to := from.Add(time.Hour), from.Add(2*time.Hour)
	account, post := cuid.New(), cuid.New()
	w.exec(t, `INSERT INTO channel_connection(id,"organizationId",provider,"externalAccountId","secretReference","createdByUserId","updatedAt",platform,"socialSetId",status)
        VALUES($1,$2,'social',$1,'test-only',$3,now(),'x',$4,'ACTIVE')`, account, w.org, w.owner.UserID, set.ID)
	d, err := w.repo.CreateContentDraft(w.ctx, w.owner, ContentDraftInput{Title: "Later", SocialSetID: set.ID, PrimaryPlatform: "x", ChannelConnectionIDs: []string{account}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.repo.PlanContentDraft(w.ctx, w.owner, d.ID, ContentDraftPlanInput{BaseCalendarVersion: d.CalendarVersion, PlannedFor: &due, TimeZone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	queued, err := w.repo.CreateContentDraft(w.ctx, w.owner, ContentDraftInput{Title: "Queued", SocialSetID: set.ID, PrimaryPlatform: "x", ChannelConnectionIDs: []string{account}})
	if err != nil {
		t.Fatal(err)
	}
	w.exec(t, `INSERT INTO scheduled_post(id,"organizationId","channelConnectionId","scheduledFor",caption,"idempotencyKey","updatedAt","socialSetId","contentDraftId",status)
        VALUES($1,$2,$3,$4,'post',$1,now(),$5,$6,'SCHEDULED')`, post, w.org, account, due, set.ID, queued.ID)
	for _, filter := range []string{set.ID, ""} {
		posts, err := w.repo.ListContentDraftPostsBetween(w.ctx, w.owner, from, to, filter)
		if err != nil || len(posts) != 1 || posts[0].ID != post {
			t.Errorf("filter %q scheduled posts=%d: %v", filter, len(posts), err)
		}
		plans, err := w.repo.ListPlannedContentDrafts(w.ctx, w.owner, from, to, filter)
		if err != nil || len(plans) != 1 || plans[0].ID != d.ID {
			t.Errorf("filter %q planned drafts=%d: %v", filter, len(plans), err)
		}
	}
}
