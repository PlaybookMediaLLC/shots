package publishing

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditdrain"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/activity"
	"github.com/lucsky/cuid"
)

type AuditInput struct {
	Action           string
	Actor            Actor
	EntityID         string
	EntityType       string
	IPHash           string
	Metadata         map[string]any
	Outcome          auditlog.Outcome
	Organization     string
	UserAgentSummary string
}

func AppendAudit(ctx context.Context, tx *ent.Tx, input AuditInput) error {
	return AppendEntityAudits(ctx, tx, input, []string{input.EntityID})
}

// AppendEntityAudits records the same action for a set of entities in one
// workspace. Each entity keeps its own audit entry, outbox and deliveries.
func AppendEntityAudits(ctx context.Context, tx *ent.Tx, input AuditInput, entityIDs []string) error {
	ctx = ensureTenantViewer(ctx, input.Organization, &input.Actor, "")
	for page := range slices.Chunk(entityIDs, 400) {
		builders := make([]*ent.AuditLogCreate, 0, len(page))
		for _, id := range page {
			input.EntityID = id
			builders = append(builders, auditLogCreate(tx, input))
		}
		logs, err := tx.AuditLog.CreateBulk(builders...).Save(ctx)
		if err != nil {
			return err
		}
		if err := enqueueAuditDeliveries(ctx, tx, input.Organization, logs); err != nil {
			return err
		}
	}
	return nil
}

func auditLogCreate(tx *ent.Tx, input AuditInput) *ent.AuditLogCreate {
	actorType := auditlog.ActorTypeSERVICE
	switch input.Actor.Type {
	case "USER":
		actorType = auditlog.ActorTypeUSER
	case "SUPPORT":
		actorType = auditlog.ActorTypeSUPPORT
	case "WEBHOOK":
		actorType = auditlog.ActorTypeWEBHOOK
	}
	requestID := input.Actor.RequestID
	if requestID == "" {
		requestID = cuid.New()
	}
	searchText := strings.Join([]string{input.Action, input.Actor.Display, input.EntityType, input.EntityID}, " ")
	builder := tx.AuditLog.Create().
		SetID(cuid.New()).
		SetOrganizationID(input.Organization).
		SetRequestID(requestID).
		SetActorType(actorType).
		SetAction(input.Action).
		SetOutcome(input.Outcome).
		SetEntityType(input.EntityType).
		SetEntityID(input.EntityID).
		SetSearchText(searchText)
	if input.Actor.UserID != "" {
		builder.SetActorUserID(input.Actor.UserID)
	}
	if input.Actor.Display != "" {
		builder.SetActorDisplay(input.Actor.Display)
	}
	metadata := input.Metadata
	if input.Actor.Source != "" {
		metadata = maps.Clone(metadata)
		if metadata == nil {
			metadata = map[string]any{}
		}
		metadata["actorSource"] = input.Actor.Source
	}
	if metadata != nil {
		builder.SetMetadata(metadata)
	}
	if input.IPHash != "" {
		builder.SetIPHash(input.IPHash)
	}
	if input.UserAgentSummary != "" {
		builder.SetUserAgentSummary(input.UserAgentSummary)
	}
	return builder
}

func enqueueAuditDeliveries(ctx context.Context, tx *ent.Tx, org string, logs []*ent.AuditLog) error {
	const size = 400
	query := tx.AuditDrain.Query().Where(auditdrain.OrganizationID(org), auditdrain.Enabled(true)).
		Order(ent.Asc(auditdrain.FieldID)).Limit(size)
	var outboxes []*ent.AuditOutbox
	var after string
	for {
		ids, err := query.Clone().Where(auditdrain.IDGT(after)).IDs(ctx)
		if err != nil || len(ids) == 0 {
			return err
		}
		if len(outboxes) == 0 {
			builders := make([]*ent.AuditOutboxCreate, 0, len(logs))
			for _, log := range logs {
				builders = append(builders, tx.AuditOutbox.Create().SetID(cuid.New()).SetAuditLogID(log.ID))
			}
			outboxes, err = tx.AuditOutbox.CreateBulk(builders...).Save(ctx)
			if err != nil {
				return err
			}
		}
		// Bound the number of SQL parameters even with many enabled drains.
		for batch := range slices.Chunk(outboxes, 2000/len(ids)) {
			deliveries := make([]*ent.AuditDrainDeliveryCreate, 0, len(batch)*len(ids))
			for _, outbox := range batch {
				for _, id := range ids {
					deliveries = append(deliveries, tx.AuditDrainDelivery.Create().SetID(cuid.New()).SetDrainID(id).SetOutboxID(outbox.ID))
				}
			}
			if err := tx.AuditDrainDelivery.CreateBulk(deliveries...).Exec(ctx); err != nil {
				return err
			}
		}
		if len(ids) < size {
			return nil
		}
		after = ids[len(ids)-1]
	}
}

// Keep the existing publishing call sites while product domains adopt the
// same transaction-bound audit and outbox writer.
type auditInput = AuditInput

func appendAudit(ctx context.Context, tx *ent.Tx, input auditInput) error {
	return AppendAudit(ctx, tx, input)
}

// recordPostActivity is used by scheduling and publishing terminal transitions.
func recordPostActivity(ctx context.Context, tx *ent.Tx, event string, input auditInput) error {
	payload := map[string]any{}
	for k, v := range input.Metadata {
		payload[k] = v
	}
	actor := ""
	if input.Actor.Type == "USER" {
		actor = input.Actor.UserID
	} else {
		payload["background"] = true
	}
	if err := activity.Emit(ctx, tx, input.Organization, event, input.EntityType, input.EntityID, actor, "", payload); err != nil {
		return err
	}
	return AppendAudit(ctx, tx, input)
}
