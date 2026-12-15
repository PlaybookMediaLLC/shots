// Package interceptors implements composable Ent query interceptors and
// traversal guards for the social database client (server/internal/social/ent).
//
// Execution model:
//   - Security/visibility filters (SoftDeleteInterceptor, TenantTraversalInterceptor)
//     use intercept.TraverseFunc so predicates apply to root queries, every hop
//     of graph traversals (QueryA().QueryB()), and eager loads (WithB()).
//   - Execution-time cross-cutting concerns (ReadOnlyGuardInterceptor,
//     ObservabilityInterceptor, DefaultLimitInterceptor) use ent.InterceptFunc
//     so they wrap the final query execution without interfering with intermediate
//     traversal steps.
//
// All interceptors obey ADR-0002 (zero imports of platform ent or internal/product)
// and never log query parameters, credentials, or PII.
package interceptors

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"go.opentelemetry.io/otel/trace"
)

// Sentinel errors returned by social query interceptors.
var (
	ErrMaintenancePaused = errors.New("social interceptors: query blocked during maintenance pause")
	ErrReadOnlyViolation = errors.New("social interceptors: operation rejected in read-only mode")
)

// ChainConfig configures DefaultInterceptors.
type ChainConfig struct {
	DefaultLimit              int
	SlowQueryThreshold        time.Duration
	QueryCountWarnThreshold   int
	Logger                    *slog.Logger
	Tracer                    trace.Tracer
	Clock                     func() time.Time
	SoftDeleteTenantScopedSet []string
	MaintenanceChecker        func(context.Context) (bool, string)
	AllowReadsInMaintenance   bool
}

// ChainOption customizes DefaultInterceptors.
type ChainOption func(*ChainConfig)

// WithDefaultLimit overrides the default upper bound for unbounded All queries (default 500).
func WithDefaultLimit(limit int) ChainOption {
	return func(c *ChainConfig) { c.DefaultLimit = limit }
}

// WithSlowQueryThreshold overrides the slow-query slog.Warn threshold (default 250ms).
func WithSlowQueryThreshold(d time.Duration) ChainOption {
	return func(c *ChainConfig) { c.SlowQueryThreshold = d }
}

// WithQueryCountWarnThreshold overrides the per-request query-count N+1 warning threshold (default 50).
func WithQueryCountWarnThreshold(n int) ChainOption {
	return func(c *ChainConfig) { c.QueryCountWarnThreshold = n }
}

// WithLogger overrides the slog.Logger used for slow-query and N+1 warnings.
func WithLogger(l *slog.Logger) ChainOption {
	return func(c *ChainConfig) { c.Logger = l }
}

// WithTracer overrides the OpenTelemetry tracer used by ObservabilityInterceptor.
func WithTracer(t trace.Tracer) ChainOption {
	return func(c *ChainConfig) { c.Tracer = t }
}

// WithClock overrides the clock used for query latency timing.
func WithClock(fn func() time.Time) ChainOption {
	return func(c *ChainConfig) { c.Clock = fn }
}

// WithSoftDeleteTenantScopedOnly restricts soft-delete traversal filtering on the
// named entities to contexts carrying a TenantViewer (Wave 2 legacy compatibility).
func WithSoftDeleteTenantScopedOnly(entities ...string) ChainOption {
	return func(c *ChainConfig) {
		c.SoftDeleteTenantScopedSet = append(c.SoftDeleteTenantScopedSet, entities...)
	}
}

// WithMaintenanceChecker installs a dynamic client-level maintenance/pause predicate.
func WithMaintenanceChecker(fn func(context.Context) (bool, string)) ChainOption {
	return func(c *ChainConfig) { c.MaintenanceChecker = fn }
}

// WithAllowReadsInMaintenance permits queries to proceed during maintenance mode
// while still tagging the span and enforcing read-only posture.
func WithAllowReadsInMaintenance(allow bool) ChainOption {
	return func(c *ChainConfig) { c.AllowReadsInMaintenance = allow }
}

// DefaultInterceptors returns the canonical ordered slice of runtime query
// interceptors wired by socialdatabase.NewClient.
func DefaultInterceptors(opts ...ChainOption) []ent.Interceptor {
	var cfg ChainConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	roOpts := []ReadOnlyOption{}
	if cfg.MaintenanceChecker != nil {
		roOpts = append(roOpts, WithGuardMaintenanceChecker(cfg.MaintenanceChecker))
	}
	if cfg.AllowReadsInMaintenance {
		roOpts = append(roOpts, WithGuardAllowReadsInMaintenance(true))
	}

	obsOpts := []ObservabilityOption{}
	if cfg.SlowQueryThreshold > 0 {
		obsOpts = append(obsOpts, WithObservabilitySlowThreshold(cfg.SlowQueryThreshold))
	}
	if cfg.QueryCountWarnThreshold > 0 {
		obsOpts = append(obsOpts, WithObservabilityQueryCountWarn(cfg.QueryCountWarnThreshold))
	}
	if cfg.Logger != nil {
		obsOpts = append(obsOpts, WithObservabilityLogger(cfg.Logger))
	}
	if cfg.Tracer != nil {
		obsOpts = append(obsOpts, WithObservabilityTracer(cfg.Tracer))
	}
	if cfg.Clock != nil {
		obsOpts = append(obsOpts, WithObservabilityClock(cfg.Clock))
	}

	limitOpts := []LimitOption{}
	if cfg.DefaultLimit > 0 {
		limitOpts = append(limitOpts, WithMaxLimit(cfg.DefaultLimit))
	}

	sdOpts := []SoftDeleteOption{}
	if len(cfg.SoftDeleteTenantScopedSet) > 0 {
		sdOpts = append(sdOpts, WithSoftDeleteTenantScopedEntities(cfg.SoftDeleteTenantScopedSet...))
	}

	return []ent.Interceptor{
		ReadOnlyGuardInterceptor(roOpts...),
		ObservabilityInterceptor(obsOpts...),
		DefaultLimitInterceptor(limitOpts...),
		SoftDeleteInterceptor(sdOpts...),
		TenantTraversalInterceptor(),
	}
}
