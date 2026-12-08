package temporalpublishing

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/postoptions"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialapi"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

func TestAutomationPlan(t *testing.T) {
	// 2026-03-07 20:00 in New York; the clocks go forward the next night.
	published := time.Date(2026, 3, 8, 1, 0, 0, 0, time.UTC)
	steps := automationPlan(PreparedPublication{
		Platform: "x",
		Options:  &postoptions.PublishOptions{FirstComment: "x has no first comment"},
		AutoActions: &postoptions.AutoActions{
			Retweets: []postoptions.RetweetRule{
				{AfterMinutes: 360},
				{Days: 1, At: "10:30", TimeZone: "America/New_York"},
				{At: "25:00", TimeZone: "America/New_York"},
			},
			UnretweetAfterMinutes: 720,
			PlugAtLikes:           100, PlugText: "Get the guide",
		},
	}, published)
	byKey := map[string][]AutomationStep{}
	for index, step := range steps {
		if index > 0 && step.At.Before(steps[index-1].At) {
			t.Fatalf("steps out of order at %d: %+v", index, steps)
		}
		byKey[step.Key] = append(byKey[step.Key], step)
	}
	if _, ok := byKey["first-comment"]; ok {
		t.Fatal("first comment planned for X")
	}
	if got := byKey["retweet:0"][0].At; !got.Equal(published.Add(6 * time.Hour)) {
		t.Fatalf("relative rule at %v", got)
	}
	// 10:30 the next day is after the spring-forward change: 14:30 UTC, not 15:30.
	if got := byKey["retweet:1"][0].At; !got.Equal(time.Date(2026, 3, 8, 14, 30, 0, 0, time.UTC)) {
		t.Fatalf("wall-clock rule at %v", got)
	}
	if _, ok := byKey["retweet:2"]; ok {
		t.Fatal("an invalid rule was planned")
	}
	if got := byKey["unretweet:1"][0]; !got.At.Equal(byKey["retweet:1"][0].At.Add(12*time.Hour)) || got.Rule != 1 {
		t.Fatalf("removal = %+v", got)
	}
	plug := byKey["plug"]
	if len(plug) != 66 || plug[0].At != published.Add(15*time.Minute) || !plug[len(plug)-1].Final ||
		plug[len(plug)-1].At != published.Add(plugWindow) || plug[0].Final {
		t.Fatalf("plug checks = %d, first %v, last %+v", len(plug), plug[0].At, plug[len(plug)-1])
	}
	linkedIn := automationPlan(PreparedPublication{
		Platform: "linkedin-page", Options: &postoptions.PublishOptions{FirstComment: "Link in the comments"},
	}, published)
	if len(linkedIn) != 1 || linkedIn[0].Kind != AutomationFirstComment || !linkedIn[0].At.Equal(published) {
		t.Fatalf("linkedin = %+v", linkedIn)
	}
	for _, platform := range []string{"instagram", "instagram-standalone", "facebook"} {
		instagram := automationPlan(PreparedPublication{
			Platform: platform, Options: &postoptions.PublishOptions{FirstComment: "#launch"},
		}, published)
		if len(instagram) != 1 || instagram[0].Kind != AutomationFirstComment || !instagram[0].At.Equal(published) {
			t.Fatalf("%s = %+v", platform, instagram)
		}
	}
}

