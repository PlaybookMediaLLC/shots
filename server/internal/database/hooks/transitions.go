package hooks

import (
	"context"
	"fmt"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaignpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/hook"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
)

// campaignContentFields are content attributes blocked from editing while a
// Campaign is ARCHIVED (unless simultaneously restoring to DRAFT).
var campaignContentFields = []string{
	campaign.FieldName,
	campaign.FieldObjective,
	campaign.FieldAudience,
	campaign.FieldFeature,
	campaign.FieldMessaging,
	campaign.FieldReleaseID,
	campaign.FieldProductSurfaceID,
}

// IsValidCampaignTransition reports whether Campaign status transition from->to
// is legal per internal/product/campaign_transitions.go (INV-06).
func IsValidCampaignTransition(from, to campaign.Status) bool {
	if from == to {
		return true
	}
	switch from {
	case campaign.StatusDRAFT:
		return to == campaign.StatusREADY_FOR_REVIEW || to == campaign.StatusARCHIVED
	case campaign.StatusREADY_FOR_REVIEW:
		return to == campaign.StatusAPPROVED || to == campaign.StatusARCHIVED || to == campaign.StatusDRAFT
	case campaign.StatusAPPROVED:
		return to == campaign.StatusARCHIVED || to == campaign.StatusDRAFT
	case campaign.StatusARCHIVED:
		return to == campaign.StatusDRAFT
	default:
		return false
	}
}

// IsValidCampaignPostTransition reports whether CampaignPost status transition
// from->to is legal per internal/product/campaign_transitions.go,
// campaign_schedule.go, and launch.go (INV-06).
func IsValidCampaignPostTransition(from, to campaignpost.Status) bool {
	if from == to {
		return true
	}
	switch from {
	case campaignpost.StatusDRAFT:
		return to == campaignpost.StatusREADY_FOR_REVIEW
	case campaignpost.StatusNEEDS_CHANGES:
		return to == campaignpost.StatusREADY_FOR_REVIEW || to == campaignpost.StatusDRAFT
	case campaignpost.StatusREADY_FOR_REVIEW:
		return to == campaignpost.StatusAPPROVED ||
			to == campaignpost.StatusREJECTED ||
			to == campaignpost.StatusNEEDS_CHANGES ||
			to == campaignpost.StatusDRAFT
	case campaignpost.StatusAPPROVED:
		return to == campaignpost.StatusSCHEDULED ||
			to == campaignpost.StatusPUBLISHED ||
			to == campaignpost.StatusDRAFT ||
			to == campaignpost.StatusNEEDS_CHANGES ||
			to == campaignpost.StatusREJECTED
	case campaignpost.StatusREJECTED:
		return to == campaignpost.StatusDRAFT || to == campaignpost.StatusREADY_FOR_REVIEW
	case campaignpost.StatusSCHEDULED:
		return to == campaignpost.StatusPUBLISHED || to == campaignpost.StatusDRAFT
	case campaignpost.StatusPUBLISHED:
		return false // Terminal state.
	default:
		return false
	}
}

// IsScheduledPostTerminal reports whether status is a terminal ScheduledPost
// status per ScheduledPostLifecycle.tla (INV-07).
func IsScheduledPostTerminal(status string) bool {
	switch status {
	case string(scheduledpost.StatusPUBLISHED),
		string(scheduledpost.StatusCANCELLED),
		"MISSED_WINDOW":
		return true
	default:
		return false
	}
}

// IsValidScheduledPostTransition enforces ScheduledPostLifecycle.tla (INV-07):
//   - Terminal statuses (PUBLISHED, CANCELLED, MISSED_WINDOW) are immutable.
//   - UNKNOWN_DELIVERY may NEVER auto-retry back to DRAFT, SCHEDULED, or
//     PROCESSING (only reconciliation to PUBLISHED, FAILED, or CANCELLED).
func IsValidScheduledPostTransition(from, to string) bool {
	if from == to {
		return true
	}
	if IsScheduledPostTerminal(from) {
		return false
	}
	if from == string(scheduledpost.StatusUNKNOWN_DELIVERY) {
		switch to {
		case string(scheduledpost.StatusPUBLISHED),
			string(scheduledpost.StatusFAILED),
			string(scheduledpost.StatusCANCELLED):
			return true
		default:
			return false
		}
	}
	return true
}

