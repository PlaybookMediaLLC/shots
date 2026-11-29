package tenantpublishing

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	productent "github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/postoptions"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	socialent "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/helpers"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/integrations"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/integrations/social/instagram"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/temporalx"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialapi"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalpublishing"
)

type fakeBindings struct {
	item *productent.SocialTenantBinding
}

func (f fakeBindings) Binding(context.Context, string) (*productent.SocialTenantBinding, error) {
	return f.item, nil
}

type fakeIntegrations struct{ item *socialent.Integration }

func (f fakeIntegrations) FindIntegration(context.Context, string, string, string) (*socialent.Integration, error) {
	if f.item == nil {
		return nil, nil
	}
	row := *f.item
	return &row, nil
}

type fakeSigner struct {
	calls     int
	afterSign func()
	err       error
}

func (f *fakeSigner) SignDelivery(_ context.Context, organizationID, key string) (string, error) {
	f.calls++
	if f.afterSign != nil {
		f.afterSign()
	}
	if f.err != nil {
		return "", f.err
	}
	if !strings.HasPrefix(key, "org/"+organizationID+"/") {
		return "", errors.New("wrong tenant media")
	}
	return "https://r2.example/private/image.png?fresh-signature", nil
}

type fakePoster struct {
	quoteState string
	releaseURL string
	calls      int
	media      int
	// replies records each reply as "message>answers", in order.
	replies               []string
	poll                  *integrations.PollDetails
	replyPolls            []*integrations.PollDetails
	message               string
	path                  string
	thumbnail             string
	thumbnailTimestamp    *int64
	captions              []integrations.CaptionTrack
	err                   error
	status                string
	expectedNativeID      string
	afterPost             func()
	afterReply            func()
	missingCommentReceipt bool
}

func (f *fakePoster) Post(_ context.Context, id, token string, posts []integrations.PostDetails, _ *socialent.Integration) ([]integrations.PostResponse, error) {
	f.calls++
	wantID := f.expectedNativeID
	if wantID == "" {
		wantID = "remote-user"
	}
	if id != wantID || token != "private-token" || len(posts) != 1 || posts[0].ID != "canonical-post-1" {
		return nil, errors.New("incorrect provider input")
	}
	f.message, f.media, f.poll = posts[0].Message, len(posts[0].Media), posts[0].Poll
	if len(posts[0].Media) > 0 {
		f.path = posts[0].Media[0].Path
		f.thumbnail = posts[0].Media[0].Thumbnail
		f.thumbnailTimestamp = posts[0].Media[0].ThumbnailTimestamp
		f.captions = posts[0].Media[0].Captions
	}
	if f.err != nil {
		return nil, f.err
	}
	status := f.status
	if status == "" {
		status = "posted"
	}
	if f.afterPost != nil {
		f.afterPost()
	}
	return []integrations.PostResponse{{PostID: "remote-post-1", ReleaseURL: f.releaseURL, Status: status, QuoteState: f.quoteState}}, nil
}

func (f *fakePoster) Comment(_ context.Context, _, postID, lastCommentID, _ string, posts []integrations.PostDetails, _ *socialent.Integration) ([]integrations.PostResponse, error) {
	answers := lastCommentID
	if answers == "" {
		answers = postID
	}
	f.replies = append(f.replies, posts[0].Message+">"+answers)
	f.replyPolls = append(f.replyPolls, posts[0].Poll)
	if f.afterReply != nil {
		f.afterReply()
	}
	if f.missingCommentReceipt {
		return nil, nil
	}
	return []integrations.PostResponse{{PostID: fmt.Sprintf("reply-%d", len(f.replies)), QuoteState: f.quoteState}}, nil
}

func TestNativeQuoteReceiptsPreservePublishedRootAndReplies(t *testing.T) {
	for _, replies := range []int{0, 1} {
		p, _, poster, input := directFixture()
		poster.quoteState = "pending"
		if replies > 0 {
			input.Replies = []publishing.PublishReply{{Caption: "Finisher"}}
		}
		result, err := p.PublishThread(context.Background(), input)
		if err != nil || result.PostID != "remote-post-1" || result.Thread.Posted != replies || len(result.Thread.Quotes) != replies+1 || poster.calls != 1 {
			t.Fatalf("published outcome lost: %#v %v", result, err)
		}
		for _, quote := range result.Thread.Quotes {
			if quote.PostID == "" || quote.State != "pending" {
				t.Fatal(quote)
			}
		}
	}
}

func directFixture() (*Publisher, *fakeSigner, *fakePoster, socialapi.PublishInput) {
	signer, fakeProvider := &fakeSigner{}, &fakePoster{}
	p := &Publisher{
		bindings:     fakeBindings{&productent.SocialTenantBinding{GoOrganizationID: "social-org", SecretReference: "SOCIAL_API_KEY"}},
		integrations: fakeIntegrations{&socialent.Integration{ID: "destination", OrganizationID: "social-org", ProviderIdentifier: "linkedin", InternalID: "remote-user", Token: "private-token"}},
		signer:       signer, resolve: func(string) poster { return fakeProvider },
		now: func() time.Time { return time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC) },
	}
	return p, signer, fakeProvider, socialapi.PublishInput{
		OrganizationID: "product-org", DestinationID: "destination", Platform: "linkedin",
		PostID:          "canonical-post-1",
		SecretReference: "SOCIAL_API_KEY", AssetObjectKey: "org/product-org/image.png", AssetMediaType: "image/png", Caption: "Canary",
	}
}

