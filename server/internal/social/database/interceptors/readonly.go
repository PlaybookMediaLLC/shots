package interceptors

import (
	"context"
	"fmt"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
)

type (
	maintenancePausedKey  struct{}
	readOnlyDiagnosticKey struct{}
)

type pauseState struct {
	reason string
}

// WithMaintenancePaused marks ctx as operating under a maintenance/restore pause
// (e.g., MAINTENANCE_PAUSED / PUBLISHING_PAUSED). ReadOnlyGuardInterceptor blocks
// queries unless configured with WithGuardAllowReadsInMaintenance(true).
func WithMaintenancePaused(ctx context.Context, reason string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, maintenancePausedKey{}, pauseState{reason: strings.TrimSpace(reason)})
}

// IsMaintenancePaused reports whether maintenance pause is active on ctx and
// returns its diagnostic reason.
func IsMaintenancePaused(ctx context.Context) (bool, string) {
	if ctx == nil {
		return false, ""
	}
	st, ok := ctx.Value(maintenancePausedKey{}).(pauseState)
	return ok, st.reason
}

// WithReadOnlyDiagnostic marks ctx as an explicit read-only diagnostic path
// (reads are permitted even when maintenance pause is active).
func WithReadOnlyDiagnostic(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, readOnlyDiagnosticKey{}, true)
}

// IsReadOnlyDiagnostic reports whether ctx is explicitly marked for read-only
// diagnostic queries.
func IsReadOnlyDiagnostic(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(readOnlyDiagnosticKey{}).(bool)
	return v
}

type readOnlyGuardConfig struct {
	maintenanceChecker      func(context.Context) (bool, string)
	allowReadsInMaintenance bool
}

// ReadOnlyOption configures ReadOnlyGuardInterceptor.
type ReadOnlyOption func(*readOnlyGuardConfig)

// WithGuardMaintenanceChecker installs a dynamic client-level predicate checked
// before executing queries.
func WithGuardMaintenanceChecker(fn func(context.Context) (bool, string)) ReadOnlyOption {
	return func(c *readOnlyGuardConfig) { c.maintenanceChecker = fn }
}

// WithGuardAllowReadsInMaintenance permits queries to proceed during maintenance
// mode (default false: maintenance pause blocks queries unless ctx is marked
// WithReadOnlyDiagnostic).
func WithGuardAllowReadsInMaintenance(allow bool) ReadOnlyOption {
	return func(c *readOnlyGuardConfig) { c.allowReadsInMaintenance = allow }
}

// ReadOnlyGuardInterceptor enforces maintenance-pause and read-only diagnostic
// rules at the social Ent query boundary.
func ReadOnlyGuardInterceptor(opts ...ReadOnlyOption) ent.Interceptor {
	var cfg readOnlyGuardConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			if cfg.allowReadsInMaintenance || IsReadOnlyDiagnostic(ctx) {
				return next.Query(ctx, q)
			}

			if paused, reason := IsMaintenancePaused(ctx); paused {
				if reason != "" {
					return nil, fmt.Errorf("%w: %s", ErrMaintenancePaused, reason)
				}
				return nil, ErrMaintenancePaused
			}

			if cfg.maintenanceChecker != nil {
				if paused, reason := cfg.maintenanceChecker(ctx); paused {
					if reason != "" {
						return nil, fmt.Errorf("%w: %s", ErrMaintenancePaused, reason)
					}
					return nil, ErrMaintenancePaused
				}
			}

			return next.Query(ctx, q)
		})
	})
}
