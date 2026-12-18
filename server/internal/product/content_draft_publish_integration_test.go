package product

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lucsky/cuid"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/outboxevent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/postautomationrun"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/dbtest"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/draftdoc"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/postoptions"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialapi"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialidentity"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalpublishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/thread"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/webhooks"
)

type withdrawnQuoteProvider struct{ temporalpublishing.Provider }

func (withdrawnQuoteProvider) Publish(context.Context, socialapi.PublishInput) (string, error) {
	return "unexpected-publication", nil
}

// standings supplies display metadata; it cannot authorize scheduling.
type standings map[string]bool

func (s standings) AccountStanding(_ context.Context, _, destinationID, _, _ string) (AccountStanding, error) {
	standing := AccountStanding{Premium: s[destinationID]}
	if s[destinationID] {
		seconds := 7500
		standing.XVideoMaxSeconds = &seconds
	}
	return standing, nil
}

// Mentions answers with the account and query it was asked with.
func (s standings) Mentions(_ context.Context, _, destinationID, platform, _, query string) ([]Mention, error) {
	return []Mention{{Kind: "person", Label: destinationID, ProviderID: platform + ":" + query}}, nil
}

func (s standings) PeopleMentions(_ context.Context, _, destinationID, platform, _, query string) ([]Mention, error) {
	if platform != "linkedin-page" {
		return nil, errors.New("people lookup used a personal profile")
	}
	return []Mention{{Kind: "person", Label: destinationID + ":" + query, ProviderID: "urn:li:person:lookup123"}}, nil
}

