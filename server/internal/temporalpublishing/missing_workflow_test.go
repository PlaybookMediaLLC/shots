package temporalpublishing

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"go.temporal.io/api/serviceerror"
	workflowservice "go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

func TestMissingPostWorkflowRunsImmediatelyAndHourly(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	calls := 0
	env.RegisterActivityWithOptions(func(context.Context) (int, error) {
		calls++
		return 0, nil
	}, activity.RegisterOptions{Name: RecoverActivityName})
	env.RegisterDelayedCallback(env.CancelWorkflow, 2*time.Hour+time.Minute)
	env.ExecuteWorkflow(MissingPostWorkflow)
	if calls != 3 {
		t.Fatalf("recovery calls = %d, want 3", calls)
	}
}

func TestMissingPostWorkflowContinuesAsNewAndSurvivesErrors(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	calls := 0
	env.RegisterActivityWithOptions(func(context.Context) (int, error) {
		calls++
		if calls <= 3 {
			// Exhaust all 3 activity retry attempts on the first iteration.
			return 0, errors.New("transient database blip")
		}
		return 0, nil
	}, activity.RegisterOptions{Name: RecoverActivityName})
	env.ExecuteWorkflow(MissingPostWorkflow)
	err := env.GetWorkflowError()
	var continueErr *workflow.ContinueAsNewError
	if !errors.As(err, &continueErr) {
		t.Fatalf("expected ContinueAsNewError after 24 iterations, got %v", err)
	}
	// 3 attempts for the failing first iteration + 23 succeeding iterations = 26 calls.
	if calls != 26 {
		t.Fatalf("recovery calls = %d, want 26", calls)
	}
}

func TestDispatchDueAndRecoverRespectPublishingPaused(t *testing.T) {
	t.Setenv("PUBLISHING_PAUSED", "true")
	// Nil store/scheduler would panic if touched; paused must short-circuit first.
	recovery := NewRecoveryActivities(nil, nil)
	if n, err := recovery.DispatchDue(context.Background()); err != nil || n != 0 {
		t.Fatalf("DispatchDue while paused = (%d, %v), want (0, nil)", n, err)
	}
	if n, err := recovery.Recover(context.Background()); err != nil || n != 0 {
		t.Fatalf("Recover while paused = (%d, %v), want (0, nil)", n, err)
	}
}

type fakeCancelClient struct {
	client.Client
	gotID string
	err   error
}

func (f *fakeCancelClient) CancelWorkflow(_ context.Context, workflowID, _ string) error {
	f.gotID = workflowID
	return f.err
}

func TestCancelMissingWorkflowIgnoresNotFoundAndAlreadyRequested(t *testing.T) {
	fc := &fakeCancelClient{err: serviceerror.NewNotFound("not found")}
	s := NewScheduler(fc, SchedulerConfig{})
	if err := s.CancelMissingWorkflow(context.Background()); err != nil {
		t.Fatalf("expected NotFound to be ignored, got %v", err)
	}
	if fc.gotID != MissingWorkflowID {
		t.Fatalf("cancelled %q, want %q", fc.gotID, MissingWorkflowID)
	}

	fc.err = serviceerror.NewCancellationAlreadyRequested("already cancelling")
	if err := s.CancelMissingWorkflow(context.Background()); err != nil {
		t.Fatalf("expected CancellationAlreadyRequested to be ignored, got %v", err)
	}

	boom := errors.New("temporal unavailable")
	fc.err = boom
	if err := s.CancelMissingWorkflow(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("expected error %v, got %v", boom, err)
	}
}

type fakeRecoveryStore struct {
	stalled     []publishing.StalledPost
	recoverable []publishing.RecoverablePost
	releaseErr  map[string]error
	released    []string
}

