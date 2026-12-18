package temporalpublishing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/postoptions"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialapi"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
)

type ActivityStore interface {
	CancelIneligible(context.Context, *ent.ScheduledPost, string, string) error
	Claim(context.Context, string, string, time.Time) (bool, error)
	Complete(context.Context, *ent.ScheduledPost, publishing.Attempt, string, string) error
	Fail(context.Context, *ent.ScheduledPost, publishing.Attempt, string, *time.Time, string) error
	FailUnknown(context.Context, string, string, int, string) error
	FailUnsent(context.Context, *ent.ScheduledPost, string, string) error
	LoadPublishJob(context.Context, string, string) (publishing.PublishJob, error)
	PostScheduledFor(context.Context, string, string) (time.Time, error)
	StartAttempt(context.Context, *ent.ScheduledPost, string, int) (publishing.Attempt, error)
}

type Provider interface {
	Publish(context.Context, socialapi.PublishInput) (string, error)
	Status(context.Context, socialapi.StatusInput) (socialapi.StatusResult, error)
}

type Activities struct {
	provider Provider
	store    ActivityStore
	now      func() time.Time
}

func NewActivities(store ActivityStore, provider Provider) *Activities {
	return &Activities{provider: provider, store: store, now: time.Now}
}

// LatePublicationWindow is how late a post may still start publishing. A
// post that could not start within it (its worker or Temporal was down) is
// not sent: it fails as MISSED_WINDOW so a person publishes or reschedules it
// knowingly, rather than an old post appearing hours after its moment.
const LatePublicationWindow = time.Hour

// errMissedWindow stops a send that would start past LatePublicationWindow.
var errMissedWindow = errors.New("publication missed its late window")

// errPublishingPaused holds a due post while PUBLISHING_PAUSED=true, set
// during a database restore (docs/deployment.md). Prepare fails before it
// claims the post, so nothing is sent and the post stays SCHEDULED for the
// dispatcher to start again once the pause is cleared.
var errPublishingPaused = errors.New("publishing is paused")

func publishingWorkerCtx(ctx context.Context, reason string) context.Context {
	return tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{
		Reason: reason,
		Source: "temporalpublishing",
	})
}

func (a *Activities) Prepare(ctx context.Context, input PrepareInput) (PreparedPublication, error) {
	ctx = publishingWorkerCtx(ctx, "worker:scheduled-posts-prepare")
	// Read on every call, not cached at startup.
	if os.Getenv("PUBLISHING_PAUSED") == "true" {
		slog.WarnContext(ctx, "publication held: publishing is paused", "post", input.PostID)
		return PreparedPublication{}, errPublishingPaused
	}
	now := a.now().UTC()
	claimed, err := a.store.Claim(ctx, input.PostID, input.RunID, now)
	if err != nil || !claimed {
		return PreparedPublication{}, err
	}
	job, err := a.store.LoadPublishJob(ctx, input.PostID, input.RunID)
	if err != nil {
		if errors.Is(err, publishing.ErrNotFound) || errors.Is(err, publishing.ErrNotEligible) {
			return PreparedPublication{}, nil
		}
		return PreparedPublication{}, err
	}
	late := now.Sub(job.Post.ScheduledFor)
	switch {
	case job.Ineligible == publishing.FailureMediaUnavailable:
		slog.WarnContext(ctx, "publication failed before sending", "post", job.Post.ID, "failureCode", job.Ineligible)
		return PreparedPublication{}, a.store.FailUnsent(ctx, job.Post, job.Ineligible, input.RunID)
	case !job.WorkspaceActive:
		slog.WarnContext(ctx, "publication cancelled as ineligible", "post", job.Post.ID, "failureCode", job.Ineligible)
		return PreparedPublication{}, a.store.CancelIneligible(ctx, job.Post, job.Ineligible, input.RunID)
	case late > LatePublicationWindow:
		slog.WarnContext(ctx, "publication missed its window", "post", job.Post.ID, "lateSeconds", int(late.Seconds()))
		return PreparedPublication{}, a.store.FailUnsent(ctx, job.Post, publishing.FailureMissedWindow, input.RunID)
	}
	slog.InfoContext(ctx, "publication starting", "post", job.Post.ID, "platform", job.Connection.Platform, "lateSeconds", int(max(late, 0).Seconds()))
	return PreparedPublication{
		AssetMediaType: job.AssetMediaType, AssetObjectKey: job.AssetObjectKey, Assets: job.Assets, Replies: job.Replies, ReplyTo: job.ReplyTo,
		AutoActions: optionalActions(job.AutoActions), Poll: optionalPoll(job.Poll), Options: optionalOptions(job.Options),
		Document: job.Document, Cover: job.Cover, Captions: job.Captions,
		Caption: job.Post.Caption, DestinationID: job.Connection.ExternalAccountID,
		OrganizationID: job.Post.OrganizationID, Platform: job.Connection.Platform,
		PostID: job.Post.ID, ProviderSettings: job.Connection.ProviderSettings,
		Ready: true, SecretReference: job.Connection.SecretReference,
	}, nil
}

