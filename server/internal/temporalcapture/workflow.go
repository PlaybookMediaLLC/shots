// Package temporalcapture runs authenticated capture jobs. Workflow history
// holds only IDs and retry delays: never session state, URLs, or page content.
package temporalcapture

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/browser"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/privaterunner"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/videoprocessing"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

const (
	TaskQueue                          = "platform-capture"
	JobWorkflowName                    = "platform-capture-job-v1"
	ConnectWorkflow                    = "platform-capture-connection-v1"
	BootstrapWorkflowName              = "platform-capture-bootstrap-v1"
	VaultWorkflowName                  = "platform-capture-vault-v1"
	DeploymentCaptureWorkflow          = "platform-capture-deployment-v1"
	MotionClipOrchestratorWorkflowName = "platform-capture-motion-clip-v1"
	RunActivity                        = "platform-capture-run-v1"
	CompletePrivateActivity            = "platform-capture-private-complete-v1"
	CompleteMotionClipActivity         = "platform-capture-motion-clip-complete-v1"
	CompleteActivity                   = "platform-capture-complete-connection-v1"
	BootstrapActivity                  = "platform-capture-bootstrap-run-v1"
	VaultActivity                      = "platform-capture-vault-run-v1"
	DeploymentCaptureActivity          = "platform-capture-deployment-run-v1"
	maxJobRounds                       = 200
	deploymentCaptureMaxAttempts       = 4
	activityHeartbeats                 = 30 * time.Second
)

// Input names a job or connection; it is safe in workflow history.
type Input struct {
	OrganizationID string `json:"organizationId"`
	ID             string `json:"id"`
}

// PrivateCompleteInput pairs a prepared PrivateCaptureDispatch with the
// secret-free result reported back by the outbound-only VPC shots-runner.
type PrivateCompleteInput struct {
	OrganizationID string                         `json:"organizationId"`
	JobID          string                         `json:"jobId"`
	Dispatch       product.PrivateCaptureDispatch `json:"dispatch"`
	Result         privaterunner.Result           `json:"result"`
}

// MotionClipOrchestratorInput drives isolated FFmpeg rendering on video-worker
// and then marks the tenant Asset ready (or failed) on the product DB.
type MotionClipOrchestratorInput struct {
	OrganizationID string                            `json:"organizationId"`
	AssetID        string                            `json:"assetId"`
	Request        videoprocessing.MotionClipRequest `json:"request"`
}

// MotionClipCompleteInput updates the Asset status after video-worker finishes.
type MotionClipCompleteInput struct {
	OrganizationID string `json:"organizationId"`
	AssetID        string `json:"assetId"`
	SizeBytes      int64  `json:"sizeBytes"`
	Ready          bool   `json:"ready"`
}

