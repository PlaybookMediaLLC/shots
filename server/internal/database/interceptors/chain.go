// Package interceptors provides the canonical, composable query interceptor
// suite for the platform Ent client (*ent.Client).
//
// DefaultInterceptors registers the runtime pipeline in documented order:
//  1. ObservabilityInterceptor   (ent.InterceptFunc)      - OTel query span + slow-query slog.Warn (zero param PII) + per-request QueryCounter
//  2. ReadOnlyGuardInterceptor   (ent.InterceptFunc)      - Composable read-only / maintenance guard for diagnostic or restore-mode paths
//  3. TenantTraversalInterceptor (intercept.TraverseFunc) - Enforces organization_id / reference_id across root queries, traversals, and eager loads when TenantViewer is in ctx
//  4. SoftDeleteInterceptor      (intercept.TraverseFunc) - Appends deleted_at IS NULL on soft-deletable entities unless tenantctx.IsIncludeSoftDeleted(ctx)
//  5. DefaultLimitInterceptor    (ent.InterceptFunc)      - Caps unbounded OpQueryAll queries lacking .Limit() at DefaultMaxLimit (500) unless tenantctx.IsAllowUnboundedQuery(ctx)
package interceptors

import (
	"context"
	"errors"
	"log/slog"
	"time"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/hooks"
	"go.opentelemetry.io/otel/trace"
)

const (
	// DefaultMaxLimit is the default upper bound applied to unbounded All()
	// queries that omit .Limit() and do not carry tenantctx.WithAllowUnboundedQuery.
	DefaultMaxLimit = 500
	// DefaultSlowQueryThreshold is the latency above which ObservabilityInterceptor
	// emits a structured slog.Warn without raw SQL parameter PII.
	DefaultSlowQueryThreshold = 250 * time.Millisecond
	// DefaultNPlusOneWarnThreshold is the per-request query count above which
	// ObservabilityInterceptor emits a structured N+1 warning when a QueryCounter
	// is attached to ctx.
	DefaultNPlusOneWarnThreshold = 50
)

// Sentinel errors returned by platform query interceptors.
var (
	ErrMissingTenantOrganizationID = errors.New("interceptors: active tenant viewer missing organization_id")
	ErrMaintenanceBlocked          = errors.New("interceptors: query blocked by read-only or maintenance guard")
)

// Config configures the default platform query interceptor suite.
type Config struct {
	// DefaultLimit is the cap applied to unbounded All() queries. Defaults to DefaultMaxLimit (500).
	DefaultLimit int
	// SlowQueryThreshold is the latency above which slow-query warnings are logged.
	// Defaults to DefaultSlowQueryThreshold (250ms). Set negative to disable.
	SlowQueryThreshold time.Duration
	// NPlusOneWarnThreshold is the per-request query count threshold that triggers
	// a structured warning when a QueryCounter is attached to ctx.
	// Defaults to DefaultNPlusOneWarnThreshold (50). Set negative to disable.
	NPlusOneWarnThreshold int
	// Logger overrides slog.Default() for structured query warnings.
	Logger *slog.Logger
	// Tracer overrides the default OTel tracer ("screenshot-studio/ent/platform").
	Tracer trace.Tracer
	// SoftDeleteEntities maps soft-deletable entity type names to their SQL
	// deleted_at column names. Defaults to hooks.DefaultSoftDeleteEntities().
	SoftDeleteEntities map[string]string
	// MaintenanceGuard configures optional read-only / maintenance blocking.
	MaintenanceGuard ReadOnlyGuardConfig
}

// Option customizes Config for DefaultInterceptors.
type Option func(*Config)

// WithDefaultLimit overrides the unbounded All() limit cap.
func WithDefaultLimit(limit int) Option {
	return func(c *Config) { c.DefaultLimit = limit }
}

// WithSlowQueryThreshold overrides the slow-query warning threshold.
func WithSlowQueryThreshold(d time.Duration) Option {
	return func(c *Config) { c.SlowQueryThreshold = d }
}

// WithNPlusOneWarnThreshold overrides the per-request N+1 warning threshold.
func WithNPlusOneWarnThreshold(n int) Option {
	return func(c *Config) { c.NPlusOneWarnThreshold = n }
}

// WithLogger overrides slog.Default() for interceptor warnings.
func WithLogger(l *slog.Logger) Option {
	return func(c *Config) { c.Logger = l }
}

// WithTracer overrides the OTel tracer for query spans.
func WithTracer(tr trace.Tracer) Option {
	return func(c *Config) { c.Tracer = tr }
}

// WithSoftDeleteEntities configures which entities participate in SoftDeleteInterceptor.
func WithSoftDeleteEntities(entities map[string]string) Option {
	return func(c *Config) { c.SoftDeleteEntities = entities }
}

// WithReadOnlyGuardConfig configures the read-only / maintenance guard interceptor.
func WithReadOnlyGuardConfig(cfg ReadOnlyGuardConfig) Option {
	return func(c *Config) { c.MaintenanceGuard = cfg }
}

// DefaultConfig returns the production defaults for DefaultInterceptors.
func DefaultConfig() Config {
	return Config{
		DefaultLimit:          DefaultMaxLimit,
		SlowQueryThreshold:    DefaultSlowQueryThreshold,
		NPlusOneWarnThreshold: DefaultNPlusOneWarnThreshold,
		SoftDeleteEntities:    hooks.DefaultSoftDeleteEntities(),
	}
}

// DefaultInterceptors returns the canonical platform query interceptors
// registered by database.NewClient in documented order.
func DefaultInterceptors(opts ...Option) []entgo.Interceptor {
	cfg := DefaultConfig()
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.DefaultLimit <= 0 {
		cfg.DefaultLimit = DefaultMaxLimit
	}
	if cfg.SlowQueryThreshold == 0 {
		cfg.SlowQueryThreshold = DefaultSlowQueryThreshold
	}
	if cfg.NPlusOneWarnThreshold == 0 {
		cfg.NPlusOneWarnThreshold = DefaultNPlusOneWarnThreshold
	}
	return []entgo.Interceptor{
		ObservabilityInterceptor(ObservabilityConfig{
			SlowThreshold:         cfg.SlowQueryThreshold,
			NPlusOneWarnThreshold: cfg.NPlusOneWarnThreshold,
			Logger:                cfg.Logger,
			Tracer:                cfg.Tracer,
		}),
		ReadOnlyGuardInterceptor(cfg.MaintenanceGuard),
		TenantTraversalInterceptor(),
		SoftDeleteInterceptor(SoftDeleteConfig{
			Entities: cfg.SoftDeleteEntities,
		}),
		DefaultLimitInterceptor(DefaultLimitConfig{
			MaxLimit: cfg.DefaultLimit,
		}),
	}
}

// Context helper to inspect whether a query is blocked in tests or callers.
func nonNilContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
