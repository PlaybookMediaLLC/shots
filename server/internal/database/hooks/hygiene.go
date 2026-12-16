package hooks

import (
	"context"
	"fmt"
	"strings"
	"time"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/lucsky/cuid"
)

type stringIDMutator interface {
	ID() (string, bool)
	SetID(string)
}

var timestampFields = []string{"createdAt", "created_at", "updatedAt", "updated_at"}

// HygieneHook enforces canonical ID generation, UTC timestamps, NUL-byte
// rejection, and non-negative numerical invariants (INV-05):
//   - On OpCreate: generates a canonical CUID when string id is unset (O(1),
//     zero DB queries, bulk-safe; skips 1:1 org singleton entities whose id is
//     organizationId).
//   - On OpCreate|OpUpdate|OpUpdateOne: forces created_at / updated_at values
//     to UTC.
//   - On OpCreate|OpUpdate|OpUpdateOne: rejects NUL bytes (\x00) in any string
//     field without echoing raw field values in errors.
//   - On WorkspaceCreditGrant: enforces credits >= 0, remaining >= 0, and
//     remaining <= credits (reading OldField("credits") ONLY on OpUpdateOne
//     when remaining is explicitly set and credits is unset).
//   - On Asset: enforces bytes >= 0 when bytes is set.
func HygieneHook() entgo.Hook {
	return func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			op := m.Op()
			if !op.Is(entgo.OpCreate | entgo.OpUpdate | entgo.OpUpdateOne) {
				return next.Mutate(ctx, m)
			}

			// 1. Canonical CUID auto-generation when id is unset on OpCreate.
			if op.Is(entgo.OpCreate) && !IsSingletonOrgEntity(m.Type()) {
				if idm, ok := m.(stringIDMutator); ok {
					if id, exists := idm.ID(); !exists || id == "" {
						idm.SetID(cuid.New())
					}
				}
			}

			// 2. UTC normalization on created_at / updated_at.
			for _, f := range timestampFields {
				if v, ok := m.Field(f); ok {
					if ts, isTime := v.(time.Time); isTime && ts.Location() != time.UTC {
						if err := m.SetField(f, ts.UTC()); err != nil {
							return nil, err
						}
					}
				}
			}

			// 3. Reject NUL bytes (\x00) in all string fields (safe error: field name only, never value).
			for _, f := range m.Fields() {
				v, ok := m.Field(f)
				if !ok {
					continue
				}
				if s, isStr := v.(string); isStr && strings.ContainsRune(s, '\x00') {
					return nil, fmt.Errorf("%w: %s field %q contains NUL byte", ErrInvalidInput, m.Type(), f)
				}
			}

			// 4. Non-negative domain bounds checks (INV-05 defense-in-depth).
			switch m.Type() {
			case ent.TypeWorkspaceCreditGrant:
				if err := validateCreditGrantBounds(ctx, m); err != nil {
					return nil, err
				}
			case ent.TypeAsset:
				if err := validateAssetBounds(m); err != nil {
					return nil, err
				}
			}

			return next.Mutate(ctx, m)
		})
	}
}

func validateCreditGrantBounds(ctx context.Context, m entgo.Mutation) error {
	creditsVal, hasCredits := m.Field("credits")
	remainingVal, hasRemaining := m.Field("remaining")
	if hasCredits {
		if credits, ok := creditsVal.(int); ok && credits < 0 {
			return fmt.Errorf("%w: WorkspaceCreditGrant credits (%d) must be non-negative", ErrInvalidInput, credits)
		}
	}
	if hasRemaining {
		remaining, ok := remainingVal.(int)
		if !ok {
			return nil
		}
		if remaining < 0 {
			return fmt.Errorf("%w: WorkspaceCreditGrant remaining (%d) must be non-negative", ErrInvalidInput, remaining)
		}
		if hasCredits {
			if credits, cOK := creditsVal.(int); cOK && remaining > credits {
				return fmt.Errorf("%w: WorkspaceCreditGrant remaining (%d) exceeds credits (%d)", ErrInvalidInput, remaining, credits)
			}
		} else if m.Op().Is(entgo.OpUpdateOne) {
			oldCreditsVal, err := m.OldField(ctx, "credits")
			if err != nil {
				return err
			}
			if credits, cOK := oldCreditsVal.(int); cOK && remaining > credits {
				return fmt.Errorf("%w: WorkspaceCreditGrant remaining (%d) exceeds credits (%d)", ErrInvalidInput, remaining, credits)
			}
		}
	}
	return nil
}

func validateAssetBounds(m entgo.Mutation) error {
	v, ok := m.Field("bytes")
	if !ok {
		return nil
	}
	switch n := v.(type) {
	case int:
		if n < 0 {
			return fmt.Errorf("%w: Asset bytes (%d) must be non-negative", ErrInvalidInput, n)
		}
	case int64:
		if n < 0 {
			return fmt.Errorf("%w: Asset bytes (%d) must be non-negative", ErrInvalidInput, n)
		}
	}
	return nil
}
