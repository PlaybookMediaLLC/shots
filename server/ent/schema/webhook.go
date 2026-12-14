package schema

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema/entmeta"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema/mixin"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
)

// ErrUnsafeOutboundURL is returned by schema hooks when an outbound endpoint
// fails HTTPS or SSRF public-host validation (INV-09).
var ErrUnsafeOutboundURL = errors.New("schema: unsafe outbound URL")

func validateOutboundHTTPSURL(raw string, maxLen int) error {
	if raw == "" || len(raw) > maxLen {
		return fmt.Errorf("%w: URL must be between 1 and %d bytes", ErrUnsafeOutboundURL, maxLen)
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7f {
			return fmt.Errorf("%w: URL contains control characters", ErrUnsafeOutboundURL)
		}
	}
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("%w: malformed URL", ErrUnsafeOutboundURL)
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return fmt.Errorf("%w: outbound URL must use https", ErrUnsafeOutboundURL)
	}
	if parsed.User != nil {
		return fmt.Errorf("%w: outbound URL must not contain credentials", ErrUnsafeOutboundURL)
	}
	if parsed.Fragment != "" {
		return fmt.Errorf("%w: outbound URL must not contain a fragment", ErrUnsafeOutboundURL)
	}
	if !publicnet.IsPublicHost(parsed.Hostname()) {
		return fmt.Errorf("%w: outbound host is not public", ErrUnsafeOutboundURL)
	}
	return nil
}

// WebhookSubscription is a workspace's outbound endpoint (RFC 024): the
// events it receives and its signing secret, encrypted at rest.
type WebhookSubscription struct{ ent.Schema }

func (WebhookSubscription) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "webhook_subscription"}}
}

func (WebhookSubscription) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("name").StorageKey("name"),
		field.String("url").StorageKey("url"),
		field.JSON("events", []string{}).StorageKey("events"),
		field.Bool("enabled").StorageKey("enabled").Default(true),
		field.String("encrypted_secret").StorageKey("encryptedSecret").Sensitive(),
		// After a rotation the previous secret also signs until it expires.
		field.String("previous_encrypted_secret").StorageKey("previousEncryptedSecret").Optional().Nillable().Sensitive(),
		field.Time("previous_secret_expires_at").StorageKey("previousSecretExpiresAt").Optional().Nillable(),
		field.String("created_by_user_id").StorageKey("createdByUserId").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
		field.Time("last_success_at").StorageKey("lastSuccessAt").Optional().Nillable(),
		field.Time("last_failure_at").StorageKey("lastFailureAt").Optional().Nillable(),
	}
}

func (WebhookSubscription) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("deliveries", WebhookDelivery.Type),
	}
}

func (WebhookSubscription) Indexes() []ent.Index {
	return []ent.Index{index.Fields("organization_id", "created_at")}
}

func (WebhookSubscription) Hooks() []ent.Hook {
	return []ent.Hook{
		func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
				if m.Op().Is(ent.OpCreate | ent.OpUpdate | ent.OpUpdateOne) {
					if v, ok := m.Field("url"); ok {
						raw, _ := v.(string)
						if err := validateOutboundHTTPSURL(raw, 2048); err != nil {
							return nil, fmt.Errorf("webhook_subscription url: %w", err)
						}
					}
					if v, ok := m.Field("encryptedSecret"); ok {
						secret, _ := v.(string)
						if strings.TrimSpace(secret) == "" {
							return nil, fmt.Errorf("webhook_subscription encrypted_secret must not be empty")
						}
					} else if m.Op().Is(ent.OpCreate) {
						return nil, fmt.Errorf("webhook_subscription encrypted_secret is required")
					}
				}
				return next.Mutate(ctx, m)
			})
		},
	}
}

// WebhookDelivery is one event owed to one subscription. The body is the exact
// bytes signed, so a retry or replay sends the same thing.
type WebhookDelivery struct{ ent.Schema }

func (WebhookDelivery) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "webhook_delivery"},
		entmeta.TenantIndexExempt("webhook deliveries are indexed by (subscriptionId, eventId), (subscriptionId, createdAt), and dispatch (status, nextAttemptAt)"),
	}
}

func (WebhookDelivery) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("subscription_id").StorageKey("subscriptionId").Immutable(),
		field.String("event_id").StorageKey("eventId").Immutable(),
		field.String("event_type").StorageKey("eventType").Immutable(),
		field.String("body").StorageKey("body").Immutable(),
		field.Enum("status").StorageKey("status").Values("PENDING", "SENDING", "SUCCEEDED", "DEAD").Default("PENDING"),
		field.Int("attempts").StorageKey("attempts").Default(0),
		field.Time("next_attempt_at").StorageKey("nextAttemptAt").Default(time.Now),
		field.Time("lease_until").StorageKey("leaseUntil").Optional().Nillable(),
		field.Time("last_attempt_at").StorageKey("lastAttemptAt").Optional().Nillable(),
		field.Int("response_status").StorageKey("responseStatus").Optional().Nillable(),
		field.String("error_class").StorageKey("errorClass").Optional().Nillable(),
		// A replay an admin asked for: it is tried once, not retried.
		field.Bool("manual").StorageKey("manual").Default(false),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (WebhookDelivery) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("subscription", WebhookSubscription.Type).Ref("deliveries").Field("subscription_id").Unique().Required().Immutable(),
		edge.To("delivery_attempts", WebhookDeliveryAttempt.Type),
	}
}

func (WebhookDelivery) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("subscription_id", "event_id").Unique(),
		index.Fields("status", "next_attempt_at"),
		index.Fields("subscription_id", "created_at"),
	}
}

// WebhookDeliveryAttempt is one try at a delivery: when, how long, and what
// came back. It never holds the secret or the response body.
type WebhookDeliveryAttempt struct{ ent.Schema }

func (WebhookDeliveryAttempt) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "webhook_delivery_attempt"},
		entmeta.TenantIndexExempt("child attempt rows are indexed by unique (deliveryId, attemptNumber) under a tenant-owned delivery"),
	}
}

func (WebhookDeliveryAttempt) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixin.ImmutableMixin{AllowDelete: true},
	}
}

func (WebhookDeliveryAttempt) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("delivery_id").StorageKey("deliveryId").Immutable(),
		field.Int("attempt_number").StorageKey("attemptNumber").Immutable(),
		field.Time("started_at").StorageKey("startedAt").Immutable(),
		field.Int("duration_ms").StorageKey("durationMs").Immutable(),
		field.Enum("outcome").StorageKey("outcome").Values("SUCCEEDED", "FAILED").Immutable(),
		field.Int("response_status").StorageKey("responseStatus").Optional().Nillable().Immutable(),
		field.String("error_class").StorageKey("errorClass").Optional().Nillable().Immutable(),
	}
}

func (WebhookDeliveryAttempt) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("delivery", WebhookDelivery.Type).Ref("delivery_attempts").Field("delivery_id").Unique().Required().Immutable(),
	}
}

func (WebhookDeliveryAttempt) Indexes() []ent.Index {
	return []ent.Index{index.Fields("delivery_id", "attempt_number").Unique()}
}
