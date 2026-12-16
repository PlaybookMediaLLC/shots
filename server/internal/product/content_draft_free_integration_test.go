package product

import (
	"errors"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

// Starter Free Sandbox grants 1 social set, 2 channels, and 10 posts/month so solo
// builders can experience drafting and scheduling; exceeding Free caps or pausing the
// workspace blocks new work while keeping existing drafts intact.
func TestUnsubscribedWorkspaceCannotScheduleUntilItSubscribes(t *testing.T) {
	w := newTestWorkspace(t)
	ctx, repo := w.ctx, w.repo.WithMonthlyMeter(&recordingMonthlyMeter{})
	add := socialCredentialFixture(t, ctx, w.db.SQL, w.org)
	add("free-x-1-"+w.id, "x")
	add("free-x-2-"+w.id, "x")
	add("free-x-3-"+w.id, "x")
	actor := publishing.Actor{Organization: w.org, UserID: w.owner.UserID, Type: "USER"}
	connect := func(ext string) publishing.CreateConnectionInput {
		return publishing.CreateConnectionInput{ExternalAccountID: ext, Platform: "x", SecretReference: "SOCIAL_API_KEY", ProviderSettings: map[string]any{}}
	}

	// Free Sandbox allows connecting up to 2 channels and drafting, while blocking channel #3 and paid features.
	conn1, err := repo.auth.CreateConnection(ctx, actor, connect("free-x-1-"+w.id))
	if err != nil {
		t.Fatalf("free channel 1: %v", err)
	}
	if _, err := repo.auth.CreateConnection(ctx, actor, connect("free-x-2-"+w.id)); err != nil {
		t.Fatalf("free channel 2: %v", err)
	}
	var limit *PlanLimitError
	if _, err := repo.auth.CreateConnection(ctx, actor, connect("free-x-3-"+w.id)); !errors.As(err, &limit) || limit.Name != LimitChannels {
		t.Fatalf("free channel 3 should hit channel limit: %v", err)
	}
	if sets, err := repo.ListSocialSets(ctx, w.owner); err != nil || len(sets.Items) != 1 {
		t.Fatalf("free social sets = %v err=%v", sets, err)
	}
	var gate *FeatureNotEntitledError
	if _, err := repo.CreateSocialSet(ctx, w.owner, SocialSetInput{Name: "Second Free Set"}); !errors.As(err, &gate) || gate.RequiredPlan != "pro" {
		t.Fatalf("second social set on free should require pro: %v", err)
	}
	if remaining, err := repo.ConsumeWorkspaceQuota(ctx, w.owner, QuotaPosts, 0); err != nil || remaining != 10 {
		t.Fatalf("free post quota remaining=%d err=%v", remaining, err)
	}
	if _, err := repo.ConsumeWorkspaceQuota(ctx, w.owner, QuotaEmails, 0); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("free workspace should have 0 email quota: %v", err)
	}
	freeDraft, err := repo.CreateContentDraft(ctx, w.owner, ContentDraftInput{Title: "Starter sandbox draft"})
	if err != nil {
		t.Fatalf("free draft: %v", err)
	}

	subscribe(t, ctx, repo, w.org, "pro")
	if _, err := repo.auth.CreateConnection(ctx, actor, connect("free-x-3-"+w.id)); err != nil {
		t.Fatalf("pro channel 3: %v", err)
	}
	draft, err := repo.CreateContentDraft(ctx, w.owner, ContentDraftInput{Title: "Paid draft"})
	if err != nil {
		t.Fatal(err)
	}
	input := ScheduleContentDraftInput{Version: draft.Version, ScheduledFor: time.Now().Add(24 * time.Hour), Queue: true,
		Targets: []ContentDraftScheduleTarget{{ChannelConnectionID: conn1.ID, Caption: "A scheduled post"}}}
	if result, err := repo.ScheduleContentDraft(ctx, w.owner, draft.ID, input); err != nil || !result.Created {
		t.Fatalf("subscribed schedule: %+v %v", result, err)
	}

	// Pausing the subscription closes writing and quotas while keeping existing drafts.
	if _, err := repo.SyncWorkspaceEntitlement(ctx, EntitlementSyncInput{EventID: "pause-" + w.id, EventType: "test.pause", ExpectedVersion: 1, OrganizationID: w.org, Plan: "pro", Provider: "test", Status: "paused"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateContentDraft(ctx, w.owner, ContentDraftInput{Title: "After pause"}); !errors.As(err, &gate) {
		t.Fatalf("paused draft: %v", err)
	}
	if _, err := repo.ListSocialSets(ctx, w.owner); !errors.As(err, &gate) {
		t.Fatalf("paused social sets: %v", err)
	}
	if _, err := repo.ConsumeWorkspaceQuota(ctx, w.owner, QuotaPosts, 0); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("paused posts: %v", err)
	}
	if kept, err := w.db.Client.ContentDraft.Get(testFixtureCtx(ctx), draft.ID); err != nil || kept == nil {
		t.Fatalf("pausing deleted a draft: %v", err)
	}
	if kept, err := w.db.Client.ContentDraft.Get(testFixtureCtx(ctx), freeDraft.ID); err != nil || kept == nil {
		t.Fatalf("pausing deleted free draft: %v", err)
	}
}
