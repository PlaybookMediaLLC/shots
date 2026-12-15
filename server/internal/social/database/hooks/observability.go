package hooks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// DefaultSlowMutationThreshold is the default latency threshold above which
// ObservabilityHook emits a structured slog.Warn.
const DefaultSlowMutationThreshold = 250 * time.Millisecond

const socialTracerName = "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/hooks"

type observabilityConfig struct {
	slowThreshold time.Duration
	logger        *slog.Logger
	tracer        trace.Tracer
	clock         func() time.Time
}

// ObservabilityOption configures ObservabilityHook.
type ObservabilityOption func(*observabilityConfig)

// WithObservabilitySlowThreshold overrides the slow-mutation warning threshold.
func WithObservabilitySlowThreshold(d time.Duration) ObservabilityOption {
	return func(c *observabilityConfig) { c.slowThreshold = d }
}

// WithObservabilityLogger overrides the slog.Logger used for slow-mutation warnings.
func WithObservabilityLogger(l *slog.Logger) ObservabilityOption {
	return func(c *observabilityConfig) { c.logger = l }
}

// WithObservabilityTracer overrides the OTel tracer.
func WithObservabilityTracer(t trace.Tracer) ObservabilityOption {
	return func(c *observabilityConfig) { c.tracer = t }
}

// WithObservabilityClock overrides the clock used to measure mutation duration.
func WithObservabilityClock(fn func() time.Time) ObservabilityOption {
	return func(c *observabilityConfig) { c.clock = fn }
}

// ObservabilityHook wraps every social Ent mutation in an OpenTelemetry span
// named "ent.mutate.social.<Entity>.<Op>" and emits a structured slog.Warn
// when execution exceeds SlowThreshold (default 250ms).
//
// Neither the span nor the warning log ever records raw field values, tokens,
// OAuth credentials, secrets, or PII.
func ObservabilityHook(opts ...ObservabilityOption) ent.Hook {
	cfg := observabilityConfig{
		slowThreshold: DefaultSlowMutationThreshold,
		clock:         time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			tracer := cfg.tracer
			if tracer == nil {
				tracer = otel.Tracer(socialTracerName)
			}
			logger := cfg.logger
			if logger == nil {
				logger = slog.Default()
			}
			now := cfg.clock
			if now == nil {
				now = time.Now
			}

			entity := m.Type()
			op := m.Op().String()
			inTx := isMutationInTx(m)
			viewer, hasViewer := tenantctx.FromContext(ctx)

			socialOrgID := extractSafeSocialOrgID(m, viewer, hasViewer)
			attrs := []attribute.KeyValue{
				attribute.String("ent.domain", "social"),
				attribute.String("ent.entity", entity),
				attribute.String("ent.op", op),
				attribute.Bool("ent.in_tx", inTx),
			}
			if socialOrgID != "" {
				attrs = append(attrs, attribute.String("ent.org_id", socialOrgID))
			}
			if hasViewer {
				attrs = append(attrs, attribute.String("ent.viewer_kind", viewer.Kind().String()))
			}

			spanName := fmt.Sprintf("ent.mutate.social.%s.%s", entity, op)
			ctx, span := tracer.Start(ctx, spanName, trace.WithAttributes(attrs...))
			defer span.End()

			start := now()
			val, err := next.Mutate(ctx, m)
			elapsed := now().Sub(start)

			if err != nil {
				err = SanitizeError(err, m)
				kind := classifyMutationError(err)
				span.SetAttributes(attribute.String("ent.error_kind", kind))
				span.SetStatus(codes.Error, kind)
			}

			if cfg.slowThreshold > 0 && elapsed >= cfg.slowThreshold {
				logAttrs := []any{
					"domain", "social",
					"entity", entity,
					"op", op,
					"duration_ms", elapsed.Milliseconds(),
					"in_tx", inTx,
					"changed_fields", SafeMutationFields(m),
				}
				if socialOrgID != "" {
					logAttrs = append(logAttrs, "social_org_id", socialOrgID)
				}
				if hasViewer && viewer.RequestID() != "" {
					logAttrs = append(logAttrs, "request_id", viewer.RequestID())
				}
				if err != nil {
					logAttrs = append(logAttrs, "error_kind", classifyMutationError(err))
				}
				logger.WarnContext(ctx, "slow social ent mutation", logAttrs...)
			}

			return val, err
		})
	}
}

func isMutationInTx(m ent.Mutation) bool {
	tp, ok := m.(txProvider)
	if !ok {
		return false
	}
	tx, err := tp.Tx()
	return err == nil && tx != nil
}

func extractSafeSocialOrgID(m ent.Mutation, viewer tenantctx.Viewer, hasViewer bool) string {
	if hasViewer && viewer.IsTenant() && viewer.SocialOrganizationID() != "" {
		return viewer.SocialOrganizationID()
	}
	if spec, ok := orgSpecForEntity(m.Type()); ok {
		if v, exists := readMutationString(m, spec.storageKey); exists && v != "" {
			return v
		}
	}
	return ""
}

func classifyMutationError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "context_canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case ent.IsNotFound(err):
		return "not_found"
	case ent.IsNotSingular(err):
		return "not_singular"
	case ent.IsConstraintError(err):
		return "constraint"
	case ent.IsValidationError(err):
		return "validation"
	case errors.Is(err, privacy.Deny):
		return "privacy_deny"
	case errors.Is(err, ErrTenantMismatch), errors.Is(err, ErrCrossOrgReassignment), errors.Is(err, ErrEmptyOrganizationID):
		return "tenant_guard"
	case errors.Is(err, ErrBlockedURL):
		return "ssrf_blocked"
	case errors.Is(err, ErrInvalidIntegration), errors.Is(err, ErrTokenRequired):
		return "integration_guard"
	case errors.Is(err, ErrNULByte):
		return "input_hygiene"
	case errors.Is(err, ErrReadOnlyMutation):
		return "read_only"
	default:
		return "error"
	}
}
