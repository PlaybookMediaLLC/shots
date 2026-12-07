package temporalpublishing

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

// TestConformanceScheduledPostNoAutoRetryOnAmbiguousFailure proves SPEC-01 / INV-07:
// when SubmitPost returns an error or ambiguous failure, PostWorkflowV2 transitions
// to UNKNOWN_DELIVERY after strictly 1 submit attempt and NEVER auto-retries.
func TestConformanceScheduledPostNoAutoRetryOnAmbiguousFailure(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	submitCalls := 0
	unknownMarked := 0

	env.RegisterActivityWithOptions(func(context.Context, PrepareInput) (PreparedPublication, error) {
		return PreparedPublication{PostID: "post-ambig", OrganizationID: "org-1", Ready: true}, nil
	}, activity.RegisterOptions{Name: PrepareActivityName})
	env.RegisterActivityWithOptions(func(_ context.Context, input BeginInput) (BeginResult, error) {
		return BeginResult{AttemptID: "att-1", AttemptNumber: input.AttemptNumber}, nil
	}, activity.RegisterOptions{Name: BeginActivityName})
	env.RegisterActivityWithOptions(func(context.Context, SubmitInput) (PublishResult, error) {
		submitCalls++
		return PublishResult{}, errors.New("connection reset after write")
	}, activity.RegisterOptions{Name: SubmitActivityName})
	env.RegisterActivityWithOptions(func(context.Context, MarkUnknownInput) error {
		unknownMarked++
		return nil
	}, activity.RegisterOptions{Name: MarkUnknownActivityName})

	env.ExecuteWorkflow(PostWorkflowV2, WorkflowInput{
		ActivityTaskQueue: DefaultActivityQueue,
		ActivityTimeout:   time.Minute,
		MainTaskQueue:     DefaultWorkflowQueue,
		MaxAttempts:       3,
		PostID:            "post-ambig",
		RetryDelay:        time.Minute,
		ScheduledFor:      time.Now().Add(time.Second),
	})
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	var result WorkflowResult
	if err := env.GetWorkflowResult(&result); err != nil {
		t.Fatal(err)
	}
	if result.Outcome != OutcomeFailed || result.FailureCode != "UNKNOWN_DELIVERY" {
		t.Fatalf("expected OutcomeFailed with FailureCode UNKNOWN_DELIVERY, got %+v", result)
	}
	if submitCalls != 1 {
		t.Fatalf("INV-07 violation: SubmitPost called %d times on ambiguous failure, want strictly 1", submitCalls)
	}
	if unknownMarked != 1 {
		t.Fatalf("expected MarkPostDeliveryUnknown called once, got %d", unknownMarked)
	}
}

// TestConformanceRunAutomationSingleAttempt proves REG-05 / INV-07:
// RunAutomation never auto-retries a non-idempotent social follow-up mutation on error.
func TestConformanceRunAutomationSingleAttempt(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	automationCalls := 0

	env.RegisterActivityWithOptions(func(context.Context, PrepareInput) (PreparedPublication, error) {
		return PreparedPublication{PostID: "post-auto", OrganizationID: "org-1", Platform: "linkedin", Ready: true}, nil
	}, activity.RegisterOptions{Name: PrepareActivityName})
	env.RegisterActivityWithOptions(func(_ context.Context, input BeginInput) (BeginResult, error) {
		return BeginResult{AttemptID: "att-1", AttemptNumber: input.AttemptNumber}, nil
	}, activity.RegisterOptions{Name: BeginActivityName})
	env.RegisterActivityWithOptions(func(context.Context, SubmitInput) (PublishResult, error) {
		return PublishResult{Outcome: OutcomePublished, ProviderID: "remote-1"}, nil
	}, activity.RegisterOptions{Name: SubmitActivityName})
	env.RegisterActivityWithOptions(func(context.Context, CompleteInput) error {
		return nil
	}, activity.RegisterOptions{Name: CompleteActivityName})
	env.RegisterActivityWithOptions(func(_ context.Context, input PlanAutomationsInput) ([]AutomationStep, error) {
		return []AutomationStep{{Key: "first-comment", Kind: AutomationFirstComment, At: input.PublishedAt}}, nil
	}, activity.RegisterOptions{Name: PlanAutomationsActivityName})
	env.RegisterActivityWithOptions(func(context.Context, AutomationInput) (AutomationResult, error) {
		automationCalls++
		return AutomationResult{}, errors.New("transient error after comment write")
	}, activity.RegisterOptions{Name: RunAutomationActivityName})

	env.ExecuteWorkflow(PostWorkflowV2, WorkflowInput{
		ActivityTaskQueue: DefaultActivityQueue,
		ActivityTimeout:   time.Minute,
		MainTaskQueue:     DefaultWorkflowQueue,
		MaxAttempts:       3,
		PostID:            "post-auto",
		RetryDelay:        time.Minute,
		ScheduledFor:      time.Now().Add(time.Second),
	})
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if automationCalls != 1 {
		t.Fatalf("REG-05 violation: RunAutomation executed %d times on error, want strictly 1 (MaximumAttempts=1)", automationCalls)
	}
}

// TestConformanceBlueskyRefreshIncluded verifies REG-04: RefreshSocialTokens includes bluesky.
func TestConformanceBlueskyRefreshIncluded(t *testing.T) {
	src, err := os.ReadFile("../social/tenantpublishing/refresh.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `"bluesky"`) {
		t.Fatal("REG-04 regression: social/tenantpublishing/refresh.go must include bluesky in active token refresh")
	}
}
