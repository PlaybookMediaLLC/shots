// Package hooks implements the layered, composable Ent mutation hook pipeline
// for the social database client (server/internal/social/ent).
//
// Execution order in DefaultChain (outermost to innermost):
//  1. ReadOnlyMutationHook (optional maintenance/read-only guard when active)
//  2. ObservabilityHook (OTel span ent.mutate.social.<Entity>.<Op> + slow-mutation slog.Warn, zero PII/secrets)
//  3. InputHygieneHook (CUID/UUID auto-ID on create, UTC timestamp normalization, NUL-byte rejection)
//  4. TenantGuardHook (organization_id / org_id boundary + cross-org reassignment guard)
//  5. IntegrationLifecycleHook (provider_identifier/internal_id validation + active token-clearing guard)
//  6. SSRFValidationHook (lexical + ssrf.IsBlockedIP / publicnet.IsPublicHost check on Webhooks.url & Integration.custom_instance_details)
//  7. SoftDeleteHook (rewrites OpDelete/OpDeleteOne to SET deletedAt = NOW() UTC unless tenantctx.IsSkipSoftDelete)
//  8. SecurityAuditHook (structured post-commit security audit event for Integration, OAuthApp, OAuthAuthorization)
//
// All hooks obey ADR-0002 (zero imports of platform ent or internal/product),
// perform zero synchronous network/DNS/external I/O, and never log or return
// raw Field.Sensitive() values.
package hooks

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/hook"
	"go.opentelemetry.io/otel/trace"
)

// Sentinel errors returned by social database mutation hooks.
var (
	ErrEmptyOrganizationID  = errors.New("social hooks: organization ID must not be empty")
	ErrCrossOrgReassignment = errors.New("social hooks: cross-organization reassignment is forbidden")
	ErrTenantMismatch       = errors.New("social hooks: mutation organization ID does not match tenant viewer")
	ErrNULByte              = errors.New("social hooks: field contains forbidden NUL byte")
	ErrInvalidIntegration   = errors.New("social hooks: invalid integration identifier")
	ErrTokenRequired        = errors.New("social hooks: cannot clear required token on active non-disabled integration")
	ErrBlockedURL           = errors.New("social hooks: outbound URL blocked by SSRF policy")
	ErrReadOnlyMutation     = errors.New("social hooks: mutation rejected in read-only or maintenance mode")
)

// ChainConfig configures the default social mutation hook chain.
type ChainConfig struct {
	SlowThreshold             time.Duration
	Logger                    *slog.Logger
	Tracer                    trace.Tracer
	Clock                     func() time.Time
	AuditSink                 SecurityAuditSink
	AllowLoopbackForTesting   bool
	SoftDeleteTenantScopedSet []string
	ReadOnlyChecker           func(context.Context) (bool, string)
}

// ChainOption customizes DefaultChain / DefaultHooks.
type ChainOption func(*ChainConfig)

// WithSlowThreshold overrides the slow-mutation warning threshold (default 250ms).
func WithSlowThreshold(d time.Duration) ChainOption {
	return func(c *ChainConfig) { c.SlowThreshold = d }
}

// WithLogger overrides the slog.Logger used by observability and security audit hooks.
func WithLogger(l *slog.Logger) ChainOption {
	return func(c *ChainConfig) { c.Logger = l }
}

// WithTracer overrides the OpenTelemetry tracer used by ObservabilityHook.
func WithTracer(t trace.Tracer) ChainOption {
	return func(c *ChainConfig) { c.Tracer = t }
}

// WithClock overrides the clock used for slow-mutation timing, soft-delete timestamps, and audit events.
func WithClock(fn func() time.Time) ChainOption {
	return func(c *ChainConfig) { c.Clock = fn }
}

// WithAuditSink installs an additional sink invoked for every social security audit event.
func WithAuditSink(sink SecurityAuditSink) ChainOption {
	return func(c *ChainConfig) { c.AuditSink = sink }
}

// WithAllowLoopbackForTesting allows loopback HTTP/HTTPS endpoints in SSRF validation for tests.
func WithAllowLoopbackForTesting(allow bool) ChainOption {
	return func(c *ChainConfig) { c.AllowLoopbackForTesting = allow }
}

// WithSoftDeleteTenantScopedOnly restricts soft-delete rewriting on the named entities
// to contexts carrying a TenantViewer (preserving legacy Wave 2 system/repository hard-delete behavior).
func WithSoftDeleteTenantScopedOnly(entities ...string) ChainOption {
	return func(c *ChainConfig) {
		c.SoftDeleteTenantScopedSet = append(c.SoftDeleteTenantScopedSet, entities...)
	}
}

// WithReadOnlyChecker installs a dynamic client-level read-only/maintenance predicate
// checked before any mutation executes.
func WithReadOnlyChecker(fn func(context.Context) (bool, string)) ChainOption {
	return func(c *ChainConfig) { c.ReadOnlyChecker = fn }
}

// DefaultChain returns the canonical composed hook.Chain for social Ent clients.
func DefaultChain(opts ...ChainOption) hook.Chain {
	return hook.NewChain(DefaultHooks(opts...)...)
}

// DefaultHooks returns the canonical ordered slice of runtime mutation hooks
// registered by socialdatabase.NewClient.
func DefaultHooks(opts ...ChainOption) []ent.Hook {
	var cfg ChainConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	obsOpts := []ObservabilityOption{}
	if cfg.SlowThreshold > 0 {
		obsOpts = append(obsOpts, WithObservabilitySlowThreshold(cfg.SlowThreshold))
	}
	if cfg.Logger != nil {
		obsOpts = append(obsOpts, WithObservabilityLogger(cfg.Logger))
	}
	if cfg.Tracer != nil {
		obsOpts = append(obsOpts, WithObservabilityTracer(cfg.Tracer))
	}
	if cfg.Clock != nil {
		obsOpts = append(obsOpts, WithObservabilityClock(cfg.Clock))
	}

	sdOpts := []SoftDeleteOption{}
	if cfg.Clock != nil {
		sdOpts = append(sdOpts, WithSoftDeleteClock(cfg.Clock))
	}
	if len(cfg.SoftDeleteTenantScopedSet) > 0 {
		sdOpts = append(sdOpts, WithSoftDeleteTenantScopedEntities(cfg.SoftDeleteTenantScopedSet...))
	}

	auditOpts := []AuditOption{}
	if cfg.Logger != nil {
		auditOpts = append(auditOpts, WithAuditLogger(cfg.Logger))
	}
	if cfg.Clock != nil {
		auditOpts = append(auditOpts, WithAuditClock(cfg.Clock))
	}
	if cfg.AuditSink != nil {
		auditOpts = append(auditOpts, WithSecurityAuditSink(cfg.AuditSink))
	}

	ssrfOpts := []SSRFOption{}
	if cfg.AllowLoopbackForTesting {
		ssrfOpts = append(ssrfOpts, WithSSRFAllowLoopback(true))
	}

	roOpts := []ReadOnlyOption{}
	if cfg.ReadOnlyChecker != nil {
		roOpts = append(roOpts, WithReadOnlyMutationChecker(cfg.ReadOnlyChecker))
	}

	return []ent.Hook{
		ReadOnlyMutationHook(roOpts...),
		ObservabilityHook(obsOpts...),
		InputHygieneHook(),
		TenantGuardHook(),
		IntegrationLifecycleHook(),
		SSRFValidationHook(ssrfOpts...),
		SoftDeleteHook(sdOpts...),
		SecurityAuditHook(auditOpts...),
	}
}
