package interceptors

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/intercept"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const (
	// DefaultSlowQueryThreshold is the default latency threshold for slow-query warnings.
	DefaultSlowQueryThreshold = 250 * time.Millisecond
	// DefaultQueryCountWarnThreshold is the default per-request query count that triggers an N+1 warning.
	DefaultQueryCountWarnThreshold = 50

	socialQueryTracerName = "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/interceptors"
)

type queryCounterKey struct{}

// QueryCounter tracks per-request social Ent query counts for N+1 detection.
type QueryCounter struct {
	count  atomic.Int64
	warned atomic.Bool
}

// Count returns the total number of queries observed on this counter.
func (c *QueryCounter) Count() int64 {
	if c == nil {
		return 0
	}
	return c.count.Load()
}

// WithQueryCounter attaches a fresh per-request QueryCounter to ctx and returns
// both the derived context and counter handle.
func WithQueryCounter(ctx context.Context) (context.Context, *QueryCounter) {
	if ctx == nil {
		ctx = context.Background()
	}
	counter := &QueryCounter{}
	return context.WithValue(ctx, queryCounterKey{}, counter), counter
}

// QueryCountFromContext returns the observed social Ent query count on ctx, or 0
// if no QueryCounter was attached via WithQueryCounter.
func QueryCountFromContext(ctx context.Context) int64 {
	if ctx == nil {
		return 0
	}
	c, _ := ctx.Value(queryCounterKey{}).(*QueryCounter)
	return c.Count()
}

func counterFromContext(ctx context.Context) *QueryCounter {
	if ctx == nil {
		return nil
	}
	c, _ := ctx.Value(queryCounterKey{}).(*QueryCounter)
	return c
}

type observabilityConfig struct {
	slowThreshold  time.Duration
	queryCountWarn int
	logger         *slog.Logger
	tracer         trace.Tracer
	clock          func() time.Time
}

// ObservabilityOption configures ObservabilityInterceptor.
type ObservabilityOption func(*observabilityConfig)

// WithObservabilitySlowThreshold overrides the slow-query slog.Warn threshold.
func WithObservabilitySlowThreshold(d time.Duration) ObservabilityOption {
	return func(c *observabilityConfig) { c.slowThreshold = d }
}

// WithObservabilityQueryCountWarn overrides the per-request query-count warning threshold.
func WithObservabilityQueryCountWarn(n int) ObservabilityOption {
	return func(c *observabilityConfig) { c.queryCountWarn = n }
}

// WithObservabilityLogger overrides the slog.Logger used for query warnings.
func WithObservabilityLogger(l *slog.Logger) ObservabilityOption {
	return func(c *observabilityConfig) { c.logger = l }
}

// WithObservabilityTracer overrides the OTel tracer.
func WithObservabilityTracer(t trace.Tracer) ObservabilityOption {
	return func(c *observabilityConfig) { c.tracer = t }
}

// WithObservabilityClock overrides the clock used for query latency timing.
func WithObservabilityClock(fn func() time.Time) ObservabilityOption {
	return func(c *observabilityConfig) { c.clock = fn }
}