func TestDirectPublisherUsesFreshSignedMediaAndRemoteReceipt(t *testing.T) {
	p, signer, poster, input := directFixture()
	id, err := p.Publish(context.Background(), input)
	if err != nil || id != "remote-post-1" || signer.calls != 1 || poster.calls != 1 || poster.path != "https://r2.example/private/image.png?fresh-signature" {
		t.Fatalf("id=%q err=%v signer=%d provider=%d path=%q", id, err, signer.calls, poster.calls, poster.path)
	}
}

func TestThreadsKeepsTheProvidersLinkToTheLivePost(t *testing.T) {
	p, _, poster, input := directFixture()
	poster.releaseURL = "https://www.threads.net/@shots/post/1"
	p.integrations = fakeIntegrations{&socialent.Integration{ID: "destination", OrganizationID: "social-org", ProviderIdentifier: "threads", InternalID: "remote-user", Token: "private-token"}}
	input.Platform = "threads"
	receipt, err := p.PublishThread(context.Background(), input)
	if err != nil || receipt.Thread.Publication == nil || receipt.Thread.Publication.URL != poster.releaseURL {
		t.Fatalf("receipt=%+v err=%v", receipt, err)
	}
}

func TestFacebookAndPinterestKeepTheProvidersLinkAndAPinNeedsItsBoard(t *testing.T) {
	for _, platform := range []string{"facebook", "pinterest"} {
		p, _, poster, input := directFixture()
		poster.releaseURL = "https://www.pinterest.com/pin/77/"
		p.integrations = fakeIntegrations{&socialent.Integration{ID: "destination", OrganizationID: "social-org", ProviderIdentifier: platform, InternalID: "remote-user", Token: "private-token"}}
		input.Platform = platform
		if platform == "pinterest" {
			_, err := p.PublishThread(context.Background(), input)
			var coded *socialapi.Error
			if !errors.As(err, &coded) || coded.Code != publishing.FailurePostOptions || poster.calls != 0 {
				t.Fatalf("a pin without a board: err=%v calls=%d", err, poster.calls)
			}
			input.Options = &postoptions.PublishOptions{Pinterest: &postoptions.PinterestOptions{BoardID: "1001"}}
		}
		receipt, err := p.PublishThread(context.Background(), input)
		if err != nil || receipt.Thread.Publication == nil || receipt.Thread.Publication.URL != poster.releaseURL {
			t.Fatalf("%s receipt=%+v err=%v", platform, receipt, err)
		}
	}
}

func TestDirectPublisherSendsEveryAssetInOnePost(t *testing.T) {
	p, signer, poster, input := directFixture()
	input.Assets = []publishing.MediaAsset{{MediaType: "image/png", ObjectKey: "org/product-org/1.png"},
		{MediaType: "image/png", ObjectKey: "org/product-org/2.png"}}
	if _, err := p.Publish(context.Background(), input); err != nil || signer.calls != 2 || poster.media != 2 {
		t.Fatalf("err=%v signer=%d media=%d", err, signer.calls, poster.media)
	}
}

func TestDirectPublisherPostsAThreadAsChainedReplies(t *testing.T) {
	p, _, poster, input := directFixture()
	input.Replies = []publishing.PublishReply{{Caption: "two"}, {Caption: "three"}}
	id, err := p.Publish(context.Background(), input)
	if err != nil || id != "remote-post-1" || strings.Join(poster.replies, ",") != "two>remote-post-1,three>reply-1" {
		t.Fatalf("id=%q err=%v replies=%v", id, err, poster.replies)
	}
}

