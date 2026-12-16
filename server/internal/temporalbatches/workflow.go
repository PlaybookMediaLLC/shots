// Package temporalbatches applies a bulk batch's frozen schedule, one item at a
// time, after the browser that asked has gone. Keep v1 registered while any v1
// workflow remains in flight.
package temporalbatches

import (
	"context"
	"errors"
	"log/slog"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalpublishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

const (
	TaskQueue           = "platform-content-batches"
	WorkflowName        = "platform-content-batch-submit-v1"
	NextActivity        = "content-batch-schedule-next-v1"
	UnconfirmedActivity = "content-batch-mark-unconfirmed-v1"
)

// Input names a run; its frozen requests stay in the database, not in history.
type Input struct {
	OrganizationID string `json:"organizationId"`
	RunID          string `json:"runId"`
}

const (
	batchMaxIterationsPerRun = 250
	batchItemsPerActivity    = 10
	batchActivitySoftBudget  = 90 * time.Second
)

// Workflow schedules a run's items in order. An item with no answer after its
// retries is marked and the rest go on: one stuck item never holds up the others.
func Workflow(ctx workflow.Context, input Input) error {
	nextCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 3 * time.Minute,
		HeartbeatTimeout:    30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 5 * time.Second, MaximumAttempts: 4},
	})
	unconfirmedCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 5 * time.Second, MaximumAttempts: 4},
	})
	version := workflow.GetVersion(ctx, "batch-continue-as-new", workflow.DefaultVersion, 1)
	for iteration := 0; ; iteration++ {
		var done bool
		err := workflow.ExecuteActivity(nextCtx, NextActivity, input).Get(ctx, &done)
		if err != nil {
			if temporal.IsCanceledError(err) {
				return err
			}
			if err := workflow.ExecuteActivity(unconfirmedCtx, UnconfirmedActivity, input).Get(ctx, nil); err != nil {
				return err
			}
		} else if done {
			return nil
		}
		if version >= 1 && (iteration+1 >= batchMaxIterationsPerRun || workflow.GetInfo(ctx).GetContinueAsNewSuggested()) {
			return workflow.NewContinueAsNewError(ctx, WorkflowName, input)
		}
	}
}

// Store is the product's run steps.
type Store interface {
	ScheduleNextBatchRunItem(ctx context.Context, organizationID, runID string) (*product.BatchRunStep, error)
	MarkBatchRunItemUnconfirmed(ctx context.Context, organizationID, runID string) error
}

// Publisher wakes and stops post workflows.
type Publisher interface {
	Start(ctx context.Context, input temporalpublishing.ScheduleInput) error
	Cancel(ctx context.Context, postID string) error
}

// Activities carries out a run's steps.
type Activities struct {
	Publisher Publisher
	Store     Store
}

// Next schedules up to batchItemsPerActivity items (within a soft time budget)
// and wakes their posts. The posts are committed either way: the once-a-minute
// dispatcher starts a due post whose wakeup failed.
func (a *Activities) Next(ctx context.Context, input Input) (bool, error) {
	ctx = tenantctx.WithTenantViewer(ctx, tenantctx.TenantViewer{
		OrganizationID: input.OrganizationID,
		ActorKind:      tenantctx.ActorKindService,
		Source:         "temporalbatches",
	})
	if activity.IsActivity(ctx) {
		hbCtx, cancelHB := context.WithCancel(ctx)
		exited := make(chan struct{})
		go func() {
			defer close(exited)
			ticker := time.NewTicker(10 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-hbCtx.Done():
					return
				case <-ticker.C:
					activity.RecordHeartbeat(hbCtx)
				}
			}
		}()
		defer func() {
			cancelHB()
			<-exited
		}()
	}
	started := time.Now()
	for i := 0; i < batchItemsPerActivity; i++ {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if i > 0 && time.Since(started) >= batchActivitySoftBudget {
			return false, nil
		}
		step, err := a.Store.ScheduleNextBatchRunItem(ctx, input.OrganizationID, input.RunID)
		if err != nil {
			return false, err
		}
		if a.Publisher != nil {
			var wakeup error
			for _, postID := range step.Cancelled {
				wakeup = errors.Join(wakeup, a.Publisher.Cancel(ctx, postID))
			}
			for _, post := range step.Scheduled {
				wakeup = errors.Join(wakeup, a.Publisher.Start(ctx, temporalpublishing.ScheduleInput{
					OrganizationID: post.OrganizationID, PostID: post.ID, ScheduledFor: post.ScheduledFor,
				}))
			}
			if wakeup != nil {
				slog.WarnContext(ctx, "batch post workflows were not woken", "run", input.RunID, "error", wakeup)
			}
		}
		if step.Done {
			return true, nil
		}
	}
	return false, nil
}

// Unconfirmed settles the item whose retries found no answer.
func (a *Activities) Unconfirmed(ctx context.Context, input Input) error {
	ctx = tenantctx.WithTenantViewer(ctx, tenantctx.TenantViewer{
		OrganizationID: input.OrganizationID,
		ActorKind:      tenantctx.ActorKindService,
		Source:         "temporalbatches",
	})
	return a.Store.MarkBatchRunItemUnconfirmed(ctx, input.OrganizationID, input.RunID)
}

// Register adds the workflow and activities to a worker on TaskQueue.
func Register(w worker.Worker, a *Activities) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(a.Next, activity.RegisterOptions{Name: NextActivity})
	w.RegisterActivityWithOptions(a.Unconfirmed, activity.RegisterOptions{Name: UnconfirmedActivity})
}

// Client starts runs.
type Client struct{ Temporal client.Client }

// StartBatchRun starts a run's workflow; a run already started is left alone.
func (c *Client) StartBatchRun(ctx context.Context, organizationID, runID string) error {
	if c == nil || c.Temporal == nil {
		return errors.New("batch temporal client is not configured")
	}
	_, err := c.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: "content-batch-submit-" + runID, TaskQueue: TaskQueue, WorkflowExecutionTimeout: 6 * time.Hour,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
		WorkflowIDReusePolicy:    enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
	}, WorkflowName, Input{OrganizationID: organizationID, RunID: runID})
	var duplicate *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &duplicate) {
		return nil
	}
	return err
}
