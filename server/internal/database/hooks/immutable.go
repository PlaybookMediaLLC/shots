package hooks

import (
	"context"
	"fmt"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

// appendOnlyUpdateForbidden lists immutable platform entities whose rows may
// never be updated once written, mirroring PostgreSQL BEFORE UPDATE triggers.
var appendOnlyUpdateForbidden = map[string]bool{
	ent.TypeAuditLog:                     true,
	ent.TypeReleaseEvidence:              true,
	ent.TypeEvidenceClearance:            true,
	ent.TypeReleaseClaimVersion:          true,
	ent.TypeClaimSupportSet:              true,
	ent.TypeClaimSupport:                 true,
	ent.TypeClaimVerification:            true,
	ent.TypeClaimPathBinding:             true,
	ent.TypeReleaseLineage:               true,
	ent.TypeReleaseLineageBinding:        true,
	ent.TypeKitArtifactClaim:             true,
	ent.TypeKitMember:                    true,
	ent.TypeKitSourcePin:                 true,
	ent.TypeKitReviewDecision:            true,
	ent.TypeReleaseSourceObservation:     true,
	ent.TypeReleaseQualificationSource:   true,
	ent.TypeReleaseQualification:         true,
	ent.TypeReleaseQualificationDecision: true,
	ent.TypeReleaseQualificationAsset:    true,
	ent.TypeReadinessCommandReceipt:      true,
	ent.TypeLaunchRunStep:                true,
	ent.TypeWebhookDeliveryAttempt:       true,
}

// IsImmutableEntity reports whether entityType forbids updates once inserted.
func IsImmutableEntity(entityType string) bool {
	return appendOnlyUpdateForbidden[entityType]
}

// ImmutableHook fast-fails prohibited Update and Delete mutations on
// append-only platform tables before hitting PostgreSQL triggers:
//   - AuditLog blocks OpUpdate|OpUpdateOne unconditionally, and blocks
//     OpDelete|OpDeleteOne unless tenantctx.IsAuditRetention(ctx) is active
//     (mirroring SET LOCAL shots.audit_retention = 'on').
//   - Immutable evidence, clearance, lineage, kit, source-observation,
//     qualification, launch-step, and webhook-attempt entities block
//     OpUpdate|OpUpdateOne unconditionally.
func ImmutableHook() entgo.Hook {
	return func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			entity := m.Type()
			op := m.Op()
			if !appendOnlyUpdateForbidden[entity] {
				return next.Mutate(ctx, m)
			}
			if op.Is(entgo.OpUpdate | entgo.OpUpdateOne) {
				return nil, fmt.Errorf("%w: %s cannot be updated", ErrImmutableMutation, entity)
			}
			if entity == ent.TypeAuditLog && op.Is(entgo.OpDelete|entgo.OpDeleteOne) {
				if !tenantctx.IsAuditRetention(ctx) {
					return nil, fmt.Errorf("%w: %s cannot be deleted without audit retention context", ErrImmutableMutation, entity)
				}
			}
			return next.Mutate(ctx, m)
		})
	}
}
