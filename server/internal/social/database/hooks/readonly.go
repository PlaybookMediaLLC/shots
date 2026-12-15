package hooks

import (
	"context"
	"fmt"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
)

type (
	readOnlyContextKey struct{}
)

type readOnlyState struct {
	reason string
}

// WithReadOnly marks ctx so ReadOnlyMutationHook rejects all social mutations
// (for read-only diagnostic paths and restore/maintenance safety).
func WithReadOnly(ctx context.Context, reason string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, readOnlyContextKey{}, readOnlyState{reason: strings.TrimSpace(reason)})
}

// IsReadOnly reports whether read-only mutation guard is active on ctx and
// returns its reason if supplied.
func IsReadOnly(ctx context.Context) (bool, string) {
	if ctx == nil {
		return false, ""
	}
	st, ok := ctx.Value(readOnlyContextKey{}).(readOnlyState)
	return ok, st.reason
}

type readOnlyConfig struct {
	checker func(context.Context) (bool, string)
}

// ReadOnlyOption configures ReadOnlyMutationHook.
type ReadOnlyOption func(*readOnlyConfig)

// WithReadOnlyMutationChecker installs a dynamic predicate (such as
// MAINTENANCE_PAUSED / PUBLISHING_PAUSED) that blocks mutations when true.
func WithReadOnlyMutationChecker(fn func(context.Context) (bool, string)) ReadOnlyOption {
	return func(c *readOnlyConfig) { c.checker = fn }
}

// ReadOnlyMutationHook blocks all mutations when read-only mode is active on
// ctx (WithReadOnly) or when the configured checker returns true.
func ReadOnlyMutationHook(opts ...ReadOnlyOption) ent.Hook {
	var cfg readOnlyConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if active, reason := IsReadOnly(ctx); active {
				if reason != "" {
					return nil, fmt.Errorf("%w: %s (%s.%s)", ErrReadOnlyMutation, reason, m.Type(), m.Op())
				}
				return nil, fmt.Errorf("%w: %s.%s", ErrReadOnlyMutation, m.Type(), m.Op())
			}
			if cfg.checker != nil {
				if active, reason := cfg.checker(ctx); active {
					if reason != "" {
						return nil, fmt.Errorf("%w: %s (%s.%s)", ErrReadOnlyMutation, reason, m.Type(), m.Op())
					}
					return nil, fmt.Errorf("%w: %s.%s", ErrReadOnlyMutation, m.Type(), m.Op())
				}
			}
			return next.Mutate(ctx, m)
		})
	}
}
