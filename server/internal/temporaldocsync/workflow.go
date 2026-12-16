// Package temporaldocsync runs durable Temporal workflows for heavy initial
// Notion/Google Drive folder backfills and webhook-triggered Google Drive
// incremental changes.list sweeps. Workflows carry stable IDs only — never
// OAuth tokens, sessions, or document contents.
package temporaldocsync

import (
	"context"
	"errors"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/docsync"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

const (
	TaskQueue               = "platform-docsync"
	BackfillWorkflowName    = "docsync-backfill-binding-v1"
	DriveChangesWorkflow    = "docsync-drive-changes-v1"
	SyncBindingActivityName = "docsync-sync-binding-v1"
	DriveChangesActName     = "docsync-process-drive-changes-v1"
	DirtySignalName         = "docsync-dirty"

	defaultHeartbeatInterval = 30 * time.Second
	maxDirtyRescans          = 5
)

// BackfillInput carries only stable IDs (never tokens or content).
type BackfillInput struct {
	OrganizationID string `json:"organizationId"`
	OwnerUserID    string `json:"ownerUserId"`
	BindingID      string `json:"bindingId"`
}

// DriveChangesInput carries only stable IDs for one Google Drive connection.
type DriveChangesInput struct {
	OrganizationID string `json:"organizationId"`
	OwnerUserID    string `json:"ownerUserId"`
	ConnectionID   string `json:"connectionId"`
}

// SyncRunner executes the domain sync operations inside Temporal activities.
type SyncRunner interface {
	SyncBinding(ctx context.Context, orgID, ownerUserID, bindingID string) (int, error)
	ProcessDriveChanges(ctx context.Context, orgID, ownerUserID, connectionID string) (int, error)
}

// BackfillBinding executes one durable folder/database backfill or resync.
// If additional webhooks or manual sync triggers arrive mid-run via
// SignalWithStartWorkflow(DirtySignalName), the workflow performs a bounded
// follow-up pass so mid-run changes are never dropped.
func BackfillBinding(ctx workflow.Context, input BackfillInput) (int, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout:    15 * time.Minute,
		ScheduleToCloseTimeout: 45 * time.Minute,
		HeartbeatTimeout:       2 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    10 * time.Second,
			BackoffCoefficient: 2.0,
			MaximumInterval:    2 * time.Minute,
			MaximumAttempts:    4,
		},
	})
	return runWithDirtySignal(ctx, SyncBindingActivityName, input)
}

// ProcessDriveChanges executes one durable Google Drive changes.list sweep,
// re-running if a follow-up Drive webhook signals DirtySignalName mid-run.
func ProcessDriveChanges(ctx workflow.Context, input DriveChangesInput) (int, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout:    10 * time.Minute,
		ScheduleToCloseTimeout: 30 * time.Minute,
		HeartbeatTimeout:       2 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    5 * time.Second,
			BackoffCoefficient: 2.0,
			MaximumInterval:    time.Minute,
			MaximumAttempts:    4,
		},
	})
	return runWithDirtySignal(ctx, DriveChangesActName, input)
}

func runWithDirtySignal(ctx workflow.Context, activityName string, input any) (int, error) {
	dirtyCh := workflow.GetSignalChannel(ctx, DirtySignalName)
	total := 0
	for pass := 0; pass <= maxDirtyRescans; pass++ {
		// Drain any coalesced signals queued before this pass starts.
		drainSignalChannel(dirtyCh)
		var count int
		if err := workflow.ExecuteActivity(ctx, activityName, input).Get(ctx, &count); err != nil {
			return total, err
		}
		total += count
		// If no new signal arrived while the activity ran, we are done.
		if !drainSignalChannel(dirtyCh) {
			return total, nil
		}
		if pass == maxDirtyRescans && workflow.GetVersion(ctx, "docsync-continue-as-new", workflow.DefaultVersion, 1) == 1 {
			if err := workflow.Sleep(ctx, 5*time.Second); err != nil {
				return total, err
			}
			return total, workflow.NewContinueAsNewError(ctx, workflow.GetInfo(ctx).WorkflowType.Name, input)
		}
	}
	return total, nil
}

func drainSignalChannel(ch workflow.ReceiveChannel) bool {
	received := false
	for {
		var ignored any
		if !ch.ReceiveAsync(&ignored) {
			return received
		}
		received = true
	}
}

// Activities adapts SyncRunner into Temporal activities with periodic
// heartbeating and strict error classification (permanent auth/not-found errors
// are marked non-retryable and error strings never leak tokens or content).
type Activities struct {
	Runner            SyncRunner
	heartbeatInterval time.Duration
	recordHeartbeat   func(context.Context)
}

