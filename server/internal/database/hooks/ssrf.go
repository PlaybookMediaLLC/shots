package hooks

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditdrain"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/webhooksubscription"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
)

// RedactedPlaceholder replaces sensitive field values in audit diffs, outbox
// payloads, and diagnostics.
const RedactedPlaceholder = "[REDACTED]"

// URLValidatorFunc validates an outbound destination URL (e.g. AuditDrain.endpoint
// or WebhookSubscription.url) against SSRF and scheme rules (INV-09).
type URLValidatorFunc func(raw string, maxLen int) error

// ValidatePublicHTTPSURL enforces INV-09 outbound URL hygiene using
// internal/publicnet.IsPublicHost:
//   - Non-empty and <= maxLen bytes, zero ASCII control characters.
//   - Strict https scheme, non-empty host, no embedded userinfo, no #fragment.
//   - Public routable host per publicnet.IsPublicHost (rejects localhost,
//     .local, .internal, loopback/private/link-local/reserved IPs, and
//     non-canonical numeric/octal/hex IPv4 encodings).
func ValidatePublicHTTPSURL(raw string, maxLen int) error {
	if maxLen <= 0 {
		maxLen = 2048
	}
	if raw == "" || len(raw) > maxLen {
		return fmt.Errorf("%w: URL length must be between 1 and %d bytes", ErrUnsafeOutboundURL, maxLen)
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

// OutboundURLHook validates outbound destination URLs via validator (defaulting
// to ValidatePublicHTTPSURL) and rejects empty/blank encrypted signing secrets
// on AuditDrain and WebhookSubscription creates and updates.
func OutboundURLHook(validator URLValidatorFunc) entgo.Hook {
	if validator == nil {
		validator = ValidatePublicHTTPSURL
	}
	return func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			op := m.Op()
			if !op.Is(entgo.OpCreate | entgo.OpUpdate | entgo.OpUpdateOne) {
				return next.Mutate(ctx, m)
			}
			switch m.Type() {
			case ent.TypeAuditDrain:
				if v, ok := m.Field(auditdrain.FieldEndpoint); ok {
					raw, _ := v.(string)
					if err := validator(raw, 2000); err != nil {
						return nil, fmt.Errorf("AuditDrain.endpoint: %w", err)
					}
				}
				if err := checkRequiredSecretField(m, auditdrain.FieldEncryptedSigningSecret, op.Is(entgo.OpCreate)); err != nil {
					return nil, err
				}
			case ent.TypeWebhookSubscription:
				if v, ok := m.Field(webhooksubscription.FieldURL); ok {
					raw, _ := v.(string)
					if err := validator(raw, 2048); err != nil {
						return nil, fmt.Errorf("WebhookSubscription.url: %w", err)
					}
				}
				if err := checkRequiredSecretField(m, webhooksubscription.FieldEncryptedSecret, op.Is(entgo.OpCreate)); err != nil {
					return nil, err
				}
			}
			return next.Mutate(ctx, m)
		})
	}
}

func checkRequiredSecretField(m entgo.Mutation, field string, isCreate bool) error {
	if v, ok := m.Field(field); ok {
		secret, _ := v.(string)
		if strings.TrimSpace(secret) == "" {
			return fmt.Errorf("%w: %s.%s", ErrMissingEncryptedSecret, m.Type(), field)
		}
		return nil
	}
	if isCreate {
		return fmt.Errorf("%w: %s.%s is required on create", ErrMissingEncryptedSecret, m.Type(), field)
	}
	return nil
}

// sensitiveFieldTokens matches Ent field names and map keys whose values must
// NEVER appear in logs, spans, audit diffs, or outbox payloads.
var sensitiveFieldTokens = []string{
	"secret",
	"token",
	"password",
	"passwd",
	"encrypted",
	"credential",
	"apikey",
	"api_key",
	"private_key",
	"privatekey",
	"authorization",
	"cookie",
	"signing",
	"bearer",
}

// IsSensitiveField reports whether fieldName denotes a credential, token,
// secret, or encrypted payload that must always be redacted.
func IsSensitiveField(fieldName string) bool {
	lower := strings.ToLower(strings.TrimSpace(fieldName))
	if lower == "" {
		return false
	}
	for _, tok := range sensitiveFieldTokens {
		if strings.Contains(lower, tok) {
			return true
		}
	}
	return false
}

// RedactMap returns a shallow-to-deep redacted copy of m where any sensitive
// key is replaced with RedactedPlaceholder.
func RedactMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		if IsSensitiveField(k) {
			out[k] = RedactedPlaceholder
			continue
		}
		out[k] = RedactValue(k, v)
	}
	return out
}

// RedactValue redacts sensitive keys recursively inside maps and slices.
func RedactValue(key string, v any) any {
	if IsSensitiveField(key) {
		return RedactedPlaceholder
	}
	switch typed := v.(type) {
	case map[string]any:
		return RedactMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = RedactValue("", item)
		}
		return out
	case []byte:
		return RedactedPlaceholder
	default:
		return v
	}
}
