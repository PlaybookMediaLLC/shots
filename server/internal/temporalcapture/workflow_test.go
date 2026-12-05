package temporalcapture

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/browser"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/privaterunner"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/videoprocessing"
	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

func jobEnvironment(t *testing.T, run func(context.Context, Input) (*product.CaptureJobOutcome, error)) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	suite := &testsuite.WorkflowTestSuite{}
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterActivityWithOptions(run, activity.RegisterOptions{Name: RunActivity})
	return env
}

func TestJobWorkflowSleepsBetweenAttemptsUntilDone(t *testing.T) {
	calls := 0
	env := jobEnvironment(t, func(context.Context, Input) (*product.CaptureJobOutcome, error) {
		calls++
		if calls < 3 {
			return &product.CaptureJobOutcome{RetryAfterSeconds: 60}, nil
		}
		return &product.CaptureJobOutcome{Done: true}, nil
	})
	started := env.Now()
	env.ExecuteWorkflow(JobWorkflow, Input{OrganizationID: "org", ID: "job"})
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil || calls != 3 {
		t.Fatalf("completed=%v err=%v calls=%d", env.IsWorkflowCompleted(), env.GetWorkflowError(), calls)
	}
	if waited := env.Now().Sub(started); waited < 2*time.Minute {
		t.Fatalf("waited only %s between attempts", waited)
	}
}

func TestJobWorkflowStopsOnADoneJobAndEndsOnExhaustion(t *testing.T) {
	calls := 0
	env := jobEnvironment(t, func(context.Context, Input) (*product.CaptureJobOutcome, error) {
		calls++
		return &product.CaptureJobOutcome{RetryAfterSeconds: 1}, nil
	})
	env.ExecuteWorkflow(JobWorkflow, Input{OrganizationID: "org", ID: "job"})
	if env.GetWorkflowError() == nil || calls != maxJobRounds {
		t.Fatalf("err=%v calls=%d", env.GetWorkflowError(), calls)
	}
}

func TestConnectionWorkflowRunsOnce(t *testing.T) {
	suite := &testsuite.WorkflowTestSuite{}
	env := suite.NewTestWorkflowEnvironment()
	calls := 0
	env.RegisterActivityWithOptions(func(context.Context, Input) error {
		calls++
		return errors.New("provider unavailable")
	}, activity.RegisterOptions{Name: CompleteActivity})
	env.ExecuteWorkflow(ConnectionWorkflow, Input{OrganizationID: "org", ID: "connection"})
	if env.GetWorkflowError() == nil || calls != 1 {
		t.Fatalf("err=%v calls=%d", env.GetWorkflowError(), calls)
	}
}

// Workflow history records inputs and outputs: they carry only IDs and delays.
func TestWorkflowPayloadsCarryNoSessionMaterial(t *testing.T) {
	suite := &testsuite.WorkflowTestSuite{}
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterActivityWithOptions(func(context.Context, Input) (*product.CaptureJobOutcome, error) {
		return &product.CaptureJobOutcome{Done: true}, nil
	}, activity.RegisterOptions{Name: RunActivity})
	seen := []string{}
	env.OnActivity(RunActivity, mock.Anything, mock.Anything).Return(func(_ context.Context, input Input) (*product.CaptureJobOutcome, error) {
		body, _ := json.Marshal(input)
		seen = append(seen, string(body))
		return &product.CaptureJobOutcome{Done: true}, nil
	})
	env.ExecuteWorkflow(JobWorkflow, Input{OrganizationID: "org", ID: "job"})
	if env.GetWorkflowError() != nil || len(seen) != 1 || strings.Contains(seen[0], "state") || strings.Contains(seen[0], "url") {
		t.Fatalf("err=%v seen=%v", env.GetWorkflowError(), seen)
	}
	for _, payload := range []any{Input{}, product.CaptureJobOutcome{}} {
		body, _ := json.Marshal(payload)
		for _, forbidden := range []string{"cookie", "token", "state", "url", "liveView"} {
			if strings.Contains(strings.ToLower(string(body)), strings.ToLower(forbidden)) {
				t.Errorf("%s carries %s", body, forbidden)
			}
		}
	}
	if safeError(errors.New("https://user:secret@provider/session")).Error() == "" || strings.Contains(safeError(errors.New("secret-url")).Error(), "secret-url") {
		t.Fatal("an activity error carried provider text")
	}
}

