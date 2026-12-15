package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/browser"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/emailauth"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/sessionstate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/config"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/docsync"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/enrichment"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/githubapp"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/httpguard"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/hubclient"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/maintenance"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/media"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/notifications"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/onboarding"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/platformai"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/quota"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/tenantpublishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/telemetry"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalbatches"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalcapture"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporaldocsync"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalmaintenance"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalonboarding"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalpublishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalreleaseautomation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/webhooks"
	"github.com/getsentry/sentry-go"
	"github.com/lucsky/cuid"
	goredis "github.com/redis/go-redis/v9"
	workflowservice "go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// workerStopTimeout gives in-flight Temporal activities (including provider
// mutations) up to 18 seconds to finish cleanly before SIGTERM forces exit,
// staying strictly inside combined-backend's 25-second grace period.
const workerStopTimeout = 18 * time.Second

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("product-worker stopped with error", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	runCtx = tenantctx.WithSystemViewer(runCtx, tenantctx.SystemViewer{Reason: "worker:product-worker", Source: "product-worker"})

	var (
		fatalMu  sync.Mutex
		fatalErr error
	)
	triggerFatal := func(component string, err error) {
		slog.Error("fatal worker error", "component", component, "error", err)
		fatalMu.Lock()
		if fatalErr == nil {
			fatalErr = fmt.Errorf("%s: %w", component, err)
		}
		fatalMu.Unlock()
		cancel()
	}

	// First, so clients built below use the traced default transport.
	defer telemetry.Start(runCtx, "publishing-orchestrator")()
	cfg, err := config.LoadOrchestrator()
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	db, err := database.OpenWithOptions(runCtx, cfg.DatabaseURL, database.PoolConfigFromEnv(25, 10))
	if err != nil {
		return fmt.Errorf("database unavailable: %w", err)
	}
	defer db.Close()
	temporalClient, err := temporalpublishing.Dial(runCtx, temporalpublishing.ConnectionConfig{
		APIKey: cfg.APIKey, Address: cfg.Address, Namespace: cfg.Namespace, TLS: cfg.TLS,
	})
	if err != nil {
		return fmt.Errorf("Temporal unavailable: %w", err)
	}
	defer temporalClient.Close()
	if !cfg.TLS && cfg.APIKey == "" {
		if err := temporalpublishing.RegisterSearchAttributes(runCtx, temporalClient, cfg.Namespace); err != nil {
			return fmt.Errorf("Temporal search attributes unavailable: %w", err)
		}
	}

	var (
		resourceClosers []func()
		startedWorkers  []worker.Worker
		workersReady    atomic.Bool
		bgWait          sync.WaitGroup
		stopPollers     []func()
		healthServer    *http.Server
		healthDrained   chan struct{}
	)
	// Resource closers run AFTER all workers, pollers, and background goroutines stop.
	defer func() {
		for i := len(resourceClosers) - 1; i >= 0; i-- {
			resourceClosers[i]()
		}
	}()
	// Stop order on exit (runs before resourceClosers, temporalClient.Close, db.Close):
	// mark /readyz unready, cancel runCtx, then drain all pollers, started
	// Temporal workers, and the health HTTP server concurrently within one
	// shared shutdown budget so SIGTERM never exceeds combined-backend's grace window.
	defer func() {
		workersReady.Store(false)
		cancel()
		var stopWG sync.WaitGroup
		for _, fn := range stopPollers {
			stopFn := fn
			stopWG.Add(1)
			go func() {
				defer stopWG.Done()
				stopFn()
			}()
		}
		for _, w := range startedWorkers {
			wk := w
			stopWG.Add(1)
			go func() {
				defer stopWG.Done()
				wk.Stop()
			}()
		}
		if healthServer != nil {
			srv := healthServer
			drained := healthDrained
			stopWG.Add(1)
			go func() {
				defer stopWG.Done()
				shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer shutdownCancel()
				_ = srv.Shutdown(shutdownCtx)
				if drained != nil {
					<-drained
				}
			}()
		}
		stopWG.Wait()
		bgWait.Wait()
	}()

	startWorker := func(name string, w worker.Worker) error {
		if err := w.Start(); err != nil {
			return fmt.Errorf("%s worker did not start: %w", name, err)
		}
		startedWorkers = append(startedWorkers, w)
		return nil
	}

	repository := publishing.NewRepository(db.Client)
	objectStore, err := media.NewS3StoreFromEnvironment()
	if err != nil || objectStore == nil {
		if err == nil {
			err = errors.New("object store not configured")
		}
		return fmt.Errorf("media storage unavailable: %w", err)
	}
	tenantObjects := media.NewTenantObjects(objectStore)
	// The social Ent projection and canonical scheduled_post share the worker DB pool.
	xLinkStore := product.NewConfiguration(db.Client)
	provider := tenantpublishing.NewWithSQL(db.SQL, repository, tenantObjects).
		WithXLinkPolicy(xLinkPolicyAdapter{store: xLinkStore}).
		WithXLinkRecorder(repository).
		WithReconnectNotifier(repository.EmitConnectionNeedsReconnect)
	activities := temporalpublishing.NewActivities(repository, provider)
	scheduler := temporalpublishing.NewScheduler(temporalClient, temporalpublishing.SchedulerConfig{
		ActivityTaskQueue: cfg.ActivityTaskQueue, ActivityTimeout: cfg.ActivityTimeout,
		MaxAttempts: cfg.MaxAttempts, Namespace: cfg.Namespace,
		RetryDelay: cfg.RetryDelay, WorkflowTaskQueue: cfg.WorkflowTaskQueue,
	})
	recovery := temporalpublishing.NewRecoveryActivities(repository, scheduler)

	var workflowWorker worker.Worker
	if !slices.Contains(cfg.ExcludedQueues, cfg.WorkflowTaskQueue) {
		workflowWorker = worker.New(temporalClient, cfg.WorkflowTaskQueue, worker.Options{
			MaxConcurrentActivityExecutionSize: max(1, 20/cfg.WorkerConcurrencyDivider),
			MaxHeartbeatThrottleInterval:       15 * time.Second,
			WorkerStopTimeout:                  workerStopTimeout,
			OnFatalError:                       func(err error) { triggerFatal("Temporal workflow worker", err) },
		})
		workflowWorker.RegisterWorkflowWithOptions(temporalpublishing.PostWorkflowV1, workflow.RegisterOptions{Name: temporalpublishing.WorkflowNameV1})
		workflowWorker.RegisterWorkflowWithOptions(temporalpublishing.PostWorkflowV2, workflow.RegisterOptions{Name: temporalpublishing.WorkflowNameV2})
		workflowWorker.RegisterWorkflowWithOptions(temporalpublishing.MissingPostWorkflow, workflow.RegisterOptions{Name: temporalpublishing.MissingWorkflowName})
		workflowWorker.RegisterActivityWithOptions(activities.Prepare, activity.RegisterOptions{Name: temporalpublishing.PrepareActivityName})
		workflowWorker.RegisterActivityWithOptions(activities.Begin, activity.RegisterOptions{Name: temporalpublishing.BeginActivityName})
		workflowWorker.RegisterActivityWithOptions(activities.CompleteV2, activity.RegisterOptions{Name: temporalpublishing.CompleteActivityName})
		workflowWorker.RegisterActivityWithOptions(activities.FailV2, activity.RegisterOptions{Name: temporalpublishing.FailActivityName})
		workflowWorker.RegisterActivityWithOptions(activities.MarkUnknown, activity.RegisterOptions{Name: temporalpublishing.MarkUnknownActivityName})
		workflowWorker.RegisterActivityWithOptions(activities.PlanAutomations, activity.RegisterOptions{Name: temporalpublishing.PlanAutomationsActivityName})
		workflowWorker.RegisterActivityWithOptions(activities.SettleFailedAutomation, activity.RegisterOptions{Name: temporalpublishing.SettleFailedAutomationActivityName})
		workflowWorker.RegisterActivityWithOptions(recovery.Recover, activity.RegisterOptions{Name: temporalpublishing.RecoverActivityName})
		workflowWorker.RegisterWorkflowWithOptions(temporalpublishing.PostDeleteWorkflow, workflow.RegisterOptions{Name: temporalpublishing.DeleteWorkflowName})
		workflowWorker.RegisterActivityWithOptions(activities.PlanDeletion, activity.RegisterOptions{Name: temporalpublishing.PlanDeletionActivityName})
		workflowWorker.RegisterActivityWithOptions(activities.SettleFailedDeletePart, activity.RegisterOptions{Name: temporalpublishing.SettleFailedDeletePartActivity})
		workflowWorker.RegisterActivityWithOptions(activities.SettleDeletion, activity.RegisterOptions{Name: temporalpublishing.SettleDeletionActivityName})
	}

	var activityWorker, legacyActivityWorker worker.Worker
	newActivityWorker := func(queue string) worker.Worker {
		concurrency := max(1, cfg.ActivityConcurrency/cfg.WorkerConcurrencyDivider)
		aw := worker.New(temporalClient, queue, worker.Options{
			DisableWorkflowWorker:              true,
			MaxConcurrentActivityExecutionSize: concurrency,
			MaxHeartbeatThrottleInterval:       15 * time.Second,
			WorkerStopTimeout:                  workerStopTimeout,
			OnFatalError:                       func(err error) { triggerFatal("Temporal activity worker ("+queue+")", err) },
		})
		// Keep the V1 registrations until no V1 execution remains in Temporal.
		aw.RegisterActivityWithOptions(activities.Prepare, activity.RegisterOptions{Name: temporalpublishing.PrepareActivityName})
		aw.RegisterActivityWithOptions(activities.Publish, activity.RegisterOptions{Name: temporalpublishing.PublishActivityName})
		aw.RegisterActivityWithOptions(activities.MarkUnknown, activity.RegisterOptions{Name: temporalpublishing.MarkUnknownActivityName})
		aw.RegisterActivityWithOptions(activities.Submit, activity.RegisterOptions{Name: temporalpublishing.SubmitActivityName})
		aw.RegisterActivityWithOptions(activities.RunAutoActions, activity.RegisterOptions{Name: temporalpublishing.AutoActionsActivityName})
		aw.RegisterActivityWithOptions(activities.RunAutomation, activity.RegisterOptions{Name: temporalpublishing.RunAutomationActivityName})
		aw.RegisterActivityWithOptions(activities.DeletePart, activity.RegisterOptions{Name: temporalpublishing.DeletePartActivityName})
		aw.RegisterActivityWithOptions(activities.Check, activity.RegisterOptions{Name: temporalpublishing.CheckActivityName})
		return aw
	}
	if !slices.Contains(cfg.ExcludedQueues, cfg.ActivityTaskQueue) {
		activityWorker = newActivityWorker(cfg.ActivityTaskQueue)
		// cutover: workflows started before the queue rename carry the legacy queue
		// in their input. Poll it until they drain, then delete this worker.
		if cfg.ActivityTaskQueue != temporalpublishing.LegacyActivityQueue && !slices.Contains(cfg.ExcludedQueues, temporalpublishing.LegacyActivityQueue) {
			legacyActivityWorker = newActivityWorker(temporalpublishing.LegacyActivityQueue)
		}
	}

	// Share one OpenRouter HTTP client across onboarding, release automation,
	// and maintenance sweeps so connection pools are reused.
	aiModel := platformai.FromEnvironment()

	// The onboarding agent's background read (docs/rfcs/032) on its own queue.
	// Onboarding spends no AI credits, so its store needs no quota meter.
	onboardingStore := product.NewConfiguration(db.Client)
	fetcher := onboarding.NewFetcher()
	onboardingActivities := &temporalonboarding.Activities{Fetcher: fetcher, Store: onboardingStore,
		Enricher: &enrichment.Enricher{Providers: enrichment.FromEnvironment(fetcher), Store: onboardingStore}}
	if aiModel != nil {
		onboardingActivities.Model = aiModel
	}
	if !slices.Contains(cfg.ExcludedQueues, temporalonboarding.TaskQueue) {
		temporalonboarding.InitSentry("publishing-orchestrator")
		resourceClosers = append(resourceClosers, func() { sentry.Flush(2 * time.Second) })
		onboardingWorker := worker.New(temporalClient, temporalonboarding.TaskQueue, worker.Options{
			Interceptors:                       []interceptor.WorkerInterceptor{&temporalonboarding.Observer{}},
			MaxConcurrentActivityExecutionSize: max(1, 10/cfg.WorkerConcurrencyDivider),
			MaxHeartbeatThrottleInterval:       5 * time.Second,
			WorkerStopTimeout:                  workerStopTimeout,
			OnFatalError:                       func(err error) { triggerFatal("Temporal onboarding worker", err) },
		})
		temporalonboarding.Register(onboardingWorker, onboardingActivities)
		if err := startWorker("Temporal onboarding", onboardingWorker); err != nil {
			return err
		}
	}

	github, err := githubapp.FromEnvironment()
	if err != nil {
		return fmt.Errorf("invalid GitHub App configuration: %w", err)
	}
	// Batch submits schedule here, so this store judges an account as the API does.
	automationStore := product.NewConfiguration(db.Client).WithObjectStore(objectStore).WithAccountStanding(provider).
		WithCapturer(capture.FromEnvironment())
	captureKeys, err := sessionstate.FromEnvironment()
	if err != nil {
		return errors.New("invalid capture session key")
	}
	captureProvider := browser.RouterFromEnvironment()
	if captureKeys != nil && captureProvider != nil {
		var runner product.CaptureRunner = browser.Runner{Provider: captureProvider}
		if agentRunner := browser.AgentRunnerFromEnvironment(captureProvider); agentRunner != nil {
			runner = agentRunner
		}
		automationStore.WithAuthenticatedCapture(runner, captureKeys)
	} else if captureKeys != nil {
		automationStore.WithAuthenticatedCapture(nil, captureKeys)
	}
	// Unattended email sign-in (RFC 007A) runs its attempts on this worker.
	emailAuth, err := emailauth.SettingsFromEnvironment()
	if err != nil {
		return fmt.Errorf("invalid capture email sign-in configuration: %w", err)
	}
	if emailAuth != nil {
		automationStore.WithEmailAuth(emailAuth)
	}
	if github != nil {
		// render_code_visual reads a merged pull request's diff only where its owner allowed it.
		automationStore.WithGitHubApp(github).WithCodeReader(github)
	}
	// Paid workflow copy needs a model and the credit meter that bills it;
	// without both this worker never advertises the ai capability.
	if aiModel != nil {
		automationStore.WithAutomationModel(aiModel)
	}
	if renderer := product.AutomationRendererFromEnvironment(); renderer != nil {
		// One signed web client renders creatives and lays out canvases.
		automationStore.WithAutomationRenderer(renderer).WithAutomationCanvases(renderer)
	}
	if redisURL := os.Getenv("REDIS_URL"); redisURL != "" {
		redisOpts, err := goredis.ParseURL(redisURL)
		if err != nil {
			return errors.New("invalid REDIS_URL configuration")
		}
		redisOpts.DialTimeout = 10 * time.Second
		telemetry.ApplyRedisDefaults(redisOpts)
		workerRedis := goredis.NewClient(redisOpts)
		telemetry.InstrumentRedis("product-worker", workerRedis)
		resourceClosers = append(resourceClosers, func() { _ = workerRedis.Close() })

		counter := quota.NewRedisCounterWithClient(workerRedis)
		meter, err := counter.MonthlyMeter()
		if err != nil {
			return fmt.Errorf("monthly quota meter unavailable: %w", err)
		}
		automationStore.WithMonthlyMeter(meter)
		automationStore.WithBrowserSemaphore(capture.NewRedisBrowserSemaphore(workerRedis, 0))
	}
	automationStore.WithMotionClipDispatcher(&temporalcapture.Client{Temporal: temporalClient})
	automationStore.WithCaptureCompletedSignaler(&temporalreleaseautomation.Client{Temporal: temporalClient})
	// A batch submit schedules with the same media, standing and quota as the API.
	product.EnableE2EDraftPlatformFromEnv()
	if !slices.Contains(cfg.ExcludedQueues, temporalbatches.TaskQueue) {
		batchWorker := worker.New(temporalClient, temporalbatches.TaskQueue, worker.Options{
			MaxConcurrentActivityExecutionSize: max(1, 5/cfg.WorkerConcurrencyDivider),
			MaxHeartbeatThrottleInterval:       5 * time.Second,
			WorkerStopTimeout:                  workerStopTimeout,
			OnFatalError:                       func(err error) { triggerFatal("Temporal batch worker", err) },
		})
		temporalbatches.Register(batchWorker, &temporalbatches.Activities{Publisher: scheduler, Store: automationStore})
		if err := startWorker("batch", batchWorker); err != nil {
			return err
		}
	}
	deploymentCaptureEnabled := capture.FromEnvironment() != nil || automationStore.CaptureAvailable()
	if deploymentCaptureEnabled && !slices.Contains(cfg.ExcludedQueues, temporalcapture.TaskQueue) {
		captureActivities := &temporalcapture.Activities{Store: automationStore}
		captureWorker := worker.New(temporalClient, temporalcapture.TaskQueue, worker.Options{
			// Shared with design rendering's provider account: a low ceiling keeps
			// capacity for renders, and a stalled page holds one slot, not the queue.
			MaxConcurrentActivityExecutionSize: max(1, 3/cfg.WorkerConcurrencyDivider),
			MaxHeartbeatThrottleInterval:       5 * time.Second,
			WorkerStopTimeout:                  workerStopTimeout,
			OnFatalError:                       func(err error) { triggerFatal("Temporal capture worker", err) },
		})
		temporalcapture.Register(captureWorker, captureActivities)
		if err := startWorker("capture", captureWorker); err != nil {
			return err
		}
		if automationStore.CaptureAvailable() {
			bgWait.Add(1)
			go func() {
				defer bgWait.Done()
				ticker := time.NewTicker(time.Minute)
				defer ticker.Stop()
				for {
					select {
					case <-runCtx.Done():
						return
					case <-ticker.C:
					}
					reclaimCtx, reclaimCancel := context.WithTimeout(runCtx, 45*time.Second)
					if err := automationStore.ReclaimCaptureResources(reclaimCtx); err != nil {
						slog.Warn("capture cleanup did not finish", "error", err)
					}
					reclaimCancel()
				}
			}()
		}
	}

	if !slices.Contains(cfg.ExcludedQueues, temporalreleaseautomation.TaskQueue) {
		automationWorker := worker.New(temporalClient, temporalreleaseautomation.TaskQueue, worker.Options{
			MaxConcurrentActivityExecutionSize: max(1, 5/cfg.WorkerConcurrencyDivider),
			MaxHeartbeatThrottleInterval:       5 * time.Second,
			WorkerStopTimeout:                  workerStopTimeout,
			OnFatalError:                       func(err error) { triggerFatal("Temporal release automation worker", err) },
		})
		temporalreleaseautomation.Register(automationWorker, &temporalreleaseautomation.Activities{Store: automationStore})
		if err := startWorker("release automation", automationWorker); err != nil {
			return err
		}
		leaseID := cuid.New()
		bgWait.Add(1)
		go func() {
			defer bgWait.Done()
			ticker := time.NewTicker(20 * time.Second)
			defer ticker.Stop()
			for {
				if github != nil && cfg.RunMaintenance {
					leaseCtx, leaseCancel := context.WithTimeout(runCtx, 5*time.Second)
					if err := automationStore.AdvertiseReleaseAutomationExecutor(leaseCtx, leaseID, automationStore.AutomationCapabilities()...); err != nil {
						slog.Warn("release automation capability lease not renewed", "error", err)
					}
					leaseCancel()
				}
				select {
				case <-runCtx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}

	var docSyncObjects docsync.ObjectStore
	if objectStore != nil {
		docSyncObjects = objectStore
	}
	docSyncService, err := docsync.NewServiceFromEnvironment(db.SQL, docSyncObjects, &temporaldocsync.Client{Temporal: temporalClient})
	if err != nil {
		return fmt.Errorf("invalid docsync configuration: %w", err)
	}
	if docSyncService != nil && !slices.Contains(cfg.ExcludedQueues, temporaldocsync.TaskQueue) {
		docSyncWorker := worker.New(temporalClient, temporaldocsync.TaskQueue, worker.Options{
			MaxConcurrentActivityExecutionSize: max(1, 5/cfg.WorkerConcurrencyDivider),
			MaxHeartbeatThrottleInterval:       15 * time.Second,
			WorkerStopTimeout:                  workerStopTimeout,
			OnFatalError:                       func(err error) { triggerFatal("Temporal docsync worker", err) },
		})
		temporaldocsync.Register(docSyncWorker, docSyncService)
		if err := startWorker("docsync", docSyncWorker); err != nil {
			return err
		}
	}

	if cfg.RunMaintenance {
		retentionSQL := db.SQL
		if cfg.AuditRetentionDatabaseURL != cfg.DatabaseURL {
			retentionPool := database.PoolConfigFromEnv(2, 1)
			retentionPool.MaxOpenConns = 2
			retentionPool.MaxIdleConns = 1
			retention, err := database.OpenWithOptions(runCtx, cfg.AuditRetentionDatabaseURL, retentionPool)
			if err != nil {
				return errors.New("audit retention database unavailable")
			}
			resourceClosers = append(resourceClosers, func() { _ = retention.Close() })
			retentionSQL = retention.SQL
		}
		events := product.NewConfiguration(db.Client).WithWebhooks(cfg.WebhookEncryptionKey, nil).WithAIKeyEncryptionKeys(cfg.AIKeyEncryptionKey, cfg.AIKeyEncryptionKeyPrevious).WithCapturer(capture.FromEnvironment()).WithPostMetrics(provider).WithAnalytics(provider)
		if objectStore != nil {
			events.WithObjectStore(objectStore)
		}
		if renderer := product.AutomationRendererFromEnvironment(); renderer != nil {
			events.WithAutomationRenderer(renderer)
		}
		automationDispatcher := &temporalreleaseautomation.Client{Temporal: temporalClient}
		events.WithAutomationDispatcher(automationDispatcher)
		if !slices.Contains(cfg.ExcludedQueues, temporalreleaseautomation.TaskQueue) {
			events.WithKitDispatcher(automationDispatcher)
		}
		if deploymentCaptureEnabled {
			events.WithCaptureDispatcher(&temporalcapture.Client{Temporal: temporalClient})
		}
		if github != nil {
			events.WithGitHubApp(github)
		}
		// The voice-commands sweep retries parses that waited on the model.
		if aiModel != nil {
			events.WithAutomationModel(aiModel)
		}
		activityService := notifications.New(db.SQL, db.Client)
		activityService.DispatchWorkers = 4
		hubClient, err := hubclient.FromEnv()
		if err != nil {
			return fmt.Errorf("invalid founder hub internal client config: %w", err)
		}
		jobs := &maintenance.Store{Analytics: events, Tokens: provider, Activity: activityService, DB: db.SQL, RetentionDB: retentionSQL, Objects: tenantObjects, Events: events, HubClient: hubClient,
			Onboarding: &temporalonboarding.Client{Temporal: temporalClient},
			Drains:     maintenance.NewDrainSender(cfg.AuditDrainEncryptionKey),
			Webhooks:   webhooks.NewDispatcher(db.SQL, cfg.WebhookEncryptionKey),
			Mail:       &maintenance.Mailer{APIKey: cfg.ResendAPIKey, From: cfg.EmailFrom, BaseURL: cfg.AuthBaseURL, SigningSecret: cfg.AuthSecret, AutomationSigningSecret: config.EmailUnsubscribeSecret(), PostalAddress: cfg.CompanyPostalAddress},
		}
		if docSyncService != nil {
			jobs.DocSync = docSyncService
		}
		if !slices.Contains(cfg.ExcludedQueues, temporalmaintenance.TaskQueue) {
			maintenanceWorker := worker.New(temporalClient, temporalmaintenance.TaskQueue, worker.Options{
				MaxConcurrentActivityExecutionSize: max(1, 4/cfg.WorkerConcurrencyDivider),
				MaxHeartbeatThrottleInterval:       15 * time.Second,
				WorkerStopTimeout:                  workerStopTimeout,
				OnFatalError:                       func(err error) { triggerFatal("maintenance worker", err) },
			})
			// Temporal runs (scheduled or on-demand/E2E) wait for any in-flight
			// poller lock so explicit triggers always execute a fresh pass.
			temporalmaintenance.Register(maintenanceWorker, temporalmaintenance.RunnerFunc(func(ctx context.Context, job string) (int, error) {
				if job == "scheduled-posts" {
					return jobs.WithLockWait(ctx, job, recovery.DispatchDue)
				}
				return jobs.RunWait(ctx, job)
			}))
			if err := startWorker("maintenance", maintenanceWorker); err != nil {
				return err
			}
		}
		reconcileCtx, reconcileCancel := context.WithTimeout(runCtx, 30*time.Second)
		err = temporalmaintenance.Reconcile(reconcileCtx, temporalClient.ScheduleClient())
		reconcileCancel()
		if err != nil {
			return fmt.Errorf("maintenance schedules unavailable: %w", err)
		}
		// Partition pollers into three isolated pools so slow external-HTTP jobs
		// (audit drains, communications, analytics) can never starve due posts
		// or low-latency event delivery (webhooks, notifications, tenant-outbox).
		var scheduledPostsJob, fastDeliveryJobs, slowPollJobs []maintenance.PollJob
		for _, job := range maintenance.DefaultPollJobs {
			switch job.Name {
			case "scheduled-posts":
				scheduledPostsJob = append(scheduledPostsJob, job)
			case "webhooks", "notifications", "tenant-outbox":
				fastDeliveryJobs = append(fastDeliveryJobs, job)
			default:
				slowPollJobs = append(slowPollJobs, job)
			}
		}
		stopPollers = append(stopPollers, (&maintenance.Scheduler{
			Runner: func(ctx context.Context, job string) (int, error) {
				return jobs.WithLock(ctx, job, recovery.DispatchDue)
			},
			Jobs:          scheduledPostsJob,
			MaxConcurrent: 1,
		}).Start(runCtx))
		if len(fastDeliveryJobs) > 0 {
			stopPollers = append(stopPollers, (&maintenance.Scheduler{
				Runner:        jobs.Run,
				Jobs:          fastDeliveryJobs,
				MaxConcurrent: max(1, 2/cfg.WorkerConcurrencyDivider),
			}).Start(runCtx))
		}
		if len(slowPollJobs) > 0 {
			stopPollers = append(stopPollers, (&maintenance.Scheduler{
				Runner:        jobs.Run,
				Jobs:          slowPollJobs,
				MaxConcurrent: max(1, 2/cfg.WorkerConcurrencyDivider),
			}).Start(runCtx))
		}
		slog.Info("maintenance ready", "scheduled", len(temporalmaintenance.ScheduledJobs), "retired", len(temporalmaintenance.RetiredScheduleJobs), "polled", len(maintenance.DefaultPollJobs))
	}

	health := healthHandler(repository, temporalClient, cfg.Namespace, workersReady.Load)
	server := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           health,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	healthServer = server
	healthDrained = make(chan struct{})
	go func() {
		defer close(healthDrained)
		slog.Info("publishing orchestrator health server listening", "port", cfg.Port)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			triggerFatal("orchestrator health server", err)
		}
	}()
	if activityWorker != nil {
		if err := startWorker("Temporal activity", activityWorker); err != nil {
			return err
		}
	}
	if legacyActivityWorker != nil {
		if err := startWorker("Temporal legacy activity", legacyActivityWorker); err != nil {
			return err
		}
	}
	if workflowWorker != nil {
		if err := startWorker("Temporal workflow", workflowWorker); err != nil {
			return err
		}
	}
	workersReady.Store(true)
	if cfg.RunCron || cfg.RunMaintenance {
		// MissingPostWorkflow is superseded by the scheduled-posts maintenance
		// poller and had no ContinueAsNew bound. Cancel any open execution cleanly;
		// the workflow stays registered above for replay safety.
		cancelCtx, cancelTimeout := context.WithTimeout(runCtx, 10*time.Second)
		if err := scheduler.CancelMissingWorkflow(cancelCtx); err != nil {
			slog.Warn("retired missing-post workflow could not be cancelled", "error", err)
		}
		cancelTimeout()
	}
	if cfg.RunCron && !cfg.RunMaintenance {
		// Local dev with RUN_CRON=true and RUN_MAINTENANCE=false still dispatches due posts.
		cronLocks := &maintenance.Store{DB: db.SQL}
		stopPollers = append(stopPollers, (&maintenance.Scheduler{
			Runner: func(ctx context.Context, job string) (int, error) {
				return cronLocks.WithLock(ctx, job, recovery.DispatchDue)
			},
			Jobs:          []maintenance.PollJob{{Name: "scheduled-posts", Interval: time.Minute}},
			MaxConcurrent: 1,
		}).Start(runCtx))
	}
	<-runCtx.Done()
	fatalMu.Lock()
	err = fatalErr
	fatalMu.Unlock()
	return err
}

type healthStore interface{ Ping(context.Context) error }
type temporalHealth interface {
	WorkflowService() workflowservice.WorkflowServiceClient
}

func healthHandler(store healthStore, temporal temporalHealth, namespace string, readyChecks ...func() bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "service": "publishing-orchestrator"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		for _, check := range readyChecks {
			if check != nil && !check() {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "workers are not ready"})
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		if err := store.Ping(ctx); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "database is unavailable"})
			return
		}
		if _, err := temporal.WorkflowService().DescribeNamespace(ctx, &workflowservice.DescribeNamespaceRequest{Namespace: namespace}); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Temporal is unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	return httpguard.HealthMiddleware(mux)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
