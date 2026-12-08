package temporaldocsync

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/docsync"
)

type fakeRunner struct {
	syncCalls  int
	driveCalls int
	syncErrs   []error
	driveErrs  []error
	onSync     func(callIdx int)
	sleep      time.Duration
}

func (f *fakeRunner) SyncBinding(_ context.Context, _, _, _ string) (int, error) {
	idx := f.syncCalls
	f.syncCalls++
	if f.sleep > 0 {
		time.Sleep(f.sleep)
	}
	if f.onSync != nil {
		f.onSync(idx)
	}
	if idx < len(f.syncErrs) && f.syncErrs[idx] != nil {
		return 0, f.syncErrs[idx]
	}
	return 3, nil
}

func (f *fakeRunner) ProcessDriveChanges(_ context.Context, _, _, _ string) (int, error) {
	idx := f.driveCalls
	f.driveCalls++
	if f.sleep > 0 {
		time.Sleep(f.sleep)
	}
	if idx < len(f.driveErrs) && f.driveErrs[idx] != nil {
		return 0, f.driveErrs[idx]
	}
	return 2, nil
}

func TestBackfillBindingRetriesTransientAndSucceeds(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	runner := &fakeRunner{syncErrs: []error{docsync.ErrUnavailable, nil}}
	acts := &Activities{Runner: runner, recordHeartbeat: func(context.Context) {}}
	env.RegisterActivityWithOptions(acts.SyncBinding, activity.RegisterOptions{Name: SyncBindingActivityName})

	env.ExecuteWorkflow(BackfillBinding, BackfillInput{
		OrganizationID: "org_1",
		OwnerUserID:    "user_1",
		BindingID:      "bind_1",
	})
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("expected workflow success after retry, completed=%v err=%v", env.IsWorkflowCompleted(), env.GetWorkflowError())
	}
	var count int
	if err := env.GetWorkflowResult(&count); err != nil || count != 3 {
		t.Fatalf("result=%d err=%v", count, err)
	}
	if runner.syncCalls != 2 {
		t.Fatalf("expected 2 attempts (1 transient retry), got %d", runner.syncCalls)
	}
}

func TestBackfillBindingDoesNotRetryRevokedCredentialsAndScrubsErrors(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	secretErr := fmt.Errorf("provider returned secret-token-xyz: %w", docsync.ErrProviderRevoked)
	runner := &fakeRunner{syncErrs: []error{secretErr}}
	acts := &Activities{Runner: runner, recordHeartbeat: func(context.Context) {}}
	env.RegisterActivityWithOptions(acts.SyncBinding, activity.RegisterOptions{Name: SyncBindingActivityName})

	env.ExecuteWorkflow(BackfillBinding, BackfillInput{
		OrganizationID: "org_1",
		OwnerUserID:    "user_1",
		BindingID:      "bind_1",
	})
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() == nil {
		t.Fatal("expected workflow to fail on revoked credentials")
	}
	if strings.Contains(env.GetWorkflowError().Error(), "secret-token-xyz") {
		t.Fatalf("workflow error leaked sensitive provider text: %v", env.GetWorkflowError())
	}
	var appErr *temporal.ApplicationError
	if !errors.As(env.GetWorkflowError(), &appErr) || !appErr.NonRetryable() {
		t.Fatalf("expected non-retryable ApplicationError, got %v", env.GetWorkflowError())
	}
	if runner.syncCalls != 1 {
		t.Fatalf("expected 1 attempt without retry on revoked token, got %d", runner.syncCalls)
	}
}

func TestBackfillBindingRescansOnMidRunDirtySignal(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	runner := &fakeRunner{
		onSync: func(callIdx int) {
			if callIdx == 0 {
				env.SignalWorkflow(DirtySignalName, nil)
			}
		},
	}
	acts := &Activities{Runner: runner, recordHeartbeat: func(context.Context) {}}
	env.RegisterActivityWithOptions(acts.SyncBinding, activity.RegisterOptions{Name: SyncBindingActivityName})

	env.ExecuteWorkflow(BackfillBinding, BackfillInput{
		OrganizationID: "org_1",
		OwnerUserID:    "user_1",
		BindingID:      "bind_1",
	})
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("expected workflow success, err=%v", env.GetWorkflowError())
	}
	var count int
	if err := env.GetWorkflowResult(&count); err != nil || count != 6 || runner.syncCalls != 2 {
		t.Fatalf("expected 2 passes totaling 6 items, got count=%d calls=%d err=%v", count, runner.syncCalls, err)
	}
}