// StateTransitionHook enforces domain state-machine legality at the Ent
// mutation boundary for Campaign (INV-06), CampaignPost (INV-06), and
// ScheduledPost (INV-07).
//
// Performance guarantee: OldField/OldStatus is ONLY invoked on OpUpdateOne when
// a guarded field is actually present in the mutation (zero extra SELECTs on
// unrelated updates or bulk/filtered updates).
func StateTransitionHook() entgo.Hook {
	hasAnyCampaignGuardField := hook.Condition(func(_ context.Context, m ent.Mutation) bool {
		if _, set := m.Field(campaign.FieldStatus); set {
			return true
		}
		for _, f := range campaignContentFields {
			if _, set := m.Field(f); set || m.FieldCleared(f) {
				return true
			}
		}
		return false
	})

	campaignHook := hook.If(
		func(next entgo.Mutator) entgo.Mutator {
			return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
				if m.Type() != ent.TypeCampaign {
					return next.Mutate(ctx, m)
				}
				return guardCampaignTransition(ctx, m, next)
			})
		},
		hook.And(
			hook.HasOp(entgo.OpUpdateOne),
			hasAnyCampaignGuardField,
		),
	)

	campaignPostHook := hook.If(
		func(next entgo.Mutator) entgo.Mutator {
			return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
				if m.Type() != ent.TypeCampaignPost {
					return next.Mutate(ctx, m)
				}
				return guardCampaignPostTransition(ctx, m, next)
			})
		},
		hook.And(
			hook.HasOp(entgo.OpUpdateOne),
			hook.HasFields(campaignpost.FieldStatus),
		),
	)

	scheduledPostHook := hook.If(
		func(next entgo.Mutator) entgo.Mutator {
			return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
				if m.Type() != ent.TypeScheduledPost {
					return next.Mutate(ctx, m)
				}
				return guardScheduledPostTransition(ctx, m, next)
			})
		},
		hook.And(
			hook.HasOp(entgo.OpUpdateOne),
			hook.HasFields(scheduledpost.FieldStatus),
		),
	)

	return hook.NewChain(campaignHook, campaignPostHook, scheduledPostHook).Hook()
}

func guardCampaignTransition(ctx context.Context, m entgo.Mutation, next entgo.Mutator) (entgo.Value, error) {
	newStatusVal, statusSet := m.Field(campaign.FieldStatus)
	hasContentEdit := false
	for _, f := range campaignContentFields {
		if _, set := m.Field(f); set || m.FieldCleared(f) {
			hasContentEdit = true
			break
		}
	}
	if !statusSet && !hasContentEdit {
		return next.Mutate(ctx, m)
	}

	oldVal, err := m.OldField(ctx, campaign.FieldStatus)
	if err != nil {
		return nil, err
	}
	oldStatus, err := toCampaignStatus(oldVal)
	if err != nil {
		return nil, err
	}

	if statusSet {
		newStatus, err := toCampaignStatus(newStatusVal)
		if err != nil {
			return nil, err
		}
		if !IsValidCampaignTransition(oldStatus, newStatus) {
			return nil, fmt.Errorf("%w: campaign cannot transition from %s to %s", ErrIllegalStateTransition, oldStatus, newStatus)
		}
		if oldStatus == campaign.StatusARCHIVED && newStatus == campaign.StatusARCHIVED && hasContentEdit {
			return nil, fmt.Errorf("%w: campaign status is ARCHIVED", ErrArchivedCampaignImmutable)
		}
	} else if oldStatus == campaign.StatusARCHIVED && hasContentEdit {
		return nil, fmt.Errorf("%w: campaign status is ARCHIVED", ErrArchivedCampaignImmutable)
	}

	return next.Mutate(ctx, m)
}

func guardCampaignPostTransition(ctx context.Context, m entgo.Mutation, next entgo.Mutator) (entgo.Value, error) {
	newVal, ok := m.Field(campaignpost.FieldStatus)
	if !ok {
		return next.Mutate(ctx, m)
	}
	newStatus, err := toCampaignPostStatus(newVal)
	if err != nil {
		return nil, err
	}
	oldVal, err := m.OldField(ctx, campaignpost.FieldStatus)
	if err != nil {
		return nil, err
	}
	oldStatus, err := toCampaignPostStatus(oldVal)
	if err != nil {
		return nil, err
	}
	if !IsValidCampaignPostTransition(oldStatus, newStatus) {
		return nil, fmt.Errorf("%w: campaign_post cannot transition from %s to %s", ErrIllegalStateTransition, oldStatus, newStatus)
	}
	return next.Mutate(ctx, m)
}

func guardScheduledPostTransition(ctx context.Context, m entgo.Mutation, next entgo.Mutator) (entgo.Value, error) {
	newVal, ok := m.Field(scheduledpost.FieldStatus)
	if !ok {
		return next.Mutate(ctx, m)
	}
	newStatus := toStatusString(newVal)
	oldVal, err := m.OldField(ctx, scheduledpost.FieldStatus)
	if err != nil {
		return nil, err
	}
	oldStatus := toStatusString(oldVal)
	if !IsValidScheduledPostTransition(oldStatus, newStatus) {
		return nil, fmt.Errorf("%w: scheduled_post cannot transition from %s to %s", ErrIllegalStateTransition, oldStatus, newStatus)
	}
	return next.Mutate(ctx, m)
}

func toCampaignStatus(v entgo.Value) (campaign.Status, error) {
	switch s := v.(type) {
	case campaign.Status:
		return s, nil
	case string:
		return campaign.Status(s), nil
	default:
		return "", fmt.Errorf("%w: unexpected campaign status type %T", ErrInvalidInput, v)
	}
}

func toCampaignPostStatus(v entgo.Value) (campaignpost.Status, error) {
	switch s := v.(type) {
	case campaignpost.Status:
		return s, nil
	case string:
		return campaignpost.Status(s), nil
	default:
		return "", fmt.Errorf("%w: unexpected campaign_post status type %T", ErrInvalidInput, v)
	}
}

func toStatusString(v entgo.Value) string {
	switch s := v.(type) {
	case scheduledpost.Status:
		return string(s)
	case string:
		return s
	default:
		return fmt.Sprint(v)
	}
}