func TestDirectPublisherKeepsEachReplyPoll(t *testing.T) {
	p, _, poster, input := directFixture()
	input.Replies = []publishing.PublishReply{{Caption: "First reply"}, {Caption: "Question?", Poll: &postoptions.Poll{DurationMinutes: 6, Options: []string{"Yes", "No"}}}}
	if _, err := p.Publish(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if len(poster.replyPolls) != 2 || poster.replyPolls[0] != nil || poster.replyPolls[1] == nil || poster.replyPolls[1].DurationMinutes != 6 {
		t.Fatalf("reply polls were lost or moved: %+v", poster.replyPolls)
	}
}

func TestThreadReceiptsKeepEachExactProviderIDForAnalytics(t *testing.T) {
	p, _, _, input := directFixture()
	input.Replies = []publishing.PublishReply{{Caption: "two"}, {Caption: "three"}}
	receipt, err := p.PublishThread(context.Background(), input)
	if err != nil || len(receipt.Thread.Receipts) != 2 {
		t.Fatalf("receipt=%+v %v", receipt, err)
	}
	for i, remote := range receipt.Thread.Receipts {
		if remote.Position != i+1 || remote.RemoteID == "" || remote.RemoteID == receipt.PostID || remote.PublishedAt.IsZero() {
			t.Fatalf("reply=%+v", remote)
		}
	}
	if receipt.Thread.Receipts[0].RemoteID == receipt.Thread.Receipts[1].RemoteID {
		t.Fatal("reply IDs collapsed")
	}
}

func TestDirectPublisherAcceptsConfirmedInstagramReceipt(t *testing.T) {
	p, _, poster, input := directFixture()
	input.Platform = "instagram-standalone"
	p.integrations = fakeIntegrations{&socialent.Integration{ID: "destination", OrganizationID: "social-org", ProviderIdentifier: input.Platform, InternalID: "remote-user", Token: "private-token"}}
	poster.status = "success"
	id, err := p.Publish(context.Background(), input)
	if err != nil || id != "remote-post-1" || poster.calls != 1 {
		t.Fatalf("id=%q err=%v providerCalls=%d", id, err, poster.calls)
	}
}

func TestDirectPublisherAcceptsCompletedBlueskyReceipt(t *testing.T) {
	p, _, poster, input := directFixture()
	input.Platform = "bluesky"
	account := p.integrations.(fakeIntegrations).item
	verifiedDirectAccount(t, account, input.Platform)
	poster.expectedNativeID = account.InternalID
	poster.status = "completed"
	id, err := p.Publish(context.Background(), input)
	if err != nil || id != "remote-post-1" || poster.calls != 1 {
		t.Fatalf("id=%q err=%v providerCalls=%d", id, err, poster.calls)
	}
}

func TestDirectPublisherRejectsExpiredCredentialsBeforeMediaOrProviderCall(t *testing.T) {
	p, signer, poster, input := directFixture()
	expired := p.integrations.(fakeIntegrations)
	date := time.Date(2026, 10, 14, 11, 0, 0, 0, time.UTC)
	expired.item.TokenExpiration = &date
	p.integrations = expired
	_, err := p.Publish(context.Background(), input)
	if err == nil || signer.calls != 0 || poster.calls != 0 {
		t.Fatalf("err=%v signer=%d provider=%d", err, signer.calls, poster.calls)
	}
}

func TestDirectPublisherMarksAmbiguousProviderFailureUnknown(t *testing.T) {
	p, _, poster, input := directFixture()
	poster.err = context.DeadlineExceeded
	_, err := p.Publish(context.Background(), input)
	var providerErr *socialapi.Error
	if !errors.As(err, &providerErr) || !providerErr.UnknownDelivery || poster.calls != 1 {
		t.Fatalf("err=%v providerCalls=%d", err, poster.calls)
	}
}

// inboxTikTok is TikTok taking the video as an app-inbox draft (UPLOAD): its
// receipt is "missing" with the publish id in a messages link, not a video.
type inboxTikTok struct{ *fakePoster }

func (p inboxTikTok) Post(ctx context.Context, id, token string, posts []integrations.PostDetails, account *socialent.Integration) ([]integrations.PostResponse, error) {
	if _, err := p.fakePoster.Post(ctx, id, token, posts, account); err != nil {
		return nil, err
	}
	return []integrations.PostResponse{{PostID: "missing", ReleaseURL: "https://www.tiktok.com/messages?lang=en#v_inbox_file~1", Status: "completed"}}, nil
}

func (inboxTikTok) CreatorInfo(context.Context, string) (*postoptions.TikTokCreator, error) {
	return &postoptions.TikTokCreator{PrivacyLevels: []string{"SELF_ONLY"}, MaxDurationSeconds: 300}, nil
}

// A video sent to the TikTok app as a draft is not live: recording it as
// published would mark the post PUBLISHED and emit draft.published.
func TestTikTokInboxDraftIsNotAPublishedReceipt(t *testing.T) {
	p, _, fake, input := directFixture()
	p.integrations = fakeIntegrations{&socialent.Integration{ID: "destination", OrganizationID: "social-org", ProviderIdentifier: "tiktok", InternalID: "remote-user", Token: "private-token"}}
	p.resolve = func(string) poster { return inboxTikTok{fake} }
	duration := 10_000
	input.Platform, input.AssetObjectKey = "tiktok", ""
	input.Assets = []publishing.MediaAsset{{MediaType: "video/mp4", ObjectKey: "org/product-org/clip.mp4", DurationMs: &duration}}
	input.Options = &postoptions.PublishOptions{TikTok: &postoptions.TikTokOptions{Privacy: "SELF_ONLY", Consent: true}}
	receipt, err := p.PublishThread(context.Background(), input)
	var providerErr *socialapi.Error
	if !errors.As(err, &providerErr) || !providerErr.UnknownDelivery || !strings.Contains(err.Error(), "final video receipt") ||
		receipt.PostID != "" || fake.calls != 1 {
		t.Fatalf("receipt=%+v err=%v providerCalls=%d", receipt, err, fake.calls)
	}
}

func TestDirectPublisherFailsExpiredCredentialWithoutUnknownDelivery(t *testing.T) {
	p, _, poster, input := directFixture()
	poster.err = temporalx.RefreshToken("linkedin", "{}", "{}", "expired")
	_, err := p.Publish(context.Background(), input)
	var providerErr *socialapi.Error
	if !errors.As(err, &providerErr) || providerErr.UnknownDelivery || providerErr.Status != 409 || poster.calls != 1 {
		t.Fatalf("err=%v providerCalls=%d", err, poster.calls)
	}
}

func TestDirectPublisherReconnectNotifier(t *testing.T) {
	p, _, _, _ := directFixture()
	var events []string
	p.WithReconnectNotifier(func(_ context.Context, orgID, integrationID, reason string) error {
		events = append(events, orgID+":"+integrationID+":"+reason)
		return errors.New("webhook sink down")
	})
	p.notifyReconnect(context.Background(), nil, "credentials_rejected")
	p.notifyReconnect(context.Background(), &socialent.Integration{ID: "destination", OrganizationID: "social-org"}, "credentials_rejected")
	if len(events) != 1 || events[0] != "social-org:destination:credentials_rejected" {
		t.Fatalf("events=%v", events)
	}
}

func TestDirectPublisherRejectsWrongWorkspaceBinding(t *testing.T) {
	p, signer, poster, input := directFixture()
	input.SecretReference = "OTHER_WORKSPACE_KEY"
	_, err := p.Publish(context.Background(), input)
	if err == nil || signer.calls != 0 || poster.calls != 0 {
		t.Fatalf("err=%v signer=%d provider=%d", err, signer.calls, poster.calls)
	}
}

// A rate limit in the middle of a thread keeps the live post, the replies
// already out and the progress, and never resends any of them: the rest wait
// for the composer's resume.
func TestThreadRateLimitedMidwayKeepsPostedReplies(t *testing.T) {
	p, _, fake, input := directFixture()
	input.Replies = []publishing.PublishReply{{Caption: "two"}, {Caption: "three"}, {Caption: "four"}}
	limited := &rateLimitedReplies{fakePoster: fake, after: 1}
	p.resolve = func(string) poster { return limited }
	receipt, err := p.PublishThread(context.Background(), input)
	if err != nil || receipt.PostID != "remote-post-1" || fake.calls != 1 || strings.Join(fake.replies, ",") != "two>remote-post-1" ||
		receipt.Thread.Posted != 1 || receipt.Thread.Total != 3 || receipt.Thread.LastReplyID != "reply-1" || len(receipt.Thread.Receipts) != 1 || limited.refused != 1 {
		t.Fatalf("receipt=%+v err=%v replies=%v refused=%d", receipt, err, fake.replies, limited.refused)
	}
}

// rateLimitedReplies posts the first `after` replies, then is rate limited.
type rateLimitedReplies struct {
	*fakePoster
	after, refused int
}

func (r *rateLimitedReplies) Comment(ctx context.Context, id, postID, lastCommentID, token string, posts []integrations.PostDetails, account *socialent.Integration) ([]integrations.PostResponse, error) {
	if len(r.replies) >= r.after {
		r.refused++
		return nil, temporalx.RateLimited("threads", 0, "Rate limited")
	}
	return r.fakePoster.Comment(ctx, id, postID, lastCommentID, token, posts, account)
}

func TestDirectPublisherResumesAThreadAndReportsProgress(t *testing.T) {
	p, _, poster, input := directFixture()
	input.ReplyTo = "live-reply-2"
	input.Replies = []publishing.PublishReply{{Caption: "four"}}
	receipt, err := p.PublishThread(context.Background(), input)
	// The resumed first part answers the live post; the rest answer it.
	if err != nil || poster.calls != 0 || strings.Join(poster.replies, ",") != "Canary>live-reply-2,four>reply-1" ||
		receipt.Thread.Posted != 1 || receipt.Thread.Total != 1 || receipt.Thread.LastReplyID != "reply-2" {
		t.Fatalf("receipt=%+v err=%v replies=%v", receipt, err, poster.replies)
	}
}

func TestDirectPublisherSendsAPoll(t *testing.T) {
	p, _, poster, input := directFixture()
	input.Poll = &postoptions.Poll{DurationMinutes: 90, Options: []string{"Yes", "No"}}
	if _, err := p.Publish(context.Background(), input); err != nil || poster.poll == nil || poster.poll.Duration != 2 || poster.poll.DurationMinutes != 90 {
		t.Fatalf("err=%v poll=%+v", err, poster.poll)
	}
}

func TestDirectPublisherKeepsInvalidPollsForProviderValidation(t *testing.T) {
	for _, poll := range []*postoptions.Poll{
		{DurationMinutes: 60},
		{Options: []string{"Only one"}, DurationMinutes: 60},
		{Options: []string{"A", "B"}, DurationMinutes: 0},
	} {
		p, _, provider, input := directFixture()
		input.Poll = poll
		if _, err := p.Publish(context.Background(), input); err != nil {
			t.Fatal(err)
		}
		if provider.poll == nil || len(provider.poll.Options) != len(poll.Options) || provider.poll.DurationMinutes != poll.DurationMinutes {
			t.Fatalf("invalid poll dropped or changed before validation: %+v", provider.poll)
		}
		if poll.DurationMinutes == 0 && provider.poll.Duration != 0 {
			t.Fatalf("zero minutes became a valid legacy duration: %+v", provider.poll)
		}
	}
}

type uncertainAutoPoster struct {
	fakePoster
	repostErr error
	plugCalls int
}

func (p *uncertainAutoPoster) AutoRepostPost(context.Context, *socialent.Integration, string, map[string]string) (bool, error) {
	return false, p.repostErr
}
func (p *uncertainAutoPoster) AutoPlugPost(context.Context, *socialent.Integration, string, map[string]string) (bool, error) {
	p.plugCalls++
	return false, temporalx.UnknownDelivery("x", "Uncertain reply")
}

func TestLegacyAutoActStopsAfterUncertainRepost(t *testing.T) {
	p, _, _, input := directFixture()
	provider := &uncertainAutoPoster{repostErr: temporalx.UnknownDelivery("x", "Uncertain repost")}
	p.resolve = func(string) poster { return provider }
	result, err := p.AutoAct(context.Background(), socialapi.AutoActionInput{OrganizationID: input.OrganizationID, DestinationID: input.DestinationID, Platform: input.Platform, SecretReference: input.SecretReference, RemotePostID: "42", Repost: true, RepostAtLikes: 1, Plug: true, PlugAtLikes: 1, PlugText: "reply", Quote: true, QuoteText: "later"})
	if temporalx.FailureType(err) != temporalx.TypeUnknownDelivery || result.Reposted || provider.plugCalls != 0 || provider.calls != 0 {
		t.Fatalf("uncertainty swallowed or later mutation sent: %+v %v plugs=%d calls=%d", result, err, provider.plugCalls, provider.calls)
	}
}
func TestLegacyAutoActPreservesUnknownDelivery(t *testing.T) {
	p, _, _, input := directFixture()
	provider := &uncertainAutoPoster{}
	p.resolve = func(string) poster { return provider }
	result, err := p.AutoAct(context.Background(), socialapi.AutoActionInput{OrganizationID: input.OrganizationID, DestinationID: input.DestinationID, Platform: input.Platform, SecretReference: input.SecretReference, RemotePostID: "42", Plug: true, PlugAtLikes: 1, PlugText: "reply", Quote: true, QuoteText: "later"})
	if temporalx.FailureType(err) != temporalx.TypeUnknownDelivery || result.Plugged || provider.calls != 0 {
		t.Fatalf("uncertainty swallowed or later mutation sent: %+v %v calls=%d", result, err, provider.calls)
	}
}

func TestArticlePublisherUsesRichSnapshotAndSignsInlineMediaOnce(t *testing.T) {
	p, signer, provider, input := directFixture()
	account := p.integrations.(fakeIntegrations).item
	verifiedDirectAccount(t, account, "x")
	provider.expectedNativeID = account.InternalID
	input.Platform = "x"
	input.Assets = []publishing.MediaAsset{{AssetID: "casset000001", MediaType: "image/png", ObjectKey: "org/product-org/inline.png"}}
	input.Options = &postoptions.PublishOptions{ArticleTitle: "Article", ArticleHTML: `<p><em>rich</em></p><img data-asset-id="casset000001">`}
	if _, err := p.Publish(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if signer.calls != 1 || provider.media != 0 || !strings.Contains(provider.message, `<em>rich</em>`) || !strings.Contains(provider.message, `src="https://r2.example/private/image.png?fresh-signature"`) {
		t.Fatalf("signs=%d media=%d message=%s", signer.calls, provider.media, provider.message)
	}
	input.Options.ArticleHTML = `<img data-asset-id="cother000001">`
	if _, err := p.Publish(context.Background(), input); err == nil || provider.calls != 1 {
		t.Fatal("unbound image reached provider")
	}
}

type analyticsPoster struct{ *fakePoster }

func (p *analyticsPoster) PostAnalytics(context.Context, string, string, string, int64) ([]integrations.AnalyticsData, error) {
	return []integrations.AnalyticsData{{Label: "Impressions", Data: []integrations.AnalyticsItem{{Total: "0", Date: "2026-10-24"}}}}, nil
}

func TestAnalyticsCapabilitiesDoNotInheritPublishingRolloutRestrictions(t *testing.T) {
	p, _, base, input := directFixture()
	p.integrations.(fakeIntegrations).item.ProviderIdentifier = "tumblr"
	p.resolve = func(string) poster { return &analyticsPoster{base} }
	if !p.AnalyticsCapabilities("tumblr").Posts {
		t.Fatal("installed analytics capability hidden")
	}
	metrics, err := p.PostMetrics(context.Background(), input.OrganizationID, input.DestinationID, "tumblr", input.SecretReference, "remote-post")
	if err != nil || len(metrics) != 1 || metrics["impressions"] != 0 {
		t.Fatalf("metrics=%v error=%v", metrics, err)
	}
	if _, err := p.PostMetrics(context.Background(), input.OrganizationID, input.DestinationID, "tumblr", "another-tenant-secret", "remote-post"); err == nil {
		t.Fatal("analytics bypassed credential binding")
	}
	input.Platform = "tumblr"
	if _, err := p.Publish(context.Background(), input); err == nil {
		t.Fatal("analytics widened publication rollout")
	}
}

func TestDirectPublisherPreservesDefiniteRejection(t *testing.T) {
	p, _, poster, input := directFixture()
	poster.err = temporalx.PublicationRejected("x", "invalid poll")
	_, err := p.Publish(context.Background(), input)
	var providerErr *socialapi.Error
	if !errors.As(err, &providerErr) || providerErr.UnknownDelivery || providerErr.Status != 400 || poster.calls != 1 {
		t.Fatalf("known rejection became unknown: %v", err)
	}
}

type providerHTTPError struct{ error }

func (providerHTTPError) HTTPStatus() int { return http.StatusForbidden }
func (e providerHTTPError) Unwrap() error { return e.error }

type deniedMentionPoster struct{ fakePoster }

func (*deniedMentionPoster) Mention(context.Context, string, string, string, *socialent.Integration) ([]integrations.MentionResult, bool, error) {
	return nil, false, providerHTTPError{temporalx.PublicationRejected("linkedin", "ACCESS_DENIED: lookup permission required")}
}

func TestProviderPermissionRefusalPreservesStatus(t *testing.T) {
	p, _, provider, input := directFixture()
	provider.err = providerHTTPError{temporalx.PublicationRejected("linkedin", "ACCESS_DENIED: permission required")}
	_, err := p.Publish(context.Background(), input)
	var refused *socialapi.Error
	if !errors.As(err, &refused) || refused.UnknownDelivery || refused.Status != http.StatusForbidden || !strings.Contains(refused.ProviderMessage, "ACCESS_DENIED") || provider.calls != 1 {
		t.Fatalf("publish refusal = %#v, calls=%d", err, provider.calls)
	}
	p.resolve = func(string) poster { return &deniedMentionPoster{} }
	_, err = p.Mentions(context.Background(), input.OrganizationID, input.DestinationID, input.Platform, input.SecretReference, "solomon")
	if !errors.As(err, &refused) || refused.Status != http.StatusForbidden || !strings.Contains(err.Error(), "approved mention lookup permissions") {
		t.Fatalf("mention refusal = %#v", err)
	}
}

// A lasting rate limit retries durably with the provider's guidance; a daily
// cap fails definitely with its own code. Neither is an unknown delivery.
func TestRateLimitsAndDailyCapsAreDefiniteOutcomes(t *testing.T) {
	var limited *socialapi.Error
	err := publicationOutcome(temporalx.RateLimited("x", 7*time.Minute, "slow down"))
	if !errors.As(err, &limited) || limited.UnknownDelivery || limited.Status != 429 || limited.RetryAfter != 7*time.Minute || limited.ProviderMessage != "slow down" {
		t.Fatalf("rate limit = %#v", err)
	}
	var capped *socialapi.Error
	err = publicationOutcome(temporalx.DailyLimit("instagram", "25 posts per day"))
	if !errors.As(err, &capped) || capped.UnknownDelivery || capped.Status == 429 || capped.Code != publishing.FailureProviderDailyLimit || capped.ProviderMessage != "25 posts per day" {
		t.Fatalf("daily limit = %#v", err)
	}
}

// Shots running out of time counting a post's text sent nothing and blames
// neither the platform nor the text, which passed the same count when it was
// scheduled: the post retries.
func TestTextTooComplexToCountRetries(t *testing.T) {
	var retry *socialapi.Error
	err := publicationOutcome(fmt.Errorf("x: %w", helpers.ErrTextTooComplex))
	if !errors.As(err, &retry) || retry.UnknownDelivery || retry.Status != http.StatusTooManyRequests ||
		retry.Code != publishing.FailurePublisherError || !strings.Contains(retry.ProviderMessage, "nothing was sent") {
		t.Fatalf("too complex = %#v", err)
	}
}

// A refusal of Shots' own app access fails definitely and blames no account.
func TestAppAccessRefusalBlamesNoAccount(t *testing.T) {
	var refused *socialapi.Error
	err := publicationOutcome(temporalx.AppAccess("x", "client-not-enrolled"))
	if !errors.As(err, &refused) || refused.UnknownDelivery || refused.Code != publishing.FailurePublisherUnavailable ||
		refused.Status != http.StatusServiceUnavailable || !strings.Contains(refused.ProviderMessage, "client-not-enrolled") ||
		!strings.Contains(refused.ProviderMessage, "No account needs reconnecting") {
		t.Fatalf("app access = %#v", err)
	}
}

func TestLegacyBadBodyCannotProveRejectedDelivery(t *testing.T) {
	err := publicationOutcome(temporalx.BadBody("linkedin", "{}", "{}", "may already be published"))
	var providerErr *socialapi.Error
	if !errors.As(err, &providerErr) || !providerErr.UnknownDelivery {
		t.Fatalf("unsafe retry enabled: %v", err)
	}
}

// basePoster publishes with one POST through the shared provider client.
type basePoster struct {
	*integrations.Base
	url    string
	client *http.Client
}

func (p basePoster) Post(ctx context.Context, _, _ string, _ []integrations.PostDetails, _ *socialent.Integration) ([]integrations.PostResponse, error) {
	res, err := p.Fetch(ctx, p.url, integrations.Request{Method: http.MethodPost, Client: p.client})
	if err != nil {
		return nil, err
	}
	return []integrations.PostResponse{{PostID: res.Text(), Status: "posted"}}, nil
}

// dueStore answers the one store call a send makes: the late-window check.
type dueStore struct {
	temporalpublishing.ActivityStore
}

func (dueStore) PostScheduledFor(context.Context, string, string) (time.Time, error) {
	return time.Now(), nil
}

// From the platform's answer to the outcome the send activity hands the
// workflow: a rate limit that lifts publishes once; a lasting one is retried
// durably (the workflow fails it as 429 after its last attempt), not left
// unknown; a daily cap fails with its reason; a 500 to the publish is never
// resent.
func TestPlatformLimitsReachTheirPublicationOutcome(t *testing.T) {
	for _, test := range []struct {
		name, body string
		// statuses answers each request in turn; the last one repeats.
		statuses             []int
		requests             int
		outcome, failureCode string
	}{
		{"429 then success", "remote-post-1", []int{429, 200}, 2, temporalpublishing.OutcomePublished, ""},
		{"lasting 429", "{}", []int{429}, 4, temporalpublishing.OutcomeRetry, "429"},
		{"daily cap", `{"error":{"error_subcode":2207042}}`, []int{400}, 1, temporalpublishing.OutcomeFailed, publishing.FailureProviderDailyLimit},
		{"500 to the publish", "{}", []int{500}, 1, temporalpublishing.OutcomeUnknown, publishing.FailureUnknownDelivery},
		{"retryable 500 to the publish", `{"error":{"message":"An unknown error occurred"}}`, []int{500}, 1, temporalpublishing.OutcomeUnknown, publishing.FailureUnknownDelivery},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.statuses[min(int(requests.Add(1)), len(test.statuses))-1])
				_, _ = w.Write([]byte(test.body))
			}))
			defer srv.Close()
			p, _, _, input := directFixture()
			// Instagram's error table names the daily cap.
			base := integrations.NewBase("instagram", instagram.HandleErrors)
			base.RetryDelay = 0
			p.resolve = func(string) poster { return basePoster{Base: base, url: srv.URL, client: srv.Client()} }
			result, err := temporalpublishing.NewActivities(dueStore{}, p).Submit(context.Background(), temporalpublishing.SubmitInput{Job: temporalpublishing.PreparedPublication{
				AssetMediaType: input.AssetMediaType, AssetObjectKey: input.AssetObjectKey, Caption: input.Caption, DestinationID: input.DestinationID,
				OrganizationID: input.OrganizationID, Platform: input.Platform, PostID: input.PostID, SecretReference: input.SecretReference,
			}})
			if err != nil || int(requests.Load()) != test.requests || result.Outcome != test.outcome || result.FailureCode != test.failureCode {
				t.Fatalf("requests=%d result=%+v err=%v", requests.Load(), result, err)
			}
		})
	}
}