// errScheduleUnreadable marks a transient DB failure reading ScheduledFor
// before any provider request is attempted.
var errScheduleUnreadable = errors.New("publication schedule is temporarily unreadable")

func hasThreadProgress(p postoptions.ThreadProgress) bool {
	return p.Publication != nil || len(p.Receipts) > 0 || len(p.Quotes) > 0 || p.Posted > 0 || p.Total > 0 || p.LastReplyID != ""
}

func nonRetryableStoreErr(err error) error {
	if errors.Is(err, publishing.ErrNotFound) || errors.Is(err, publishing.ErrInvalidState) {
		return temporal.NewNonRetryableApplicationError(err.Error(), "store_permanent_error", err)
	}
	return err
}

const activityHeartbeatInterval = 15 * time.Second

func withActivityHeartbeat[T any](ctx context.Context, fn func(context.Context) (T, error)) (T, error) {
	if !activity.IsActivity(ctx) {
		return fn(ctx)
	}
	label := activity.GetInfo(ctx).ActivityType.Name
	hbCtx, cancelHB := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		// time.NewTicker waits one interval before the first tick so fast activities emit zero RPCs.
		ticker := time.NewTicker(activityHeartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				activity.RecordHeartbeat(hbCtx, label)
			}
		}
	}()
	defer func() {
		cancelHB()
		<-done
	}()
	return fn(ctx)
}

func (a *Activities) Publish(ctx context.Context, input PublishInput) (PublishResult, error) {
	ctx = publishingWorkerCtx(ctx, "worker:scheduled-posts-publish")
	return withActivityHeartbeat(ctx, func(ctx context.Context) (PublishResult, error) {
		return a.publishV1(ctx, input)
	})
}

