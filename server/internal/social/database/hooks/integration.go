package hooks

import (
	"context"
	"fmt"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/hook"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/integration"
)

// IntegrationLifecycleHook guards Integration credential and identity invariants
// without interfering with credential.go's ValueScannerFunc encryption codecs:
//   - Rejects empty/whitespace-only provider_identifier or internal_id on create and update.
//   - Blocks clearing or blanking the required token field on active, non-disabled,
//     non-deleted integrations.
//   - Reads OldDisabled/OldDeletedAt ONLY when OpUpdateOne explicitly attempts to
//     blank/clear token without setting disabled=true or deleted_at (zero extra SQL
//     on normal updates).
func IntegrationLifecycleHook() ent.Hook {
	hk := hook.IntegrationFunc(func(ctx context.Context, m *ent.IntegrationMutation) (ent.Value, error) {
		return nil, validateIntegrationMutation(ctx, m)
	})
	return hook.If(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if _, err := hk.Mutate(ctx, m); err != nil {
				return nil, err
			}
			return next.Mutate(ctx, m)
		})
	}, func(_ context.Context, m ent.Mutation) bool {
		return m.Type() == ent.TypeIntegration && m.Op().Is(ent.OpCreate|ent.OpUpdate|ent.OpUpdateOne)
	})
}

func validateIntegrationMutation(ctx context.Context, m *ent.IntegrationMutation) error {
	op := m.Op()

	switch {
	case op.Is(ent.OpCreate):
		prov, ok := m.ProviderIdentifier()
		if !ok || strings.TrimSpace(prov) == "" {
			return fmt.Errorf("%w: provider_identifier must not be empty", ErrInvalidIntegration)
		}
		internalID, ok := m.InternalID()
		if !ok || strings.TrimSpace(internalID) == "" {
			return fmt.Errorf("%w: internal_id must not be empty", ErrInvalidIntegration)
		}

	case op.Is(ent.OpUpdate | ent.OpUpdateOne):
		if m.FieldCleared(integration.FieldProviderIdentifier) {
			return fmt.Errorf("%w: cannot clear provider_identifier", ErrInvalidIntegration)
		}
		if prov, ok := m.ProviderIdentifier(); ok && strings.TrimSpace(prov) == "" {
			return fmt.Errorf("%w: provider_identifier must not be empty", ErrInvalidIntegration)
		}
		if m.FieldCleared(integration.FieldInternalID) {
			return fmt.Errorf("%w: cannot clear internal_id", ErrInvalidIntegration)
		}
		if internalID, ok := m.InternalID(); ok && strings.TrimSpace(internalID) == "" {
			return fmt.Errorf("%w: internal_id must not be empty", ErrInvalidIntegration)
		}

		clearingToken := m.FieldCleared(integration.FieldToken)
		if tok, ok := m.Token(); ok && strings.TrimSpace(tok) == "" {
			clearingToken = true
		}
		if !clearingToken {
			return nil
		}

		// Clearing/blanking token is permitted when the integration is simultaneously
		// being disabled or soft-deleted.
		if disabled, ok := m.Disabled(); ok && disabled {
			return nil
		}
		if _, ok := m.DeletedAt(); ok {
			return nil
		}
		// Explicitly enabling/keeping active while blanking token is always rejected.
		if disabled, ok := m.Disabled(); ok && !disabled {
			return fmt.Errorf("%w: integration.token", ErrTokenRequired)
		}

		if op.Is(ent.OpUpdateOne) {
			// Conditional OldField lookup — ONLY triggered when OpUpdateOne blanks token.
			oldDisabled, err := m.OldDisabled(ctx)
			if err != nil {
				return err
			}
			oldDeletedAt, err := m.OldDeletedAt(ctx)
			if err != nil {
				return err
			}
			if oldDisabled || oldDeletedAt != nil {
				return nil
			}
		}

		return fmt.Errorf("%w: integration.token", ErrTokenRequired)
	}

	return nil
}