func TestProcessDriveChangesWorkflowAndErrorClassification(t *testing.T) {
	t.Run("retries transient error and scrubs detail", func(t *testing.T) {
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		runner := &fakeRunner{driveErrs: []error{errors.New("raw-drive-body-secret"), nil}}
		acts := &Activities{Runner: runner, recordHeartbeat: func(context.Context) {}}
		env.RegisterActivityWithOptions(acts.ProcessDriveChanges, activity.RegisterOptions{Name: DriveChangesActName})

		env.ExecuteWorkflow(ProcessDriveChanges, DriveChangesInput{
			OrganizationID: "org_1",
			OwnerUserID:    "user_1",
			ConnectionID:   "conn_1",
		})
		if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
			t.Fatalf("drive changes workflow failed: %v", env.GetWorkflowError())
		}
		var count int
		if err := env.GetWorkflowResult(&count); err != nil || count != 2 || runner.driveCalls != 2 {
			t.Fatalf("count=%d calls=%d err=%v", count, runner.driveCalls, err)
		}
	})

	t.Run("permanent error fails without retry and scrubs body", func(t *testing.T) {
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		runner := &fakeRunner{driveErrs: []error{fmt.Errorf("leaked-token: %w", docsync.ErrForbidden)}}
		acts := &Activities{Runner: runner, recordHeartbeat: func(context.Context) {}}
		env.RegisterActivityWithOptions(acts.ProcessDriveChanges, activity.RegisterOptions{Name: DriveChangesActName})

		env.ExecuteWorkflow(ProcessDriveChanges, DriveChangesInput{
			OrganizationID: "org_1",
			OwnerUserID:    "user_1",
			ConnectionID:   "conn_1",
		})
		if env.GetWorkflowError() == nil || strings.Contains(env.GetWorkflowError().Error(), "leaked-token") || runner.driveCalls != 1 {
			t.Fatalf("expected scrubbed non-retryable error, calls=%d err=%v", runner.driveCalls, env.GetWorkflowError())
		}
	})
}

func TestActivityHeartbeatsFireDuringSlowSync(t *testing.T) {
	var beats atomic.Int32
	runner := &fakeRunner{sleep: 45 * time.Millisecond}
	acts := &Activities{
		Runner:            runner,
		heartbeatInterval: 10 * time.Millisecond,
		recordHeartbeat:   func(context.Context) { beats.Add(1) },
	}
	n, err := acts.SyncBinding(context.Background(), BackfillInput{OrganizationID: "org_1", OwnerUserID: "user_1", BindingID: "bind_1"})
	if err != nil || n != 3 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if beats.Load() < 2 {
		t.Fatalf("expected >= 2 heartbeats during slow sync, got %d", beats.Load())
	}
}

type stubTemporalClient struct {
	client.Client
	calls []struct {
		workflowID   string
		signalName   string
		workflowName string
		taskQueue    string
	}
}

func (s *stubTemporalClient) SignalWithStartWorkflow(
	_ context.Context,
	workflowID string,
	signalName string,
	_ any,
	options client.StartWorkflowOptions,
	workflow any,
	_ ...any,
) (client.WorkflowRun, error) {
	wfName, _ := workflow.(string)
	s.calls = append(s.calls, struct {
		workflowID   string
		signalName   string
		workflowName string
		taskQueue    string
	}{
		workflowID:   workflowID,
		signalName:   signalName,
		workflowName: wfName,
		taskQueue:    options.TaskQueue,
	})
	return nil, nil
}

func TestClientUsesSignalWithStartWorkflow(t *testing.T) {
	stub := &stubTemporalClient{}
	c := &Client{Temporal: stub}
	if err := c.EnqueueBindingSync(context.Background(), "org_1", "user_1", "bind_42"); err != nil {
		t.Fatal(err)
	}
	if err := c.EnqueueDriveChanges(context.Background(), "org_1", "user_1", "conn_7"); err != nil {
		t.Fatal(err)
	}
	if len(stub.calls) != 2 {
		t.Fatalf("expected 2 SignalWithStartWorkflow calls, got %d", len(stub.calls))
	}
	if stub.calls[0].workflowID != "docsync_backfill_bind_42" || stub.calls[0].signalName != DirtySignalName || stub.calls[0].workflowName != BackfillWorkflowName || stub.calls[0].taskQueue != TaskQueue {
		t.Fatalf("unexpected backfill enqueue call: %+v", stub.calls[0])
	}
	if stub.calls[1].workflowID != "docsync_drive_changes_conn_7" || stub.calls[1].signalName != DirtySignalName || stub.calls[1].workflowName != DriveChangesWorkflow || stub.calls[1].taskQueue != TaskQueue {
		t.Fatalf("unexpected drive enqueue call: %+v", stub.calls[1])
	}
	var nilClient Client
	if err := nilClient.EnqueueBindingSync(context.Background(), "org_1", "user_1", "bind_42"); err == nil {
		t.Fatal("expected error when Temporal client is nil")
	}
}

func TestBackfillBindingContinuesAsNewOnFinalDirtySignal(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	runner := &fakeRunner{}
	runner.onSync = func(_ int) {
		env.SignalWorkflow(DirtySignalName, nil)
	}
	acts := &Activities{Runner: runner, recordHeartbeat: func(context.Context) {}}
	env.RegisterWorkflowWithOptions(BackfillBinding, workflow.RegisterOptions{Name: BackfillWorkflowName})
	env.RegisterActivityWithOptions(acts.SyncBinding, activity.RegisterOptions{Name: SyncBindingActivityName})
	env.ExecuteWorkflow(BackfillBinding, BackfillInput{OrganizationID: "org_1", OwnerUserID: "user_1", BindingID: "bind_1"})
	if !workflow.IsContinueAsNewError(env.GetWorkflowError()) {
		t.Fatalf("expected ContinueAsNew error after %d passes, got %v", runner.syncCalls, env.GetWorkflowError())
	}
	if runner.syncCalls != maxDirtyRescans+1 {
		t.Fatalf("expected %d passes before ContinueAsNew, got %d", maxDirtyRescans+1, runner.syncCalls)
	}
}