func (a *Activities) publishV1(ctx context.Context, input PublishInput) (PublishResult, error) {
	runID := input.RunID
	post := &ent.ScheduledPost{ID: input.Job.PostID, OrganizationID: input.Job.OrganizationID, Caption: input.Job.Caption, TriggerRunID: &runID}
	attempt, err := a.store.StartAttempt(ctx, post, input.RunID, input.AttemptNumber)
	if err != nil {
		return PublishResult{}, nonRetryableStoreErr(err)
	}
	receipt, publishErr := a.publish(ctx, socialapi.PublishInput{
		AssetMediaType: input.Job.AssetMediaType, AssetObjectKey: input.Job.AssetObjectKey, Assets: input.Job.Assets, Replies: input.Job.Replies, ReplyTo: input.Job.ReplyTo, Poll: input.Job.Poll,
		Options: input.Job.Options, Document: input.Job.Document, Cover: input.Job.Cover, Captions: input.Job.Captions,
		Caption: input.Job.Caption, DestinationID: input.Job.DestinationID,
		OrganizationID: input.Job.OrganizationID, Platform: input.Job.Platform,
		PostID:           input.Job.PostID,
		ProviderSettings: input.Job.ProviderSettings, SecretReference: input.Job.SecretReference,
	})
	providerID := receipt.PostID
	if publishErr == nil {
		if err := a.store.Complete(ctx, post, attempt, providerID, input.RunID); err != nil {
			return PublishResult{}, nonRetryableStoreErr(err)
		}
		return PublishResult{Outcome: OutcomePublished, ProviderID: providerID}, nil
	}

	providerErr := &socialapi.Error{}
	errors.As(publishErr, &providerErr)
	failureCode := failureCodeFor(ctx, input.Job, publishErr)
	if providerErr.UnknownDelivery {
		if err := a.store.FailUnknown(ctx, post.ID, input.RunID, input.AttemptNumber, providerMessage(publishErr)); err != nil {
			return PublishResult{}, nonRetryableStoreErr(err)
		}
		return PublishResult{FailureCode: failureCode, Outcome: OutcomeFailed}, nil
	}
	attempt.ProviderMessage = providerMessage(publishErr)
	if ((providerErr.Status == 429 && !providerErr.UnknownDelivery) || errors.Is(publishErr, errScheduleUnreadable)) && input.AttemptNumber < input.MaxAttempts {
		retryAt := a.now().UTC().Add(input.RetryDelay)
		if err := a.store.Fail(ctx, post, attempt, failureCode, &retryAt, input.RunID); err != nil {
			return PublishResult{}, nonRetryableStoreErr(err)
		}
		return PublishResult{
			FailureCode: failureCode, NextAttempt: input.AttemptNumber + 1,
			Outcome: OutcomeRetry, RetryAfter: input.RetryDelay,
		}, nil
	}
	if err := a.store.Fail(ctx, post, attempt, failureCode, nil, input.RunID); err != nil {
		return PublishResult{}, nonRetryableStoreErr(err)
	}
	return PublishResult{FailureCode: failureCode, Outcome: OutcomeFailed}, nil
}

// failureCodeFor is the code a failed publication keeps: missed window, a
// cause the publisher named, the provider's status, or PUBLISHER_ERROR for a
// fault with no provider status, which is logged because the code cannot
// carry it.
func failureCodeFor(ctx context.Context, job PreparedPublication, err error) string {
	if errors.Is(err, errMissedWindow) {
		return publishing.FailureMissedWindow
	}
	providerErr := &socialapi.Error{}
	if !errors.As(err, &providerErr) {
		slog.ErrorContext(ctx, "publication failed without a provider status", "post", job.PostID, "platform", job.Platform, "error", err)
		return publishing.FailurePublisherError
	}
	if providerErr.Code != "" && !providerErr.UnknownDelivery {
		return providerErr.Code
	}
	return publishing.ProviderFailureCode(providerErr.Status, providerErr.UnknownDelivery)
}

func (a *Activities) MarkUnknown(ctx context.Context, input MarkUnknownInput) error {
	ctx = publishingWorkerCtx(ctx, "worker:scheduled-posts-mark-unknown")
	if err := a.recordProgress(ctx, input.PostID, input.Progress); err != nil {
		return nonRetryableStoreErr(err)
	}
	return nonRetryableStoreErr(a.store.FailUnknown(ctx, input.PostID, input.RunID, input.AttemptNumber, input.ProviderMessage))
}

func (a *Activities) Begin(ctx context.Context, input BeginInput) (BeginResult, error) {
	ctx = publishingWorkerCtx(ctx, "worker:scheduled-posts-begin")
	runID := input.RunID
	post := &ent.ScheduledPost{
		ID: input.Job.PostID, OrganizationID: input.Job.OrganizationID,
		Caption: input.Job.Caption, TriggerRunID: &runID,
	}
	attempt, err := a.store.StartAttempt(ctx, post, input.RunID, input.AttemptNumber)
	if err != nil {
		return BeginResult{}, nonRetryableStoreErr(err)
	}
	return BeginResult{AttemptID: attempt.ID, AttemptNumber: attempt.Number}, nil
}