func TestDeploymentWorkflowRetriesTransientAndFinalizesOnLastAttempt(t *testing.T) {
	t.Run("recovers on retry", func(t *testing.T) {
		suite := &testsuite.WorkflowTestSuite{}
		env := suite.NewTestWorkflowEnvironment()
		calls := 0
		env.RegisterActivityWithOptions(func(ctx context.Context, input Input) error {
			calls++
			if calls < 3 {
				return safeError(errors.New("temporary screenshot timeout"))
			}
			return nil
		}, activity.RegisterOptions{Name: DeploymentCaptureActivity})
		env.ExecuteWorkflow(DeploymentWorkflow, Input{OrganizationID: "org", ID: "dep-1"})
		if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil || calls != 3 {
			t.Fatalf("completed=%v err=%v calls=%d", env.IsWorkflowCompleted(), env.GetWorkflowError(), calls)
		}
	})

	t.Run("final attempt disables retryTransient so deployment finalizes", func(t *testing.T) {
		suite := &testsuite.WorkflowTestSuite{}
		env := suite.NewTestWorkflowEnvironment()
		var flags []bool
		env.RegisterActivityWithOptions(func(ctx context.Context, input Input) error {
			retryTransient := int(activity.GetInfo(ctx).Attempt) < deploymentCaptureMaxAttempts
			flags = append(flags, retryTransient)
			if retryTransient {
				return safeError(errors.New("transient capture_failed"))
			}
			return nil
		}, activity.RegisterOptions{Name: DeploymentCaptureActivity})
		env.ExecuteWorkflow(DeploymentWorkflow, Input{OrganizationID: "org", ID: "dep-2"})
		if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil || len(flags) != deploymentCaptureMaxAttempts {
			t.Fatalf("completed=%v err=%v flags=%v", env.IsWorkflowCompleted(), env.GetWorkflowError(), flags)
		}
		if !flags[0] || !flags[1] || !flags[2] || flags[3] {
			t.Fatalf("expected retryTransient true,true,true,false; got %v", flags)
		}
	})

	t.Run("not eligible does not retry", func(t *testing.T) {
		suite := &testsuite.WorkflowTestSuite{}
		env := suite.NewTestWorkflowEnvironment()
		calls := 0
		env.RegisterActivityWithOptions(func(ctx context.Context, input Input) error {
			calls++
			return safeError(product.ErrNotEligible)
		}, activity.RegisterOptions{Name: DeploymentCaptureActivity})
		env.ExecuteWorkflow(DeploymentWorkflow, Input{OrganizationID: "org", ID: "dep-3"})
		if env.GetWorkflowError() == nil || calls != 1 {
			t.Fatalf("expected 1 non-retryable attempt, got calls=%d err=%v", calls, env.GetWorkflowError())
		}
	})
}

func TestBootstrapAndVaultWorkflowsExecuteSingleActivity(t *testing.T) {
	t.Run("BootstrapWorkflow runs BootstrapActivity", func(t *testing.T) {
		suite := &testsuite.WorkflowTestSuite{}
		env := suite.NewTestWorkflowEnvironment()
		var got Input
		env.RegisterActivityWithOptions(func(_ context.Context, input Input) error {
			got = input
			return nil
		}, activity.RegisterOptions{Name: BootstrapActivity})
		env.ExecuteWorkflow(BootstrapWorkflow, Input{OrganizationID: "org_1", ID: "conn_1"})
		if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil || got.OrganizationID != "org_1" || got.ID != "conn_1" {
			t.Fatalf("BootstrapWorkflow failed: completed=%v err=%v got=%+v", env.IsWorkflowCompleted(), env.GetWorkflowError(), got)
		}
	})

	t.Run("VaultWorkflow runs VaultActivity", func(t *testing.T) {
		suite := &testsuite.WorkflowTestSuite{}
		env := suite.NewTestWorkflowEnvironment()
		var got Input
		env.RegisterActivityWithOptions(func(_ context.Context, input Input) error {
			got = input
			return nil
		}, activity.RegisterOptions{Name: VaultActivity})
		env.ExecuteWorkflow(VaultWorkflow, Input{OrganizationID: "org_2", ID: "conn_2"})
		if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil || got.OrganizationID != "org_2" || got.ID != "conn_2" {
			t.Fatalf("VaultWorkflow failed: completed=%v err=%v got=%+v", env.IsWorkflowCompleted(), env.GetWorkflowError(), got)
		}
	})
}

