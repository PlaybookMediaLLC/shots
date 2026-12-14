package interceptors

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "screenshot-studio/ent/platform"

type queryCounterKey struct{}

// QueryCounter tracks per-request Ent query counts safely across goroutines
// (e.g., parallel loaders) so ObservabilityInterceptor can detect N+1 patterns.
type QueryCounter struct {
	total    atomic.Int64
	warned   atomic.Bool
	mu       sync.Mutex
	byEntity map[string]int64
}

// NewQueryCounter creates a fresh per-request QueryCounter.
func NewQueryCounter() *QueryCounter {
	return &QueryCounter{
		byEntity: make(map[string]int64),
	}
}

// Inc records one executed query for entity and returns the new total count.
func (c *QueryCounter) Inc(entity string) int64 {
	total := c.total.Add(1)
	if entity != "" {
		c.mu.Lock()
		c.byEntity[entity]++
		c.mu.Unlock()
	}
	return total
}

// Total returns the total number of queries executed in this request scope.
func (c *QueryCounter) Total() int64 {
	return c.total.Load()
}

// SnapshotByEntity returns a copy of per-entity query counts.
func (c *QueryCounter) SnapshotByEntity() map[string]int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.byEntity)
}

// WithQueryCounter attaches counter (or a newly constructed one if nil) to ctx.
func WithQueryCounter(ctx context.Context, counter *QueryCounter) (context.Context, *QueryCounter) {
	if counter == nil {
		counter = NewQueryCounter()
	}
	return context.WithValue(nonNilContext(ctx), queryCounterKey{}, counter), counter
}

// QueryCounterFromContext extracts the per-request *QueryCounter attached to ctx.
func QueryCounterFromContext(ctx context.Context) (*QueryCounter, bool) {
	if ctx == nil {
		return nil, false
	}
	c, ok := ctx.Value(queryCounterKey{}).(*QueryCounter)
	return c, ok && c != nil
}

// ObservabilityConfig configures ObservabilityInterceptor.
type ObservabilityConfig struct {
	// SlowThreshold triggers a structured slog.Warn when a query exceeds this
	// duration. Zero defaults to DefaultSlowQueryThreshold (250ms). Negative
	// disables slow-query warnings.
	SlowThreshold time.Duration
	// NPlusOneWarnThreshold triggers a structured slog.Warn once per request
	// when a context-attached QueryCounter exceeds this count. Zero defaults to
	// DefaultNPlusOneWarnThreshold (50). Negative disables N+1 warnings.
	NPlusOneWarnThreshold int
	// Logger overrides slog.Default() when non-nil.
	Logger *slog.Logger
	// Tracer overrides otel.Tracer("screenshot-studio/ent/platform") when non-nil.
	Tracer trace.Tracer
}

// ObservabilityInterceptor wraps every platform Ent query with:
//  1. An OTel span ("ent.query.platform.<Entity>.<Op>") carrying safe,
//     parameter-free attributes (ent.domain, ent.entity, ent.op, ent.has_limit,
//     ent.org_id, ent.error_kind).
//  2. Structured slow-query warning logs when latency exceeds SlowThreshold
//     (ZERO SQL parameter values or PII).
//  3. Per-request QueryCounter instrumentation with N+1 threshold warnings.
func ObservabilityInterceptor(cfg ObservabilityConfig) entgo.Interceptor {
	slowThreshold := cfg.SlowThreshold
	if slowThreshold == 0 {
		slowThreshold = DefaultSlowQueryThreshold
	}
	nPlusOneThreshold := cfg.NPlusOneWarnThreshold
	if nPlusOneThreshold == 0 {
		nPlusOneThreshold = DefaultNPlusOneWarnThreshold
	}

	return entgo.InterceptFunc(func(next entgo.Querier) entgo.Querier {
		return entgo.QuerierFunc(func(ctx context.Context, q entgo.Query) (entgo.Value, error) {
			qc := entgo.QueryFromContext(ctx)
			entity := "unknown"
			op := "query"
			hasLimit := false
			if qc != nil {
				if qc.Type != "" {
					entity = qc.Type
				}
				if qc.Op != "" {
					op = qc.Op
				}
				hasLimit = qc.Limit != nil
			}

			var orgID string
			if viewer, ok := tenantctx.FromContext(ctx); ok && viewer.IsTenant() {
				orgID = viewer.OrganizationID()
			}

			tr := cfg.Tracer
			if tr == nil {
				tr = otel.Tracer(tracerName)
			}
			attrs := []attribute.KeyValue{
				attribute.String("ent.domain", "platform"),
				attribute.String("ent.entity", entity),
				attribute.String("ent.op", op),
				attribute.Bool("ent.has_limit", hasLimit),
			}
			if orgID != "" {
				attrs = append(attrs, attribute.String("ent.org_id", orgID))
			}

			spanCtx, span := tr.Start(ctx, "ent.query.platform."+entity+"."+op, trace.WithAttributes(attrs...))
			defer span.End()

			start := time.Now()
			val, err := next.Query(spanCtx, q)
			elapsed := time.Since(start)

			var errKind string
			if err != nil {
				errKind = classifyQueryError(err)
				span.SetAttributes(attribute.String("ent.error_kind", errKind))
				// ent.NotFound is a normal domain miss, not an operational span error.
				if !ent.IsNotFound(err) {
					span.SetStatus(codes.Error, errKind)
				}
			}

			logger := cfg.Logger
			if logger == nil {
				logger = slog.Default()
			}

			if slowThreshold > 0 && elapsed >= slowThreshold {
				logAttrs := []slog.Attr{
					slog.String("ent.domain", "platform"),
					slog.String("ent.entity", entity),
					slog.String("ent.op", op),
					slog.Bool("ent.has_limit", hasLimit),
					slog.Int64("duration_ms", elapsed.Milliseconds()),
				}
				if orgID != "" {
					logAttrs = append(logAttrs, slog.String("ent.org_id", orgID))
				}
				if errKind != "" {
					logAttrs = append(logAttrs, slog.String("ent.error_kind", errKind))
				}
				logger.LogAttrs(spanCtx, slog.LevelWarn, "slow ent query", logAttrs...)
			}

			if counter, ok := QueryCounterFromContext(spanCtx); ok {
				total := counter.Inc(entity)
				span.SetAttributes(attribute.Int64("ent.request_query_count", total))
				if nPlusOneThreshold > 0 && total > int64(nPlusOneThreshold) && counter.warned.CompareAndSwap(false, true) {
					logAttrs := []slog.Attr{
						slog.String("ent.domain", "platform"),
						slog.String("ent.entity", entity),
						slog.Int64("query_count", total),
						slog.Int("threshold", nPlusOneThreshold),
					}
					if orgID != "" {
						logAttrs = append(logAttrs, slog.String("ent.org_id", orgID))
					}
					logger.LogAttrs(spanCtx, slog.LevelWarn, "high per-request ent query count (possible N+1)", logAttrs...)
				}
			}

			return val, err
		})
	})
}

func classifyQueryError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrMissingTenantOrganizationID):
		return "tenant_boundary"
	case errors.Is(err, ErrMaintenanceBlocked):
		return "maintenance_blocked"
	case ent.IsNotFound(err):
		return "not_found"
	case ent.IsNotSingular(err):
		return "not_singular"
	case ent.IsValidationError(err):
		return "validation"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	default:
		return "internal"
	}
}