func optionalActions(actions postoptions.AutoActions) *postoptions.AutoActions {
	if actions.Empty() {
		return nil
	}
	return &actions
}

func optionalOptions(options postoptions.PublishOptions) *postoptions.PublishOptions {
	if options.Empty() {
		return nil
	}
	return &options
}

func optionalPoll(poll postoptions.Poll) *postoptions.Poll {
	if len(poll.Options) == 0 {
		return nil
	}
	return &poll
}

// threadPublisher publishes and reports how far a thread got.
type threadPublisher interface {
	PublishThread(context.Context, socialapi.PublishInput) (socialapi.Receipt, error)
}

// threadRecorder keeps a thread's progress on its post.
type threadRecorder interface {
	RecordThread(context.Context, string, postoptions.ThreadProgress) error
}

// publish uses the provider's thread-aware call when it has one, and keeps
// the thread's progress; a progress that cannot be kept is logged, since
// the post is live either way. It checks the late window again first: the
// send runs on the activity queue, whose worker may start it long after
// Prepare checked, and a post that cannot be checked is not sent.
func (a *Activities) publish(ctx context.Context, input socialapi.PublishInput) (socialapi.Receipt, error) {
	scheduledFor, err := a.store.PostScheduledFor(ctx, input.OrganizationID, input.PostID)
	if errors.Is(err, publishing.ErrNotEligible) {
		return socialapi.Receipt{}, &socialapi.Error{Code: publishing.FailureAccountUnavailable}
	}
	if err != nil {
		slog.ErrorContext(ctx, "publication not sent: its schedule could not be read", "post", input.PostID, "error", err)
		if !errors.Is(err, publishing.ErrNotFound) {
			return socialapi.Receipt{}, fmt.Errorf("%w: %w", errScheduleUnreadable, err)
		}
		return socialapi.Receipt{}, err
	}
	if late := a.now().UTC().Sub(scheduledFor); late > LatePublicationWindow {
		slog.WarnContext(ctx, "publication missed its window", "post", input.PostID, "lateSeconds", int(late.Seconds()))
		return socialapi.Receipt{}, errMissedWindow
	}
	threads, ok := a.provider.(threadPublisher)
	if !ok {
		id, err := a.provider.Publish(ctx, input)
		return socialapi.Receipt{PostID: id}, err
	}
	receipt, err := threads.PublishThread(ctx, input)
	if err != nil && !hasThreadProgress(receipt.Thread) {
		return socialapi.Receipt{}, err
	}
	if recorder, ok := a.store.(threadRecorder); ok {
		if err := recorder.RecordThread(ctx, input.PostID, receipt.Thread); err != nil {
			slog.ErrorContext(ctx, "thread progress was not recorded", "post", input.PostID, "error", err)
		}
	}
	return receipt, err
}

// autoActor runs a live post's follow-ups (repost, plug, quote).
type autoActor interface {
	AutoAct(context.Context, socialapi.AutoActionInput) (socialapi.AutoActionResult, error)
}

// autoActionRecorder records a follow-up that went out (RFC 024).
type autoActionRecorder interface {
	RecordAutoAction(context.Context, string, string) error
}

// connectionChecker reports whether a post's account may still act.
type connectionChecker interface {
	PostConnectionActive(context.Context, string) (bool, error)
}

// RunAutoActions runs the follow-ups due now; a provider without them has
// nothing to do, so every one reports done. An account removed from its
// social set since the post went out (RFC 024) takes no further action.
func (a *Activities) RunAutoActions(ctx context.Context, input AutoActionsInput) (AutoActionsResult, error) {
	ctx = publishingWorkerCtx(ctx, "worker:scheduled-posts-auto-actions")
	return withActivityHeartbeat(ctx, func(ctx context.Context) (AutoActionsResult, error) {
		return a.runAutoActions(ctx, input)
	})
}

