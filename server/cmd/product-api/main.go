package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/agentclients"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/authstore"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/browser"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/emailauth"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/capture/sessionstate"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/collab"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/config"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/docsync"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/githubapp"
	internalgraphql "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/graphql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/httpapi"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/hubclient"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/mcp"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/media"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/notifications"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/onboarding"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/platformai"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/quota"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/httpx"
	socialredis "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/redis"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/tenantpublishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialapi"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialconnect"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/telemetry"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalbatches"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalcapture"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporaldocsync"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalonboarding"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/temporalpublishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/getsentry/sentry-go"
	goredis "github.com/redis/go-redis/v9"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("product-api stopped with error", "error", err)
		os.Exit(1)
	}
}

func apiPoolConfig() database.PoolConfig {
	cfg := database.PoolConfigFromEnv(25, 15)
	if os.Getenv("DB_CONN_MAX_IDLE_TIME") == "" {
		cfg.ConnMaxIdleTime = 15 * time.Minute
	}
	return cfg
}

func run(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	runCtx = tenantctx.WithSystemViewer(runCtx, tenantctx.SystemViewer{Reason: "cmd:product-api", Source: "product-api"})

	// First, so clients built below use the traced default transport.
	defer telemetry.Start(runCtx, "publishing-backend")()
	cfg, err := config.LoadBackend()
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	db, err := database.OpenWithOptions(runCtx, cfg.DatabaseURL, apiPoolConfig())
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
	scheduler := temporalpublishing.NewScheduler(temporalClient, temporalpublishing.SchedulerConfig{
		ActivityTaskQueue: cfg.ActivityTaskQueue, ActivityTimeout: cfg.ActivityTimeout,
		MaxAttempts: cfg.MaxAttempts, Namespace: cfg.Namespace,
		RetryDelay: cfg.RetryDelay, WorkflowTaskQueue: cfg.WorkflowTaskQueue,
	})
	objects, err := media.NewS3StoreFromEnvironment()
	if err != nil {
		return fmt.Errorf("media storage unavailable: %w", err)
	}
	agentClients := agentclients.New(db.SQL)
	configuration := product.NewConfiguration(db.Client).WithNotifications(notifications.New(db.SQL, db.Client)).WithAuthStore(authstore.New(db.SQL)).
		WithAgentClients(agentClients).WithInvitationEmailVerification(os.Getenv("AUTH_REQUIRE_EMAIL_VERIFICATION") != "false").
		WithAssetDownloads(cfg.ServiceToken, os.Getenv("BETTER_AUTH_URL"))
	if nangoKey := os.Getenv("NANGO_API_KEY"); nangoKey != "" {
		configuration.WithFounderHubNango(product.NewFounderHubNangoClient(nangoKey, os.Getenv("NANGO_API_BASE"), os.Getenv("NANGO_CONNECT_URL")))
	}
	hubClient, err := hubclient.FromEnv()
	if err != nil {
		return fmt.Errorf("invalid founder hub internal client config: %w", err)
	}
	if hubClient != nil {
		configuration.WithFounderHubClient(hubClient)
	}
	if objects != nil {
		configuration.WithObjectStore(objects)
	}
	// Starting a sign-in needs the browser provider here; jobs run on the worker.
	captureKeys, err := sessionstate.FromEnvironment()
	if err != nil {
		return errors.New("invalid capture session key")
	}
	if provider := browser.RouterFromEnvironment(); provider != nil && captureKeys != nil {
		configuration.WithAuthenticatedCapture(browser.Runner{Provider: provider}, captureKeys)
	} else if captureKeys != nil {
		configuration.WithAuthenticatedCapture(nil, captureKeys)
	}
	// Unattended email sign-in (RFC 007A): setup, tests and the Resend webhook.
	emailAuth, err := emailauth.SettingsFromEnvironment()
	if err != nil {
		return fmt.Errorf("invalid capture email sign-in configuration: %w", err)
	}
	if emailAuth != nil {
		configuration.WithEmailAuth(emailAuth)
	}
	// Live draft posts' engagement is read through the direct social publisher,
	// which shares this database pool (RFC 013).
	publishingRepo := publishing.NewRepository(db.Client)
	publisher := tenantpublishing.NewWithSQL(db.SQL, publishingRepo, media.NewTenantObjects(objects)).
		WithXLinkPolicy(xLinkPolicyAdapter{store: configuration}).
		WithXLinkRecorder(publishingRepo).
		WithReconnectNotifier(publishingRepo.EmitConnectionNeedsReconnect)
	configuration.WithPostMetrics(publisher).WithAccountStanding(publisher).WithAnalytics(publisher)
	// Outbound webhooks (RFC 024): the key seals signing secrets.
	webhookKey, err := config.WebhookEncryptionKey()
	if err != nil {
		return fmt.Errorf("invalid webhook configuration: %w", err)
	}
	aiKey, aiKeyPrev, err := config.AIKeyEncryptionKeys()
	if err != nil {
		return fmt.Errorf("invalid AI key encryption configuration: %w", err)
	}
	configuration.WithWebhooks(webhookKey, nil).WithAIKeyEncryptionKeys(aiKey, aiKeyPrev)
	// End-to-end runs publish drafts through the local provider fixture (RFC 025).
	// Fail closed in production so test fixtures can never be enabled on live pods.
	product.EnableE2EDraftPlatformFromEnv()
	// Content draft collaboration (RFC 013): only the backend can sign tokens.
	if key := os.Getenv("COLLAB_TOKEN_SECRET"); key != "" {
		configuration.WithCollabKey([]byte(key))
	}
	github, err := githubapp.FromEnvironment()
	if err != nil {
		return fmt.Errorf("invalid GitHub App configuration: %w", err)
	}
	if github != nil {
		configuration.WithGitHubApp(github)
		configuration.WithCodeReader(github)
	} else {
		// Without the App, Code Studio still imports public repositories and gists.
		configuration.WithCodeReader(githubapp.NewPublic())
	}
	// One shared Redis client serves collaboration epochs, quotas, and social OAuth state.
	var limiter product.QuotaCounter
	var sharedRedis *goredis.Client
	var readyChecks []httpapi.ReadyCheck
	if redisURL := os.Getenv("REDIS_URL"); redisURL != "" {
		redisOpts, err := goredis.ParseURL(redisURL)
		if err != nil {
			return errors.New("invalid REDIS_URL configuration")
		}
		redisOpts.DialTimeout = 10 * time.Second
		telemetry.ApplyRedisDefaults(redisOpts)
		sharedRedis = goredis.NewClient(redisOpts)
		telemetry.InstrumentRedis("product-api", sharedRedis)
		defer sharedRedis.Close()

		readyChecks = append(readyChecks, httpapi.ReadyCheck{
			Name: "redis",
			Check: func(checkCtx context.Context) error {
				pingCtx, pingCancel := context.WithTimeout(checkCtx, 2*time.Second)
				defer pingCancel()
				return sharedRedis.Ping(pingCtx).Err()
			},
		})

		// Collaboration access counts are shared by every backend replica.
		epochs := collab.NewRedisEpochsWithClient(sharedRedis)
		configuration.WithCollabEpochs(epochs)
		counter := quota.NewRedisCounterWithClient(sharedRedis)
		limiter = counter
		configuration.WithQuotaCounter(counter)
		meter, err := counter.MonthlyMeter()
		if err != nil {
			return fmt.Errorf("monthly quota meter unavailable: %w", err)
		}
		configuration.WithMonthlyMeter(meter)
	}

	configuration.WithBatchRuns(&temporalbatches.Client{Temporal: temporalClient})
	configuration.WithMotionClipDispatcher(&temporalcapture.Client{Temporal: temporalClient})
	configuration.WithPostDeletions(scheduler)
	temporalonboarding.InitSentry("publishing-backend")
	defer sentry.Flush(2 * time.Second)
	// Without OPENROUTER_API_KEY the onboarding drafts come from page metadata.
	var model onboarding.Model
	if client := platformai.FromEnvironment(); client != nil {
		model = client
		// Voice commands parse inline and voice drafts are written here.
		configuration.WithAutomationModel(client)
	}
	// SOCIAL_API_URL keeps the HTTP social API (the browser e2e suite mocks it);
	// otherwise channels connect in process sharing the DB and Redis clients.
	var verifier httpapi.DestinationVerifier
	if socialURL := os.Getenv("SOCIAL_API_URL"); socialURL != "" {
		verifier = socialapi.New(socialURL, &http.Client{Timeout: 20 * time.Second}, nil)
	} else {
		connector, err := socialconnect.OpenWithShared(db.SQL, db.Client, socialredis.NewWithClient(sharedRedis))
		if err != nil {
			return fmt.Errorf("social connections unavailable: %w", err)
		}
		verifier = connector
	}
	graphqlHandler, err := internalgraphql.NewServer(internalgraphql.Config{
		SQL:                 db.SQL,
		Scheduler:           scheduler,
		EnableIntrospection: os.Getenv("GRAPHQL_ENABLE_INTROSPECTION") == "true",
		EnablePlayground:    false,
	})
	if err != nil {
		return fmt.Errorf("internal GraphQL server unavailable: %w", err)
	}
	server := &http.Server{
		Addr: fmt.Sprintf(":%d", cfg.Port),
		Handler: telemetry.Handler(httpx.Compress(httpapi.NewWithGraphQL(publishing.NewRepository(db.Client), scheduler, verifier, cfg.ServiceToken, configuration,
			&onboarding.Service{Background: &temporalonboarding.Client{SeedSurfaces: os.Getenv("PLATFORM_ONBOARDING_SURFACES") == "enabled", Temporal: temporalClient},
				FastPath: &onboarding.FastPath{Fetcher: onboarding.NewFetcher(), Model: model}, Store: configuration}, graphqlHandler, readyChecks...)), false),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       60 * time.Second,
		// Above ReadTimeout so slow bodies or heavy endpoints are bounded by route
		// context deadlines rather than prematurely severed mid-response.
		WriteTimeout:   65 * time.Second,
		IdleTimeout:    60 * time.Second,
		MaxHeaderBytes: 128 << 10,
	}
	var docSyncObjects docsync.ObjectStore
	if objects != nil {
		docSyncObjects = objects
	}
	docSyncService, err := docsync.NewServiceFromEnvironment(db.SQL, docSyncObjects, &temporaldocsync.Client{Temporal: temporalClient})
	if err != nil {
		return fmt.Errorf("invalid docsync configuration: %w", err)
	}
	servers := []*http.Server{server}
	serveErr := make(chan error, 2)
	if port := os.Getenv("PUBLIC_PORT"); port != "" {
		handler, err := publicHandler(configuration, limiter, agentClients, objects, docSyncService)
		if err != nil {
			return fmt.Errorf("public listener unavailable: %w", err)
		}
		public := &http.Server{
			Addr: ":" + port,
			// The public port faces the internet: it never joins a caller's trace.
			Handler:           telemetry.Handler(handler, true),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       60 * time.Second,
			// Above the MCP tool call timeout (60s), so a slow call still answers.
			WriteTimeout:   90 * time.Second,
			IdleTimeout:    60 * time.Second,
			MaxHeaderBytes: 64 << 10,
		}
		servers = append(servers, public)
		go func() {
			slog.Info("public listener", "port", port)
			if err := public.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				serveErr <- fmt.Errorf("public listener stopped: %w", err)
				cancel()
			}
		}()
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-runCtx.Done()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer shutdownCancel()
		// Both ports stop accepting at once and drain within the same budget.
		var wait sync.WaitGroup
		for _, s := range servers {
			srv := s
			wait.Go(func() { _ = srv.Shutdown(shutdownCtx) })
		}
		wait.Wait()
	}()
	slog.Info("publishing backend listening", "port", cfg.Port)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		serveErr <- fmt.Errorf("backend stopped: %w", err)
		cancel()
	}
	// ListenAndServe returns as Shutdown starts: wait up to 20 seconds for
	// open requests, so their spans are flushed and the database closes after
	// them. A longer request (an MCP call can take 60 s) is cut off.
	<-drained
	select {
	case err := <-serveErr:
		return err
	default:
		return nil
	}
}

