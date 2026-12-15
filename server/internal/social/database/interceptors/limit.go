package interceptors

import (
	"context"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/intercept"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// DefaultMaxLimit is the default upper bound applied to unbounded social All queries.
const DefaultMaxLimit = 500

type limitConfig struct {
	maxLimit int
}

// LimitOption configures DefaultLimitInterceptor.
type LimitOption func(*limitConfig)

// WithMaxLimit overrides the default row cap applied to unbounded All queries.
func WithMaxLimit(limit int) LimitOption {
	return func(c *limitConfig) {
		if limit > 0 {
			c.maxLimit = limit
		}
	}
}

// DefaultLimitInterceptor protects against accidental unbounded table scans on
// social Ent All(...) queries that omit .Limit(...):
//   - Applies a default upper bound (500) ONLY when QueryContext.Op == ent.OpQueryAll
//     and QueryContext.Limit is nil (or <= 0).
//   - Honors tenantctx.IsAllowUnboundedQuery(ctx) for streaming/export/maintenance paths.
//   - Never modifies Count, Exist, Only, OnlyID, First, FirstID, GroupBy, Select, or Aggregate queries.
func DefaultLimitInterceptor(opts ...LimitOption) ent.Interceptor {
	cfg := limitConfig{maxLimit: DefaultMaxLimit}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			qc := entgo.QueryFromContext(ctx)
			if qc != nil && qc.Op == entgo.OpQueryAll && !tenantctx.IsAllowUnboundedQuery(ctx) {
				if qc.Limit == nil || *qc.Limit <= 0 {
					if iq, err := intercept.NewQuery(q); err == nil {
						iq.Limit(cfg.maxLimit)
					}
				}
			}
			return next.Query(ctx, q)
		})
	})
}