// JobWorkflow runs attempts until the job is done, sleeping durably between
// them, so a slow deployment holds neither a worker slot nor a browser. A person
// reconnecting starts a new workflow; none waits for them.
func JobWorkflow(ctx workflow.Context, input Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 4 * time.Minute, HeartbeatTimeout: activityHeartbeats,
		RetryPolicy: &temporal.RetryPolicy{InitialInterval: 5 * time.Second, MaximumInterval: time.Minute, MaximumAttempts: 3}})
	privateDispatchVersion := workflow.GetVersion(ctx, "private-runner-dispatch-v1", workflow.DefaultVersion, 1)
	for round := 0; round < maxJobRounds; round++ {
		var outcome product.CaptureJobOutcome
		if err := workflow.ExecuteActivity(ctx, RunActivity, input).Get(ctx, &outcome); err != nil {
			return err
		}
		if privateDispatchVersion >= 1 && outcome.PrivateDispatch != nil {
			dispatch := *outcome.PrivateDispatch
			privateCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
				TaskQueue:              dispatch.TaskQueue,
				ScheduleToStartTimeout: 2 * time.Minute,
				StartToCloseTimeout:    3 * time.Minute,
				HeartbeatTimeout:       activityHeartbeats,
				RetryPolicy:            &temporal.RetryPolicy{MaximumAttempts: 1},
			})
			var runnerRes privaterunner.Result
			if runnerErr := workflow.ExecuteActivity(privateCtx, privaterunner.ActivityName, dispatch.Task).Get(ctx, &runnerRes); runnerErr != nil {
				runnerRes = privaterunner.Result{FailureCode: "provider_unavailable"}
			}
			var finalOutcome product.CaptureJobOutcome
			if err := workflow.ExecuteActivity(ctx, CompletePrivateActivity, PrivateCompleteInput{
				OrganizationID: input.OrganizationID,
				JobID:          input.ID,
				Dispatch:       dispatch,
				Result:         runnerRes,
			}).Get(ctx, &finalOutcome); err != nil {
				return err
			}
			outcome = finalOutcome
		}
		if outcome.Done {
			return nil
		}
		retryAfter := max(outcome.RetryAfterSeconds, 1)
		if err := workflow.Sleep(ctx, time.Duration(retryAfter)*time.Second); err != nil {
			return err
		}
	}
	return temporal.NewNonRetryableApplicationError("Capture job exceeded its attempts", "CaptureJobExhausted", nil)
}

// MotionClipOrchestratorWorkflow runs FFmpeg on the zero-privilege video-worker
// queue and then transitions the tenant Asset row from PENDING to UPLOADED/FAILED.
func MotionClipOrchestratorWorkflow(ctx workflow.Context, input MotionClipOrchestratorInput) error {
	videoCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		TaskQueue:              videoprocessing.TaskQueue,
		StartToCloseTimeout:    5 * time.Minute,
		ScheduleToCloseTimeout: 15 * time.Minute,
		HeartbeatTimeout:       time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:        5 * time.Second,
			MaximumInterval:        30 * time.Second,
			MaximumAttempts:        2,
			NonRetryableErrorTypes: []string{"VIDEO_PROCESSING_FAILED"},
		},
	})
	var res videoprocessing.TranscodeResult
	renderErr := workflow.ExecuteActivity(videoCtx, videoprocessing.MotionActivityName, input.Request).Get(ctx, &res)

	completeCtx, _ := workflow.NewDisconnectedContext(ctx)
	completeCtx = workflow.WithActivityOptions(completeCtx, workflow.ActivityOptions{
		TaskQueue:           TaskQueue,
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 2 * time.Second, MaximumAttempts: 3},
	})
	if err := workflow.ExecuteActivity(completeCtx, CompleteMotionClipActivity, MotionClipCompleteInput{
		OrganizationID: input.OrganizationID,
		AssetID:        input.AssetID,
		SizeBytes:      res.OutputBytes,
		Ready:          renderErr == nil && res.OutputBytes > 0,
	}).Get(completeCtx, nil); err != nil {
		return err
	}
	return renderErr
}

// ConnectionWorkflow validates one finished sign-in. It runs once: the login
// browser closes during the attempt, so only a new sign-in can try again.
func ConnectionWorkflow(ctx workflow.Context, input Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 4 * time.Minute, HeartbeatTimeout: activityHeartbeats,
		RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1}})
	return workflow.ExecuteActivity(ctx, CompleteActivity, input).Get(ctx, nil)
}

// BootstrapWorkflow performs one unattended session renewal against a
// connection's signed BootstrapURL. It runs once per cooldown window.
func BootstrapWorkflow(ctx workflow.Context, input Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 3 * time.Minute, HeartbeatTimeout: activityHeartbeats,
		RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1}})
	return workflow.ExecuteActivity(ctx, BootstrapActivity, input).Get(ctx, nil)
}

