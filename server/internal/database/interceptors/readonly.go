package interceptors

import (
	"context"
	"fmt"
	"maps"

	entgo "entgo.io/ent"
)

type (
	maintenanceGuardKey struct{}
	readOnlyPathKey     struct{}
)

// WithMaintenanceGuard marks ctx as operating under a maintenance or restore
// guard (e.g. PUBLISHING_PAUSED or MAINTENANCE_PAUSED) with the given reason.
// ReadOnlyGuardInterceptor blocks queries unless the entity is explicitly
// allowlisted in ReadOnlyGuardConfig.AllowEntities.
func WithMaintenanceGuard(ctx context.Context, reason string) context.Context {
	if reason == "" {
		reason = "maintenance mode active"
	}
	return context.WithValue(nonNilContext(ctx), maintenanceGuardKey{}, reason)
}

// MaintenanceGuardReason extracts any active maintenance guard reason from ctx.
func MaintenanceGuardReason(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	reason, ok := ctx.Value(maintenanceGuardKey{}).(string)
	return reason, ok && reason != ""
}

// WithReadOnlyDiagnosticPath marks ctx as a read-only diagnostic path so
// downstream helpers and guards can distinguish diagnostic reads from normal
// interactive traffic.
func WithReadOnlyDiagnosticPath(ctx context.Context) context.Context {
	return context.WithValue(nonNilContext(ctx), readOnlyPathKey{}, true)
}

// IsReadOnlyDiagnosticPath reports whether ctx is marked as a read-only
// diagnostic path.
func IsReadOnlyDiagnosticPath(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(readOnlyPathKey{}).(bool)
	return v
}

// ReadOnlyGuardConfig configures ReadOnlyGuardInterceptor.
type ReadOnlyGuardConfig struct {
	// IsBlocked is an optional dynamic check (e.g. reading runtime maintenance
	// flags like PUBLISHING_PAUSED / MAINTENANCE_PAUSED). Returning (reason, true)
	// blocks the query unless the entity is in AllowEntities.
	IsBlocked func(ctx context.Context, entity, op string) (reason string, blocked bool)
	// AllowEntities lists entity type names that remain readable even while a
	// maintenance guard is active (for example health/status/config tables).
	AllowEntities map[string]bool
	// AllowDiagnosticPaths permits queries carrying WithReadOnlyDiagnosticPath(ctx)
	// to bypass the maintenance guard for operator inspection.
	AllowDiagnosticPaths bool
}

// ReadOnlyGuardInterceptor provides composable read-only / maintenance guard
// protection at the query layer. With zero configuration and no context guard
// attached, it is an O(1) pass-through.
func ReadOnlyGuardInterceptor(cfg ReadOnlyGuardConfig) entgo.Interceptor {
	allowed := maps.Clone(cfg.AllowEntities)
	return entgo.InterceptFunc(func(next entgo.Querier) entgo.Querier {
		return entgo.QuerierFunc(func(ctx context.Context, q entgo.Query) (entgo.Value, error) {
			qc := entgo.QueryFromContext(ctx)
			entity := ""
			op := ""
			if qc != nil {
				entity = qc.Type
				op = qc.Op
			}
			if allowed[entity] || (cfg.AllowDiagnosticPaths && IsReadOnlyDiagnosticPath(ctx)) {
				return next.Query(ctx, q)
			}
			if reason, blocked := MaintenanceGuardReason(ctx); blocked {
				return nil, fmt.Errorf("%w: %s", ErrMaintenanceBlocked, reason)
			}
			if cfg.IsBlocked != nil {
				if reason, blocked := cfg.IsBlocked(ctx, entity, op); blocked {
					if reason == "" {
						reason = "maintenance mode active"
					}
					return nil, fmt.Errorf("%w: %s", ErrMaintenanceBlocked, reason)
				}
			}
			return next.Query(ctx, q)
		})
	})
}