func TestJobWorkflowDispatchesPrivateRunnerAndCompletes(t *testing.T) {
	suite := &testsuite.WorkflowTestSuite{}
	env := suite.NewTestWorkflowEnvironment()

	var sawRunnerTask privaterunner.Task
	var sawComplete PrivateCompleteInput
	env.RegisterActivityWithOptions(func(_ context.Context, input Input) (*product.CaptureJobOutcome, error) {
		return &product.CaptureJobOutcome{
			Done: false,
			PrivateDispatch: &product.PrivateCaptureDispatch{
				TaskQueue:     "private-runner-org-r1",
				RunnerID:      "r1",
				AttemptID:     "att-1",
				FencingToken:  7,
				StagingObjKey: "private-capture/org/att-1.png",
				Task: privaterunner.Task{
					JobID:        input.ID,
					AttemptID:    "att-1",
					TargetOrigin: "https://internal.vpc.local",
					UploadURL:    "https://r2.example.test/upload",
				},
			},
		}, nil
	}, activity.RegisterOptions{Name: RunActivity})
	env.RegisterActivityWithOptions(func(_ context.Context, task privaterunner.Task) (*privaterunner.Result, error) {
		sawRunnerTask = task
		return &privaterunner.Result{Uploaded: true, SourcePath: "/dashboard"}, nil
	}, activity.RegisterOptions{Name: privaterunner.ActivityName})
	env.RegisterActivityWithOptions(func(_ context.Context, in PrivateCompleteInput) (*product.CaptureJobOutcome, error) {
		sawComplete = in
		return &product.CaptureJobOutcome{Done: true}, nil
	}, activity.RegisterOptions{Name: CompletePrivateActivity})

	env.ExecuteWorkflow(JobWorkflow, Input{OrganizationID: "org", ID: "job-priv"})
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("private runner JobWorkflow failed: completed=%v err=%v", env.IsWorkflowCompleted(), env.GetWorkflowError())
	}
	if sawRunnerTask.JobID != "job-priv" || !sawComplete.Result.Uploaded || sawComplete.Dispatch.RunnerID != "r1" {
		t.Fatalf("unexpected dispatch/completion payloads: task=%+v complete=%+v", sawRunnerTask, sawComplete)
	}
}

func TestMotionClipOrchestratorWorkflowCompletesAsset(t *testing.T) {
	suite := &testsuite.WorkflowTestSuite{}
	env := suite.NewTestWorkflowEnvironment()

	var completed MotionClipCompleteInput
	env.RegisterActivityWithOptions(func(_ context.Context, _ videoprocessing.MotionClipRequest) (videoprocessing.TranscodeResult, error) {
		return videoprocessing.TranscodeResult{OutputBytes: 409600, Width: 1920, Height: 1080, DurationMs: 6400}, nil
	}, activity.RegisterOptions{Name: videoprocessing.MotionActivityName})
	env.RegisterActivityWithOptions(func(_ context.Context, in MotionClipCompleteInput) error {
		completed = in
		return nil
	}, activity.RegisterOptions{Name: CompleteMotionClipActivity})

	env.ExecuteWorkflow(MotionClipOrchestratorWorkflow, MotionClipOrchestratorInput{
		OrganizationID: "org-1",
		AssetID:        "asset-mp4",
		Request: videoprocessing.MotionClipRequest{
			JobID:          "job-1",
			OrganizationID: "org-1",
			FrameURLs:      []string{"https://r2.example.test/frame1.png"},
			OutputPutURL:   "https://r2.example.test/out.mp4",
		},
	})
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("MotionClipOrchestratorWorkflow failed: err=%v", env.GetWorkflowError())
	}
	if !completed.Ready || completed.AssetID != "asset-mp4" || completed.SizeBytes != 409600 {
		t.Fatalf("unexpected completion input: %+v", completed)
	}
}

func TestJobWorkflowPrivateRunnerActivityErrorReportsProviderUnavailable(t *testing.T) {
	suite := &testsuite.WorkflowTestSuite{}
	env := suite.NewTestWorkflowEnvironment()

	var sawComplete PrivateCompleteInput
	env.RegisterActivityWithOptions(func(_ context.Context, input Input) (*product.CaptureJobOutcome, error) {
		return &product.CaptureJobOutcome{
			Done: false,
			PrivateDispatch: &product.PrivateCaptureDispatch{
				TaskQueue:     "platform-capture-private:org:r1",
				RunnerID:      "r1",
				AttemptID:     "att-err",
				FencingToken:  3,
				StagingObjKey: "private-capture/org/att-err.png",
				Task:          privaterunner.Task{JobID: input.ID, AttemptID: "att-err"},
			},
		}, nil
	}, activity.RegisterOptions{Name: RunActivity})
	env.RegisterActivityWithOptions(func(_ context.Context, _ privaterunner.Task) (*privaterunner.Result, error) {
		return nil, errors.New("runner worker crashed")
	}, activity.RegisterOptions{Name: privaterunner.ActivityName})
	env.RegisterActivityWithOptions(func(_ context.Context, in PrivateCompleteInput) (*product.CaptureJobOutcome, error) {
		sawComplete = in
		return &product.CaptureJobOutcome{Done: true}, nil
	}, activity.RegisterOptions{Name: CompletePrivateActivity})

	env.ExecuteWorkflow(JobWorkflow, Input{OrganizationID: "org", ID: "job-priv-err"})
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("expected graceful private runner failure completion, err=%v", env.GetWorkflowError())
	}
	if sawComplete.Result.FailureCode != "provider_unavailable" || sawComplete.Result.Uploaded {
		t.Fatalf("expected FailureCode=provider_unavailable, got %+v", sawComplete.Result)
	}
}

