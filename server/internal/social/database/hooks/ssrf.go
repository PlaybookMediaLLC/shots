package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/integration"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/webhooks"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ssrf"
)

type ssrfConfig struct {
	allowLoopback bool
}

// SSRFOption configures SSRFValidationHook.
type SSRFOption func(*ssrfConfig)

// WithSSRFAllowLoopback permits loopback http/https endpoints (e.g. httptest servers
// in tests) while still rejecting malformed URLs, embedded credentials, and non-HTTP schemes.
func WithSSRFAllowLoopback(allow bool) SSRFOption {
	return func(c *ssrfConfig) { c.allowLoopback = allow }
}

// customInstanceEndpointKeys lists JSON object keys in Integration.custom_instance_details
// that may hold outbound instance URLs when supplied in plaintext JSON.
var customInstanceEndpointKeys = []string{
	"url",
	"service",
	"endpoint",
	"instance",
	"instanceUrl",
	"instance_url",
	"server",
	"baseUrl",
	"base_url",
}

// SSRFValidationHook validates outbound URLs written to Webhooks.url and
// Integration.custom_instance_details using internal/social/ssrf and
// internal/publicnet without performing any synchronous DNS or network I/O.
//
// Honors DISABLE_SSRF_PROTECTION=true via ssrf.Disabled() for self-hosted deployments
// and preserves encrypted/sealed ciphertext stored in custom_instance_details.
// Never echoes raw custom_instance_details content in error messages.
func SSRFValidationHook(opts ...SSRFOption) ent.Hook {
	var cfg ssrfConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if !m.Op().Is(ent.OpCreate | ent.OpUpdate | ent.OpUpdateOne) {
				return next.Mutate(ctx, m)
			}

			switch m.Type() {
			case ent.TypeWebhooks:
				if rawURL, ok := readMutationString(m, webhooks.FieldURL); ok {
					if err := ValidateOutboundURL(rawURL, cfg.allowLoopback); err != nil {
						return nil, fmt.Errorf("%w: Webhooks.url (%w)", ErrBlockedURL, err)
					}
				}

			case ent.TypeIntegration:
				if rawDetails, ok := readMutationString(m, integration.FieldCustomInstanceDetails); ok {
					if err := validateCustomInstanceDetails(rawDetails, cfg.allowLoopback); err != nil {
						// Never echo raw custom_instance_details content (sensitive field).
						return nil, fmt.Errorf("%w: Integration.custom_instance_details (%w)", ErrBlockedURL, err)
					}
				}
			}

			return next.Mutate(ctx, m)
		})
	}
}

// ValidateOutboundURL validates rawURL against the social SSRF policy purely
// lexically + via ssrf.IsBlockedIP / publicnet.IsPublicHost (zero DNS/network I/O).
func ValidateOutboundURL(rawURL string, allowLoopback bool) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return fmt.Errorf("empty URL")
	}
	if strings.ContainsRune(trimmed, 0) {
		return fmt.Errorf("contains NUL byte")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("malformed URL")
	}
	if parsed.User != nil {
		return fmt.Errorf("embedded credentials not allowed")
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return fmt.Errorf("missing hostname")
	}

	if ssrf.Disabled() {
		if scheme != "https" && scheme != "http" {
			return fmt.Errorf("unsupported scheme %q", scheme)
		}
		return nil
	}

	if allowLoopback && isLoopbackHost(host) {
		if scheme != "https" && scheme != "http" {
			return fmt.Errorf("unsupported scheme %q", scheme)
		}
		return nil
	}

	if scheme != "https" {
		return fmt.Errorf("scheme must be https, got %q", scheme)
	}
	if _, err := netip.ParseAddr(host); err == nil {
		if ssrf.IsBlockedIP(host) {
			return fmt.Errorf("blocked IP address")
		}
		return nil
	}
	if !publicnet.IsPublicHost(host) {
		return fmt.Errorf("non-public host")
	}
	return nil
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Unmap().IsLoopback()
	}
	return false
}

func validateCustomInstanceDetails(raw string, allowLoopback bool) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	lower := strings.ToLower(trimmed)
	// Raw URL written directly into custom_instance_details.
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "file://") || strings.HasPrefix(lower, "gopher://") {
		return ValidateOutboundURL(trimmed, allowLoopback)
	}
	// Encrypted/sealed envelopes (e.g. credentialcipher "scc1...." or FixedEncryption blobs)
	// and opaque non-JSON test fixtures pass through without modification.
	if !strings.HasPrefix(trimmed, "{") || !json.Valid([]byte(trimmed)) {
		return nil
	}
	var rawVal any
	if err := json.Unmarshal([]byte(trimmed), &rawVal); err != nil {
		return fmt.Errorf("invalid JSON object: %w", err)
	}
	payload, ok := rawVal.(map[string]any)
	if !ok {
		return nil
	}
	for _, key := range customInstanceEndpointKeys {
		val, exists := payload[key]
		if !exists {
			continue
		}
		strVal, ok := val.(string)
		if !ok || strings.TrimSpace(strVal) == "" {
			continue
		}
		if err := ValidateOutboundURL(strVal, allowLoopback); err != nil {
			return fmt.Errorf("field %s: %w", key, err)
		}
	}
	return nil
}