// VaultWorkflow performs one unattended Tier-1 (Clerk/Supabase) or Tier-2
// (Zero-LLM Password+TOTP) credential sign-in recovery per cooldown window.
// Transient write-lease contention or provider outages retry up to 3 times;
// permanent credential rejections (CaptureVaultAuthFailed) fail fast.
func VaultWorkflow(ctx workflow.Context, input Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 4 * time.Minute, HeartbeatTimeout: activityHeartbeats,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:        10 * time.Second,
			MaximumInterval:        time.Minute,
			MaximumAttempts:        3,
			NonRetryableErrorTypes: []string{"CaptureNotEligible", "CaptureVaultAuthFailed"},
		}})
	return workflow.ExecuteActivity(ctx, VaultActivity, input).Get(ctx, nil)
}

// DeploymentWorkflow runs public & authenticated deployment captures off the
// global outbox loop so one slow tenant cannot stall outbox delivery across
// other workspaces, with bounded retries for transient screenshot provider errors.
func DeploymentWorkflow(ctx workflow.Context, input Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 10 * time.Minute, HeartbeatTimeout: activityHeartbeats,
		RetryPolicy: &temporal.RetryPolicy{InitialInterval: 10 * time.Second, MaximumInterval: 2 * time.Minute, MaximumAttempts: deploymentCaptureMaxAttempts}})
	return workflow.ExecuteActivity(ctx, DeploymentCaptureActivity, input).Get(ctx, nil)
}

// Activities adapts Temporal onto the product's capture operations.
type Activities struct{ Store *product.Configuration }

func keepAlive(ctx context.Context) func() {
	if !activity.IsActivity(ctx) {
		return func() {}
	}
	hbCtx, cancelHB := context.WithCancel(ctx)
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		// time.NewTicker waits one interval before the first tick so fast activities emit zero RPCs.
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
	return func() {
		cancelHB()
		<-exited
	}
}

// safeError keeps provider and database text out of workflow history.
func safeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	if errors.Is(err, product.ErrNotEligible) {
		return temporal.NewNonRetryableApplicationError("Capture target is no longer eligible", "CaptureNotEligible", nil)
	}
	var bf *browser.Failure
	if errors.As(err, &bf) && bf.Code == browser.NeedsAuth {
		return temporal.NewNonRetryableApplicationError("Capture credential authentication failed", "CaptureVaultAuthFailed", nil)
	}
	return temporal.NewApplicationError("Capture activity failed", "CaptureInfrastructure")
}

func captureViewerContext(ctx context.Context, organizationID string) context.Context {
	if organizationID != "" {
		return tenantctx.WithTenantViewer(ctx, tenantctx.TenantViewer{
			OrganizationID: organizationID,
			ActorKind:      tenantctx.ActorKindService,
			Source:         "temporalcapture",
		})
	}
	return tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{Reason: "worker:capture", Source: "temporalcapture"})
}

// Run performs one attempt.
func (a *Activities) Run(ctx context.Context, input Input) (*product.CaptureJobOutcome, error) {
	ctx = captureViewerContext(ctx, input.OrganizationID)
	defer keepAlive(ctx)()
	outcome, err := a.Store.RunCaptureJob(ctx, input.OrganizationID, input.ID)
	return outcome, safeError(err)
}

// CompletePrivate evaluates and commits a PNG uploaded by an outbound-only VPC runner.
func (a *Activities) CompletePrivate(ctx context.Context, input PrivateCompleteInput) (*product.CaptureJobOutcome, error) {
	ctx = captureViewerContext(ctx, input.OrganizationID)
	defer keepAlive(ctx)()
	outcome, err := a.Store.CompletePrivateCaptureAttempt(ctx, input.OrganizationID, input.JobID, input.Dispatch, input.Result)
	return outcome, safeError(err)
}

// CompleteMotionClip marks a rendered MP4 motion clip Asset UPLOADED or FAILED.
func (a *Activities) CompleteMotionClip(ctx context.Context, input MotionClipCompleteInput) error {
	ctx = captureViewerContext(ctx, input.OrganizationID)
	return safeError(a.Store.CompleteMotionClipAsset(ctx, input.OrganizationID, input.AssetID, input.SizeBytes, input.Ready))
}

