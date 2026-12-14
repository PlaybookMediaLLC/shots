package interceptors

import (
	"context"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/intercept"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// DefaultLimitConfig configures DefaultLimitInterceptor.
type DefaultLimitConfig struct {
	// MaxLimit is the upper bound applied when an OpQueryAll query omits .Limit().
	// Defaults to DefaultMaxLimit (500).
	MaxLimit int
}

// DefaultLimitInterceptor protects against accidental unbounded table scans by
// applying a default upper-bound limit (default 500) to OpQueryAll queries that
// omit `.Limit(...)`, unless tenantctx.IsAllowUnboundedQuery(ctx) is set.
//
// By design it NEVER interferes with Count, Exist, Only, OnlyID, First,
// FirstID, IDs, Select, Aggregate, or GroupBy queries (which carry distinct
// QueryContext.Op values).
func DefaultLimitInterceptor(cfg DefaultLimitConfig) entgo.Interceptor {
	maxLimit := cfg.MaxLimit
	if maxLimit <= 0 {
		maxLimit = DefaultMaxLimit
	}
	return entgo.InterceptFunc(func(next entgo.Querier) entgo.Querier {
		return entgo.QuerierFunc(func(ctx context.Context, q entgo.Query) (entgo.Value, error) {
			qc := entgo.QueryFromContext(ctx)
			if qc != nil &&
				qc.Op == entgo.OpQueryAll &&
				qc.Limit == nil &&
				!tenantctx.IsAllowUnboundedQuery(ctx) {
				if iq, err := intercept.NewQuery(q); err == nil {
					iq.Limit(maxLimit)
				} else if limiter, ok := q.(interface{ Limit(int) }); ok {
					limiter.Limit(maxLimit)
				}
			}
			return next.Query(ctx, q)
		})
	})
}