// Planning, scheduling and publishing (RFC 025): the time is resolved in Go,
// queue slots are reserved under a lock, each platform's settings are checked
// against its own rules, an account is Premium only when its platform says
// so, and a failed or unknown destination is recovered alone.
func TestWritePublishing(t *testing.T) {
	w := newTestWorkspace(t)
	ctx, owner := w.ctx, w.owner
	repo := w.repo.WithAccountStanding(standings{"x-premium-" + w.id: true, "x-standard-" + w.id: true}).WithMonthlyMeter(&recordingMonthlyMeter{})
	subscribe(t, ctx, repo, w.org, "business")
	// The Premium account has a set of its own: one X account per set. The
	// workspace's default set is its oldest, so it comes first.
	if _, err := repo.CreateSocialSet(ctx, owner, SocialSetInput{Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	premiumSet, err := repo.CreateSocialSet(ctx, owner, SocialSetInput{Name: "Premium"})
	if err != nil {
		t.Fatal(err)
	}
	addCredential := socialCredentialFixture(t, ctx, w.db.SQL, w.org)
	connect := func(platform, external string, setID *string) string {
		t.Helper()
		addCredential(external, platform)
		connection, err := repo.auth.CreateConnection(ctx, publishing.Actor{Organization: w.org, UserID: owner.UserID, RequestID: owner.RequestID, Type: "USER"},
			publishing.CreateConnectionInput{ExternalAccountID: external, Platform: platform, ProviderSettings: map[string]any{},
				SecretReference: "SOCIAL_API_KEY", SocialSetID: setID})
		if err != nil {
			t.Fatal(err)
		}
		return connection.ID
	}
	x, linkedin := connect("x", "x-standard-"+w.id, nil), connect("linkedin", "li-"+w.id, nil)
	premium, premiumLinkedIn := connect("x", "x-premium-"+w.id, &premiumSet.ID), connect("linkedin", "li-premium-"+w.id, &premiumSet.ID)
	subscription := "Premium"
	premiumCaps := socialidentity.XVerifiedAccountLimits("read-write", &subscription)
	proofJSON, err := json.Marshal(socialidentity.Capabilities{Version: 1, X: &premiumCaps})
	if err != nil {
		t.Fatal(err)
	}
	w.exec(t, `UPDATE "Integration" SET "verifiedCapabilities"=$2 WHERE id=$1`, "x-premium-"+w.id, string(proofJSON))
	// The set list carries each account's standing, read for the X accounts of both sets at once.
	listed, err := repo.ListSocialSets(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	listedPremium, listedVideo := map[string]bool{}, map[string]bool{}
	for _, set := range listed.Items {
		for _, account := range set.Accounts {
			listedPremium[account.ID] = account.Premium
			listedVideo[account.ID] = account.XVideoMaxSeconds != nil && *account.XVideoMaxSeconds == 7500
		}
	}
	if !listedPremium[x] || !listedPremium[premium] || listedPremium[linkedin] || listedPremium[premiumLinkedIn] {
		t.Fatalf("listed standings=%v", listedPremium)
	}
	// The verified X video length reaches the listed account, which the composer reads.
	if !listedVideo[x] || !listedVideo[premium] || listedVideo[linkedin] || listedVideo[premiumLinkedIn] {
		t.Fatalf("listed video lengths=%v", listedVideo)
	}
	draft := func(input ContentDraftInput) *ContentDraftRecord {
		t.Helper()
		created, err := repo.CreateContentDraft(ctx, owner, input)
		if err != nil {
			t.Fatal(err)
		}
		return created
	}
	target := func(caption, connection string) []ContentDraftScheduleTarget {
		return []ContentDraftScheduleTarget{{Caption: caption, ChannelConnectionID: connection}}
	}
	posts := func(draftID string) []ContentDraftPost {
		t.Helper()
		items, err := repo.ListContentDraftPosts(ctx, owner, draftID)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}

	t.Run("publish now goes out now, once, and keeps a backup", func(t *testing.T) {
		d := draft(ContentDraftInput{})
		input := ScheduleContentDraftInput{PublishNow: true, Targets: target("Live now", x), Version: 1}
		result, err := repo.ScheduleContentDraft(ctx, owner, d.ID, input)
		if err != nil || len(result.Posts) != 1 || time.Since(result.Posts[0].ScheduledFor) > time.Minute {
			t.Fatalf("publish now=%+v err=%v", result, err)
		}
		replay, err := repo.ScheduleContentDraft(ctx, owner, d.ID, input)
		if err != nil || replay.Created || len(posts(d.ID)) != 1 {
			t.Fatalf("a second click published again: %+v err=%v", replay, err)
		}
		revisions, _ := repo.ListContentDraftRevisions(ctx, owner, d.ID)
		if len(revisions) != 1 || revisions[0].Reason != "publish" {
			t.Fatalf("revisions=%+v", revisions)
		}
		if _, err := repo.ScheduleContentDraft(ctx, owner, draft(ContentDraftInput{}).ID, ScheduleContentDraftInput{PublishNow: true, Queue: true,
			Targets: target("x", x), Version: 1}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("now and queued at once: %v", err)
		}
	})

	t.Run("a local time is resolved in its zone; skipped and repeated times are explained", func(t *testing.T) {
		d := draft(ContentDraftInput{})
		local := ScheduleContentDraftInput{LocalTime: "2030-07-01T12:00", TimeZone: "Europe/Paris", Targets: target("Paris noon", x), Version: 1}
		result, err := repo.ScheduleContentDraft(ctx, owner, d.ID, local)
		if err != nil || !result.Posts[0].ScheduledFor.Equal(time.Date(2030, 7, 1, 10, 0, 0, 0, time.UTC)) {
			t.Fatalf("local=%+v err=%v", result, err)
		}
		gap := draft(ContentDraftInput{})
		var skipped *LocalTimeError
		_, err = repo.ScheduleContentDraft(ctx, owner, gap.ID, ScheduleContentDraftInput{LocalTime: "2030-03-10T02:30",
			TimeZone: "America/New_York", Targets: target("gap", x), Version: 1})
		if !errors.As(err, &skipped) || skipped.Kind != "gap" {
			t.Fatalf("a skipped time: %v", err)
		}
		repeated := ScheduleContentDraftInput{LocalTime: "2030-11-03T01:30", TimeZone: "America/New_York", Targets: target("repeat", x), Version: 1}
		var twice *LocalTimeError
		if _, err := repo.ScheduleContentDraft(ctx, owner, gap.ID, repeated); !errors.As(err, &twice) || twice.Kind != "ambiguous" {
			t.Fatalf("a repeated time: %v", err)
		}
		repeated.Disambiguation = "later"
		later, err := repo.ScheduleContentDraft(ctx, owner, gap.ID, repeated)
		if err != nil || !later.Posts[0].ScheduledFor.Equal(time.Date(2030, 11, 3, 6, 30, 0, 0, time.UTC)) {
			t.Fatalf("the later of two: %+v err=%v", later, err)
		}
		past := draft(ContentDraftInput{})
		if _, err := repo.ScheduleContentDraft(ctx, owner, past.ID, ScheduleContentDraftInput{LocalTime: "2020-01-01T09:00",
			TimeZone: "UTC", Targets: target("past", x), Version: 1}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("a past time: %v", err)
		}
	})

	t.Run("simultaneous queue requests take different slots", func(t *testing.T) {
		if _, err := repo.UpdateContentDraftSettings(ctx, owner, ContentDraftSettingsUpdate{PostingSlots: &[]schema.QueueSlot{
			{Weekday: 0, Time: "09:00"}, {Weekday: 1, Time: "09:00"}, {Weekday: 2, Time: "09:00"}, {Weekday: 3, Time: "09:00"},
			{Weekday: 4, Time: "09:00"}, {Weekday: 5, Time: "09:00"}, {Weekday: 6, Time: "09:00"}}}); err != nil {
			t.Fatal(err)
		}
		drafts := []*ContentDraftRecord{draft(ContentDraftInput{}), draft(ContentDraftInput{}), draft(ContentDraftInput{}), draft(ContentDraftInput{})}
		var group sync.WaitGroup
		times := make([]time.Time, len(drafts))
		errs := make([]error, len(drafts))
		for index, d := range drafts {
			group.Add(1)
			go func() {
				defer group.Done()
				result, err := repo.ScheduleContentDraft(ctx, owner, d.ID, ScheduleContentDraftInput{Queue: true,
					Targets: target("queued", linkedin), Version: 1})
				errs[index] = err
				if err == nil {
					times[index] = result.Posts[0].ScheduledFor
				}
			}()
		}
		group.Wait()
		seen := map[int64]bool{}
		for index, at := range times {
			if errs[index] != nil {
				t.Fatalf("queue request %d: %v", index, errs[index])
			}
			if seen[at.Unix()] {
				t.Fatalf("two drafts took the slot %v", at)
			}
			seen[at.Unix()] = true
		}
	})

	t.Run("scheduling a planned draft clears its plan", func(t *testing.T) {
		d := draft(ContentDraftInput{})
		plan := time.Now().Add(72 * time.Hour)
		if _, err := repo.PlanContentDraft(ctx, owner, d.ID, ContentDraftPlanInput{BaseCalendarVersion: d.CalendarVersion, PlannedFor: &plan, TimeZone: "UTC"}); err != nil {
			t.Fatal(err)
		}
		result, err := repo.ScheduleContentDraft(ctx, owner, d.ID, ScheduleContentDraftInput{ScheduledFor: plan, Targets: target("planned", x), Version: 1})
		if err != nil || result.Draft.PlannedFor != nil {
			t.Fatalf("scheduled=%+v err=%v", result, err)
		}
	})

	t.Run("each platform's settings are checked against its own rules and kept on the post", func(t *testing.T) {
		at := time.Now().Add(6 * time.Hour)
		schedule := func(kind string, targets []ContentDraftScheduleTarget) (*ScheduleContentDraftResult, error) {
			d := draft(ContentDraftInput{Kind: kind, Target: kindTarget(kind)})
			return repo.ScheduleContentDraft(ctx, owner, d.ID, ScheduleContentDraftInput{ScheduledFor: at, Targets: targets, Version: 1})
		}
		withOptions := func(connection string, options postoptions.PublishOptions, poll *postoptions.Poll) []ContentDraftScheduleTarget {
			return []ContentDraftScheduleTarget{{Caption: "Settings", ChannelConnectionID: connection, Options: &options, Poll: poll}}
		}
		ok, err := schedule("standard", append(withOptions(x, postoptions.PublishOptions{ReplySettings: "following", MadeWithAI: true}, nil),
			ContentDraftScheduleTarget{Caption: "LinkedIn", ChannelConnectionID: linkedin, Options: &postoptions.PublishOptions{Visibility: "CONNECTIONS", PollQuestion: "Ship it?"},
				Poll: &postoptions.Poll{DurationMinutes: 3 * 24 * 60, Options: []string{"Yes", "No"}}}))
		if err != nil {
			t.Fatal(err)
		}
		stored, err := w.db.Client.ScheduledPost.Query().Where(scheduledpost.IDIn(ok.Posts[0].ID, ok.Posts[1].ID)).All(testFixtureCtx(ctx))
		if err != nil || len(stored) != 2 {
			t.Fatal(err)
		}
		for _, post := range stored {
			if post.ChannelConnectionID == x && (post.PublishOptions.ReplySettings != "following" || !post.PublishOptions.MadeWithAI) {
				t.Fatalf("X settings were not kept: %+v", post.PublishOptions)
			}
			if post.ChannelConnectionID == linkedin && post.PublishOptions.Visibility != "CONNECTIONS" {
				t.Fatalf("LinkedIn settings were not kept: %+v", post.PublishOptions)
			}
		}
		for name, targets := range map[string][]ContentDraftScheduleTarget{
			"visibility on X":            withOptions(x, postoptions.PublishOptions{Visibility: "PUBLIC"}, nil),
			"reply settings on LinkedIn": withOptions(linkedin, postoptions.PublishOptions{ReplySettings: "verified"}, nil),
			"an unknown reply setting":   withOptions(x, postoptions.PublishOptions{ReplySettings: "friends"}, nil),
			"a LinkedIn poll with no question": withOptions(linkedin, postoptions.PublishOptions{},
				&postoptions.Poll{DurationMinutes: 24 * 60, Options: []string{"a", "b"}}),
			"a LinkedIn poll of 2 hours": withOptions(linkedin, postoptions.PublishOptions{PollQuestion: "Q?"},
				&postoptions.Poll{DurationMinutes: 120, Options: []string{"a", "b"}}),
			"an X poll choice of 26 characters": withOptions(x, postoptions.PublishOptions{},
				&postoptions.Poll{DurationMinutes: 60, Options: []string{strings.Repeat("a", 26), "b"}}),
			"a document that is not an asset": withOptions(linkedin, postoptions.PublishOptions{DocumentAssetID: "cnotanasset0000000000"}, nil),
			"the first post quoting itself":   withOptions(x, postoptions.PublishOptions{QuoteFirstPost: true}, nil),
			"a community on LinkedIn":         withOptions(linkedin, postoptions.PublishOptions{CommunityID: "123"}, nil),
		} {
			if _, err := schedule("standard", targets); !errors.Is(err, ErrInvalidInput) {
				t.Errorf("%s accepted: %v", name, err)
			}
		}
		if _, err := schedule("standard", []ContentDraftScheduleTarget{{Caption: "Q", ChannelConnectionID: linkedin,
			Options: &postoptions.PublishOptions{PollQuestion: "Which?"}, Poll: &postoptions.Poll{DurationMinutes: 7 * 24 * 60, Options: []string{"a", "b"}}}}); err != nil {
			t.Fatalf("a valid LinkedIn poll: %v", err)
		}
		// Quoting requires separately verified Enterprise API access.
		quoting := []ContentDraftScheduleTarget{{Caption: "Root", ChannelConnectionID: x,
			Replies: []thread.Reply{{Caption: "Finisher", Options: &postoptions.PublishOptions{QuoteFirstPost: true}}}}}
		if _, err := schedule("standard", quoting); !errors.Is(err, publishing.ErrConflict) {
			t.Fatalf("an unverified Enterprise quote was accepted: %v", err)
		}
	})

	t.Run("kinds publish only as they can", func(t *testing.T) {
		at := time.Now().Add(6 * time.Hour)
		schedule := func(kind string, targets []ContentDraftScheduleTarget) error {
			input := ContentDraftInput{Kind: kind, Target: kindTarget(kind)}
			if targets[0].ChannelConnectionID == premium {
				input.SocialSetID = premiumSet.ID
			}
			d := draft(input)
			_, err := repo.ScheduleContentDraft(ctx, owner, d.ID, ScheduleContentDraftInput{ScheduledFor: at, Targets: targets, Version: 1})
			return err
		}
		if err := schedule("reply", target("No target id", x)); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("a reply without the post it answers: %v", err)
		}
		if err := schedule("reply", []ContentDraftScheduleTarget{{Caption: "Agreed", ChannelConnectionID: x, ReplyTo: "1234567890"}}); err != nil {
			t.Fatalf("a reply: %v", err)
		}
		if err := schedule("quote", target("No quote", x)); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("a quote without the quoted post: %v", err)
		}
		article := func(connection string) []ContentDraftScheduleTarget {
			return []ContentDraftScheduleTarget{{Caption: strings.Repeat("Long form. ", 100), ChannelConnectionID: connection,
				Options: &postoptions.PublishOptions{ArticleTitle: "Why we built it"}}}
		}
		if err := schedule("article", article(x)); !errors.Is(err, publishing.ErrConflict) {
			t.Fatalf("an article from a standard account: %v", err)
		}
		if err := schedule("article", article(premium)); err != nil {
			t.Fatalf("an article from a Premium account: %v", err)
		}
		if err := schedule("article", append(article(premium), target("and LinkedIn", premiumLinkedIn)...)); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("an article beside another platform: %v", err)
		}
	})

	t.Run("Premium is the account's: 281 characters on X only from a Premium account", func(t *testing.T) {
		long := strings.Repeat("a", 281)
		standard := draft(ContentDraftInput{})
		if _, err := repo.ScheduleContentDraft(ctx, owner, standard.ID, ScheduleContentDraftInput{PublishNow: true, Targets: target(long, x), Version: 1}); !errors.Is(err, publishing.ErrConflict) {
			t.Fatalf("a standard account took 281 characters: %v", err)
		}
		fromPremium := draft(ContentDraftInput{SocialSetID: premiumSet.ID})
		if _, err := repo.ScheduleContentDraft(ctx, owner, fromPremium.ID, ScheduleContentDraftInput{PublishNow: true, Targets: target(long, premium), Version: 1}); err != nil {
			t.Fatalf("a Premium account: %v", err)
		}
	})

	t.Run("authenticated subscription facts distinguish long posts from Articles", func(t *testing.T) {
		defer w.exec(t, `UPDATE "Integration" SET "verifiedCapabilities"=$2 WHERE id=$1`, "x-premium-"+w.id, string(proofJSON))
		for _, subscription := range []string{"None", "Basic", "Premium", "PremiumPlus", "FutureTier"} {
			caps := socialidentity.XVerifiedAccountLimits("read-write", &subscription)
			encoded, err := json.Marshal(socialidentity.Capabilities{Version: 1, X: &caps})
			if err != nil {
				t.Fatal(err)
			}
			w.exec(t, `UPDATE "Integration" SET "verifiedCapabilities"=$2 WHERE id=$1`, "x-premium-"+w.id, string(encoded))
			for _, kind := range []string{"standard", "article"} {
				d := draft(ContentDraftInput{SocialSetID: premiumSet.ID, Kind: kind})
				targets := target(strings.Repeat("a", 281), premium)
				allowed := caps.LongPostMaxWeightedCharacters != nil
				if kind == "article" {
					targets[0].Options = &postoptions.PublishOptions{ArticleTitle: "Verified eligibility"}
					allowed = caps.Articles != nil && *caps.Articles
				}
				// Each subscription posts the same long text on purpose: a confirmed repeat.
				_, err := repo.ScheduleContentDraft(ctx, owner, d.ID, ScheduleContentDraftInput{PublishNow: true, Targets: targets, Version: 1, ConfirmDuplicate: true})
				if allowed && err != nil || !allowed && !errors.Is(err, publishing.ErrConflict) {
					t.Fatalf("%s %s allowed=%v: %v", subscription, kind, allowed, err)
				}
				if !allowed && len(posts(d.ID)) != 0 {
					t.Fatal("denied content created a scheduled post")
				}
			}
		}
	})

	t.Run("X validates media metadata on roots, replies, and article covers", func(t *testing.T) {
		assetIDs := map[string]string{}
		assets := map[string]struct {
			mime  string
			bytes int
		}{
			"png": {"image/png", 5_000_000}, "oversized": {"image/png", 20_000_001},
			"gif": {"image/gif", 15_000_000}, "video": {"video/mp4", 1_000}, "pdf": {"application/pdf", 100},
		}
		for name, info := range assets {
			id := cuid.New()
			assetIDs[name] = id
			w.exec(t, `INSERT INTO asset (id,"organizationId","objectKey","mediaType",bytes,status,width,height,"createdAt","updatedAt") VALUES ($1,$2,$3,$4,$5,'UPLOADED',1,1,now(),now())`,
				id, w.org, "org/"+w.org+"/"+name, info.mime, info.bytes)
		}
		for _, item := range []struct {
			name, kind      string
			selected, reply []string
			cover           string
			allowed         bool
		}{
			{name: "image exact bound", selected: []string{"png"}, allowed: true},
			{name: "GIF exact bound", selected: []string{"gif"}, allowed: true},
			{name: "oversized image", selected: []string{"oversized"}},
			{name: "mixed GIF", selected: []string{"gif", "png"}},
			{name: "unsupported PDF", selected: []string{"pdf"}},
			{name: "unknown video entitlement", selected: []string{"video"}},
			{name: "oversized reply", reply: []string{"oversized"}},
			{name: "article GIF", kind: "article", selected: []string{"gif"}},
			{name: "article invalid cover", kind: "article", cover: "pdf"},
			{name: "article image cover", kind: "article", cover: "png", allowed: true},
		} {
			draftInput := ContentDraftInput{Kind: item.kind}
			channel := x
			if item.kind == "article" {
				draftInput.SocialSetID, channel = premiumSet.ID, premium
			}
			d := draft(draftInput)
			targets := target("Media selection", channel)
			for _, name := range item.selected {
				targets[0].AssetIDs = append(targets[0].AssetIDs, assetIDs[name])
			}
			for _, name := range item.reply {
				targets[0].Replies = append(targets[0].Replies, thread.Reply{Caption: "Reply", AssetIDs: []string{assetIDs[name]}})
			}
			if item.kind == "article" {
				targets[0].Options = &postoptions.PublishOptions{ArticleTitle: "Title"}
			}
			if item.cover != "" {
				targets[0].Options.ArticleCoverAssetID = assetIDs[item.cover]
			}
			_, err := repo.ScheduleContentDraft(ctx, owner, d.ID, ScheduleContentDraftInput{PublishNow: true, Targets: targets, Version: 1})
			if item.allowed && err != nil || !item.allowed && !errors.Is(err, publishing.ErrConflict) {
				t.Fatalf("%s allowed=%v: %v", item.name, item.allowed, err)
			}
			if !item.allowed && len(posts(d.ID)) != 0 {
				t.Fatal("invalid media created a scheduled post")
			}
		}
	})

	t.Run("a failed destination is retried alone, once; an unknown one is reconciled first", func(t *testing.T) {
		d := draft(ContentDraftInput{})
		result, err := repo.ScheduleContentDraft(ctx, owner, d.ID, ScheduleContentDraftInput{PublishNow: true,
			Targets: append(target("To X", x), target("To LinkedIn", linkedin)...), Version: 1})
		if err != nil {
			t.Fatal(err)
		}
		failed, unknown := result.Posts[0].ID, result.Posts[1].ID
		w.exec(t, `UPDATE scheduled_post SET status='FAILED' WHERE id=$1`, failed)
		w.exec(t, `UPDATE scheduled_post SET status='UNKNOWN_DELIVERY',"failureCode"='UNKNOWN_DELIVERY' WHERE id=$1`, unknown)
		retried, err := repo.RetryContentDraftPost(ctx, owner, failed)
		if err != nil || retried.Post.ChannelConnectionID != x || retried.Post.Status != "SCHEDULED" {
			t.Fatalf("retried=%+v err=%v", retried, err)
		}
		// The retry keeps the zone, so it reads the same time as the post it replaces.
		if optionalText(retried.Post.ScheduleTimeZone) == "" || optionalText(retried.Post.ScheduleTimeZone) != optionalText(result.Posts[0].ScheduleTimeZone) {
			t.Fatalf("the retry lost its time zone: %v", retried.Post.ScheduleTimeZone)
		}
		// The retry keeps the brand, so its failure can link to the account.
		if optionalText(retried.Post.SocialSetID) != optionalText(result.Posts[0].SocialSetID) || retried.Post.SocialSetID == nil {
			t.Fatalf("the retry lost its social set: %v", retried.Post.SocialSetID)
		}
		if _, err := repo.RetryContentDraftPost(ctx, owner, failed); !errors.Is(err, publishing.ErrConflict) {
			t.Fatalf("a second click retried again: %v", err)
		}
		// A failed retry is the one to retry: the replaced original is history.
		w.exec(t, `UPDATE scheduled_post SET status='FAILED' WHERE id=$1`, retried.Post.ID)
		if _, err := repo.RetryContentDraftPost(ctx, owner, failed); !errors.Is(err, publishing.ErrConflict) {
			t.Fatalf("a replaced failure was retried, which could publish twice: %v", err)
		}
		second, err := repo.RetryContentDraftPost(ctx, owner, retried.Post.ID)
		if err != nil {
			t.Fatalf("the newest failure cannot be retried: %v", err)
		}
		w.exec(t, `UPDATE scheduled_post SET status='CANCELLED' WHERE id=$1`, second.Post.ID)
		if _, err := repo.RetryContentDraftPost(ctx, owner, unknown); !errors.Is(err, publishing.ErrConflict) {
			t.Fatalf("an unknown outcome was retried blindly: %v", err)
		}
		if _, err := repo.ReconcileContentDraftPost(ctx, owner, unknown, ReconcileInput{Live: true, URL: "https://example.com/nope"}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("a URL from elsewhere: %v", err)
		}
		w.db.Client.WebhookSubscription.Create().SetID("hook_" + w.org).SetOrganizationID(w.org).SetName("Hook").
			SetURL("https://hooks.example.test/shots").SetEvents([]string{webhooks.DraftPublished}).SetEncryptedSecret("unused").SaveX(testFixtureCtx(ctx))
		t.Cleanup(func() { w.exec(t, `DELETE FROM webhook_subscription WHERE id=$1`, "hook_"+w.org) })
		published := func(draftID string) []*ent.OutboxEvent {
			return w.db.Client.OutboxEvent.Query().Where(outboxevent.OrganizationID(w.org),
				outboxevent.Type("webhook."+webhooks.DraftPublished), outboxevent.AggregateID(draftID)).AllX(testFixtureCtx(ctx))
		}
		live, err := repo.ReconcileContentDraftPost(ctx, owner, unknown, ReconcileInput{Live: true,
			URL: "https://www.linkedin.com/feed/update/urn:li:share:7100000000000000000/"})
		if err != nil || live.Status != "PUBLISHED" || live.URL == nil || live.FailureCode != nil {
			t.Fatalf("live=%+v err=%v", live, err)
		}
		// A post a person confirmed live notifies subscribers as the worker would.
		events := published(d.ID)
		if len(events) != 1 {
			t.Fatalf("%d draft.published events for the reconciled post, want 1", len(events))
		}
		data, _ := events[0].Payload["data"].(map[string]any)
		if post, _ := data["post"].(map[string]any); post["id"] != unknown || post["remotePostId"] != "urn:li:share:7100000000000000000" ||
			post["url"] != "https://www.linkedin.com/feed/update/urn:li:share:7100000000000000000" {
			t.Fatalf("event data %+v", data)
		}
		other := draft(ContentDraftInput{})
		again, err := repo.ScheduleContentDraft(ctx, owner, other.ID, ScheduleContentDraftInput{PublishNow: true, Targets: target("Unknown", x), Version: 1})
		if err != nil {
			t.Fatal(err)
		}
		w.exec(t, `UPDATE scheduled_post SET status='UNKNOWN_DELIVERY',"failureCode"='UNKNOWN_DELIVERY' WHERE id=$1`, again.Posts[0].ID)
		notLive, err := repo.ReconcileContentDraftPost(ctx, owner, again.Posts[0].ID, ReconcileInput{Live: false})
		if err != nil || notLive.Status != "FAILED" || notLive.FailureCode == nil || *notLive.FailureCode != publishing.FailureNotLive {
			t.Fatalf("not live=%+v err=%v", notLive, err)
		}
		if events := published(other.ID); len(events) != 0 {
			t.Fatalf("a post reconciled as not live emitted %d draft.published events", len(events))
		}
		retriedAgain, err := repo.RetryContentDraftPost(ctx, owner, again.Posts[0].ID)
		if err != nil {
			t.Fatalf("a post reconciled as not live cannot be retried: %v", err)
		}
		// Confirmed live without its URL: subscribers hear of it with no remote id.
		w.exec(t, `UPDATE scheduled_post SET status='UNKNOWN_DELIVERY',"failureCode"='UNKNOWN_DELIVERY' WHERE id=$1`, retriedAgain.Post.ID)
		if _, err := repo.ReconcileContentDraftPost(ctx, owner, retriedAgain.Post.ID, ReconcileInput{Live: true}); err != nil {
			t.Fatal(err)
		}
		if events = published(other.ID); len(events) != 1 {
			t.Fatalf("%d draft.published events for the post confirmed live without a URL, want 1", len(events))
		}
		data, _ = events[0].Payload["data"].(map[string]any)
		if post, _ := data["post"].(map[string]any); post["id"] != retriedAgain.Post.ID || post["remotePostId"] != nil || post["url"] != nil {
			t.Fatalf("event data %+v", data)
		}
		if n, err := w.db.Client.ScheduledPost.Query().Where(scheduledpost.ContentDraftID(d.ID)).Count(testFixtureCtx(ctx)); err != nil || n != 4 {
			t.Fatalf("the draft has %d posts, want the two and two retries: %v", n, err)
		}
	})

	t.Run("video reconciliation retains native identity and a usable receipt without republishing", func(t *testing.T) {
		w.addMember(t, "viewer", "viewer")
		for _, item := range []struct {
			platform, inputURL, canonicalURL, remoteID, visibility string
			options                                                postoptions.PublishOptions
			invalidURLs                                            []string
		}{
			{"tiktok", "https://www.tiktok.com/@canary/video/7704057968177761550?share=discarded", "https://www.tiktok.com/@canary/video/7704057968177761550", "7704057968177761550", "SELF_ONLY",
				postoptions.PublishOptions{TikTok: &postoptions.TikTokOptions{Privacy: "SELF_ONLY", Consent: true}},
				[]string{"", "https://example.com/@canary/video/7704057968177761550", "https://www.tiktok.com.evil.test/@canary/video/7704057968177761550", "https://www.tiktok.com/@canary", "https://www.tiktok.com/@other/video/7704057968177761550", "https://www.tiktok.com/@canary/video/v_pub_session", "https://user@www.tiktok.com/@canary/video/7704057968177761550", "https://www.tiktok.com/@canary/video/7704057968177761550/extra", "http://www.tiktok.com/@canary/video/7704057968177761550"}},
			{"youtube", "https://youtu.be/abcdefghijk?share=discarded", "https://www.youtube.com/watch?v=abcdefghijk", "abcdefghijk", "private",
				postoptions.PublishOptions{YouTube: &postoptions.YouTubeOptions{Privacy: "private"}},
				[]string{"", "https://example.com/watch?v=abcdefghijk", "https://www.youtube.com/@canary", "https://www.youtube.com/watch?v=bad", "https://user@www.youtube.com/watch?v=abcdefghijk"}},
		} {
			t.Run(item.platform, func(t *testing.T) {
				connection := connect(item.platform, "reconcile-"+item.platform+"-"+w.id, nil)
				if err := w.db.Client.ChannelConnection.UpdateOneID(connection).SetHandle("@canary").Exec(testFixtureCtx(ctx)); err != nil {
					t.Fatal(err)
				}
				d := draft(ContentDraftInput{})
				post, err := w.db.Client.ScheduledPost.Create().SetID(cuid.New()).SetOrganizationID(w.org).
					SetContentDraftID(d.ID).SetChannelConnectionID(connection).SetScheduledFor(time.Now().UTC()).
					SetStatus(scheduledpost.StatusUNKNOWN_DELIVERY).SetCaption("Reconciliation canary").SetIdempotencyKey(cuid.New()).
					SetFailureCode(publishing.FailureUnknownDelivery).SetPublishOptions(item.options).
					SetThreadProgress(postoptions.ThreadProgress{Total: 1}).Save(testFixtureCtx(ctx))
				if err != nil {
					t.Fatal(err)
				}
				for _, badURL := range item.invalidURLs {
					if _, err := repo.ReconcileContentDraftPost(ctx, owner, post.ID, ReconcileInput{Live: true, URL: badURL}); !errors.Is(err, ErrInvalidInput) {
						t.Fatalf("accepted invalid %s URL %q: %v", item.platform, badURL, err)
					}
				}
				if _, err := repo.ReconcileContentDraftPost(ctx, w.actor("viewer"), post.ID, ReconcileInput{Live: true, URL: item.inputURL}); err == nil {
					t.Fatal("viewer reconciled publication")
				}
				live, err := repo.ReconcileContentDraftPost(ctx, owner, post.ID, ReconcileInput{Live: true, URL: item.inputURL})
				if err != nil || live.Status != "PUBLISHED" || live.URL == nil || *live.URL != item.canonicalURL || live.FailureCode != nil {
					t.Fatalf("live=%+v err=%v", live, err)
				}
				stored, err := w.db.Client.ScheduledPost.Get(testFixtureCtx(ctx), post.ID)
				if err != nil {
					t.Fatal(err)
				}
				receipt := stored.ThreadProgress.Publication
				if stored.RemotePostID == nil || *stored.RemotePostID != item.remoteID || receipt == nil || receipt.RemoteID != item.remoteID || receipt.URL != item.canonicalURL || receipt.Visibility != item.visibility || stored.ThreadProgress.Total != 1 {
					t.Fatalf("incorrect persisted identity: %+v", stored)
				}
				if _, err := repo.ReconcileContentDraftPost(ctx, owner, post.ID, ReconcileInput{Live: true, URL: item.inputURL}); !errors.Is(err, publishing.ErrConflict) {
					t.Fatalf("duplicate reconciliation: %v", err)
				}
				if _, err := repo.RetryContentDraftPost(ctx, owner, post.ID); !errors.Is(err, publishing.ErrConflict) {
					t.Fatalf("reconciled video retried: %v", err)
				}
				if count := w.db.Client.ScheduledPost.Query().Where(scheduledpost.ContentDraftID(d.ID)).CountX(testFixtureCtx(ctx)); count != 1 {
					t.Fatalf("created %d posts", count)
				}
			})
		}
	})

	// A confirmed post's link reaches webhook subscribers, so it must be a post
	// on its own platform, never an arbitrary page or a link with credentials.
	t.Run("a live post's link must point at its own platform", func(t *testing.T) {
		for _, item := range []struct {
			platform, handle, link, remoteID, liveURL string
			invalid                                   []string
		}{
			// Stored without its tracking query or fragment, in canonical form.
			{"threads", "@canary", "HTTPS://WWW.Threads.com/@canary/post/C8abc?igsh=share#top", "https://www.threads.com/@canary/post/C8abc", "https://www.threads.com/@canary/post/C8abc",
				[]string{"https://example.com/@canary/post/C8abc", "https://www.threads.net.evil.test/@canary/post/C8abc", "https://evilthreads.net/@canary/post/C8abc",
					"https://user:pw@www.threads.net/@canary/post/C8abc", "http://www.threads.net/@canary/post/C8abc", "https://www.threads.net:8443/@canary/post/C8abc",
					"https://[::ffff:169.254.169.254%25.threads.net]/@canary/post/C8abc", "https://l.threads.com/?u=https://evil.test", "https://www.threads.net/",
					"https://www.threads.net/@someone/post/C8abc", `https://www.threads.net/@canary/post/C8abc"><svg>`}},
			{"instagram-standalone", "", "https://www.instagram.com/reel/C8abc/?igsh=share", "https://www.instagram.com/reel/C8abc/", "",
				[]string{"https://instagram.com.evil.test/p/C8abc/", "https://user@www.instagram.com/p/C8abc/", "https://l.instagram.com/?u=https://evil.test",
					"https://www.instagram.com/accounts/login/"}},
			// The query is the post's address here, so it stays.
			{"facebook", "", "https://www.facebook.com/permalink.php?story_fbid=1&id=2", "https://www.facebook.com/permalink.php?story_fbid=1&id=2", "",
				[]string{"https://facebook.evil.test/permalink.php?story_fbid=1&id=2", "https://l.facebook.com/l.php?u=https://evil.test", "https://www.facebook.com/l.php?u=https://evil.test"}},
			{"pinterest", "", "https://www.pinterest.com/pin/123/", "https://www.pinterest.com/pin/123/", "", []string{"https://example.com/pin/123/", "https://www.pinterest.com/canary/"}},
			{"gmb", "", "https://local.google.com/place?id=1&use=posts&lpsid=2", "https://local.google.com/place?id=1&use=posts&lpsid=2", "",
				[]string{"https://www.google.com/url?q=https://evil.test"}},
			{"bluesky", "canary.bsky.social", "https://bsky.app/profile/canary.bsky.social/post/3kabc", "at://canary.bsky.social/app.bsky.feed.post/3kabc", "https://bsky.app/profile/canary.bsky.social/post/3kabc",
				[]string{"https://example.com/profile/canary.bsky.social/post/3kabc", "https://bsky.app/profile/canary.bsky.social", "https://bsky.app/profile/someone.bsky.social/post/3kabc", "at://did:plc:abcdefghijklmnopqrstuvwx/app.bsky.feed.post/3kabc"}},
			{"mastodon", "", "HTTPS://mastodon.social/@canary/112233", "https://mastodon.social/@canary/112233", "https://mastodon.social/@canary/112233",
				[]string{"https://mastodon.social/about", "https://user@mastodon.social/@canary/112233", "https://mastodon.social/@canary/112233?ref=x"}},
			// Legacy names of a platform take its rules.
			{"mastodon-custom", "", "https://fixture.social/@canary/112233", "https://fixture.social/@canary/112233", "", []string{"https://example.com/about"}},
			{"twitter", "@canary", "https://x.com/canary/status/1234567890", "1234567890", "", []string{"https://x.com/canary", "https://example.com/status/112", "https://x.com/other/status/789", "https://user@x.com/canary/status/112", "https://x.com/canary/status/123/extra"}},
			{"linkedin-page", "", "https://www.linkedin.com/feed/update/urn:li:share:912/", "urn:li:share:912", "", []string{"https://example.com/feed/update/urn:li:share:912", "https://user@linkedin.com/feed/update/urn:li:share:912", "https://linkedin.com/search?q=urn:li:share:912", "https://linkedin.com.evil.test/feed/update/urn:li:share:912"}},
		} {
			t.Run(item.platform, func(t *testing.T) {
				connection := connect(item.platform, "link-"+item.platform+"-"+w.id, nil)
				if item.handle != "" {
					w.db.Client.ChannelConnection.UpdateOneID(connection).SetHandle(item.handle).ExecX(testFixtureCtx(ctx))
				}
				post := w.db.Client.ScheduledPost.Create().SetID(cuid.New()).SetOrganizationID(w.org).
					SetContentDraftID(draft(ContentDraftInput{}).ID).SetChannelConnectionID(connection).
					SetScheduledFor(time.Now().UTC()).SetStatus(scheduledpost.StatusUNKNOWN_DELIVERY).SetCaption("Link canary").
					SetIdempotencyKey(cuid.New()).SetFailureCode(publishing.FailureUnknownDelivery).SaveX(testFixtureCtx(ctx))
				for _, bad := range item.invalid {
					if _, err := repo.ReconcileContentDraftPost(ctx, owner, post.ID, ReconcileInput{Live: true, URL: bad}); !errors.Is(err, ErrInvalidInput) {
						t.Fatalf("accepted %q: %v", bad, err)
					}
				}
				live, err := repo.ReconcileContentDraftPost(ctx, owner, post.ID, ReconcileInput{Live: true, URL: item.link})
				if err != nil || item.liveURL != "" && (live.URL == nil || *live.URL != item.liveURL) {
					t.Fatalf("live=%+v err=%v", live, err)
				}
				if stored := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), post.ID); stored.RemotePostID == nil || *stored.RemotePostID != item.remoteID {
					t.Fatalf("stored remote id %v, want %q", stored.RemotePostID, item.remoteID)
				}
			})
		}
	})

	t.Run("verified Bluesky recovery requires the bound DID", func(t *testing.T) {
		external := "did-recovery-" + w.id
		connection := connect("bluesky", external, &premiumSet.ID)
		did := "did:plc:abcdefghijklmnopqrstuvwx"
		caps := socialidentity.BlueskyLexiconLimits()
		proof, e := json.Marshal(socialidentity.Capabilities{Version: 1, Bluesky: &caps})
		if e != nil {
			t.Fatal(e)
		}
		w.exec(t, `UPDATE "Integration" SET "internalId"=$2,"verifiedAccountKey"=$3,"verifiedAccountKind"='profile',"verifiedScopes"='["com.atproto.appPass"]',"verifiedCapabilities"=$4,"identityVerifiedAt"=now() WHERE id=$1`, external, did, "bluesky:"+did, string(proof))
		d := draft(ContentDraftInput{SocialSetID: premiumSet.ID, ChannelConnectionIDs: []string{connection}})
		post := w.db.Client.ScheduledPost.Create().SetID(cuid.New()).SetOrganizationID(w.org).SetSocialSetID(premiumSet.ID).
			SetContentDraftID(d.ID).SetChannelConnectionID(connection).SetScheduledFor(time.Now().UTC()).SetStatus(scheduledpost.StatusUNKNOWN_DELIVERY).
			SetCaption("Bluesky test").SetIdempotencyKey(cuid.New()).SetFailureCode(publishing.FailureUnknownDelivery).SaveX(testFixtureCtx(ctx))
		link := "at://" + did + "/app.bsky.feed.post/3kabc"
		if _, e = repo.ReconcileContentDraftPost(ctx, owner, post.ID, ReconcileInput{Live: true, URL: strings.Replace(link, did, "did:plc:bcdefghijklmnopqrstuvwxy", 1)}); !errors.Is(e, ErrInvalidInput) {
			t.Fatalf("accepted foreign DID: %v", e)
		}
		if _, e = repo.ReconcileContentDraftPost(ctx, owner, post.ID, ReconcileInput{Live: true, URL: link}); e != nil {
			t.Fatal(e)
		}
		if saved := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), post.ID); optionalText(saved.RemotePostID) != link {
			t.Fatalf("wrong DID: %v", saved.RemotePostID)
		}
	})

	t.Run("linked quote delivery and recovery", func(t *testing.T) {
		client, recorder := dbtest.NewRecordedClient(w.db)
		queue := publishing.NewRepository(client)
		finish := func(t *testing.T, id, receipt string) {
			t.Helper()
			row := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), id)
			run := "delivery-" + id
			if claimed, e := queue.Claim(ctx, id, run, row.ScheduledFor.Add(time.Minute)); e != nil || !claimed {
				t.Fatalf("claim=%v err=%v", claimed, e)
			}
			row = w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), id)
			attempt, e := queue.StartAttempt(ctx, row, run, 1)
			if e != nil {
				t.Fatal(e)
			}
			if receipt == "" {
				if e = queue.FailUnknown(ctx, id, run, 1, "lost receipt"); e != nil {
					t.Fatal(e)
				}
			} else {
				for i := 0; i < 2; i++ {
					if e = queue.Complete(ctx, row, attempt, receipt, run); e != nil {
						t.Fatalf("receipt %d: %v", i+1, e)
					}
				}
			}
		}
		t.Run("Threads quote rollout and edits", func(t *testing.T) {
			const gate = "PLATFORM_THREADS_QUOTES_ENABLED"
			conn := connect("threads", "threads-"+w.id, &premiumSet.ID)
			d := draft(ContentDraftInput{Title: "Threads quote", SocialSetID: premiumSet.ID, PrimaryPlatform: "threads", ChannelConnectionIDs: []string{conn}})
			in := CrossAccountQuoteInput{RootChannelConnectionID: conn, QuoteSocialSetID: premiumSet.ID, QuoteChannelConnectionID: conn, Caption: "Quoted text", DelayMinutes: 30, RequestKey: "threads-" + w.id}
			t.Setenv(gate, "false")
			if _, err := repo.CreateDraftQuote(ctx, owner, d.ID, in); err == nil {
				t.Error("legacy pollers could receive a Threads quote")
			}
			t.Setenv(gate, "true")
			q, err := repo.CreateDraftQuote(ctx, owner, d.ID, in)
			if err != nil {
				t.Fatal(err)
			}
			scheduled, err := repo.ScheduleContentDraft(ctx, owner, d.ID, ScheduleContentDraftInput{Version: d.Version, ScheduledFor: time.Now().Add(time.Hour), Targets: target("Source for Threads quote", conn)})
			if err != nil {
				t.Fatal(err)
			}
			const receipt = "12345"
			t.Setenv(gate, "false")
			finish(t, scheduled.Posts[0].ID, receipt)
			get := func() *ent.CrossAccountQuote { return w.db.Client.CrossAccountQuote.GetX(testFixtureCtx(ctx), q.ID) }
			if row := get(); row.Status != "WAITING" || row.ChildScheduledPostID != nil {
				t.Errorf("disabled quote materialized as %s", row.Status)
			}
			t.Setenv(gate, "true")
			links, err := repo.ListDraftQuotes(ctx, owner, d.ID)
			if err != nil || len(links) != 1 || links[0].Reconfirmation == nil || links[0].Reconfirmation.Target != receipt {
				t.Errorf("missing recovery for pending Threads quote: %+v %v", links, err)
			}
			in.ReconfirmQuoteID, in.ConfirmedTarget = q.ID, receipt
			if _, err := repo.CreateDraftQuote(ctx, owner, d.ID, in); err != nil {
				t.Fatal(err)
			}
			link := get()
			if link.ChildScheduledPostID == nil {
				t.Fatal("no child after review")
			}
			readChild := func() *ent.ScheduledPost {
				return w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), *link.ChildScheduledPostID)
			}
			child := readChild()
			quoted := w.db.Client.ContentDraft.GetX(testFixtureCtx(ctx), *child.ContentDraftID)
			image := cuid.New()
			w.exec(t, `INSERT INTO asset (id,"organizationId","objectKey","mediaType",bytes,status,width,height,"createdAt","updatedAt") VALUES ($1,$2,$3,'image/png',68,'UPLOADED',800,800,now(),now())`, image, w.org, "org/"+w.org+"/threads.png")
			for _, edit := range []string{"media", "poll", "disabled", "text"} {
				t.Run(edit, func(t *testing.T) {
					if edit == "disabled" {
						t.Setenv(gate, "false")
					}
					item := ContentDraftScheduleTarget{Caption: "Edited quote", ChannelConnectionID: conn, Options: &postoptions.PublishOptions{QuoteRemoteID: receipt}}
					switch edit {
					case "media":
						item.AssetIDs = []string{image}
					case "poll":
						item.Poll = &postoptions.Poll{Options: []string{"Yes", "No"}}
					}
					res, err := repo.ScheduleContentDraft(ctx, owner, quoted.ID, ScheduleContentDraftInput{Version: quoted.Version, ScheduledFor: time.Now().Add(2 * time.Hour), Targets: []ContentDraftScheduleTarget{item}})
					if edit == "text" {
						if err != nil {
							t.Fatal(err)
						}
						saved := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), res.Posts[0].ID)
						if saved.Status != "SCHEDULED" || saved.PublishOptions.QuoteRemoteID != receipt || saved.Caption != item.Caption {
							t.Error("lost quote after editing text")
						}
						return
					}
					if err == nil || !strings.Contains(err.Error(), "Threads quote") {
						t.Errorf("unsafe edit result: %v", err)
					}
					if current := readChild(); current.Status != "SCHEDULED" || current.Caption != child.Caption || current.PublishOptions.QuoteRemoteID != receipt || !current.ScheduledFor.Equal(child.ScheduledFor) {
						t.Error("edit cancelled or replaced the original quote")
					}
				})
			}
		})
		const remote = "urn:li:share:7100000000000123456"
		const liveURL = "https://www.linkedin.com/feed/update/" + remote + "/"
		for _, operation := range []string{"restore", "manual", "legacy", "old-worker", "child-live", "child-retry", "child-unschedule", "cancel-source", "cancel-child", "large-receipt", "large-detach", "large-remove", "large-race", "profile-lock", "remove-lock-order", "remove-pending-source", "remove-pending-destination", "remove-after-receipt", "remove-busy", "delete-profile", "revoke-stalled", "revoke-before-attempt", "revoke-before-submit", "remove-retry", "remove-during-receipt", "legacy-move", "legacy-retry", "direct-move", "direct-swap",
			"delete-held", "delete-scheduled", "delete-claimed", "delete-failed", "delete-stalled", "delete-rate-limit", "delete-ambiguous", "delete-old-retry", "remove-account", "reschedule", "change-text", "change-target"} {
			t.Run(operation, func(t *testing.T) {
				source := draft(ContentDraftInput{Title: "Linked quote " + operation, PrimaryPlatform: "linkedin", ChannelConnectionIDs: []string{linkedin, x}})
				in := CrossAccountQuoteInput{
					RootChannelConnectionID: linkedin, QuoteSocialSetID: premiumSet.ID, QuoteChannelConnectionID: premiumLinkedIn,
					Caption: "Reaction " + operation, DelayMinutes: 30, RequestKey: "link-" + operation + "-" + w.id,
				}
				if operation == "remove-busy" || operation == "delete-profile" || operation == "revoke-stalled" || operation == "revoke-before-attempt" || operation == "revoke-before-submit" || operation == "remove-retry" || operation == "remove-pending-source" || operation == "remove-after-receipt" || operation == "remove-lock-order" {
					set, err := repo.CreateSocialSet(ctx, owner, SocialSetInput{Name: "Source " + operation})
					if err != nil {
						t.Fatal(err)
					}
					in.RootChannelConnectionID = connect("linkedin", "li-source-"+operation+w.id, &set.ID)
					source = draft(ContentDraftInput{Title: "Source " + operation, SocialSetID: set.ID, PrimaryPlatform: "linkedin", ChannelConnectionIDs: []string{in.RootChannelConnectionID}})
				}
				if operation == "profile-lock" {
					saved, err := repo.ScheduleContentDraft(ctx, owner, source.ID, ScheduleContentDraftInput{Version: source.Version, ScheduledFor: time.Now().Add(4 * time.Hour), Targets: target("Check profile lock", linkedin)})
					if err != nil {
						t.Fatal(err)
					}
					in.QuoteSocialSetID, in.QuoteChannelConnectionID = *saved.Draft.SocialSetID, linkedin
					assertPostUnlocked(t, w, `SELECT pg_backend_pid() FROM social_set WHERE id=$1 AND "organizationId"=$2 FOR UPDATE`, in.QuoteSocialSetID, saved.Posts[0].ID, func(ctx context.Context) error {
						_, err := repo.CreateDraftQuote(ctx, owner, source.ID, in)
						return err
					})
					return
				}
				if operation == "remove-account" || operation == "large-remove" || operation == "large-race" || operation == "remove-pending-destination" || operation == "remove-during-receipt" {
					set, e := repo.CreateSocialSet(ctx, owner, SocialSetInput{Name: "Removing " + operation})
					if e != nil {
						t.Fatal(e)
					}
					in.QuoteSocialSetID = set.ID
					in.QuoteChannelConnectionID = connect("linkedin", "li-removing-"+operation+w.id, &set.ID)
				}
				q, e := repo.CreateDraftQuote(ctx, owner, source.ID, in)
				if e != nil {
					t.Fatal(e)
				}
				read := func() CrossAccountQuoteRecord {
					t.Helper()
					quotes, e := repo.ListDraftQuotes(ctx, owner, source.ID)
					if e != nil || len(quotes) != 1 || quotes[0].ID != q.ID {
						t.Fatalf("quotes=%+v err=%v", quotes, e)
					}
					return quotes[0]
				}
				version := source.Version
				schedule := func(channels ...string) string {
					t.Helper()
					targets := []ContentDraftScheduleTarget{}
					for _, channel := range channels {
						targets = append(targets, target("Source "+operation+" "+channel, channel)...)
					}
					saved, e := repo.ScheduleContentDraft(ctx, owner, source.ID, ScheduleContentDraftInput{Version: version, ScheduledFor: time.Now().Add(4 * time.Hour), Targets: targets, ConfirmDuplicate: true})
					if e != nil {
						t.Fatal(e)
					}
					version = saved.Draft.Version
					return saved.Posts[0].ID
				}
				switch operation {
				case "remove-busy", "delete-profile", "revoke-stalled", "revoke-before-attempt", "revoke-before-submit", "remove-retry":
					finish(t, schedule(in.RootChannelConnectionID), remote)
					childID := optionalText(read().ChildScheduledPostID)
					child := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), childID)
					conn := w.db.Client.ChannelConnection.GetX(testFixtureCtx(ctx), in.RootChannelConnectionID)
					if operation == "delete-profile" {
						result, err := repo.DeleteSocialSet(ctx, owner, *conn.SocialSetID, "Source "+operation)
						if err != nil || len(result.CancelledPostIDs) != 1 || result.CancelledPostIDs[0] != childID {
							t.Fatalf("deleted profile left linked queue: %+v %v", result, err)
						}
					} else {
						if ok, err := queue.Claim(ctx, childID, "busy", child.ScheduledFor.Add(time.Minute)); !ok || err != nil {
							t.Fatalf("claim=%v %v", ok, err)
						}
						if operation == "remove-busy" {
							if _, err := repo.RemoveChannelAccount(ctx, owner, conn.ID); err == nil {
								t.Fatal("removed source with a claimed child")
							}
							if w.db.Client.ChannelConnection.GetX(testFixtureCtx(ctx), conn.ID).Status != "ACTIVE" {
								t.Fatal("removal did not roll back")
							}
							return
						}
						if operation == "remove-retry" {
							if err := queue.FailUnsent(ctx, child, publishing.FailureMediaUnavailable, "busy"); err != nil {
								t.Fatal(err)
							}
							err := whileBlocked(t, w, `SELECT pg_backend_pid() FROM scheduled_post WHERE id=$1 AND "organizationId"=$2 FOR UPDATE`, read().RootScheduledPostID, func(ctx context.Context) error {
								_, err := repo.RemoveChannelAccount(ctx, owner, conn.ID)
								return err
							}, func(ctx context.Context, tx *sql.Tx) {
								// Commit the replacement while the retry owns the published source.
								if _, err := tx.ExecContext(ctx, `UPDATE scheduled_post SET status='SCHEDULED',"triggerRunId"=NULL WHERE id=$1 AND "organizationId"=$2 AND status='FAILED'`, childID, w.org); err != nil {
									t.Fatal(err)
								}
								if _, err := tx.ExecContext(ctx, `UPDATE cross_account_quote SET status='SCHEDULED' WHERE id=$1 AND "organizationId"=$2`, q.ID, w.org); err != nil {
									t.Fatal(err)
								}
								if err := tx.Commit(); err != nil {
									t.Fatal(err)
								}
							})
							if err != nil {
								t.Fatal(err)
							}
							if claimed, err := queue.Claim(ctx, childID, "withdrawn", child.ScheduledFor.Add(time.Hour)); err != nil || claimed {
								t.Fatalf("retry remained claimable: %t %v", claimed, err)
							}
							return
						}
						activities := temporalpublishing.NewActivities(queue, withdrawnQuoteProvider{})
						job := temporalpublishing.PreparedPublication{OrganizationID: w.org, PostID: childID, Platform: "linkedin"}
						var begun temporalpublishing.BeginResult
						if operation == "revoke-before-submit" {
							var err error
							begun, err = activities.Begin(ctx, temporalpublishing.BeginInput{Job: job, AttemptNumber: 1, RunID: "busy"})
							if err != nil {
								t.Fatal(err)
							}
						}
						if _, err := repo.RevokeProviderConnections(ctx, []string{conn.ExternalAccountID}, "test"); err != nil {
							t.Fatal(err)
						}
						if operation == "revoke-before-submit" {
							result, err := activities.Submit(ctx, temporalpublishing.SubmitInput{Job: job})
							if err != nil || result.Outcome != temporalpublishing.OutcomeFailed || result.FailureCode != publishing.FailureAccountUnavailable {
								t.Fatalf("revoked submission: %+v %v", result, err)
							}
							if err := queue.Fail(ctx, child, publishing.Attempt{ID: begun.AttemptID, Number: begun.AttemptNumber}, result.FailureCode, nil, "busy"); err != nil {
								t.Fatal(err)
							}
							saved := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), childID)
							if saved.Status != "FAILED" || saved.RemotePostID != nil || optionalText(saved.FailureCode) != publishing.FailureAccountUnavailable {
								t.Fatalf("revoked send recorded as %s", saved.Status)
							}
							return
						}
						if operation == "revoke-before-attempt" {
							if _, err := queue.StartAttempt(ctx, child, "busy", 1); !errors.Is(err, publishing.ErrInvalidState) {
								t.Fatalf("started after revocation: %v", err)
							}
						}
						if outcome, err := queue.ReleaseStalled(ctx, childID, "busy"); err != nil || outcome != "cancelled" {
							t.Fatalf("revoked child recovered as %s: %v", outcome, err)
						}
					}
					if w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), childID).Status != "CANCELLED" || w.db.Client.ContentDraft.GetX(testFixtureCtx(ctx), *child.ContentDraftID).Status != "draft" {
						t.Fatal("quote not cancelled and reopened")
					}
					return
				case "remove-lock-order":
					root := schedule(in.RootChannelConnectionID)
					err := whileBlocked(t, w, `SELECT pg_backend_pid() FROM scheduled_post WHERE id=$1 AND "organizationId"=$2 FOR UPDATE`, root, func(ctx context.Context) error {
						_, err := repo.RemoveChannelAccount(ctx, owner, in.RootChannelConnectionID)
						return err
					}, func(ctx context.Context, tx *sql.Tx) {
						var id string
						if err := tx.QueryRowContext(ctx, `SELECT id FROM cross_account_quote WHERE id=$1 AND "organizationId"=$2 AND "rootScheduledPostId"=$3 FOR UPDATE NOWAIT`, q.ID, w.org, root).Scan(&id); err != nil {
							t.Errorf("account removal took the quote before its scheduled post: %v", err)
						}
					})
					if err != nil {
						t.Fatal(err)
					}
					post := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), root)
					link := w.db.Client.CrossAccountQuote.GetX(testFixtureCtx(ctx), q.ID)
					if post.Status != "CANCELLED" || link.Status != "CANCELLED" || link.ChildScheduledPostID != nil {
						t.Errorf("account removal left post=%s link=%s child=%v", post.Status, link.Status, link.ChildScheduledPostID)
					}
					return
				case "remove-pending-source", "remove-pending-destination", "remove-after-receipt":
					removing := in.RootChannelConnectionID
					if operation == "remove-pending-destination" {
						removing = in.QuoteChannelConnectionID
					}
					var child string
					if operation == "remove-after-receipt" {
						finish(t, schedule(in.RootChannelConnectionID), remote)
						child = optionalText(read().ChildScheduledPostID)
						if child == "" {
							t.Fatal("missing scheduled child")
						}
					}
					if operation == "remove-pending-destination" {
						_, e = repo.RemoveSocialSetAccount(ctx, owner, in.QuoteSocialSetID, removing)
					} else {
						_, e = repo.RemoveChannelAccount(ctx, owner, removing)
					}
					if e != nil {
						t.Fatal(e)
					}
					// OAuth reconnects an existing remote identity using the same row.
					w.exec(t, `UPDATE channel_connection SET status='ACTIVE' WHERE "organizationId"=$1 AND id=$2 AND status='DISABLED'`, w.org, removing)
					if child == "" {
						finish(t, schedule(in.RootChannelConnectionID), remote)
					}
					link := w.db.Client.CrossAccountQuote.GetX(testFixtureCtx(ctx), q.ID)
					if link.Status != "CANCELLED" || optionalText(link.ChildScheduledPostID) != child {
						t.Errorf("reconnected account retained %s consent or resumed a quote", link.Status)
					}
					if child != "" {
						post := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), child)
						if w.db.Client.ContentDraft.GetX(testFixtureCtx(ctx), *post.ContentDraftID).Status != "draft" {
							t.Error("cancelled quote draft still scheduled")
						}
						if claimed, err := queue.Claim(ctx, child, "removed-source", time.Now().Add(time.Hour)); err != nil || claimed {
							t.Errorf("claim after source disconnection=%v: %v", claimed, err)
						}
					}
					return
				case "remove-during-receipt":
					root := schedule(linkedin)
					if claimed, err := queue.Claim(ctx, root, "in-progress", time.Now().Add(5*time.Hour)); err != nil || !claimed {
						t.Fatalf("claim=%v: %v", claimed, err)
					}
					post := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), root)
					attempt, err := queue.StartAttempt(ctx, post, "in-progress", 1)
					if err != nil {
						t.Fatal(err)
					}
					// Mutate the account only once the receipt is waiting for the profile.
					err = whileBlocked(t, w, `SELECT pg_backend_pid() FROM social_set WHERE id=$1 AND "organizationId"=$2 FOR UPDATE`, in.QuoteSocialSetID, func(ctx context.Context) error {
						return queue.Complete(ctx, post, attempt, remote, "in-progress")
					}, func(ctx context.Context, tx *sql.Tx) {
						if _, err := tx.ExecContext(ctx, `UPDATE channel_connection SET status='DISABLED' WHERE "organizationId"=$1 AND id=$2`, w.org, in.QuoteChannelConnectionID); err != nil {
							t.Fatal(err)
						}
						if err := tx.Commit(); err != nil {
							t.Fatal(err)
						}
					})
					if err != nil {
						t.Fatal(err)
					}
					link := w.db.Client.CrossAccountQuote.GetX(testFixtureCtx(ctx), q.ID)
					if link.ChildScheduledPostID != nil || link.Status != "FAILED" {
						t.Errorf("receipt scheduled a disconnected destination: %s", link.Status)
					}
					if rootRow := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), root); rootRow.Status != "PUBLISHED" {
						t.Fatal("lost the source receipt")
					}
					return
				}
				if strings.HasPrefix(operation, "large-") {
					bounded := repo.withClient(client)
					// Exercise both the production 500-row limit and the PostgreSQL bind limit.
					size := 501
					if operation == "large-receipt" {
						size = 2400
					}
					w.exec(t, `INSERT INTO cross_account_quote
						(id,"organizationId","rootDraftId","rootChannelConnectionId","quoteSocialSetId","quoteChannelConnectionId",platform,caption,"delayMinutes","confirmedByUserId")
						SELECT id || '-' || i,"organizationId","rootDraftId","rootChannelConnectionId","quoteSocialSetId","quoteChannelConnectionId",platform,caption || '-' || i,"delayMinutes","confirmedByUserId"
						FROM cross_account_quote CROSS JOIN generate_series(2,$2) AS i WHERE id=$1`, q.ID, size)
					checkList := func(stage string, rows []CrossAccountQuoteRecord, err error) {
						t.Helper()
						seen := map[string]bool{}
						for _, link := range rows {
							seen[link.ID] = true
						}
						if err != nil || len(rows) != size || len(seen) != size {
							t.Errorf("%s listed %d unique links out of %d: %v", stage, len(seen), size, err)
						}
					}
					if operation == "large-receipt" {
						rows, err := bounded.ListDraftQuotes(ctx, owner, source.ID)
						checkList("draft", rows, err)
						drafts := []ContentDraftRecord{*source}
						if err := bounded.attachPlannedQuotes(ensureActorViewer(ctx, owner), owner, drafts, []string{in.QuoteSocialSetID}); err != nil || len(drafts[0].LinkedQuotes) != size {
							t.Errorf("planned %d of %d: %v", len(drafts[0].LinkedQuotes), size, err)
						}
					}
					recorder.Reset()
					var saved int
					var bulkSource string
					if operation == "large-detach" {
						if e := bounded.DeleteContentDraft(ctx, owner, source.ID); e != nil {
							t.Fatal(e)
						}
						e = w.db.SQL.QueryRowContext(ctx, `SELECT count(DISTINCT "plainText") FROM content_draft
							WHERE "organizationId"=$1 AND "socialSetId"=$2 AND title='Saved quote' AND "plainText" LIKE $3 AND status='draft'`, w.org, premiumSet.ID, in.Caption+"%").Scan(&saved)
					} else {
						root := schedule(linkedin, x)
						bulkSource = root
						if e := bounded.DeleteContentDraft(ctx, owner, source.ID); !errors.Is(e, publishing.ErrConflict) {
							t.Fatalf("deleted scheduled source: %v", e)
						}
						for _, stmt := range recorder.Snapshot() {
							if strings.Contains(stmt.Query, `INSERT INTO "content_draft"`) {
								t.Fatal("copied captions despite a scheduled reference")
							}
						}
						recorder.Reset()
						finish(t, root, remote)
						e = w.db.SQL.QueryRowContext(ctx, `SELECT count(DISTINCT c.id)
							FROM cross_account_quote q JOIN scheduled_post c ON c.id=q."childScheduledPostId"
							JOIN scheduled_post r ON r.id=q."rootScheduledPostId" JOIN content_draft d ON d.id=c."contentDraftId"
							WHERE r.id=$1 AND r.status='PUBLISHED' AND r."remotePostId"=$2 AND c."organizationId"=r."organizationId"
							AND q.status='SCHEDULED' AND c.status='SCHEDULED' AND d."plainText"=q.caption AND c.caption=q.caption
							AND c."channelConnectionId"=q."quoteChannelConnectionId" AND c."scheduledFor"=(r."publishedAt" AT TIME ZONE 'UTC')::timestamp(3)+interval '30 minutes'`, root, remote).Scan(&saved)
					}
					if e != nil || saved != size {
						t.Fatalf("preserved %d of %d quotes: %v", saved, size, e)
					}
					inserts := 0
					for _, stmt := range recorder.Snapshot() {
						if strings.Contains(stmt.Query, `INSERT INTO "content_draft"`) {
							inserts++
						}
					}
					if inserts == 0 || inserts > 10 {
						t.Fatalf("unexpected draft insert count for %d quotes: %d", size, inserts)
					}
					if operation == "large-detach" {
						w.exec(t, `UPDATE content_draft SET "plannedFor"=now() + interval '2 hours'
      WHERE "organizationId"=$1 AND "socialSetId"=$2 AND title='Saved quote' AND "plainText" LIKE $3`, w.org, premiumSet.ID, in.Caption+"%")
						drafts, err := bounded.ListPlannedContentDrafts(ctx, owner, time.Now(), time.Now().Add(3*time.Hour), premiumSet.ID)
						seen := map[string]bool{}
						for _, d := range drafts {
							if strings.HasPrefix(d.PlainText, in.Caption) {
								seen[d.ID] = true
							}
						}
						if err != nil || len(seen) != size {
							t.Fatalf("planned calendar returned %d of %d: %v", len(seen), size, err)
						}
						return
					}
					if operation == "large-race" {
						var first, last string
						if err := w.db.SQL.QueryRowContext(ctx, `SELECT min(id),max(id) FROM scheduled_post WHERE "organizationId"=$1 AND "channelConnectionId"=$2 AND status='SCHEDULED'`, w.org, in.QuoteChannelConnectionID).Scan(&first, &last); err != nil {
							t.Fatal(err)
						}
						err := whileBlocked(t, w, `SELECT pg_backend_pid() FROM scheduled_post WHERE id=$1 AND "organizationId"=$2 FOR UPDATE`, first, func(ctx context.Context) error {
							_, err := bounded.RemoveSocialSetAccount(ctx, owner, in.QuoteSocialSetID, in.QuoteChannelConnectionID)
							return err
						}, func(ctx context.Context, _ *sql.Tx) {
							if ok, err := queue.Claim(ctx, last, "race", time.Now().Add(time.Hour)); err != nil || !ok {
								t.Fatalf("concurrent claim=%t: %v", ok, err)
							}
						})
						if !errors.Is(err, publishing.ErrConflict) {
							t.Errorf("removal missed concurrent claim: %v", err)
						}
						var left int
						if err := w.db.SQL.QueryRowContext(ctx, `SELECT count(*) FROM scheduled_post p JOIN channel_connection c ON c.id=p."channelConnectionId" WHERE c.id=$1 AND c.status='ACTIVE' AND p.status='SCHEDULED'`, in.QuoteChannelConnectionID).Scan(&left); err != nil || left != size-1 {
							t.Fatalf("remaining scheduled on active account=%d: %v", left, err)
						}
						return
					}
					if operation == "large-remove" {
						for _, name := range []string{"first", "second", "disabled"} {
							drain := w.db.Client.AuditDrain.Create().SetID(cuid.New()).SetOrganizationID(w.org).
								SetName(name).SetEndpoint("https://logs.example/" + name).SetEnabled(name != "disabled").
								SetEncryptedSigningSecret("iv.tag.body").SaveX(testFixtureCtx(ctx))
							t.Cleanup(func() { w.db.Client.AuditDrain.UpdateOneID(drain.ID).SetEnabled(false).ExecX(testFixtureCtx(ctx)) })
						}
						recorder.Reset()
						removed, err := bounded.RemoveSocialSetAccount(ctx, owner, in.QuoteSocialSetID, in.QuoteChannelConnectionID)
						if err != nil {
							t.Fatal(err)
						}
						var events, deliveries int
						err = w.db.SQL.QueryRowContext(ctx, `SELECT count(DISTINCT p.id),count(d.id) FROM scheduled_post p
      JOIN audit_log a ON a."entityId"=p.id AND a."organizationId"=p."organizationId" AND a.action='post.cancelled'
      JOIN audit_outbox b ON b."auditLogId"=a.id JOIN audit_drain_delivery d ON d."outboxId"=b.id
      WHERE p."channelConnectionId"=$1 AND p."organizationId"=$2`, in.QuoteChannelConnectionID, w.org).Scan(&events, &deliveries)
						if err != nil || events != size || deliveries != size*2 {
							t.Fatalf("cancellation audits=%d deliveries=%d: %v", events, deliveries, err)
						}
						reads, writes := 0, 0
						for _, stmt := range recorder.Snapshot() {
							if strings.Contains(stmt.Query, `FROM "audit_drain"`) {
								reads++
							}
							if strings.Contains(stmt.Query, `INSERT INTO "audit_log"`) {
								writes++
							}
						}
						if reads < 1 || writes < 1 || reads > 4 || writes > 4 {
							t.Errorf("unbounded cancellation audits: %d drain reads, %d log inserts", reads, writes)
						}
						if len(removed.CancelledPostIDs) != size {
							t.Errorf("removed %d of %d posts", len(removed.CancelledPostIDs), size)
						}
						var active int
						if err := w.db.SQL.QueryRowContext(ctx, `SELECT count(*) FROM cross_account_quote q JOIN scheduled_post p ON p.id=q."childScheduledPostId" WHERE q."rootScheduledPostId"=$1 AND (q.status<>'CANCELLED' OR p.status<>'CANCELLED')`, bulkSource).Scan(&active); err != nil || active != 0 {
							t.Fatalf("%d active after removal: %v", active, err)
						}
						return
					}
					if bulkSource != "" {
						rows, err := bounded.ListDraftQuotes(ctx, owner, source.ID)
						checkList("published draft", rows, err)
						posts, err := bounded.ListCrossAccountQuotes(ctx, owner, bulkSource)
						checkList("published source", posts, err)
						calendar := []CalendarPost{{ContentDraftPost: ContentDraftPost{ID: bulkSource}, DraftID: source.ID}}
						if err := bounded.attachCalendarQuotes(ensureActorViewer(ctx, owner), owner, calendar, []string{in.QuoteSocialSetID}); err != nil || len(calendar[0].LinkedQuotes) != size {
							t.Errorf("calendar %d of %d: %v", len(calendar[0].LinkedQuotes), size, err)
						}
						public, err := bounded.ListContentDraftPostsBetween(ctx, owner, time.Now().Add(-time.Hour), time.Now().Add(12*time.Hour), "")
						if err != nil {
							t.Fatal(err)
						}
						children := map[string]bool{}
						for _, item := range public {
							if item.ID == bulkSource {
								for _, ref := range item.LinkedQuotes {
									if ref.ChildPostID != "" {
										children[ref.ChildPostID] = true
									}
								}
							}
						}
						if len(children) != size {
							t.Errorf("calendar returned %d of %d child references across %d posts", len(children), size, len(public))
						}
						if len(rows) > 500 {
							last := rows[len(rows)-1]
							if err := bounded.DeleteDraftQuote(ctx, owner, source.ID, last.ID); err != nil {
								t.Fatal(err)
							}
							if claimed, err := queue.Claim(ctx, optionalText(last.ChildScheduledPostID), "late", time.Now().Add(time.Hour)); err != nil || claimed {
								t.Fatalf("late link claim=%t: %v", claimed, err)
							}
						}
						if _, e := queue.PlanDeletion(ctx, w.org, bulkSource, owner.UserID); e != nil {
							t.Fatal(e)
						}
						var cancelled int
						e := w.db.SQL.QueryRowContext(ctx, `SELECT count(*) FROM cross_account_quote q
							JOIN scheduled_post p ON p.id=q."childScheduledPostId" JOIN content_draft d ON d.id=p."contentDraftId"
							WHERE q."rootScheduledPostId"=$1 AND q.status='CANCELLED' AND p.status='CANCELLED' AND d.status='draft'`,
							bulkSource).Scan(&cancelled)
						if e != nil || cancelled != size {
							t.Fatalf("cancelled %d of %d quotes: %v", cancelled, size, e)
						}
					}
					return
				}
				if operation == "direct-move" || operation == "direct-swap" {
					root := schedule(linkedin)
					var otherID string
					if operation == "direct-swap" {
						other := draft(ContentDraftInput{Title: "Other for swap", PrimaryPlatform: "linkedin", ChannelConnectionIDs: []string{linkedin}})
						saved, err := repo.ScheduleContentDraft(ctx, owner, other.ID, ScheduleContentDraftInput{Version: other.Version, ScheduledFor: time.Now().Add(6 * time.Hour), Targets: target("Second for swap", linkedin), ConfirmDuplicate: true})
						if err != nil {
							t.Fatal(err)
						}
						otherID = saved.Posts[0].ID
					}
					assertCancellationLockOrder(t, w, source.ID, root, func(ctx context.Context) error {
						if otherID != "" {
							_, err := repo.SwapContentDraftPosts(ctx, owner, root, otherID)
							return err
						}
						_, err := repo.MoveContentDraftPost(ctx, owner, root, time.Now().Add(5*time.Hour))
						return err
					})
					moved := read()
					if moved.RootScheduledPostID == "" || moved.RootScheduledPostID == root || moved.Status != "PENDING" {
						t.Fatalf("quote did not follow calendar edit: %+v", moved)
					}
					return
				}
				if operation == "cancel-source" {
					root := schedule(linkedin)
					assertCancellationLockOrder(t, w, source.ID, root, func(ctx context.Context) error {
						_, err := queue.CancelScheduledPost(ctx, publishing.Actor{Organization: w.org, UserID: owner.UserID, RequestID: owner.RequestID, Type: "USER"}, root)
						return err
					})
					if link := w.db.Client.CrossAccountQuote.GetX(testFixtureCtx(ctx), q.ID); link.Status != "CANCELLED" {
						t.Fatalf("pending link survived cancellation: %v", link.Status)
					}
					return
				}
				root := schedule(linkedin, x)
				if operation == "restore" {
					schedule(x)
					if removed := read(); removed.RootScheduledPostID != "" || removed.Status != "PENDING" {
						t.Fatalf("still linked to retired post: %+v", removed)
					}
					root = schedule(linkedin, x)
					if moved := read(); moved.RootScheduledPostID != root {
						t.Fatalf("did not rebind source: %+v", moved)
					}
				}
				if strings.HasPrefix(operation, "delete-") {
					if operation == "delete-held" {
						w.db.Client.CrossAccountQuote.UpdateOneID(q.ID).ClearConfirmedByUserID().ExecX(testFixtureCtx(ctx))
					}
					finish(t, root, remote)
					original := read()
					childID := optionalText(original.ChildScheduledPostID)
					if childID != "" && operation != "delete-scheduled" {
						if claimed, err := queue.Claim(ctx, childID, "claimed", time.Now().Add(time.Hour)); err != nil || !claimed {
							t.Fatalf("claim=%t err=%v", claimed, err)
						}
						if operation == "delete-failed" || operation == "delete-old-retry" {
							child := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), childID)
							if err := queue.FailUnsent(ctx, child, publishing.FailureMediaUnavailable, "claimed"); err != nil {
								t.Fatal(err)
							}
						}
					}
					var attempt publishing.Attempt
					if operation == "delete-ambiguous" || operation == "delete-rate-limit" {
						child := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), childID)
						attempt, e = queue.StartAttempt(ctx, child, "claimed", 1)
						if e != nil {
							t.Fatal(e)
						}
					}
					if operation == "delete-old-retry" {
						if _, err := repo.RetryContentDraftPost(ctx, owner, childID); err != nil {
							t.Fatal(err)
						}
					}
					for i := 0; i < 2; i++ {
						if _, e := queue.PlanDeletion(ctx, w.org, root, owner.UserID); e != nil {
							t.Fatal(e)
						}
					}
					if operation == "delete-claimed" {
						if child := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), childID); child.Status != scheduledpost.StatusPROCESSING {
							t.Fatalf("overwrote a claimed publication: %v", child.Status)
						}
						return
					}
					switch operation {
					case "delete-stalled", "delete-ambiguous":
						outcome, err := queue.ReleaseStalled(ctx, childID, "claimed")
						if err != nil {
							t.Fatal(err)
						}
						if operation == "delete-ambiguous" {
							if outcome != "unknown_delivery" || w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), childID).Status != "UNKNOWN_DELIVERY" {
								t.Fatalf("lost uncertain outcome: %s", outcome)
							}
							return
						}
						if outcome != "cancelled" {
							t.Errorf("stalled quote was %s", outcome)
						}
					case "delete-rate-limit":
						child := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), childID)
						retryAt := time.Now().UTC().Add(time.Minute)
						for i := 0; i < 2; i++ {
							if err := queue.Fail(ctx, child, attempt, "RATE_LIMIT", &retryAt, "claimed"); err != nil {
								t.Fatal(err)
							}
						}
					case "delete-failed", "delete-old-retry":
						child := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), childID)
						active := w.db.Client.ScheduledPost.Query().Where(scheduledpost.OrganizationID(w.org), scheduledpost.ContentDraftID(*child.ContentDraftID), scheduledpost.StatusEQ(scheduledpost.StatusSCHEDULED))
						if _, err := repo.RetryContentDraftPost(ctx, owner, childID); !errors.Is(err, publishing.ErrConflict) {
							t.Errorf("retried a quote during source deletion: %v", err)
						}
						if active.ExistX(testFixtureCtx(ctx)) {
							t.Fatal("retry created another delivery for a removed source")
						}
						return
					}
					if link := w.db.Client.CrossAccountQuote.GetX(testFixtureCtx(ctx), q.ID); link.Status != "CANCELLED" {
						t.Errorf("follow-up still active during deletion: %v", link.Status)
					}
					if err := queue.RecordDeletion(ctx, root, "root", "done", ""); err != nil {
						t.Fatal(err)
					}
					if done, e := queue.SettleDeletion(ctx, root); e != nil || !done {
						t.Fatalf("deleted=%v err=%v", done, e)
					}
					if operation == "delete-held" {
						in.ReconfirmQuoteID, in.ConfirmedTarget = q.ID, remote
						if _, e := repo.CreateDraftQuote(ctx, owner, source.ID, in); !errors.Is(e, publishing.ErrConflict) {
							t.Fatalf("released a quote after deletion: %v", e)
						}
					} else {
						if claimed, err := queue.Claim(ctx, childID, "late", time.Now().Add(time.Hour)); err != nil || claimed {
							t.Fatalf("claim after deletion=%t err=%v", claimed, err)
						}
						child := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), childID)
						if child.Status != scheduledpost.StatusCANCELLED || w.db.Client.ContentDraft.GetX(testFixtureCtx(ctx), *child.ContentDraftID).Status != "draft" {
							t.Fatal("deleted source left a scheduled child or unusable draft")
						}
					}
					return
				}
				if operation == "manual" || operation == "legacy" || operation == "old-worker" {
					if operation == "manual" {
						finish(t, root, "")
						if _, e = repo.ReconcileContentDraftPost(ctx, owner, root, ReconcileInput{Live: true, URL: liveURL}); e != nil {
							t.Fatal(e)
						}
					} else if operation == "old-worker" {
						if waiting := read(); waiting.Reconfirmation != nil {
							t.Fatal("confirmed scheduled quote asked for review")
						}
						// A worker from before the rollout saves the source receipt
						// but only selects PENDING links, leaving WAITING untouched.
						w.exec(t, `UPDATE scheduled_post SET status='PUBLISHED',"remotePostId"=$2,"publishedAt"=now() WHERE id=$1 AND "organizationId"=$3`, root, remote, w.org)
					} else {
						w.db.Client.CrossAccountQuote.UpdateOneID(q.ID).ClearConfirmedByUserID().ExecX(testFixtureCtx(ctx))
						if waiting := read(); waiting.Reconfirmation == nil || waiting.Reconfirmation.Published {
							t.Fatal("unconfirmed scheduled quote was hidden")
						}
						finish(t, root, remote)
					}
					if operation == "manual" {
						w.db.Client.ScheduledPost.UpdateOneID(root).SetPublishedAt(time.Now().Add(-3 * time.Hour)).ExecX(testFixtureCtx(ctx))
					}
					pending := read()
					if pending.Status != "PENDING" || pending.ChildScheduledPostID != nil || pending.Reconfirmation == nil || pending.Reconfirmation.Target != remote || !pending.Reconfirmation.Published {
						t.Fatalf("unverified follow-up did not stay on hold: %+v", pending)
					}
					in.ReconfirmQuoteID = q.ID
					in.RequestKey = cuid.New()
					for _, bad := range []string{"", "urn:li:share:222"} {
						in.ConfirmedTarget = bad
						if _, e = repo.CreateDraftQuote(ctx, owner, source.ID, in); !errors.Is(e, publishing.ErrConflict) {
							t.Fatalf("accepted stale target: %v", e)
						}
					}
					in.ConfirmedTarget = remote
					if _, e = repo.CreateDraftQuote(ctx, w.actor("viewer"), source.ID, in); e == nil {
						t.Fatal("viewer released a quote")
					}
					changed := in
					changed.Caption += " unreviewed text"
					if _, e = repo.CreateDraftQuote(ctx, owner, source.ID, changed); !errors.Is(e, publishing.ErrConflict) {
						t.Fatalf("changed caption: %v", e)
					}
					if read().ChildScheduledPostID != nil {
						t.Fatal("refusal released a quote")
					}
					saved, e := repo.CreateDraftQuote(ctx, owner, source.ID, in)
					if e != nil || saved.ChildScheduledPostID == nil || saved.ID != q.ID || saved.FailureMessage != nil {
						t.Fatalf("reconfirmation: %+v %v", saved, e)
					}
					again, e := repo.CreateDraftQuote(ctx, owner, source.ID, in)
					if e != nil || optionalText(again.ChildScheduledPostID) != *saved.ChildScheduledPostID {
						t.Fatalf("duplicate confirmation: %+v %v", again, e)
					}
					child := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), *saved.ChildScheduledPostID)
					if child.PublishOptions.QuoteRemoteID != remote || child.ChannelConnectionID != premiumLinkedIn || child.Caption != in.Caption {
						t.Fatal("child payload differs from the confirmation")
					}
					if operation == "manual" {
						// The reviewer agreed to immediate publication when the delay elapsed.
						prepared, err := temporalpublishing.NewActivities(queue, nil).Prepare(ctx, temporalpublishing.PrepareInput{PostID: child.ID, RunID: "reconfirmed"})
						if err != nil || !prepared.Ready || prepared.Caption != in.Caption || prepared.Options == nil || prepared.Options.QuoteRemoteID != remote {
							t.Fatalf("late confirmation not ready: %v, %v", prepared.Ready, err)
						}
					} else if until := time.Until(child.ScheduledFor); until < 29*time.Minute || until > 31*time.Minute {
						t.Fatalf("future delay changed: %v", until)
					}
					return
				}
				finish(t, root, remote)
				linked := read()
				if linked.ChildScheduledPostID == nil || linked.Status != "SCHEDULED" {
					t.Fatalf("missing timed child: %+v", linked)
				}
				child := w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), *linked.ChildScheduledPostID)
				switch operation {
				case "legacy-move", "legacy-retry":
					// Existing linked posts included the URL directly in the caption.
					legacy := in.Caption + "\n\n" + liveURL
					w.exec(t, `UPDATE scheduled_post SET caption=$2,"publishOptions"=NULL WHERE id=$1`, child.ID, legacy)
					w.exec(t, `UPDATE content_draft SET "plainText"=$2 WHERE id=$1`, *child.ContentDraftID, legacy)
					var replacement *MovedDraftPost
					if operation == "legacy-move" {
						replacement, e = repo.MoveContentDraftPost(ctx, owner, child.ID, time.Now().Add(time.Hour))
					} else {
						if claimed, err := queue.Claim(ctx, child.ID, "legacy", time.Now().Add(time.Hour)); err != nil || !claimed {
							t.Fatalf("legacy claim=%v: %v", claimed, err)
						}
						if err := queue.FailUnsent(ctx, w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), child.ID), publishing.FailureMediaUnavailable, "legacy"); err != nil {
							t.Fatal(err)
						}
						replacement, e = repo.RetryContentDraftPost(ctx, owner, child.ID)
					}
					if e != nil {
						t.Fatal(e)
					}
					link := w.db.Client.CrossAccountQuote.GetX(testFixtureCtx(ctx), q.ID)
					if link.Status != "SCHEDULED" || optionalText(link.ChildScheduledPostID) != replacement.Post.ID || replacement.Scheduled.Caption != legacy {
						t.Errorf("legacy link %s did not follow its snapshot", link.Status)
					}
					if _, err := queue.PlanDeletion(ctx, w.org, root, owner.UserID); err != nil {
						t.Fatal(err)
					}
					if claimed, err := queue.Claim(ctx, replacement.Post.ID, "obsolete", time.Now().Add(2*time.Hour)); err != nil || claimed {
						t.Errorf("removed source still claimable=%v: %v", claimed, err)
					}
					if operation == "legacy-retry" {
						if _, err := repo.RetryContentDraftPost(ctx, owner, child.ID); !errors.Is(err, publishing.ErrConflict) {
							t.Errorf("retried stale legacy quote: %v", err)
						}
					}
				case "restore":
					if child.PublishOptions.QuoteRemoteID != remote {
						t.Fatalf("wrong quote target %q", child.PublishOptions.QuoteRemoteID)
					}
				case "remove-account":
					if _, e = repo.RemoveSocialSetAccount(ctx, owner, in.QuoteSocialSetID, in.QuoteChannelConnectionID); e != nil {
						t.Fatal(e)
					}
					if w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), child.ID).Status != "CANCELLED" || w.db.Client.CrossAccountQuote.GetX(testFixtureCtx(ctx), q.ID).Status != "CANCELLED" {
						t.Fatal("account removal left a live quote or child")
					}
				case "reschedule", "change-text", "change-target":
					d := w.db.Client.ContentDraft.GetX(testFixtureCtx(ctx), *child.ContentDraftID)
					replacement := target(child.Caption, child.ChannelConnectionID)
					replacement[0].Options = &postoptions.PublishOptions{QuoteRemoteID: remote}
					if operation == "change-target" {
						replacement[0].Options.QuoteRemoteID = "urn:li:share:7234567890123456789"
					}
					if operation == "change-text" {
						replacement[0].Caption += " edited"
					}
					saved, err := repo.ScheduleContentDraft(ctx, owner, d.ID, ScheduleContentDraftInput{
						Version: d.Version, ScheduledFor: time.Now().Add(7 * time.Hour), Targets: replacement, ConfirmDuplicate: true})
					if err != nil {
						t.Fatal(err)
					}
					link := w.db.Client.CrossAccountQuote.GetX(testFixtureCtx(ctx), q.ID)
					if operation == "reschedule" {
						if link.Status != "SCHEDULED" || optionalText(link.ChildScheduledPostID) != saved.Posts[0].ID {
							t.Fatal("time-only move lost the link")
						}
					} else {
						if link.Status != "CANCELLED" || optionalText(link.ChildScheduledPostID) != child.ID {
							t.Errorf("original confirmation followed edited post: %s", link.Status)
						}
						if err := repo.DeleteDraftQuote(ctx, owner, source.ID, q.ID); err == nil || w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), saved.Posts[0].ID).Status != "SCHEDULED" {
							t.Fatal("old link allowed cancellation of the edited post")
						}
					}
				case "cancel-child":
					assertCancellationLockOrder(t, w, *child.ContentDraftID, child.ID, func(ctx context.Context) error {
						return repo.DeleteDraftQuote(ctx, owner, source.ID, q.ID)
					})
					if w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), child.ID).Status != "CANCELLED" || w.db.Client.CrossAccountQuote.GetX(testFixtureCtx(ctx), q.ID).Status != "CANCELLED" {
						t.Fatal("quote or post survived cancellation")
					}
				case "child-unschedule":
					d := w.db.Client.ContentDraft.GetX(testFixtureCtx(ctx), *child.ContentDraftID)
					item := CalendarPlacement{DraftID: d.ID, Version: d.Version, CalendarVersion: d.CalendarVersion, PostID: child.ID, TimeZone: "UTC", At: &child.ScheduledFor}
					if _, e = repo.MutateCalendar(ctx, owner, CalendarCommand{Key: cuid.New(), Action: "unschedule", Items: []CalendarPlacement{item}}); e != nil {
						t.Fatal(e)
					}
					remaining, e := repo.ListDraftQuotes(ctx, owner, source.ID)
					if e != nil || len(remaining) != 0 || w.db.Client.CrossAccountQuote.GetX(testFixtureCtx(ctx), q.ID).Status != "CANCELLED" || w.db.Client.ScheduledPost.GetX(testFixtureCtx(ctx), child.ID).Status != "CANCELLED" {
						t.Fatalf("calendar left a live link: %+v %v", remaining, e)
					}
				case "child-live", "child-retry":
					finish(t, child.ID, "")
					if failed := read(); failed.Status != "FAILED" || failed.FailureMessage == nil {
						t.Fatalf("missing unknown delivery: %+v", failed)
					}
					if operation == "child-live" {
						if _, e = repo.ReconcileContentDraftPost(ctx, owner, child.ID, ReconcileInput{Live: true, URL: "https://www.linkedin.com/feed/update/urn:li:share:81818/"}); e != nil {
							t.Fatal(e)
						}
						if done := read(); done.Status != "PUBLISHED" || done.FailureMessage != nil {
							t.Fatalf("stale linked status: %+v", done)
						}
						return
					}
					if _, e = repo.ReconcileContentDraftPost(ctx, owner, child.ID, ReconcileInput{Live: false}); e != nil {
						t.Fatal(e)
					}
					retry, e := repo.RetryContentDraftPost(ctx, owner, child.ID)
					if e != nil {
						t.Fatal(e)
					}
					if retried := read(); retried.Status != "SCHEDULED" || retried.FailureMessage != nil || optionalText(retried.ChildScheduledPostID) != retry.Post.ID {
						t.Fatalf("stale linked retry: %+v", retried)
					}
					finish(t, retry.Post.ID, "urn:li:share:81819")
					if done := read(); done.Status != "PUBLISHED" {
						t.Fatalf("retried quote lost receipt: %+v", done)
					}
				}
			})
		}
	})

	t.Run("P39 cross-provider partial success retains the confirmed receipt when retrying the failed target", func(t *testing.T) {
		d := draft(ContentDraftInput{PlainText: "partial publication"})
		result, e := repo.ScheduleContentDraft(ctx, owner, d.ID, ScheduleContentDraftInput{PublishNow: true, Version: d.Version, Targets: append(target("X succeeded", x), target("LinkedIn failed", linkedin)...)})
		if e != nil {
			t.Fatal(e)
		}
		queue := publishing.NewRepository(w.db.Client)
		for i, post := range result.Scheduled {
			run := "partial-" + post.ID
			claimed, e := queue.Claim(ctx, post.ID, run, time.Now().Add(time.Second))
			if e != nil || !claimed {
				t.Fatalf("claim=%v %v", claimed, e)
			}
			attempt, e := queue.StartAttempt(ctx, post, run, 1)
			if e != nil {
				t.Fatal(e)
			}
			if i == 0 {
				e = queue.Complete(ctx, post, attempt, "confirmed-x-receipt", run)
			} else {
				e = queue.Fail(ctx, post, attempt, "PROVIDER_REJECTED", nil, run)
			}
			if e != nil {
				t.Fatal(e)
			}
		}
		rows := posts(d.ID)
		if len(rows) != 2 {
			t.Fatalf("rows=%+v", rows)
		}
		var failedID string
		for _, row := range rows {
			if row.ChannelConnectionID == x {
				if row.Status != "PUBLISHED" || row.URL == nil || *row.URL != "https://x.com/i/status/confirmed-x-receipt" {
					t.Fatalf("success lost=%+v", row)
				}
			} else {
				if row.Status != "FAILED" {
					t.Fatal(row.Status)
				}
				failedID = row.ID
			}
		}
		if _, e = repo.RetryContentDraftPost(ctx, owner, failedID); e != nil {
			t.Fatal(e)
		}
		count, e := w.db.Client.ScheduledPost.Query().Where(scheduledpost.ContentDraftID(d.ID), scheduledpost.ChannelConnectionID(x), scheduledpost.StatusEQ(scheduledpost.StatusPUBLISHED), scheduledpost.RemotePostID("confirmed-x-receipt")).Count(testFixtureCtx(ctx))
		if e != nil || count != 1 {
			t.Fatalf("successful publication changed count=%d %v", count, e)
		}
	})

	t.Run("an automatic retry that fails again alerts once", func(t *testing.T) {
		d := draft(ContentDraftInput{PlainText: "retried publication"})
		result, e := repo.ScheduleContentDraft(ctx, owner, d.ID, ScheduleContentDraftInput{PublishNow: true, Version: d.Version, Targets: target("LinkedIn retried", linkedin)})
		if e != nil || len(result.Scheduled) != 1 {
			t.Fatalf("scheduled=%+v %v", result, e)
		}
		post := result.Scheduled[0]
		queue := publishing.NewRepository(w.db.Client)
		count := func(query string) int {
			var n int
			if err := w.db.SQL.QueryRow(query, w.org, post.ID).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		alerts := func() int {
			return count(`SELECT count(*) FROM outbox_event WHERE "organizationId"=$1 AND type='activity.post.publish_failed' AND "aggregateId"=$2`)
		}
		audits := func() int {
			// Each is labelled as the publishing workflow's in the draft's history.
			return count(`SELECT count(*) FROM audit_log WHERE "organizationId"=$1 AND action='post.publish_failed' AND "entityId"=$2 AND metadata->>'actorSource'='workflow'`)
		}
		fail := func(run string, number int, retryAt *time.Time) func() error {
			claimed, e := queue.Claim(ctx, post.ID, run, time.Now().Add(time.Hour))
			if e != nil || !claimed {
				t.Fatalf("claim=%v %v", claimed, e)
			}
			attempt, e := queue.StartAttempt(ctx, post, run, number)
			if e != nil {
				t.Fatal(e)
			}
			return func() error { return queue.Fail(ctx, post, attempt, "RATE_LIMITED", retryAt, run) }
		}
		retryAt := time.Now().Add(time.Minute)
		if e = fail("retry-first-"+post.ID, 1, &retryAt)(); e != nil {
			t.Fatal(e)
		}
		// The retry is recorded; no one is told while it can still go out.
		if alerts() != 0 || audits() != 1 {
			t.Fatalf("after the automatic retry: alerts=%d audits=%d", alerts(), audits())
		}
		final := fail("retry-last-"+post.ID, 2, nil)
		// A worker that reports the same final failure twice alerts once.
		for range 2 {
			if e = final(); e != nil {
				t.Fatal(e)
			}
		}
		if alerts() != 1 || audits() != 2 {
			t.Fatalf("after giving up: alerts=%d audits=%d", alerts(), audits())
		}
	})

	t.Run("an image's description is kept on it and limited to X's length", func(t *testing.T) {
		image, pdf := "img_"+w.id, "pdf_"+w.id
		w.exec(t, `INSERT INTO asset (id,"organizationId","objectKey","mediaType",bytes,status,width,height,"createdAt","updatedAt") VALUES ($1,$2,$3,'image/png',68,'UPLOADED',1,1,now(),now())`, image, w.org, "org/"+w.org+"/alt.png")
		w.exec(t, `INSERT INTO asset (id,"organizationId","objectKey","mediaType",bytes,status,width,height,"createdAt","updatedAt") VALUES ($1,$2,$3,'application/pdf',68,'UPLOADED',1,1,now(),now())`, pdf, w.org, "org/"+w.org+"/alt.pdf")
		saved, err := repo.SetAssetAltText(ctx, owner, image, "  A chart of weekly signups  ")
		if err != nil || saved.AltText == nil || *saved.AltText != "A chart of weekly signups" {
			t.Fatalf("saved=%+v err=%v", saved, err)
		}
		if _, err := repo.SetAssetAltText(ctx, owner, image, strings.Repeat("a", 1001)); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("over the limit: %v", err)
		}
		if _, err := repo.SetAssetAltText(ctx, owner, pdf, "A deck"); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("a PDF: %v", err)
		}
		if _, err := repo.SetAssetAltText(ctx, w.actor("viewer"), image, "Mine"); err == nil {
			t.Fatal("a viewer described an image")
		}
		cleared, err := repo.SetAssetAltText(ctx, owner, image, "")
		if err != nil || cleared.AltText != nil {
			t.Fatalf("cleared=%+v err=%v", cleared, err)
		}
	})

	t.Run("mentions are looked up with the set's own account", func(t *testing.T) {
		sets, err := repo.ListSocialSets(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		found, err := repo.LookupMentions(ctx, owner, sets.Items[0].ID, "x", "@someone")
		if err != nil || len(found) != 1 || found[0].ProviderID != "x:someone" || !strings.HasPrefix(found[0].Label, "x-") {
			t.Fatalf("found=%+v err=%v", found, err)
		}
		if _, err := repo.LookupMentions(ctx, owner, sets.Items[0].ID, "linkedin", "Jane Doe"); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("a person's name on LinkedIn: %v", err)
		}
		if _, err := repo.LookupMentions(ctx, w.actor("viewer"), sets.Items[0].ID, "x", "someone"); err == nil {
			t.Fatal("a viewer looked up mentions")
		}
	})

	t.Run("people lookups and recent identities stay inside the authorized Page and social set", func(t *testing.T) {
		pageSet, err := repo.CreateSocialSet(ctx, owner, SocialSetInput{Name: "Private Page", Visibility: "PRIVATE"})
		if err != nil {
			t.Fatal(err)
		}
		connect("linkedin-page", "page-"+w.id, &pageSet.ID)
		found, err := repo.LookupPeopleMentions(ctx, owner, pageSet.ID, "Anne")
		if err != nil || len(found) != 1 || found[0].Label != "page-"+w.id+":Anne" || found[0].ProviderID != "urn:li:person:lookup123" {
			t.Fatalf("people=%+v err=%v", found, err)
		}
		body := []any{map[string]any{"type": "p", "children": []any{map[string]any{"type": "social_mention", "platform": "linkedin", "kind": "person", "providerId": "urn:li:person:lookup123", "label": "Anne Doe", "children": []any{map[string]any{"text": ""}}}}}}
		if _, err = repo.CreateContentDraft(ctx, owner, ContentDraftInput{SocialSetID: pageSet.ID, Body: body}); err != nil {
			t.Fatal(err)
		}
		if recent, err := repo.LookupPeopleMentions(ctx, owner, pageSet.ID, ""); err != nil || len(recent) != 1 || recent[0].Label != "Anne Doe" {
			t.Fatalf("recent=%+v err=%v", recent, err)
		}
		if recent, err := repo.LookupPeopleMentions(ctx, owner, premiumSet.ID, ""); err != nil || len(recent) != 0 {
			t.Fatalf("other set leaked recent people: %+v %v", recent, err)
		}
		for _, query := range []string{"", "Anne"} {
			if _, err := repo.LookupPeopleMentions(ctx, w.actor("viewer"), pageSet.ID, query); err == nil {
				t.Fatal("viewer read private people")
			}
			if _, err := repo.LookupPeopleMentions(ctx, w.actor("member"), pageSet.ID, query); err == nil {
				t.Fatal("another member read private people")
			}
		}
		if _, err := repo.LookupPeopleMentions(ctx, owner, premiumSet.ID, "Anne"); err == nil {
			t.Fatal("personal profile used Page directory")
		}
	})

	t.Run("follow-ups are checked, kept with receipts, and cancelled without stranding a repost", func(t *testing.T) {
		schedule := func(actions postoptions.AutoActions) (*ScheduleContentDraftResult, error) {
			return repo.ScheduleContentDraft(ctx, owner, draft(ContentDraftInput{}).ID, ScheduleContentDraftInput{
				PublishNow: true, Version: 1,
				Targets: []ContentDraftScheduleTarget{{AutoActions: &actions, Caption: "Follow-ups", ChannelConnectionID: x}},
			})
		}
		for name, bad := range map[string]postoptions.AutoActions{
			"six reposts":   {Retweets: make([]postoptions.RetweetRule, 6)},
			"no time":       {Retweets: []postoptions.RetweetRule{{}}},
			"bad zone":      {Retweets: []postoptions.RetweetRule{{At: "10:30", TimeZone: "Mars/Olympus"}}},
			"both forms":    {Retweets: []postoptions.RetweetRule{{AfterMinutes: 60, At: "10:30", TimeZone: "UTC"}}},
			"long removal":  {Retweets: []postoptions.RetweetRule{{AfterMinutes: 60}}, UnretweetAfterMinutes: 8 * 24 * 60},
			"plug on views": {PlugAtLikes: 10, PlugMetric: "views", PlugText: "Guide"},
		} {
			if _, err := schedule(bad); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("%s: %v", name, err)
			}
		}
		actions := postoptions.AutoActions{
			Retweets:              []postoptions.RetweetRule{{AfterMinutes: 360}, {Days: 1, At: "10:30", TimeZone: "Europe/Paris"}},
			UnretweetAfterMinutes: 720, PlugAtLikes: 50, PlugMetric: "reposts", PlugText: "Get the guide",
		}
		result, err := schedule(actions)
		if err != nil {
			t.Fatal(err)
		}
		postID := result.Posts[0].ID
		stored, err := w.db.Client.ScheduledPost.Get(testFixtureCtx(ctx), postID)
		if err != nil || len(stored.AutoActions.Retweets) != 2 || stored.AutoActions.PlugMetric != "reposts" {
			t.Fatalf("stored=%+v err=%v", stored.AutoActions, err)
		}

		store := publishing.NewRepository(w.db.Client)
		now := time.Now()
		receipts := []publishing.AutomationReceipt{
			{DueAt: now, Key: "retweet:0", Kind: "retweet"}, {DueAt: now, Key: "unretweet:0", Kind: "unretweet"},
			{DueAt: now, Key: "retweet:1", Kind: "retweet"}, {DueAt: now, Key: "unretweet:1", Kind: "unretweet"},
			{DueAt: now, Key: "plug", Kind: "plug"}, {DueAt: now.Add(time.Hour), Key: "plug", Kind: "plug"},
		}
		statuses, err := store.PlanAutomations(ctx, w.org, postID, receipts)
		if err != nil || len(statuses) != 5 || statuses["plug"] != "pending" {
			t.Fatalf("planned=%v err=%v", statuses, err)
		}
		if ok, err := store.RecordAutomation(ctx, postID, "retweet:0", "done", "", "", ""); !ok || err != nil {
			t.Fatalf("record repost: %v %v", ok, err)
		}
		cancelled, err := repo.CancelContentDraftPostAutomations(ctx, owner, postID)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, item := range cancelled.Automations {
			got[item.Key] = item.Status
		}
		want := map[string]string{"retweet:0": "done", "unretweet:0": "pending", "retweet:1": "cancelled",
			"unretweet:1": "pending", "plug": "cancelled"}
		for key, status := range want {
			if got[key] != status {
				t.Fatalf("after cancel %s=%s, want %s (%v)", key, got[key], status, got)
			}
		}
		// A replayed plan keeps the receipts; a cancelled step that never acted stays cancelled.
		if statuses, _ := store.PlanAutomations(ctx, w.org, postID, receipts); statuses["plug"] != "cancelled" {
			t.Fatalf("replanned=%v", statuses)
		}
		if ok, _ := store.RecordAutomation(ctx, postID, "plug", "expired", "", "threshold_not_reached", ""); ok {
			t.Fatal("a cancelled plug was settled again")
		}
		// A repost in flight when cancelled is recorded as up, so its removal runs.
		if ok, _ := store.RecordAutomation(ctx, postID, "retweet:1", "done", "", "", ""); !ok {
			t.Fatal("an in-flight repost was not recorded")
		}
		listed := posts(result.Draft.ID)
		if len(listed) != 1 || len(listed[0].Automations) != 5 || listed[0].Automations[0].DueAt.After(listed[0].Automations[4].DueAt) {
			t.Fatalf("listed=%+v", listed)
		}
		if _, err := repo.CancelContentDraftPostAutomations(ctx, w.actor("viewer"), postID); err == nil {
			t.Fatal("a member without publishing rights cancelled follow-ups")
		}
		if ok, err := store.RecordAutomation(ctx, postID, "unretweet:0", "failed", "", "http_403", "LinkedIn rejected the request (HTTP 403): ACCESS_DENIED token=secret-value"); !ok || err != nil {
			t.Fatalf("record refusal: %v %v", ok, err)
		}
		refusal, err := w.db.Client.PostAutomationRun.Query().Where(postautomationrun.ScheduledPostID(postID), postautomationrun.Key("unretweet:0")).Only(testFixtureCtx(ctx))
		if err != nil || refusal.ProviderMessage == nil || !strings.Contains(*refusal.ProviderMessage, "ACCESS_DENIED") || strings.Contains(*refusal.ProviderMessage, "secret-value") {
			t.Fatalf("stored refusal=%+v err=%v", refusal, err)
		}
	})
}