func TestMotionClipOrchestratorWorkflowFailureAndZeroBytesMarkAssetFailed(t *testing.T) {
	t.Run("FFmpeg activity error marks asset Ready=false", func(t *testing.T) {
		suite := &testsuite.WorkflowTestSuite{}
		env := suite.NewTestWorkflowEnvironment()
		var completed MotionClipCompleteInput
		env.RegisterActivityWithOptions(func(_ context.Context, _ videoprocessing.MotionClipRequest) (videoprocessing.TranscodeResult, error) {
			return videoprocessing.TranscodeResult{}, errors.New("ffmpeg exited 1")
		}, activity.RegisterOptions{Name: videoprocessing.MotionActivityName})
		env.RegisterActivityWithOptions(func(_ context.Context, in MotionClipCompleteInput) error {
			completed = in
			return nil
		}, activity.RegisterOptions{Name: CompleteMotionClipActivity})
		env.ExecuteWorkflow(MotionClipOrchestratorWorkflow, MotionClipOrchestratorInput{OrganizationID: "org-1", AssetID: "asset-err"})
		if env.GetWorkflowError() == nil {
			t.Fatal("expected workflow error when FFmpeg activity fails")
		}
		if completed.AssetID != "asset-err" || completed.Ready {
			t.Fatalf("expected Ready=false completion, got %+v", completed)
		}
	})

	t.Run("zero-byte transcode output marks asset Ready=false", func(t *testing.T) {
		suite := &testsuite.WorkflowTestSuite{}
		env := suite.NewTestWorkflowEnvironment()
		var completed MotionClipCompleteInput
		env.RegisterActivityWithOptions(func(_ context.Context, _ videoprocessing.MotionClipRequest) (videoprocessing.TranscodeResult, error) {
			return videoprocessing.TranscodeResult{OutputBytes: 0}, nil
		}, activity.RegisterOptions{Name: videoprocessing.MotionActivityName})
		env.RegisterActivityWithOptions(func(_ context.Context, in MotionClipCompleteInput) error {
			completed = in
			return nil
		}, activity.RegisterOptions{Name: CompleteMotionClipActivity})
		env.ExecuteWorkflow(MotionClipOrchestratorWorkflow, MotionClipOrchestratorInput{OrganizationID: "org-1", AssetID: "asset-zero"})
		if env.GetWorkflowError() != nil {
			t.Fatalf("unexpected error: %v", env.GetWorkflowError())
		}
		if completed.AssetID != "asset-zero" || completed.Ready {
			t.Fatalf("zero-byte output must mark Ready=false, got %+v", completed)
		}
	})
}

func TestVaultWorkflowRetriesTransientAndStopsOnNeedsAuth(t *testing.T) {
	t.Run("retries transient contention error and succeeds", func(t *testing.T) {
		suite := &testsuite.WorkflowTestSuite{}
		env := suite.NewTestWorkflowEnvironment()
		attempts := 0
		env.RegisterActivityWithOptions(func(_ context.Context, _ Input) error {
			attempts++
			if attempts == 1 {
				return safeError(&browser.Failure{Code: browser.ProviderUnavailable})
			}
			return nil
		}, activity.RegisterOptions{Name: VaultActivity})
		env.ExecuteWorkflow(VaultWorkflow, Input{OrganizationID: "org-1", ID: "conn-1"})
		if env.GetWorkflowError() != nil || attempts != 2 {
			t.Fatalf("expected 2 attempts and success, got attempts=%d err=%v", attempts, env.GetWorkflowError())
		}
	})

	t.Run("fails fast on NeedsAuth credential rejection", func(t *testing.T) {
		suite := &testsuite.WorkflowTestSuite{}
		env := suite.NewTestWorkflowEnvironment()
		attempts := 0
		env.RegisterActivityWithOptions(func(_ context.Context, _ Input) error {
			attempts++
			return safeError(&browser.Failure{Code: browser.NeedsAuth})
		}, activity.RegisterOptions{Name: VaultActivity})
		env.ExecuteWorkflow(VaultWorkflow, Input{OrganizationID: "org-1", ID: "conn-2"})
		if env.GetWorkflowError() == nil || attempts != 1 {
			t.Fatalf("expected 1 non-retryable attempt on NeedsAuth, got attempts=%d err=%v", attempts, env.GetWorkflowError())
		}
	})
}