// Complete validates a finished sign-in in a fresh browser.
func (a *Activities) Complete(ctx context.Context, input Input) error {
	ctx = captureViewerContext(ctx, input.OrganizationID)
	defer keepAlive(ctx)()
	return safeError(a.Store.CompleteCaptureConnection(ctx, input.OrganizationID, input.ID))
}

// Bootstrap executes one unattended session bootstrap renewal.
func (a *Activities) Bootstrap(ctx context.Context, input Input) error {
	ctx = captureViewerContext(ctx, input.OrganizationID)
	defer keepAlive(ctx)()
	return safeError(a.Store.RunCaptureBootstrapRecovery(ctx, input.OrganizationID, input.ID))
}

// VaultRecovery executes one unattended vault credential / token-exchange sign-in.
func (a *Activities) VaultRecovery(ctx context.Context, input Input) error {
	ctx = captureViewerContext(ctx, input.OrganizationID)
	defer keepAlive(ctx)()
	return safeError(a.Store.RunCaptureVaultRecovery(ctx, input.OrganizationID, input.ID))
}

// CaptureDeployment runs deployment surface capture inside Temporal. Non-final
// attempts allow transient screenshot failures to trigger a retry; the final
// attempt persists surface failures and finalizes the DeploymentEvent row.
func (a *Activities) CaptureDeployment(ctx context.Context, input Input) error {
	ctx = captureViewerContext(ctx, input.OrganizationID)
	defer keepAlive(ctx)()
	retryTransient := int(activity.GetInfo(ctx).Attempt) < deploymentCaptureMaxAttempts
	return safeError(a.Store.RunDeploymentCapture(ctx, input.OrganizationID, input.ID, retryTransient))
}

// Register adds the capture workflows and activities to a worker.
func Register(w worker.Worker, a *Activities) {
	w.RegisterWorkflowWithOptions(JobWorkflow, workflow.RegisterOptions{Name: JobWorkflowName})
	w.RegisterWorkflowWithOptions(ConnectionWorkflow, workflow.RegisterOptions{Name: ConnectWorkflow})
	w.RegisterWorkflowWithOptions(BootstrapWorkflow, workflow.RegisterOptions{Name: BootstrapWorkflowName})
	w.RegisterWorkflowWithOptions(VaultWorkflow, workflow.RegisterOptions{Name: VaultWorkflowName})
	w.RegisterWorkflowWithOptions(DeploymentWorkflow, workflow.RegisterOptions{Name: DeploymentCaptureWorkflow})
	w.RegisterWorkflowWithOptions(MotionClipOrchestratorWorkflow, workflow.RegisterOptions{Name: MotionClipOrchestratorWorkflowName})
	w.RegisterActivityWithOptions(a.Run, activity.RegisterOptions{Name: RunActivity})
	w.RegisterActivityWithOptions(a.CompletePrivate, activity.RegisterOptions{Name: CompletePrivateActivity})
	w.RegisterActivityWithOptions(a.CompleteMotionClip, activity.RegisterOptions{Name: CompleteMotionClipActivity})
	w.RegisterActivityWithOptions(a.Complete, activity.RegisterOptions{Name: CompleteActivity})
	w.RegisterActivityWithOptions(a.Bootstrap, activity.RegisterOptions{Name: BootstrapActivity})
	w.RegisterActivityWithOptions(a.VaultRecovery, activity.RegisterOptions{Name: VaultActivity})
	w.RegisterActivityWithOptions(a.CaptureDeployment, activity.RegisterOptions{Name: DeploymentCaptureActivity})
	RegisterEmailAuth(w, a)
}

// Client starts capture workflows from the outbox. A lost acknowledgement finds
// the same workflow, since its ID derives from the job.
type Client struct{ Temporal client.Client }

