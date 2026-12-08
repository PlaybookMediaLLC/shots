package temporalpublishing

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

// TestConcurrencyCancelAndPokeSignalsDuringTimer verifies that simultaneous
// CancelSignal and PokeSignal delivery before Claim never invokes SubmitPost
// after cancellation and terminates cleanly with OutcomeCancelled.
func TestConcurrencyCancelAndPokeSignalsDuringTimer(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	var submitCount atomic.Int32

	env.RegisterActivityWithOptions(func(context.Context, PrepareInput) (PreparedPublication, error) {
		return PreparedPublication{PostID: "post-race", OrganizationID: "org-1", Ready: true}, nil
	}, activity.RegisterOptions{Name: PrepareActivityName})
	env.RegisterActivityWithOptions(func(_ context.Context, input BeginInput) (BeginResult, error) {
		return BeginResult{AttemptID: "att-1", AttemptNumber: input.AttemptNumber}, nil
	}, activity.RegisterOptions{Name: BeginActivityName})
	env.RegisterActivityWithOptions(func(context.Context, SubmitInput) (PublishResult, error) {
		submitCount.Add(1)
		return PublishResult{Outcome: OutcomePublished, ProviderID: "remote-race"}, nil
	}, activity.RegisterOptions{Name: SubmitActivityName})
	env.RegisterActivityWithOptions(func(context.Context, CompleteInput) error {
		return nil
	}, activity.RegisterOptions{Name: CompleteActivityName})

	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(CancelSignalName, CancelSignal{})
		env.SignalWorkflow(PokeSignalName, PokeSignal{})
	}, 5*time.Second)

	env.ExecuteWorkflow(PostWorkflowV2, WorkflowInput{
		ActivityTaskQueue: DefaultActivityQueue,
		ActivityTimeout:   time.Minute,
		MainTaskQueue:     DefaultWorkflowQueue,
		MaxAttempts:       3,
		PostID:            "post-race",
		RetryDelay:        time.Minute,
		ScheduledFor:      time.Now().Add(time.Hour),
	})
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	var result WorkflowResult
	if err := env.GetWorkflowResult(&result); err != nil {
		t.Fatal(err)
	}
	if result.Outcome != OutcomeCancelled {
		t.Fatalf("expected OutcomeCancelled, got %q", result.Outcome)
	}
	if submitCount.Load() != 0 {
		t.Fatalf("cancelled post still called SubmitPost %d time(s)", submitCount.Load())
	}
}