func (a *Activities) runAutoActions(ctx context.Context, input AutoActionsInput) (AutoActionsResult, error) {
	actor, ok := a.provider.(autoActor)
	actions := input.Job.AutoActions
	if !ok || actions == nil {
		return AutoActionsResult{Plugged: true, Quoted: true, Reposted: true}, nil
	}
	if checker, ok := a.store.(connectionChecker); ok {
		active, err := checker.PostConnectionActive(ctx, input.Job.PostID)
		if err != nil {
			return AutoActionsResult{}, err
		}
		if !active {
			return AutoActionsResult{Plugged: true, Quoted: true, Reposted: true}, nil
		}
	}
	result, err := actor.AutoAct(ctx, socialapi.AutoActionInput{
		DestinationID: input.Job.DestinationID, OrganizationID: input.Job.OrganizationID,
		Platform: input.Job.Platform, SecretReference: input.Job.SecretReference, RemotePostID: input.ProviderID,
		Repost: input.Repost, RepostAtLikes: actions.RepostAtLikes,
		Plug: input.Plug, PlugAtLikes: actions.PlugAtLikes, PlugText: actions.PlugText,
		Quote: input.Quote, QuoteText: actions.QuoteText,
	})
	// A follow-up that went out on X is activity people can be told about.
	if recorder, ok := a.store.(autoActionRecorder); ok && err == nil && input.Job.Platform == "x" {
		for kind, done := range map[string]bool{
			"post.auto_repost_published": input.Repost && result.Reposted && actions.RepostAtLikes > 0,
			"post.auto_plug_published":   input.Plug && result.Plugged && actions.PlugAtLikes > 0,
		} {
			if done {
				if recordErr := recorder.RecordAutoAction(ctx, input.Job.PostID, kind); recordErr != nil {
					return AutoActionsResult{}, recordErr
				}
			}
		}
	}
	return AutoActionsResult{Plugged: result.Plugged, Quoted: result.Quoted, Reposted: result.Reposted}, err
}

func (a *Activities) Submit(ctx context.Context, input SubmitInput) (PublishResult, error) {
	ctx = publishingWorkerCtx(ctx, "worker:scheduled-posts-submit")
	return withActivityHeartbeat(ctx, func(ctx context.Context) (PublishResult, error) {
		return a.submit(ctx, input)
	})
}

func (a *Activities) submit(ctx context.Context, input SubmitInput) (PublishResult, error) {
	receipt, err := a.publish(ctx, socialapi.PublishInput{
		AssetMediaType: input.Job.AssetMediaType, AssetObjectKey: input.Job.AssetObjectKey, Assets: input.Job.Assets, Replies: input.Job.Replies, ReplyTo: input.Job.ReplyTo, Poll: input.Job.Poll,
		Options: input.Job.Options, Document: input.Job.Document, Cover: input.Job.Cover, Captions: input.Job.Captions,
		Caption: input.Job.Caption, DestinationID: input.Job.DestinationID,
		OrganizationID: input.Job.OrganizationID, Platform: input.Job.Platform,
		PostID:           input.Job.PostID,
		ProviderSettings: input.Job.ProviderSettings, SecretReference: input.Job.SecretReference,
	})
	providerID := receipt.PostID
	var progress *postoptions.ThreadProgress
	if hasThreadProgress(receipt.Thread) {
		progress = &receipt.Thread
	}
	if err == nil {
		// Evidence for reconciliation should recording the receipt fail later.
		slog.InfoContext(ctx, "provider accepted publication", "post", input.Job.PostID, "platform", input.Job.Platform, "remotePostId", providerID)
		if direct, ok := a.provider.(interface{ PublishesSynchronously() bool }); ok && direct.PublishesSynchronously() {
			return PublishResult{Outcome: OutcomePublished, ProviderID: providerID, Progress: progress}, nil
		}
		return PublishResult{Outcome: OutcomePending, ProviderID: providerID}, nil
	}
	if errors.Is(err, errScheduleUnreadable) {
		return PublishResult{FailureCode: publishing.FailurePublisherError, Outcome: OutcomeRetry, ProviderMessage: errScheduleUnreadable.Error()}, nil
	}
	providerErr := &socialapi.Error{}
	errors.As(err, &providerErr)
	failureCode := failureCodeFor(ctx, input.Job, err)
	message := providerMessage(err)
	if providerErr.UnknownDelivery {
		return PublishResult{FailureCode: failureCode, Outcome: OutcomeUnknown, ProviderID: providerID, Progress: progress, ProviderMessage: message}, nil
	}
	if providerErr.Status == 429 {
		return PublishResult{FailureCode: failureCode, Outcome: OutcomeRetry, RetryAfter: providerErr.RetryAfter, ProviderMessage: message}, nil
	}
	return PublishResult{FailureCode: failureCode, Outcome: OutcomeFailed, ProviderMessage: message}, nil
}

