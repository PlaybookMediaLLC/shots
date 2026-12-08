package temporalpublishing

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	workflowservice "go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	temporalotel "go.temporal.io/sdk/contrib/opentelemetry"
	"go.temporal.io/sdk/interceptor"
	temporallog "go.temporal.io/sdk/log"
)

type ConnectionConfig struct {
	APIKey    string
	Address   string
	Namespace string
	TLS       bool
}

type SchedulerConfig struct {
	ActivityTaskQueue string
	ActivityTimeout   time.Duration
	MaxAttempts       int
	Namespace         string
	RetryDelay        time.Duration
	WorkflowTaskQueue string
}

type Scheduler struct {
	client client.Client
	config SchedulerConfig
}

func Dial(ctx context.Context, cfg ConnectionConfig) (client.Client, error) {
	options := client.Options{
		HostPort:  cfg.Address,
		Namespace: cfg.Namespace,
		Logger:    temporallog.NewStructuredLogger(slog.Default()),
	}
	if cfg.TLS {
		options.ConnectionOptions.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	if cfg.APIKey != "" {
		options.Credentials = client.NewAPIKeyStaticCredentials(cfg.APIKey)
	}
	// Workflows and activities continue the trace of the request that started
	// them, and the SDK reports task latency, failures and worker slots. Both
	// use the global providers, which are no-ops until telemetry.Start.
	tracing, err := temporalotel.NewTracingInterceptor(temporalotel.TracerOptions{})
	if err != nil {
		return nil, err
	}
	options.Interceptors = []interceptor.ClientInterceptor{tracing}
	options.MetricsHandler = temporalotel.NewMetricsHandler(temporalotel.MetricsHandlerOptions{UseMonotonicCounters: true,
		OnError: func(err error) { slog.Warn("Temporal metric unavailable", "error", err) }})
	return client.DialContext(ctx, options)
}

func NewScheduler(temporalClient client.Client, cfg SchedulerConfig) *Scheduler {
	return &Scheduler{client: temporalClient, config: cfg}
}

func (s *Scheduler) postWorkflowArgs(input ScheduleInput) (client.StartWorkflowOptions, WorkflowInput) {
	return client.StartWorkflowOptions{
			ID:                                       WorkflowID(input.PostID),
			TaskQueue:                                s.config.WorkflowTaskQueue,
			WorkflowIDConflictPolicy:                 enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
			WorkflowIDReusePolicy:                    enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE,
			WorkflowExecutionErrorWhenAlreadyStarted: false,
			Memo:                                     map[string]any{"organizationId": input.OrganizationID, "postId": input.PostID},
			TypedSearchAttributes:                    postSearchAttributes(input.OrganizationID, input.PostID),
		}, WorkflowInput{
			ActivityTaskQueue: s.config.ActivityTaskQueue,
			ActivityTimeout:   s.config.ActivityTimeout,
			MaxAttempts:       s.config.MaxAttempts,
			MainTaskQueue:     s.config.WorkflowTaskQueue,
			OrganizationID:    input.OrganizationID,
			PostID:            input.PostID,
			RetryDelay:        s.config.RetryDelay,
			ScheduledFor:      input.ScheduledFor,
		}
}

var errSchedulerUnconfigured = errors.New("publishing temporal client is not configured")

func (s *Scheduler) Start(ctx context.Context, input ScheduleInput) error {
	if s == nil || s.client == nil {
		return errSchedulerUnconfigured
	}
	opts, args := s.postWorkflowArgs(input)
	_, err := s.client.SignalWithStartWorkflow(ctx, opts.ID, PokeSignalName, PokeSignal{}, opts, WorkflowNameV2, args)
	var alreadyStarted *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &alreadyStarted) {
		return nil
	}
	return err
}

// EnsureStarted ensures a post workflow is running without injecting a
// PokeSignal into an already-running execution. Used by periodic recovery and
// due-post sweeps to avoid appending redundant signal events to history.
func (s *Scheduler) EnsureStarted(ctx context.Context, input ScheduleInput) error {
	if s == nil || s.client == nil {
		return errSchedulerUnconfigured
	}
	opts, args := s.postWorkflowArgs(input)
	_, err := s.client.ExecuteWorkflow(ctx, opts, WorkflowNameV2, args)
	var alreadyStarted *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &alreadyStarted) {
		return nil
	}
	return err
}

// StartDelete starts deleting a published post from its platform. A delete
// already running for the post is joined; a finished one runs again, which
// retries its refused parts.
func (s *Scheduler) StartDelete(ctx context.Context, organizationID, postID, requestedBy string) error {
	if s == nil || s.client == nil {
		return errSchedulerUnconfigured
	}
	_, err := s.client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       DeleteWorkflowID(postID),
		TaskQueue:                s.config.WorkflowTaskQueue,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
		WorkflowIDReusePolicy:    enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE,
		Memo:                     map[string]any{"organizationId": organizationID, "postId": postID},
		TypedSearchAttributes:    postSearchAttributes(organizationID, postID),
	}, DeleteWorkflowName, DeleteWorkflowInput{
		ActivityTaskQueue: s.config.ActivityTaskQueue, MainTaskQueue: s.config.WorkflowTaskQueue,
		OrganizationID: organizationID, PostID: postID, RequestedBy: requestedBy,
	})
	return err
}

// CancelMissingWorkflow stops the retired hourly recovery loop if an execution
// is still open. MissingPostWorkflow remains registered for replay safety while
// that cancellation settles.
func (s *Scheduler) CancelMissingWorkflow(ctx context.Context) error {
	if s == nil || s.client == nil {
		return errSchedulerUnconfigured
	}
	err := s.client.CancelWorkflow(ctx, MissingWorkflowID, "")
	var missing *serviceerror.NotFound
	var alreadyRequested *serviceerror.CancellationAlreadyRequested
	if errors.As(err, &missing) || errors.As(err, &alreadyRequested) {
		return nil
	}
	return err
}

func (s *Scheduler) Cancel(ctx context.Context, postID string) error {
	if s == nil || s.client == nil {
		return errSchedulerUnconfigured
	}
	err := s.client.SignalWorkflow(ctx, WorkflowID(postID), "", CancelSignalName, CancelSignal{})
	var notFound *serviceerror.NotFound
	if errors.As(err, &notFound) {
		return nil
	}
	return err
}

// Running reports whether a post's workflow run is still open. A run Temporal
// no longer knows, or a run ID it never issued (a pre-Temporal publisher's),
// is not running.
func (s *Scheduler) Running(ctx context.Context, postID, runID string) (bool, error) {
	if s == nil || s.client == nil {
		return false, errSchedulerUnconfigured
	}
	if runID != "" {
		if _, err := uuid.Parse(runID); err != nil {
			return false, nil
		}
	}
	described, err := s.client.DescribeWorkflowExecution(ctx, WorkflowID(postID), runID)
	var notFound *serviceerror.NotFound
	var invalid *serviceerror.InvalidArgument
	if errors.As(err, &notFound) || errors.As(err, &invalid) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return described.GetWorkflowExecutionInfo().GetStatus() == enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING, nil
}

func (s *Scheduler) Ping(ctx context.Context) error {
	if s == nil || s.client == nil {
		return errSchedulerUnconfigured
	}
	_, err := s.client.WorkflowService().DescribeNamespace(ctx, &workflowservice.DescribeNamespaceRequest{Namespace: s.config.Namespace})
	return err
}
