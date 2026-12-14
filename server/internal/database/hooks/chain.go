// Package hooks provides the canonical, layered, composable runtime mutation
// hook suite for the platform Ent client (*ent.Client).
//
// DefaultHooks registers the runtime chain in documented outer-to-inner order:
//  1. ObservabilityHook  - OTel span (ent.mutate.platform.<Entity>.<Op>) + slow-mutation slog.Warn (zero PII/secrets)
//  2. ReadOnlyHook       - Optional context-driven read-only / maintenance guard
//  3. TenantBoundaryHook - Non-empty org_id on create, TenantViewer match when present, immutability on update, tenant WhereP scoping
//  4. ImmutableHook      - Fast-fail append-only guard (AuditLog + immutable evidence/lineage/kit/source/step/attempt entities)
//  5. HygieneHook        - O(1) bulk-safe CUID auto-generation, UTC timestamp normalization, NUL-byte rejection, credit/asset bounds
//  6. OutboundURLHook    - SSRF validation (publicnet) & required non-empty secret guard on AuditDrain & WebhookSubscription
//  7. StateTransitionHook - Domain state-machine guards (Campaign, CampaignPost [INV-06], ScheduledPost [INV-07])
//  8. SoftDeleteHook     - Rewrites OpDelete/OpDeleteOne to SET deleted_at = NOW() on soft-deletable entities unless SkipSoftDelete
//
// Additional opt-in / composable hooks provided by this package:
//   - OptimisticVersionBumpHook (versioned entities such as ContentDraft)
//   - TransactionalAuditHook    (opt-in in-tx AuditLog + redacted change-diff writer; zero recursion; honors SkipAuditHook)
//   - PostCommitHook            (queues post-commit side effects via tx.OnCommit when in tx)
//   - EnqueueOutboxHook         (writes durable OutboxEvent inside active m.Tx(); zero recursion)
package hooks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/hook"
	"go.opentelemetry.io/otel/trace"
)

// DefaultSlowMutationThreshold is the default duration above which
// ObservabilityHook emits a structured slog.Warn without raw field values.
const DefaultSlowMutationThreshold = 250 * time.Millisecond

// Sentinel errors returned by platform runtime hooks.
var (
	ErrTenantBoundary            = errors.New("hooks: tenant boundary violation")
	ErrImmutableMutation         = errors.New("hooks: immutable entity cannot be modified")
	ErrInvalidInput              = errors.New("hooks: invalid mutation input")
	ErrIllegalStateTransition    = errors.New("hooks: illegal state transition")
	ErrArchivedCampaignImmutable = errors.New("hooks: archived campaign cannot be edited without restoring to DRAFT")
	ErrUnsafeOutboundURL         = errors.New("hooks: unsafe outbound URL")
	ErrMissingEncryptedSecret    = errors.New("hooks: encrypted secret must not be empty")
	ErrAuditRequiresTx           = errors.New("hooks: transactional audit hook requires an active transaction")
	ErrOutboxRequiresTx          = errors.New("hooks: outbox hook requires an active transaction")
	ErrVersionConflict           = errors.New("hooks: optimistic version conflict")
	ErrReadOnlyMode              = errors.New("hooks: mutations blocked in read-only or maintenance mode")
)

// auditExcludedEntities are NEVER audited or enqueued into outbox hooks to
// guarantee zero infinite recursion.
var auditExcludedEntities = map[string]bool{
	ent.TypeAuditLog:           true,
	ent.TypeAuditOutbox:        true,
	ent.TypeAuditDrainDelivery: true,
	ent.TypeOutboxEvent:        true,
}

// IsAuditExcludedEntity reports whether entityType must always be excluded from
// audit and outbox hooks to prevent infinite recursion.
func IsAuditExcludedEntity(entityType string) bool {
	return auditExcludedEntities[entityType]
}

// Config configures the default runtime hook chain constructed by DefaultHooks.
type Config struct {
	// SlowMutationThreshold sets the latency above which a slow-mutation warning
	// is logged. Defaults to DefaultSlowMutationThreshold (250ms). Set negative
	// to disable slow-mutation warnings.
	SlowMutationThreshold time.Duration
	// Logger overrides slog.Default() for structured slow-mutation warnings.
	Logger *slog.Logger
	// Tracer overrides the default OTel tracer ("screenshot-studio/ent/platform").
	Tracer trace.Tracer
	// URLValidator overrides the default publicnet HTTPS SSRF validator for
	// AuditDrain.endpoint and WebhookSubscription.url (useful in tests).
	URLValidator URLValidatorFunc
	// SoftDeleteEntities maps soft-deletable entity type names to their SQL
	// deleted_at column names. Defaults to DefaultSoftDeleteEntities().
	SoftDeleteEntities map[string]string
	// Now overrides time.Now for deterministic tests. Always converted to UTC.
	Now func() time.Time
	// ReadOnlyCheck optionally blocks mutations when active (e.g. maintenance/restore mode).
	ReadOnlyCheck func(ctx context.Context, entityType string, op entgo.Op) (reason string, blocked bool)
}