// ObservabilityInterceptor wraps every social Ent query execution in an OTel span
// ("ent.query.social.<Entity>.<Op>"), emits structured slog.Warn on slow queries
// (zero SQL parameters, credentials, or PII), and increments per-request query
// counts when WithQueryCounter(ctx) is active (emitting a single N+1 warning once
// the threshold is exceeded).
func ObservabilityInterceptor(opts ...ObservabilityOption) ent.Interceptor {
	cfg := observabilityConfig{
		slowThreshold:  DefaultSlowQueryThreshold,
		queryCountWarn: DefaultQueryCountWarnThreshold,
		clock:          time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			tracer := cfg.tracer
			if tracer == nil {
				tracer = otel.Tracer(socialQueryTracerName)
			}
			logger := cfg.logger
			if logger == nil {
				logger = slog.Default()
			}
			now := cfg.clock
			if now == nil {
				now = time.Now
			}

			entity, op, limitVal, hasLimit := extractQueryMeta(ctx, q)
			viewer, hasViewer := tenantctx.FromContext(ctx)

			attrs := []attribute.KeyValue{
				attribute.String("ent.domain", "social"),
				attribute.String("ent.entity", entity),
				attribute.String("ent.op", op),
			}
			if hasLimit {
				attrs = append(attrs, attribute.Int("ent.limit", limitVal))
			}
			if hasViewer {
				attrs = append(attrs, attribute.String("ent.viewer_kind", viewer.Kind().String()))
				if viewer.SocialOrganizationID() != "" {
					attrs = append(attrs, attribute.String("ent.org_id", viewer.SocialOrganizationID()))
				}
			}

			var queryCount int64
			if counter := counterFromContext(ctx); counter != nil {
				queryCount = counter.count.Add(1)
				attrs = append(attrs, attribute.Int64("ent.request_query_count", queryCount))
				if cfg.queryCountWarn > 0 && queryCount >= int64(cfg.queryCountWarn) && counter.warned.CompareAndSwap(false, true) {
					warnAttrs := []any{
						"domain", "social",
						"entity", entity,
						"op", op,
						"query_count", queryCount,
						"threshold", cfg.queryCountWarn,
					}
					if hasViewer && viewer.RequestID() != "" {
						warnAttrs = append(warnAttrs, "request_id", viewer.RequestID())
					}
					if hasViewer && viewer.SocialOrganizationID() != "" {
						warnAttrs = append(warnAttrs, "social_org_id", viewer.SocialOrganizationID())
					}
					logger.WarnContext(ctx, "high social ent query count detected (potential N+1)", warnAttrs...)
				}
			}

			spanName := fmt.Sprintf("ent.query.social.%s.%s", entity, op)
			ctx, span := tracer.Start(ctx, spanName, trace.WithAttributes(attrs...))
			defer span.End()

			start := now()
			val, err := next.Query(ctx, q)
			elapsed := now().Sub(start)

			if err != nil {
				kind := classifyQueryError(err)
				span.SetAttributes(attribute.String("ent.error_kind", kind))
				// Record NotFound as normal outcome rather than infrastructure error,
				// while still annotating ent.error_kind for diagnostics.
				if !ent.IsNotFound(err) {
					span.SetStatus(codes.Error, kind)
				}
			}

			if cfg.slowThreshold > 0 && elapsed >= cfg.slowThreshold {
				logAttrs := []any{
					"domain", "social",
					"entity", entity,
					"op", op,
					"duration_ms", elapsed.Milliseconds(),
				}
				if hasLimit {
					logAttrs = append(logAttrs, "limit", limitVal)
				}
				if queryCount > 0 {
					logAttrs = append(logAttrs, "query_count", queryCount)
				}
				if hasViewer && viewer.SocialOrganizationID() != "" {
					logAttrs = append(logAttrs, "social_org_id", viewer.SocialOrganizationID())
				}
				if hasViewer && viewer.RequestID() != "" {
					logAttrs = append(logAttrs, "request_id", viewer.RequestID())
				}
				if err != nil {
					logAttrs = append(logAttrs, "error_kind", classifyQueryError(err))
				}
				logger.WarnContext(ctx, "slow social ent query", logAttrs...)
			}

			return val, err
		})
	})
}

func extractQueryMeta(ctx context.Context, q ent.Query) (entity, op string, limit int, hasLimit bool) {
	entity = "unknown"
	op = "Query"
	if qc := entgo.QueryFromContext(ctx); qc != nil {
		if qc.Type != "" {
			entity = qc.Type
		}
		if qc.Op != "" {
			op = qc.Op
		}
		if qc.Limit != nil {
			limit = *qc.Limit
			hasLimit = true
		}
	}
	if entity == "unknown" {
		if iq, err := intercept.NewQuery(q); err == nil && iq.Type() != "" {
			entity = iq.Type()
		}
	}
	return entity, op, limit, hasLimit
}

func classifyQueryError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "context_canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case ent.IsNotFound(err):
		return "not_found"
	case ent.IsNotSingular(err):
		return "not_singular"
	case ent.IsValidationError(err):
		return "validation"
	case errors.Is(err, privacy.Deny):
		return "privacy_deny"
	case errors.Is(err, ErrMaintenancePaused):
		return "maintenance_paused"
	default:
		return "error"
	}
}