// kindTarget is a valid target for a kind of draft in these tests.
func kindTarget(kind string) *draftdoc.Target {
	switch kind {
	case "reply", "quote":
		return &draftdoc.Target{URL: "https://x.com/someone/status/1234567890"}
	}
	return nil
}

// A confirmation owns the draft before locking its post. Wait for cancellation
// to block on that draft, then verify confirmation can still acquire the post.
func assertCancellationLockOrder(t *testing.T, w *testWorkspace, draftID, postID string, cancel func(context.Context) error) {
	t.Helper()
	assertPostUnlocked(t, w, `SELECT pg_backend_pid() FROM content_draft WHERE id=$1 AND "organizationId"=$2 FOR UPDATE`, draftID, postID, cancel)
}
func assertPostUnlocked(t *testing.T, w *testWorkspace, lock, id, postID string, op func(context.Context) error) {
	t.Helper()
	err := whileBlocked(t, w, lock, id, op, func(ctx context.Context, tx *sql.Tx) {
		if _, err := tx.ExecContext(ctx, `SELECT id FROM scheduled_post WHERE id=$1 AND "organizationId"=$2 FOR UPDATE NOWAIT`, postID, w.org); err != nil {
			t.Errorf("locked the post before its parent: %v", err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}
func whileBlocked(t *testing.T, w *testWorkspace, lock, id string, op func(context.Context) error, during func(context.Context, *sql.Tx)) error {
	t.Helper()
	ctx, stop := context.WithTimeout(w.ctx, 10*time.Second)
	defer stop()
	tx, err := w.db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var pid int
	if err := tx.QueryRowContext(ctx, lock, id, w.org).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- op(ctx) }()
	for {
		var waiting bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE NOT granted AND $1=ANY(pg_blocking_pids(pid)))`, pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("operation did not wait for its parent: %v", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	during(ctx, tx)
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		t.Fatal(err)
	}
	return <-done
}