// Option customizes Config passed to DefaultHooks.
type Option func(*Config)

// WithSlowMutationThreshold configures the slow-mutation warning threshold.
func WithSlowMutationThreshold(d time.Duration) Option {
	return func(c *Config) { c.SlowMutationThreshold = d }
}

// WithLogger sets the structured logger used by runtime hooks.
func WithLogger(l *slog.Logger) Option {
	return func(c *Config) { c.Logger = l }
}

// WithTracer sets a custom OTel tracer for mutation spans.
func WithTracer(tr trace.Tracer) Option {
	return func(c *Config) { c.Tracer = tr }
}

// WithURLValidator overrides outbound URL SSRF validation (for unit tests).
func WithURLValidator(fn URLValidatorFunc) Option {
	return func(c *Config) { c.URLValidator = fn }
}

// WithSoftDeleteEntities configures which entities participate in SoftDeleteHook.
func WithSoftDeleteEntities(entities map[string]string) Option {
	return func(c *Config) { c.SoftDeleteEntities = entities }
}

// WithClock overrides the clock used by hooks (timestamps are forced to UTC).
func WithClock(now func() time.Time) Option {
	return func(c *Config) { c.Now = now }
}

// WithReadOnlyCheck sets an optional read-only / maintenance guard predicate.
func WithReadOnlyCheck(fn func(ctx context.Context, entityType string, op entgo.Op) (string, bool)) Option {
	return func(c *Config) { c.ReadOnlyCheck = fn }
}

// DefaultConfig returns the production defaults for DefaultHooks.
func DefaultConfig() Config {
	return Config{
		SlowMutationThreshold: DefaultSlowMutationThreshold,
		URLValidator:          ValidatePublicHTTPSURL,
		SoftDeleteEntities:    DefaultSoftDeleteEntities(),
		Now:                   nowUTC,
	}
}

func nowUTC() time.Time {
	return time.Now().UTC()
}

func resolveConfig(opts ...Option) Config {
	cfg := DefaultConfig()
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.Now == nil {
		cfg.Now = nowUTC
	}
	if cfg.URLValidator == nil {
		cfg.URLValidator = ValidatePublicHTTPSURL
	}
	if cfg.SlowMutationThreshold == 0 {
		cfg.SlowMutationThreshold = DefaultSlowMutationThreshold
	}
	return cfg
}

// DefaultHooks returns the canonical runtime hook slice registered by
// database.NewClient in documented outer-to-inner execution order.
func DefaultHooks(opts ...Option) []entgo.Hook {
	cfg := resolveConfig(opts...)
	chain := hook.NewChain(
		ObservabilityHook(ObservabilityConfig{
			SlowThreshold: cfg.SlowMutationThreshold,
			Logger:        cfg.Logger,
			Tracer:        cfg.Tracer,
		}),
		ReadOnlyMutationHook(cfg.ReadOnlyCheck),
		TenantBoundaryHook(),
		ImmutableHook(),
		HygieneHook(),
		OutboundURLHook(cfg.URLValidator),
		StateTransitionHook(),
		SoftDeleteHook(SoftDeleteConfig{
			Entities: cfg.SoftDeleteEntities,
			Now:      cfg.Now,
		}),
	)
	return []entgo.Hook{chain.Hook()}
}

type readOnlyMutationKey struct{}

// WithReadOnlyMutations marks ctx so ReadOnlyMutationHook blocks all mutations
// with ErrReadOnlyMode (useful for read-only diagnostic paths or maintenance mode).
func WithReadOnlyMutations(ctx context.Context, reason string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if reason == "" {
		reason = "read-only mode active"
	}
	return context.WithValue(ctx, readOnlyMutationKey{}, reason)
}

// IsReadOnlyMutations reports whether ctx carries a read-only mutation guard.
func IsReadOnlyMutations(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	reason, ok := ctx.Value(readOnlyMutationKey{}).(string)
	return reason, ok && reason != ""
}

// ReadOnlyMutationHook rejects mutations whenever ctx carries WithReadOnlyMutations
// or check returns blocked=true.
func ReadOnlyMutationHook(check func(ctx context.Context, entityType string, op entgo.Op) (string, bool)) entgo.Hook {
	return func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			if reason, blocked := IsReadOnlyMutations(ctx); blocked {
				return nil, fmt.Errorf("%w: %s", ErrReadOnlyMode, reason)
			}
			if check != nil {
				if reason, blocked := check(ctx, m.Type(), m.Op()); blocked {
					if reason == "" {
						reason = "maintenance guard active"
					}
					return nil, fmt.Errorf("%w: %s", ErrReadOnlyMode, reason)
				}
			}
			return next.Mutate(ctx, m)
		})
	}
}
