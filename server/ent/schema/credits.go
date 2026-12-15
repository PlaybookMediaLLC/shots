package schema

import (
	"context"
	"fmt"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema/mixin"
)

// WorkspaceCreditGrant is a purchased pack of AI credits. A workspace draws on
// its grants, oldest first, once its monthly allowance is spent; grants do not
// expire. One grant per provider reference, so a replayed purchase is a no-op.
type WorkspaceCreditGrant struct{ ent.Schema }

func (WorkspaceCreditGrant) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "workspace_credit_grant"}}
}

func (WorkspaceCreditGrant) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixin.TenantMixin{},
		mixin.TimeMixin{CreateOnly: true},
	}
}

func (WorkspaceCreditGrant) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("provider").StorageKey("provider").Immutable(),
		field.String("reference").StorageKey("reference").Immutable(),
		field.Int("credits").StorageKey("credits").Immutable(),
		field.Int("remaining").StorageKey("remaining"),
	}
}

func (WorkspaceCreditGrant) Hooks() []ent.Hook {
	return []ent.Hook{
		func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
				op := m.Op()
				if !op.Is(ent.OpCreate | ent.OpUpdate | ent.OpUpdateOne) {
					return next.Mutate(ctx, m)
				}
				creditsVal, hasCredits := m.Field("credits")
				remainingVal, hasRemaining := m.Field("remaining")
				if hasCredits {
					credits, ok := creditsVal.(int)
					if ok && credits < 0 {
						return nil, fmt.Errorf("workspace_credit_grant: credits (%d) must be non-negative", credits)
					}
				}
				if hasRemaining {
					remaining, ok := remainingVal.(int)
					if ok && remaining < 0 {
						return nil, fmt.Errorf("workspace_credit_grant: remaining (%d) must be non-negative", remaining)
					}
					if ok {
						if hasCredits {
							if credits, cOK := creditsVal.(int); cOK && remaining > credits {
								return nil, fmt.Errorf("workspace_credit_grant: remaining (%d) exceeds credits (%d)", remaining, credits)
							}
						} else if op.Is(ent.OpUpdateOne) {
							oldCreditsVal, err := m.OldField(ctx, "credits")
							if err != nil {
								return nil, err
							}
							if credits, cOK := oldCreditsVal.(int); cOK && remaining > credits {
								return nil, fmt.Errorf("workspace_credit_grant: remaining (%d) exceeds credits (%d)", remaining, credits)
							}
						}
					}
				}
				return next.Mutate(ctx, m)
			})
		},
	}
}

func (WorkspaceCreditGrant) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("provider", "reference").Unique(),
		index.Fields("organization_id", "created_at"),
	}
}