func (a *Activities) Check(ctx context.Context, input CheckInput) (PublishResult, error) {
	ctx = publishingWorkerCtx(ctx, "worker:scheduled-posts-check")
	status, err := a.provider.Status(ctx, socialapi.StatusInput{
		PostID: input.ProviderID, SecretReference: input.Job.SecretReference,
	})
	if err != nil {
		return PublishResult{}, err
	}
	switch status.State {
	case "PUBLISHED":
		return PublishResult{Outcome: OutcomePublished, ProviderID: status.ProviderPostID}, nil
	case "ERROR":
		return PublishResult{FailureCode: "SOCIAL_ERROR", Outcome: OutcomeFailed}, nil
	case "QUEUE":
		return PublishResult{Outcome: OutcomePending, ProviderID: input.ProviderID}, nil
	default:
		return PublishResult{}, fmt.Errorf("unexpected social post state %q", status.State)
	}
}

func (a *Activities) CompleteV2(ctx context.Context, input CompleteInput) error {
	ctx = publishingWorkerCtx(ctx, "worker:scheduled-posts-complete")
	if err := a.recordProgress(ctx, input.Job.PostID, input.Progress); err != nil {
		return nonRetryableStoreErr(err)
	}
	runID := input.RunID
	post := &ent.ScheduledPost{
		ID: input.Job.PostID, OrganizationID: input.Job.OrganizationID,
		Caption: input.Job.Caption, TriggerRunID: &runID,
	}
	return nonRetryableStoreErr(a.store.Complete(ctx, post, publishing.Attempt{ID: input.AttemptID}, input.ProviderID, input.RunID))
}

func (a *Activities) FailV2(ctx context.Context, input FailInput) error {
	ctx = publishingWorkerCtx(ctx, "worker:scheduled-posts-fail")
	runID := input.RunID
	post := &ent.ScheduledPost{
		ID: input.Job.PostID, OrganizationID: input.Job.OrganizationID,
		Caption: input.Job.Caption, TriggerRunID: &runID,
	}
	var retryAt *time.Time
	if !input.RetryAt.IsZero() {
		retryAt = &input.RetryAt
	}
	return nonRetryableStoreErr(a.store.Fail(ctx, post, publishing.Attempt{ID: input.AttemptID, Number: input.AttemptNumber, ProviderMessage: input.ProviderMessage},
		input.FailureCode, retryAt, input.RunID))
}

// providerMessage is the provider's explanation of a failure when the
// publisher kept one, else the publisher's own message, redacted before it
// enters workflow history: a transport error's text can carry a token in a URL.
func providerMessage(err error) string {
	var providerErr *socialapi.Error
	if errors.As(err, &providerErr) && providerErr.ProviderMessage != "" {
		return publishing.RedactProviderMessage(providerErr.ProviderMessage)
	}
	if err == nil {
		return ""
	}
	return publishing.RedactProviderMessage(err.Error())
}

// recordProgress runs inside retryable outcome activities, never resubmitting a post.
func (a *Activities) recordProgress(ctx context.Context, postID string, progress *postoptions.ThreadProgress) error {
	if progress == nil {
		return nil
	}
	recorder, ok := a.store.(threadRecorder)
	if !ok {
		return errors.New("publication receipt storage is unavailable")
	}
	return recorder.RecordThread(ctx, postID, *progress)
}