func TestFailedAutomationKeepsRedactedProviderMessageAndNeverResends(t *testing.T) {
	refused := socialapi.NewError(403, false, "LinkedIn refused the comment")
	refused.ProviderMessage = "ACCESS_DENIED: Not enough permissions; access_token=secret-token"
	store := &receiptStore{receipts: map[string]*receipt{"first-comment": {status: ReceiptPending}}}
	provider := &fakeAutomator{err: refused}
	a := NewActivities(store, provider)
	input := AutomationInput{Job: PreparedPublication{PostID: "post", Platform: "linkedin"}, Step: AutomationStep{Key: "first-comment", Kind: AutomationFirstComment}}
	for range 2 {
		result, err := a.RunAutomation(context.Background(), input)
		if err != nil || !result.Settled {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	}
	r := store.receipts["first-comment"]
	if len(provider.calls) != 1 || r.attempts != 1 || r.code != "http_403" || r.status != ReceiptFailed ||
		!strings.Contains(r.message, "ACCESS_DENIED: Not enough permissions") || strings.Contains(r.message, "secret-token") {
		t.Fatalf("calls=%d receipt=%+v", len(provider.calls), r)
	}
}

type receiptStore struct {
	activityStore
	receipts map[string]*receipt
}

type receipt struct {
	status, remoteID, code, message string
	attempts                        int
}

func (s *receiptStore) PlanAutomations(_ context.Context, _, _ string, planned []publishing.AutomationReceipt) (map[string]string, error) {
	statuses := map[string]string{}
	for _, item := range planned {
		if s.receipts[item.Key] == nil {
			s.receipts[item.Key] = &receipt{status: ReceiptPending}
		}
		statuses[item.Key] = s.receipts[item.Key].status
	}
	return statuses, nil
}

func (s *receiptStore) AutomationReceipt(_ context.Context, _, key string) (string, string, error) {
	if s.receipts[key] == nil {
		return ReceiptSkipped, "", nil
	}
	return s.receipts[key].status, s.receipts[key].remoteID, nil
}

func (s *receiptStore) RecordAutomation(_ context.Context, _, key, status, remoteID, code, message string) (bool, error) {
	item := s.receipts[key]
	if item == nil || item.status != ReceiptPending {
		return false, nil
	}
	item.attempts++
	item.status, item.remoteID, item.code, item.message = status, remoteID, code, message
	return true, nil
}

type fakeAutomator struct {
	directProvider
	calls  []socialapi.AutomationInput
	result socialapi.AutomationResult
	err    error
}

func (f *fakeAutomator) Automate(_ context.Context, input socialapi.AutomationInput) (socialapi.AutomationResult, error) {
	f.calls = append(f.calls, input)
	return f.result, f.err
}

type httpError int

func (e httpError) Error() string   { return "provider said no, quoting the post" }
func (e httpError) HTTPStatus() int { return int(e) }

// A step acts once: a settled receipt (done, cancelled) stops it, a removal
// waits for its repost, an unmet threshold stays pending until the final
// check, and a failure keeps a code, never the provider's message.
func TestRunAutomation(t *testing.T) {
	ctx := context.Background()
	job := PreparedPublication{PostID: "post-1", Platform: "x",
		AutoActions: &postoptions.AutoActions{PlugAtLikes: 5, PlugMetric: "reposts", PlugText: "Get the guide"}}
	store := &receiptStore{receipts: map[string]*receipt{}}
	provider := &fakeAutomator{result: socialapi.AutomationResult{Done: true, RemoteID: "reply-1"}}
	activities := NewActivities(store, provider)
	run := func(step AutomationStep) AutomationResult {
		t.Helper()
		result, err := activities.RunAutomation(ctx, AutomationInput{Job: job, ProviderID: "remote-1", Step: step})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if _, err := activities.PlanAutomations(ctx, PlanAutomationsInput{Job: PreparedPublication{PostID: "post-1",
		AutoActions: &postoptions.AutoActions{
			Retweets: []postoptions.RetweetRule{{AfterMinutes: 60}, {AfterMinutes: 120}}, UnretweetAfterMinutes: 60,
			PlugAtLikes: 5, PlugText: "Get the guide",
		}}, PublishedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	if result := run(AutomationStep{Key: "unretweet:0", Kind: AutomationUnretweet, Rule: 0}); !result.Settled ||
		store.receipts["unretweet:0"].status != ReceiptSkipped || len(provider.calls) != 0 {
		t.Fatalf("removal before its repost: %+v %+v", result, store.receipts["unretweet:0"])
	}
	if result := run(AutomationStep{Key: "retweet:0", Kind: AutomationRetweet}); !result.Settled ||
		store.receipts["retweet:0"].status != ReceiptDone || provider.calls[0].RemotePostID != "remote-1" {
		t.Fatalf("repost: %+v", store.receipts["retweet:0"])
	}
	run(AutomationStep{Key: "retweet:0", Kind: AutomationRetweet})
	if len(provider.calls) != 1 {
		t.Fatalf("a done repost acted again: %d calls", len(provider.calls))
	}
	store.receipts["retweet:1"].status = ReceiptCancelled
	run(AutomationStep{Key: "retweet:1", Kind: AutomationRetweet})
	if len(provider.calls) != 1 {
		t.Fatal("a cancelled repost acted")
	}

	provider.result = socialapi.AutomationResult{}
	if result := run(AutomationStep{Key: "plug", Kind: AutomationPlug}); result.Settled ||
		store.receipts["plug"].status != ReceiptPending || store.receipts["plug"].attempts != 1 {
		t.Fatalf("unmet plug: %+v %+v", result, store.receipts["plug"])
	}
	last := provider.calls[len(provider.calls)-1]
	if last.Threshold != 5 || last.Metric != "reposts" || last.Text != "Get the guide" {
		t.Fatalf("plug request = %+v", last)
	}
	if result := run(AutomationStep{Final: true, Key: "plug", Kind: AutomationPlug}); !result.Settled ||
		store.receipts["plug"].status != ReceiptExpired {
		t.Fatalf("expired plug: %+v", store.receipts["plug"])
	}

	store.receipts["retweet:1"].status = ReceiptPending
	provider.err = httpError(403)
	run(AutomationStep{Key: "retweet:1", Kind: AutomationRetweet})
	if got := store.receipts["retweet:1"]; got.status != ReceiptFailed || got.code != "http_403" {
		t.Fatalf("failed repost: %+v", got)
	}
	store.receipts["first-comment"] = &receipt{status: ReceiptPending}
	provider.err = errors.Join(socialapi.ErrUnsupported)
	run(AutomationStep{Key: "first-comment", Kind: AutomationFirstComment})
	if got := store.receipts["first-comment"]; got.status != ReceiptSkipped || got.code != "unsupported" {
		t.Fatalf("unsupported: %+v", got)
	}
}

// A YouTube thumbnail is a follow-up of the live video (PB-03): planned only
// with a thumbnail to set, sent with that image, and a refusal is recorded on
// its own receipt while the video stays published.
func TestYouTubeThumbnailIsAFollowUp(t *testing.T) {
	published := time.Date(2026, 11, 13, 9, 0, 0, 0, time.UTC)
	no := false
	cover := &publishing.MediaAsset{AssetID: "thumb-1", ObjectKey: "org/thumb.png", MediaType: "image/png"}
	job := PreparedPublication{PostID: "post-1", Platform: "youtube", Cover: cover, Options: &postoptions.PublishOptions{
		YouTube: &postoptions.YouTubeOptions{Title: "Launch", Privacy: "public", MadeForKids: &no, ThumbnailAssetID: "thumb-1"}}}
	steps := automationPlan(job, published)
	if len(steps) != 1 || steps[0].Kind != AutomationThumbnail || steps[0].Key != "thumbnail" || !steps[0].At.Equal(published) {
		t.Fatalf("steps = %+v", steps)
	}
	without := job
	without.Options = &postoptions.PublishOptions{YouTube: &postoptions.YouTubeOptions{Title: "Launch", Privacy: "public", MadeForKids: &no}}
	if steps := automationPlan(without, published); len(steps) != 0 {
		t.Fatalf("a video without a thumbnail planned %+v", steps)
	}

	store := &receiptStore{receipts: map[string]*receipt{"thumbnail": {status: ReceiptPending}}}
	provider := &fakeAutomator{err: httpError(403)}
	result, err := NewActivities(store, provider).RunAutomation(context.Background(), AutomationInput{Job: job, ProviderID: "vid1", Step: steps[0]})
	if err != nil {
		t.Fatal(err)
	}
	if got := store.receipts["thumbnail"]; !result.Settled || got.status != ReceiptFailed || got.code != "http_403" {
		t.Fatalf("refused thumbnail: %+v %+v", result, got)
	}
	if call := provider.calls[0]; call.Kind != AutomationThumbnail || call.RemotePostID != "vid1" || call.Media != cover {
		t.Fatalf("thumbnail request = %+v", call)
	}

	// The image was gone when the video went out: skipped and named, nothing sent.
	gone := job
	gone.Cover = nil
	if steps := automationPlan(gone, published); len(steps) != 1 || steps[0].Kind != AutomationThumbnail {
		t.Fatalf("a missing thumbnail was not reported: %+v", steps)
	}
	store.receipts["thumbnail"] = &receipt{status: ReceiptPending}
	if _, err := NewActivities(store, provider).RunAutomation(context.Background(), AutomationInput{Job: gone, ProviderID: "vid1", Step: steps[0]}); err != nil {
		t.Fatal(err)
	}
	if got := store.receipts["thumbnail"]; got.status != ReceiptSkipped || got.code != "media_unavailable" || len(provider.calls) != 1 {
		t.Fatalf("missing thumbnail: %+v, calls %d", got, len(provider.calls))
	}
	// An Instagram reel's cover goes with the reel: no thumbnail step.
	reel := PreparedPublication{PostID: "post-2", Platform: "instagram-standalone", Cover: cover,
		Options: &postoptions.PublishOptions{Instagram: &postoptions.InstagramOptions{CoverAssetID: "thumb-1"}}}
	if steps := automationPlan(reel, published); len(steps) != 0 {
		t.Fatalf("an Instagram cover planned %+v", steps)
	}
}

func TestAutomationFailureCodeClassifiesUnknownDelivery(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"socialapi unknown delivery", socialapi.NewError(504, true, "timeout"), "UNKNOWN_DELIVERY"},
		{"deadline exceeded", context.DeadlineExceeded, "UNKNOWN_DELIVERY"},
		{"net error", &net.OpError{Op: "read", Err: errors.New("reset")}, "UNKNOWN_DELIVERY"},
		{"coded refusal", socialapi.NewCodedError(429, "X_LINK_QUOTA_EXCEEDED", "quota"), "X_LINK_QUOTA_EXCEEDED"},
	} {
		if got := automationFailureCode(tc.err); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRunAutomationsPreventsDoublePostOnAmbiguousFailure(t *testing.T) {
	store := &receiptStore{receipts: map[string]*receipt{}}
	job := PreparedPublication{
		PostID:   "post-plug",
		Platform: "x",
		AutoActions: &postoptions.AutoActions{
			PlugAtLikes: 10,
			PlugText:    "Check out our launch!",
		},
	}
	activities := NewActivities(store, &fakeAutomator{})
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterActivityWithOptions(activities.PlanAutomations, activity.RegisterOptions{Name: PlanAutomationsActivityName})
	env.RegisterActivityWithOptions(activities.SettleFailedAutomation, activity.RegisterOptions{Name: SettleFailedAutomationActivityName})
	runCalls := 0
	env.RegisterActivityWithOptions(func(context.Context, AutomationInput) (AutomationResult, error) {
		runCalls++
		return AutomationResult{}, errors.New("worker crashed after send")
	}, activity.RegisterOptions{Name: RunAutomationActivityName})

	wf := func(ctx workflow.Context) error {
		runAutomations(ctx, WorkflowInput{ActivityTaskQueue: DefaultActivityQueue, MainTaskQueue: DefaultWorkflowQueue}, job, "remote-1")
		return nil
	}
	env.ExecuteWorkflow(wf)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if runCalls != 1 {
		t.Fatalf("expected 1 RunAutomation attempt (never retry ambiguous plug into duplicate), got %d", runCalls)
	}
	r := store.receipts["plug"]
	if r == nil || r.status != ReceiptFailed || r.code != "UNKNOWN_DELIVERY" {
		t.Fatalf("expected plug receipt settled as failed/UNKNOWN_DELIVERY, got %+v", r)
	}
}

type sequenceAutomator struct {
	results []socialapi.AutomationResult
	errs    []error
	calls   int
}

func (s *sequenceAutomator) Publish(context.Context, socialapi.PublishInput) (string, error) {
	return "", nil
}
func (s *sequenceAutomator) Status(context.Context, socialapi.StatusInput) (socialapi.StatusResult, error) {
	return socialapi.StatusResult{}, nil
}
func (s *sequenceAutomator) Automate(context.Context, socialapi.AutomationInput) (socialapi.AutomationResult, error) {
	idx := s.calls
	s.calls++
	var res socialapi.AutomationResult
	if idx < len(s.results) {
		res = s.results[idx]
	}
	var err error
	if idx < len(s.errs) {
		err = s.errs[idx]
	}
	return res, err
}

func TestRunAutomationsAllowsRetryAfterPreSendPublisherUnavailable(t *testing.T) {
	job := PreparedPublication{
		PostID:   "post-plug-retry",
		Platform: "x",
		AutoActions: &postoptions.AutoActions{
			PlugAtLikes: 10,
			PlugText:    "Check out our launch!",
		},
	}

	t.Run("proven pre-send unavailable retries on next step", func(t *testing.T) {
		store := &receiptStore{receipts: map[string]*receipt{}}
		provider := &sequenceAutomator{
			errs:    []error{socialapi.NewCodedError(503, publishing.FailurePublisherUnavailable, "circuit open"), nil},
			results: []socialapi.AutomationResult{{}, {Done: true, RemoteID: "plug-1"}},
		}
		activities := NewActivities(store, provider)
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		env.RegisterActivityWithOptions(activities.PlanAutomations, activity.RegisterOptions{Name: PlanAutomationsActivityName})
		env.RegisterActivityWithOptions(activities.SettleFailedAutomation, activity.RegisterOptions{Name: SettleFailedAutomationActivityName})
		env.RegisterActivityWithOptions(activities.RunAutomation, activity.RegisterOptions{Name: RunAutomationActivityName})

		wf := func(ctx workflow.Context) error {
			runAutomations(ctx, WorkflowInput{ActivityTaskQueue: DefaultActivityQueue, MainTaskQueue: DefaultWorkflowQueue}, job, "remote-1")
			return nil
		}
		env.ExecuteWorkflow(wf)
		if err := env.GetWorkflowError(); err != nil {
			t.Fatal(err)
		}
		if provider.calls != 2 {
			t.Fatalf("expected 2 Automate calls (retry after proven pre-send unavailability), got %d", provider.calls)
		}
		if got := store.receipts["plug"]; got == nil || got.status != ReceiptDone {
			t.Fatalf("expected plug receipt done after retry, got %+v", got)
		}
	})

	t.Run("unknown delivery with same code settles failed without retry", func(t *testing.T) {
		store := &receiptStore{receipts: map[string]*receipt{}}
		ambiguous := socialapi.NewCodedError(503, publishing.FailurePublisherUnavailable, "timeout after send")
		ambiguous.UnknownDelivery = true
		provider := &sequenceAutomator{
			errs: []error{ambiguous},
		}
		activities := NewActivities(store, provider)
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		env.RegisterActivityWithOptions(activities.PlanAutomations, activity.RegisterOptions{Name: PlanAutomationsActivityName})
		env.RegisterActivityWithOptions(activities.SettleFailedAutomation, activity.RegisterOptions{Name: SettleFailedAutomationActivityName})
		env.RegisterActivityWithOptions(activities.RunAutomation, activity.RegisterOptions{Name: RunAutomationActivityName})

		wf := func(ctx workflow.Context) error {
			runAutomations(ctx, WorkflowInput{ActivityTaskQueue: DefaultActivityQueue, MainTaskQueue: DefaultWorkflowQueue}, job, "remote-1")
			return nil
		}
		env.ExecuteWorkflow(wf)
		if err := env.GetWorkflowError(); err != nil {
			t.Fatal(err)
		}
		if provider.calls != 1 {
			t.Fatalf("expected 1 Automate call (never retry ambiguous delivery), got %d", provider.calls)
		}
		if got := store.receipts["plug"]; got == nil || got.status != ReceiptFailed || got.code != "UNKNOWN_DELIVERY" {
			t.Fatalf("expected plug receipt failed/UNKNOWN_DELIVERY, got %+v", got)
		}
	})
}