// An Instagram reel's cover is signed and sent with the reel itself.
func TestInstagramReelCarriesItsSignedCover(t *testing.T) {
	p, signer, poster, input := directFixture()
	p.integrations = fakeIntegrations{&socialent.Integration{ID: "destination", OrganizationID: "social-org", ProviderIdentifier: "instagram-standalone", InternalID: "remote-user", Token: "private-token"}}
	input.Platform = "instagram-standalone"
	input.AssetObjectKey, input.AssetMediaType = "org/product-org/reel.mp4", "video/mp4"
	input.Cover = &publishing.MediaAsset{AssetID: "cover-1", MediaType: "image/jpeg", ObjectKey: "org/product-org/cover.jpg"}
	input.Options = &postoptions.PublishOptions{Instagram: &postoptions.InstagramOptions{CoverAssetID: "cover-1"}}
	if _, err := p.Publish(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if signer.calls != 2 || poster.thumbnail != "https://r2.example/private/image.png?fresh-signature" {
		t.Fatalf("signed=%d cover=%q", signer.calls, poster.thumbnail)
	}
}

func TestVideoCoversCaptionsAndTikTokCoverTimestamp(t *testing.T) {
	t.Run("LinkedIn signs cover and SRT caption track", func(t *testing.T) {
		p, signer, poster, input := directFixture()
		p.integrations = fakeIntegrations{&socialent.Integration{ID: "destination", OrganizationID: "social-org", ProviderIdentifier: "linkedin", InternalID: "remote-user", Token: "private-token"}}
		input.Platform = "linkedin"
		input.AssetObjectKey, input.AssetMediaType = "org/product-org/demo.mp4", "video/mp4"
		input.Cover = &publishing.MediaAsset{AssetID: "thumb-1", MediaType: "image/jpeg", ObjectKey: "org/product-org/thumb.jpg"}
		input.Captions = []publishing.CaptionAsset{{MediaAsset: publishing.MediaAsset{AssetID: "cap-1", MediaType: "application/x-subrip", ObjectKey: "org/product-org/en.srt"}, Language: "en"}}
		if _, err := p.Publish(context.Background(), input); err != nil {
			t.Fatal(err)
		}
		if signer.calls != 3 || poster.thumbnail == "" || len(poster.captions) != 1 || poster.captions[0].Format != "srt" || poster.captions[0].Language != "en" {
			t.Fatalf("signed=%d thumb=%q captions=%+v", signer.calls, poster.thumbnail, poster.captions)
		}
	})

	t.Run("Bluesky signs WebVTT caption tracks", func(t *testing.T) {
		p, signer, poster, input := directFixture()
		account := p.integrations.(fakeIntegrations).item
		verifiedDirectAccount(t, account, "bluesky")
		poster.expectedNativeID = account.InternalID
		input.Platform = "bluesky"
		input.AssetObjectKey, input.AssetMediaType = "org/product-org/demo.mp4", "video/mp4"
		input.Captions = []publishing.CaptionAsset{{MediaAsset: publishing.MediaAsset{AssetID: "cap-vtt", MediaType: "text/vtt", ObjectKey: "org/product-org/en.vtt"}, Language: "en"}}
		if _, err := p.Publish(context.Background(), input); err != nil {
			t.Fatal(err)
		}
		if signer.calls != 2 || len(poster.captions) != 1 || poster.captions[0].Format != "vtt" {
			t.Fatalf("signed=%d captions=%+v", signer.calls, poster.captions)
		}
	})

	t.Run("Pinterest and Mastodon sign video cover images", func(t *testing.T) {
		for _, platform := range []string{"pinterest", "mastodon-custom"} {
			p, signer, poster, input := directFixture()
			if platform == "mastodon-custom" {
				account := p.integrations.(fakeIntegrations).item
				verifiedDirectAccount(t, account, "mastodon-custom")
				poster.expectedNativeID = account.InternalID
			} else {
				p.integrations = fakeIntegrations{&socialent.Integration{ID: "destination", OrganizationID: "social-org", ProviderIdentifier: platform, InternalID: "remote-user", Token: "private-token"}}
			}
			input.Platform = platform
			input.AssetObjectKey, input.AssetMediaType = "org/product-org/demo.mp4", "video/mp4"
			input.Cover = &publishing.MediaAsset{AssetID: "cover-1", MediaType: "image/jpeg", ObjectKey: "org/product-org/cover.jpg"}
			if platform == "pinterest" {
				input.Options = &postoptions.PublishOptions{Pinterest: &postoptions.PinterestOptions{BoardID: "123456", CoverAssetID: "cover-1"}}
			}
			if _, err := p.Publish(context.Background(), input); err != nil {
				t.Fatalf("%s: %v", platform, err)
			}
			if signer.calls != 2 || poster.thumbnail == "" {
				t.Fatalf("%s: signed=%d thumb=%q", platform, signer.calls, poster.thumbnail)
			}
		}
	})

	t.Run("TikTok forwards CoverTimestampMs only for Direct Post", func(t *testing.T) {
		p, _, base, input := directFixture()
		base.status = "completed"
		tt := &fakeTikTokPoster{fakePoster: base}
		p.resolve = func(string) poster { return tt }
		p.integrations = fakeIntegrations{&socialent.Integration{ID: "destination", OrganizationID: "social-org", ProviderIdentifier: "tiktok", InternalID: "remote-user", Token: "private-token"}}
		input.Platform = "tiktok"
		input.Assets = []publishing.MediaAsset{{AssetID: "vid-1", MediaType: "video/mp4", ObjectKey: "org/product-org/demo.mp4", DurationMs: new(15_000)}}
		input.Options = &postoptions.PublishOptions{
			TikTok: &postoptions.TikTokOptions{Privacy: "SELF_ONLY", Consent: true, CoverTimestampMs: new(3500)},
		}
		if _, err := p.Publish(context.Background(), input); err != nil {
			t.Fatal(err)
		}
		if base.thumbnailTimestamp == nil || *base.thumbnailTimestamp != 3500 {
			t.Fatalf("expected ThumbnailTimestamp=3500, got %v", base.thumbnailTimestamp)
		}
	})
}

type fakeTikTokPoster struct {
	*fakePoster
}

func (f *fakeTikTokPoster) Post(ctx context.Context, id, token string, posts []integrations.PostDetails, acct *socialent.Integration) ([]integrations.PostResponse, error) {
	if _, err := f.fakePoster.Post(ctx, id, token, posts, acct); err != nil {
		return nil, err
	}
	return []integrations.PostResponse{{
		PostID:     "7391234567890",
		ReleaseURL: "https://www.tiktok.com/@creator/video/7391234567890",
		Status:     "completed",
	}}, nil
}

func (f *fakeTikTokPoster) CreatorInfo(context.Context, string) (*postoptions.TikTokCreator, error) {
	return &postoptions.TikTokCreator{
		Nickname:           "ShotsCreator",
		PrivacyLevels:      []string{"SELF_ONLY"},
		MaxDurationSeconds: 60,
	}, nil
}

type fakeYouTubePoster struct {
	*fakePoster
	confirmErr error
	captionErr error
	inserted   []string
}

func (y *fakeYouTubePoster) ConfirmVideo(context.Context, string, string, string) (string, error) {
	if y.confirmErr != nil {
		return "", y.confirmErr
	}
	return "public", nil
}

func (y *fakeYouTubePoster) InsertCaption(_ context.Context, _, videoID, _, language, _ string) (string, error) {
	y.inserted = append(y.inserted, videoID+":"+language)
	if y.captionErr != nil {
		return "", y.captionErr
	}
	return "cap-id-1", nil
}

func TestYouTubePostConfirmCaptionUploadIsNonFatal(t *testing.T) {
	for _, tc := range []struct {
		name       string
		captionErr error
	}{
		{"happy path", nil},
		{"caption upload fails but video stays published", errors.New("quota exceeded")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _, base, input := directFixture()
			yt := &fakeYouTubePoster{fakePoster: base, captionErr: tc.captionErr}
			p.resolve = func(string) poster { return yt }
			p.integrations = fakeIntegrations{&socialent.Integration{ID: "destination", OrganizationID: "social-org", ProviderIdentifier: "youtube", InternalID: "remote-user", Token: "private-token"}}
			input.Platform = "youtube"
			input.AssetObjectKey, input.AssetMediaType = "org/product-org/demo.mp4", "video/mp4"
			no := false
			input.Options = &postoptions.PublishOptions{YouTube: &postoptions.YouTubeOptions{Title: "Demo", Privacy: "public", MadeForKids: &no}}
			input.Captions = []publishing.CaptionAsset{{MediaAsset: publishing.MediaAsset{AssetID: "cap-1", MediaType: "application/x-subrip", ObjectKey: "org/product-org/en.srt"}, Language: "en", Name: "English"}}

			postID, err := p.Publish(context.Background(), input)
			if err != nil {
				t.Fatalf("expected published postID even on caption error, got %v", err)
			}
			if postID != "remote-post-1" || len(yt.inserted) != 1 || yt.inserted[0] != "remote-post-1:en" {
				t.Fatalf("unexpected postID=%q inserted=%v", postID, yt.inserted)
			}
		})
	}
}
