package hooks

import (
	"context"
	"fmt"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// softDeleteEntities lists every social Ent schema that defines a deletedAt column.
var softDeleteEntities = map[string]struct{}{
	ent.TypeAutoPost:          {},
	ent.TypeClipping:          {},
	ent.TypeComments:          {},
	ent.TypeCustomer:          {},
	ent.TypeIntegration:       {},
	ent.TypeMedia:             {},
	ent.TypeMessages:          {},
	ent.TypeNotifications:     {},
	ent.TypeOAuthApp:          {},
	ent.TypeOrganization:      {},
	ent.TypePost:              {},
	ent.TypeSignatures:        {},
	ent.TypeSocialMediaAgency: {},
	ent.TypeSubscription:      {},
	ent.TypeTags:              {},
	ent.TypeThirdParty:        {},
	ent.TypeUser:              {},
	ent.TypeWebhooks:          {},
}

// HasSoftDelete reports whether entity defines a soft-delete deletedAt column.
func HasSoftDelete(entity string) bool {
	_, ok := softDeleteEntities[entity]
	return ok
}

type softDeleteConfig struct {
	clock              func() time.Time
	tenantScopedEntity map[string]struct{}
}

// SoftDeleteOption configures SoftDeleteHook.
type SoftDeleteOption func(*softDeleteConfig)

// WithSoftDeleteClock overrides the clock used to stamp deletedAt (converted to UTC).
func WithSoftDeleteClock(fn func() time.Time) SoftDeleteOption {
	return func(c *softDeleteConfig) { c.clock = fn }
}

// WithSoftDeleteTenantScopedEntities restricts soft-delete rewriting for the listed
// entities to contexts carrying a TenantViewer (allowing legacy system/repository
// hard-delete flows to continue functioning during phased rollout).
func WithSoftDeleteTenantScopedEntities(entities ...string) SoftDeleteOption {
	return func(c *softDeleteConfig) {
		if c.tenantScopedEntity == nil {
			c.tenantScopedEntity = make(map[string]struct{}, len(entities))
		}
		for _, e := range entities {
			c.tenantScopedEntity[e] = struct{}{}
		}
	}
}

type softDeletableMutation interface {
	SetOp(ent.Op)
	Client() *ent.Client
	SetDeletedAt(time.Time)
	WhereP(...func(*sql.Selector))
}

// SoftDeleteHook intercepts OpDelete and OpDeleteOne on soft-deletable social
// entities and rewrites them into an UPDATE setting deletedAt = NOW() UTC
// (scoped to rows where deletedAt IS NULL), unless tenantctx.IsSkipSoftDelete(ctx)
// is explicitly set for hard deletion.
func SoftDeleteHook(opts ...SoftDeleteOption) ent.Hook {
	cfg := softDeleteConfig{
		clock: func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if !m.Op().Is(ent.OpDelete | ent.OpDeleteOne) {
				return next.Mutate(ctx, m)
			}
			if !HasSoftDelete(m.Type()) {
				return next.Mutate(ctx, m)
			}
			if tenantctx.IsSkipSoftDelete(ctx) {
				return next.Mutate(ctx, m)
			}
			if _, scopedOnly := cfg.tenantScopedEntity[m.Type()]; scopedOnly {
				v, ok := tenantctx.FromContext(ctx)
				if !ok || !v.IsTenant() {
					return next.Mutate(ctx, m)
				}
			}

			mx, ok := m.(softDeletableMutation)
			if !ok {
				return nil, fmt.Errorf("social hooks: unexpected soft-delete mutation type %T", m)
			}

			now := cfg.clock
			if now == nil {
				now = func() time.Time { return time.Now().UTC() }
			}

			mx.WhereP(func(s *sql.Selector) {
				s.Where(sql.IsNull(s.C("deletedAt")))
			})
			mx.SetOp(ent.OpUpdate)
			mx.SetDeletedAt(now().UTC())
			return mx.Client().Mutate(ctx, m)
		})
	}
}
