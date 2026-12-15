package hooks

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"

	entgo "entgo.io/ent"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
)

type expectedVersionKey struct{}

// WithExpectedVersion attaches an expected optimistic concurrency version to
// ctx for use with OptimisticVersionBumpHook. When set, the hook adds a
// `WHERE <field> = <expected>` predicate to OpUpdateOne mutations and translates
// Ent NotFoundError into ErrVersionConflict when the predicate fails to match.
func WithExpectedVersion(ctx context.Context, version int) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, expectedVersionKey{}, version)
}

// ExpectedVersionFromContext returns the expected optimistic version from ctx, if set.
func ExpectedVersionFromContext(ctx context.Context) (int, bool) {
	if ctx == nil {
		return 0, false
	}
	v, ok := ctx.Value(expectedVersionKey{}).(int)
	return v, ok
}

// VersionBumpConfig configures OptimisticVersionBumpHook.
type VersionBumpConfig struct {
	// Entities maps entity type names to their integer version column/field name.
	// Defaults to {"ContentDraft": "version"}.
	Entities map[string]string
}

// OptimisticVersionBumpHook provides composable optimistic version bumping for
// versioned entities (such as ContentDraft):
//   - On OpUpdateOne, if the mutation did not already explicitly set or add the
//     version field, it atomically increments the version field by 1 via
//     m.AddField(field, 1) (zero extra SELECTs).
//   - If ctx carries WithExpectedVersion(ctx, expected), it also appends
//     WhereP(sql.EQ(s.C(field), expected)) and wraps ent.NotFoundError as
//     ErrVersionConflict so stale writers fail cleanly.
func OptimisticVersionBumpHook(cfg VersionBumpConfig) entgo.Hook {
	entities := cfg.Entities
	if len(entities) == 0 {
		entities = map[string]string{
			ent.TypeContentDraft: "version",
		}
	}
	return func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			if !m.Op().Is(entgo.OpUpdateOne) {
				return next.Mutate(ctx, m)
			}
			versionField, ok := entities[m.Type()]
			if !ok || versionField == "" {
				return next.Mutate(ctx, m)
			}
			// Do not double-bump if caller explicitly set or added version.
			_, explicitSet := m.Field(versionField)
			_, explicitAdd := m.AddedField(versionField)
			if !explicitSet && !explicitAdd {
				if err := m.AddField(versionField, 1); err != nil {
					return nil, fmt.Errorf("optimistic version bump %s.%s: %w", m.Type(), versionField, err)
				}
			}

			expected, hasExpected := ExpectedVersionFromContext(ctx)
			if hasExpected {
				if wp, ok := m.(wherePMutator); ok {
					col := versionField
					wp.WhereP(func(s *entsql.Selector) {
						s.Where(entsql.EQ(s.C(col), expected))
					})
				}
			}

			val, err := next.Mutate(ctx, m)
			if err != nil && hasExpected && (ent.IsNotFound(err) || errors.Is(err, stdsql.ErrNoRows)) {
				return nil, fmt.Errorf("%w: %s expected version %d", ErrVersionConflict, m.Type(), expected)
			}
			return val, err
		})
	}
}