func (f *fakeRecoveryStore) ListStalledPosts(context.Context, time.Time, int) ([]publishing.StalledPost, error) {
	return f.stalled, nil
}
func (f *fakeRecoveryStore) ReleaseStalled(_ context.Context, postID, _ string) (string, error) {
	if err := f.releaseErr[postID]; err != nil {
		return "", err
	}
	f.released = append(f.released, postID)
	return "requeued", nil
}
func (f *fakeRecoveryStore) ListRecoverablePostsAfter(_ context.Context, _, _, _ time.Time, afterID string, _ int) ([]publishing.RecoverablePost, error) {
	if afterID != "" {
		return nil, nil
	}
	return f.recoverable, nil
}

type fakeRecoveryScheduler struct {
	runningErr map[string]error
	startErr   map[string]error
	started    []string
}

func (f *fakeRecoveryScheduler) Running(_ context.Context, postID, _ string) (bool, error) {
	if err := f.runningErr[postID]; err != nil {
		return false, err
	}
	return false, nil
}
func (f *fakeRecoveryScheduler) EnsureStarted(_ context.Context, input ScheduleInput) error {
	if err := f.startErr[input.PostID]; err != nil {
		return err
	}
	f.started = append(f.started, input.PostID)
	return nil
}

func TestRecoveryIsolatesPoisonPillPosts(t *testing.T) {
	now := time.Now().UTC()
	errCheck := errors.New("describe failed")
	errRelease := errors.New("release failed")
	errStart := errors.New("start failed")

	store := &fakeRecoveryStore{
		stalled: []publishing.StalledPost{
			{ID: "stalled-bad-check", OrganizationID: "org1", RunID: "run1"},
			{ID: "stalled-bad-release", OrganizationID: "org1", RunID: "run2"},
			{ID: "stalled-healthy", OrganizationID: "org1", RunID: "run3"},
		},
		recoverable: []publishing.RecoverablePost{
			{ID: "due-bad-start", OrganizationID: "org1", ScheduledFor: now},
			{ID: "due-healthy", OrganizationID: "org1", ScheduledFor: now},
		},
		releaseErr: map[string]error{"stalled-bad-release": errRelease},
	}
	sched := &fakeRecoveryScheduler{
		runningErr: map[string]error{"stalled-bad-check": errCheck},
		startErr:   map[string]error{"due-bad-start": errStart},
	}
	rec := &RecoveryActivities{store: store, scheduler: sched}

	released, err := rec.ReleaseStalled(context.Background())
	if released != 1 || len(store.released) != 1 || store.released[0] != "stalled-healthy" {
		t.Fatalf("expected healthy stalled post released despite poison pills, got released=%d list=%v", released, store.released)
	}
	if !errors.Is(err, errCheck) || !errors.Is(err, errRelease) {
		t.Fatalf("expected both poison-pill errors joined, got %v", err)
	}

	started, err := rec.dispatch(context.Background(), time.Time{}, now)
	if started != 1 || len(sched.started) != 1 || sched.started[0] != "due-healthy" {
		t.Fatalf("expected healthy due post started despite poison pill, got started=%d list=%v", started, sched.started)
	}
	if !errors.Is(err, errStart) {
		t.Fatalf("expected start error reported, got %v", err)
	}
}

type fakeDescribeClient struct {
	client.Client
	calls int
}

func (f *fakeDescribeClient) DescribeWorkflowExecution(context.Context, string, string) (*workflowservice.DescribeWorkflowExecutionResponse, error) {
	f.calls++
	return nil, serviceerror.NewNotFound("missing")
}

func TestSchedulerRunningValidatesUUIDBeforeRPC(t *testing.T) {
	fc := &fakeDescribeClient{}
	s := NewScheduler(fc, SchedulerConfig{})
	running, err := s.Running(context.Background(), "post-1", "legacy-non-uuid-run-id")
	if running || err != nil || fc.calls != 0 {
		t.Fatalf("expected (false, nil) with 0 RPC calls for non-UUID runID, got running=%v err=%v calls=%d", running, err, fc.calls)
	}
	// Nil client returns safe error instead of panicking.
	if _, err := (&Scheduler{}).Running(context.Background(), "post-1", ""); !errors.Is(err, errSchedulerUnconfigured) {
		t.Fatalf("expected errSchedulerUnconfigured for nil client, got %v", err)
	}
}