var errCaptureClientUnconfigured = errors.New("capture temporal client is not configured")

func (c *Client) start(ctx context.Context, id, name string, input Input) error {
	if c == nil || c.Temporal == nil {
		return errCaptureClientUnconfigured
	}
	_, err := c.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: TaskQueue, WorkflowExecutionTimeout: 2 * time.Hour,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING, WorkflowIDReusePolicy: enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE}, name, input)
	var duplicate *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &duplicate) {
		return nil
	}
	return err
}

// StartCaptureJob starts one workflow per job and resume.
func (c *Client) StartCaptureJob(ctx context.Context, org, jobID string, resume int) error {
	return c.start(ctx, fmt.Sprintf("capture-job-%s-%d", jobID, resume), JobWorkflowName, Input{OrganizationID: org, ID: jobID})
}

// StartMotionClip launches MotionClipOrchestratorWorkflow to render a branded
// MP4 launch clip on video-worker and update the Asset row upon completion.
func (c *Client) StartMotionClip(ctx context.Context, workflowID, org, assetID string, req videoprocessing.MotionClipRequest) error {
	if c == nil || c.Temporal == nil {
		return errCaptureClientUnconfigured
	}
	_, err := c.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       workflowID,
		TaskQueue:                TaskQueue,
		WorkflowExecutionTimeout: 20 * time.Minute,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
		WorkflowIDReusePolicy:    enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE_FAILED_ONLY,
	}, MotionClipOrchestratorWorkflowName, MotionClipOrchestratorInput{
		OrganizationID: org,
		AssetID:        assetID,
		Request:        req,
	})
	var duplicate *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &duplicate) {
		return nil
	}
	return err
}

// StartCaptureConnection validates a finished sign-in. Each sign-in has its own
// outbox event, so a reconnect must not collide with an earlier workflow.
func (c *Client) StartCaptureConnection(ctx context.Context, org, connectionID string) error {
	if c == nil || c.Temporal == nil {
		return errCaptureClientUnconfigured
	}
	_, err := c.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "capture-connection-" + connectionID, TaskQueue: TaskQueue, WorkflowExecutionTimeout: 10 * time.Minute,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING, WorkflowIDReusePolicy: enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE}, ConnectWorkflow, Input{OrganizationID: org, ID: connectionID})
	return err
}

// StartCaptureBootstrap starts one unattended bootstrap renewal for a connection.
func (c *Client) StartCaptureBootstrap(ctx context.Context, org, connectionID string) error {
	if c == nil || c.Temporal == nil {
		return errCaptureClientUnconfigured
	}
	_, err := c.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "capture-bootstrap-" + connectionID, TaskQueue: TaskQueue, WorkflowExecutionTimeout: 10 * time.Minute,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING, WorkflowIDReusePolicy: enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE}, BootstrapWorkflowName, Input{OrganizationID: org, ID: connectionID})
	return err
}

// StartCaptureVaultRecovery starts one unattended vault credential / token-exchange recovery.
func (c *Client) StartCaptureVaultRecovery(ctx context.Context, org, connectionID string) error {
	if c == nil || c.Temporal == nil {
		return errCaptureClientUnconfigured
	}
	_, err := c.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "capture-vault-" + connectionID, TaskQueue: TaskQueue, WorkflowExecutionTimeout: 10 * time.Minute,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING, WorkflowIDReusePolicy: enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE}, VaultWorkflowName, Input{OrganizationID: org, ID: connectionID})
	return err
}

// StartDeploymentCapture starts one durable workflow per deployment event,
// decoupling slow screenshot captures from the global outbox dispatcher.
func (c *Client) StartDeploymentCapture(ctx context.Context, org, deploymentID string) error {
	return c.start(ctx, "capture-deployment-"+deploymentID, DeploymentCaptureWorkflow, Input{OrganizationID: org, ID: deploymentID})
}