// publicHandler is all the public port serves: the MCP server (RFC 026), its
// OAuth endpoints, well-known documents, signed provider media delivery, and
// direct Dante DocSync API + webhook routes (keeping Next.js out of the Google
// CASA data plane). The internal product API stays on the internal port.
func publicHandler(configuration *product.Configuration, limiter product.QuotaCounter, clients httpapi.AgentClientRegistry, objects *media.S3Store, docSync *docsync.Service) (http.Handler, error) {
	mux := http.NewServeMux()
	if objects != nil {
		mux.Handle(media.ProviderDeliveryPath, objects.ProviderDeliveryHandler())
	}
	mux.Handle("POST /v1/private-runners/{id}/heartbeat", httpapi.PrivateRunnerHeartbeatHandler(configuration))
	if docSync != nil {
		compressedDocSync := httpx.Compress(docSync.Handler())
		mux.Handle("/v1/docsync/", compressedDocSync)
		mux.Handle("/webhooks/notion", compressedDocSync)
		mux.Handle("/webhooks/gdrive", compressedDocSync)
	}
	if os.Getenv("PLATFORM_MCP_URL") != "" || os.Getenv("PLATFORM_DOCSYNC_URL") == "" {
		// The metadata names PLATFORM_MCP_URL, and client secrets are sealed with
		// JWT_SECRET, the key the social backend registered them with.
		if os.Getenv("PLATFORM_MCP_URL") == "" || os.Getenv("JWT_SECRET") == "" {
			return nil, errors.New("PUBLIC_PORT requires PLATFORM_MCP_URL and JWT_SECRET")
		}
		server, err := mcp.New(mcp.Config{Product: configuration, Capture: capture.FromEnvironment(), Limiter: limiter})
		if err != nil {
			return nil, err
		}
		mux.Handle("/", httpx.Compress(server.Handler(httpapi.NewAgentOAuth(clients, configuration))))
	}
	return httpapi.PublicMiddleware(mux, limiter), nil
}