func (a *Activities) SyncBinding(ctx context.Context, input BackfillInput) (int, error) {
	ctx = tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{Reason: "worker:docsync-sync-binding", Source: "temporaldocsync"})
	stop := a.startHeartbeats(ctx)
	defer stop()
	n, err := a.Runner.SyncBinding(ctx, input.OrganizationID, input.OwnerUserID, input.BindingID)
	return n, classifyActivityError("sync_binding", err)
}

func (a *Activities) ProcessDriveChanges(ctx context.Context, input DriveChangesInput) (int, error) {
	ctx = tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{Reason: "worker:docsync-drive-changes", Source: "temporaldocsync"})
	stop := a.startHeartbeats(ctx)
	defer stop()
	n, err := a.Runner.ProcessDriveChanges(ctx, input.OrganizationID, input.OwnerUserID, input.ConnectionID)
	return n, classifyActivityError("drive_changes", err)
}

func (a *Activities) startHeartbeats(ctx context.Context) func() {
	interval := a.heartbeatInterval
	if interval <= 0 {
		interval = defaultHeartbeatInterval
	}
	hb := a.recordHeartbeat
	if hb == nil {
		hb = func(ctx context.Context) { activity.RecordHeartbeat(ctx) }
	}
	hbCtx, cancelHB := context.WithCancel(ctx)
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				hb(hbCtx)
			}
		}
	}()
	return func() {
		cancelHB()
		<-exited
	}
}

func classifyActivityError(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	// Never leak provider response bodies, tokens, or document content into Temporal history.
	if errors.Is(err, docsync.ErrProviderRevoked) ||
		errors.Is(err, docsync.ErrForbidden) ||
		errors.Is(err, docsync.ErrUnauthorized) ||
		errors.Is(err, docsync.ErrNotFound) ||
		errors.Is(err, docsync.ErrInvalid) {
		return temporal.NewNonRetryableApplicationError("docsync "+op+" rejected permanently", "DocSyncPermanent", nil)
	}
	return fmt.Errorf("docsync %s transient failure", op)
}

// Register binds all docsync workflows and activities onto a Temporal worker.
func Register(w worker.Worker, runner SyncRunner) {
	acts := &Activities{Runner: runner}
	w.RegisterWorkflowWithOptions(BackfillBinding, workflow.RegisterOptions{Name: BackfillWorkflowName})
	w.RegisterWorkflowWithOptions(ProcessDriveChanges, workflow.RegisterOptions{Name: DriveChangesWorkflow})
	w.RegisterActivityWithOptions(acts.SyncBinding, activity.RegisterOptions{Name: SyncBindingActivityName})
	w.RegisterActivityWithOptions(acts.ProcessDriveChanges, activity.RegisterOptions{Name: DriveChangesActName})
}

// Client implements docsync.SyncDispatcher using Temporal.
type Client struct {
	Temporal client.Client
}

var _ docsync.SyncDispatcher = (*Client)(nil)

func (c *Client) EnqueueBindingSync(ctx context.Context, orgID, ownerUserID, bindingID string) error {
	return c.enqueueWorkflow(ctx, "docsync_backfill_"+bindingID, 50*time.Minute, BackfillWorkflowName, BackfillInput{
		OrganizationID: orgID,
		OwnerUserID:    ownerUserID,
		BindingID:      bindingID,
	})
}

func (c *Client) EnqueueDriveChanges(ctx context.Context, orgID, ownerUserID, connectionID string) error {
	return c.enqueueWorkflow(ctx, "docsync_drive_changes_"+connectionID, 35*time.Minute, DriveChangesWorkflow, DriveChangesInput{
		OrganizationID: orgID,
		OwnerUserID:    ownerUserID,
		ConnectionID:   connectionID,
	})
}

func (c *Client) enqueueWorkflow(ctx context.Context, workflowID string, runTimeout time.Duration, workflowName string, input any) error {
	if c == nil || c.Temporal == nil {
		return errors.New("docsync temporal client is not configured")
	}
	_, err := c.Temporal.SignalWithStartWorkflow(ctx, workflowID, DirtySignalName, nil, client.StartWorkflowOptions{
		ID:                       workflowID,
		TaskQueue:                TaskQueue,
		WorkflowIDReusePolicy:    enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE,
		WorkflowRunTimeout:       runTimeout,
		WorkflowExecutionTimeout: 6 * time.Hour,
	}, workflowName, input)
	return err
}
