package hooks

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/google/uuid"
	"github.com/lucsky/cuid"
)

// cuidEntities lists social schemas whose Prisma primary key uses cuid() instead of uuid().
var cuidEntities = map[string]struct{}{
	ent.TypeIntegration:  {},
	ent.TypePost:         {},
	ent.TypeSubscription: {},
}

// compositePKEntities lists join tables with composite primary keys (no single "id" column).
var compositePKEntities = map[string]struct{}{
	ent.TypeIntegrationsWebhooks: {},
	ent.TypeTagsPosts:            {},
}

type stringIDMutation interface {
	ID() (string, bool)
	SetID(string)
}

// InputHygieneHook enforces canonical ID generation, UTC timestamp normalization,
// and NUL-byte rejection across all social Ent mutations:
//   - On OpCreate: auto-generates a CUID (Integration, Post, Subscription) or UUID
//     (all other single-ID schemas) when the caller leaves id unset/empty, while
//     preserving caller-supplied IDs.
//   - On OpCreate/OpUpdate/OpUpdateOne: normalizes every set time.Time field
//     (createdAt, updatedAt, deletedAt, publishDate, tokenExpiration, etc.) to UTC.
//   - On OpCreate/OpUpdate/OpUpdateOne: rejects any string/*string field containing
//     a NUL byte (\x00) without ever echoing field values in the returned error.
func InputHygieneHook() ent.Hook {
	return func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			op := m.Op()
			if !op.Is(ent.OpCreate | ent.OpUpdate | ent.OpUpdateOne) {
				return next.Mutate(ctx, m)
			}

			if op.Is(ent.OpCreate) {
				if _, isComposite := compositePKEntities[m.Type()]; !isComposite {
					if idm, ok := m.(stringIDMutation); ok {
						id, exists := idm.ID()
						if !exists || id == "" {
							if _, useCUID := cuidEntities[m.Type()]; useCUID {
								idm.SetID(cuid.New())
							} else {
								idm.SetID(uuid.NewString())
							}
						} else if strings.ContainsRune(id, 0) {
							return nil, fmt.Errorf("%w: %s.id", ErrNULByte, m.Type())
						}
					}
				}
			}

			for _, fieldName := range m.Fields() {
				raw, ok := m.Field(fieldName)
				if !ok || raw == nil {
					continue
				}
				switch v := raw.(type) {
				case string:
					if strings.ContainsRune(v, 0) {
						return nil, fmt.Errorf("%w: %s.%s", ErrNULByte, m.Type(), fieldName)
					}
				case *string:
					if v != nil && strings.ContainsRune(*v, 0) {
						return nil, fmt.Errorf("%w: %s.%s", ErrNULByte, m.Type(), fieldName)
					}
				case time.Time:
					if v.Location() != time.UTC {
						if err := m.SetField(fieldName, v.UTC()); err != nil {
							return nil, err
						}
					}
				case *time.Time:
					if v != nil && v.Location() != time.UTC {
						if err := m.SetField(fieldName, v.UTC()); err != nil {
							return nil, err
						}
					}
				}
			}

			return next.Mutate(ctx, m)
		})
	}
}
