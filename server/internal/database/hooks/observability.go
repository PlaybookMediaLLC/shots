package hooks

import (
	"context"
	"errors"
	"log/slog"
	"time"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "screenshot-studio/ent/platform"

// ObservabilityConfig configures ObservabilityHook.
type ObservabilityConfig struct {
	// SlowThreshold triggers a structured slog.Warn when a mutation exceeds this
	// duration. Zero defaults to DefaultSlowMutationThreshold (250ms). Negative
	// disables slow-mutation warning logs.
	SlowThreshold time.Duration
	// Logger overrides slog.Default() when non-nil.
	Logger *slog.Logger
	// Tracer overrides otel.Tracer("screenshot-studio/ent/platform") when non-nil.
	Tracer trace.Tracer
}

type txProvider interface {
	Tx() (*ent.Tx, error)
}

// ObservabilityHook wraps every platform Ent mutation with an OpenTelemetry
// span ("ent.mutate.platform.<Entity>.<Op>") carrying safe, secret-free
// attributes and emits a structured slog.Warn when mutation latency exceeds
// SlowThreshold. It NEVER logs raw field values, tokens, secrets, or PII.
func ObservabilityHook(cfg ObservabilityConfig) entgo.Hook {
	threshold := cfg.SlowThreshold
	if threshold == 0 {
		threshold = DefaultSlowMutationThreshold
	}
	return func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			entity := m.Type()
			opName := m.Op().String()
			inTx := isInTransaction(m)
			orgID := extractSafeOrgID(ctx, m)

			tr := cfg.Tracer
			if tr == nil {
				tr = otel.Tracer(tracerName)
			}

			attrs := []attribute.KeyValue{
				attribute.String("ent.domain", "platform"),
				attribute.String("ent.entity", entity),
				attribute.String("ent.op", opName),
				attribute.Bool("ent.in_tx", inTx),
			}
			if orgID != "" {
				attrs = append(attrs, attribute.String("ent.org_id", orgID))
			}

			spanCtx, span := tr.Start(ctx, "ent.mutate.platform."+entity+"."+opName, trace.WithAttributes(attrs...))
			defer span.End()

			start := time.Now()
			val, err := next.Mutate(spanCtx, m)
			elapsed := time.Since(start)

			var errKind string
			if err != nil {
				errKind = classifyMutationError(err)
				span.SetAttributes(attribute.String("ent.error_kind", errKind))
				span.SetStatus(codes.Error, errKind)
			}

			if threshold > 0 && elapsed >= threshold {
				logger := cfg.Logger
				if logger == nil {
					logger = slog.Default()
				}
				logAttrs := []slog.Attr{
					slog.String("ent.domain", "platform"),
					slog.String("ent.entity", entity),
					slog.String("ent.op", opName),
					slog.Bool("ent.in_tx", inTx),
					slog.Int64("duration_ms", elapsed.Milliseconds()),
					slog.Int("field_count", len(m.Fields())),
				}
				if orgID != "" {
					logAttrs = append(logAttrs, slog.String("ent.org_id", orgID))
				}
				if errKind != "" {
					logAttrs = append(logAttrs, slog.String("ent.error_kind", errKind))
				}
				logger.LogAttrs(spanCtx, slog.LevelWarn, "slow ent mutation", logAttrs...)
			}

			return val, err
		})
	}
}

func isInTransaction(m entgo.Mutation) bool {
	tp, ok := m.(txProvider)
	if !ok {
		return false
	}
	tx, err := tp.Tx()
	return err == nil && tx != nil
}

func extractSafeOrgID(ctx context.Context, m entgo.Mutation) string {
	if viewer, ok := tenantctx.FromContext(ctx); ok && viewer.IsTenant() && viewer.OrganizationID() != "" {
		return viewer.OrganizationID()
	}
	if spec, ok := TenantScopeForEntity(m.Type()); ok {
		if orgID, found := readTenantIDFromMutation(m, spec); found {
			return orgID
		}
	}
	return ""
}

// classifyMutationError maps errors to safe, low-cardinality diagnostic kinds
// without exposing raw field values, secrets, or SQL parameters.
func classifyMutationError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrTenantBoundary):
		return "tenant_boundary"
	case errors.Is(err, ErrImmutableMutation):
		return "immutable"
	case errors.Is(err, ErrIllegalStateTransition), errors.Is(err, ErrArchivedCampaignImmutable):
		return "state_transition"
	case errors.Is(err, ErrUnsafeOutboundURL):
		return "unsafe_outbound_url"
	case errors.Is(err, ErrMissingEncryptedSecret):
		return "missing_secret"
	case errors.Is(err, ErrInvalidInput):
		return "invalid_input"
	case errors.Is(err, ErrVersionConflict):
		return "version_conflict"
	case errors.Is(err, ErrReadOnlyMode):
		return "read_only"
	case errors.Is(err, ErrAuditRequiresTx), errors.Is(err, ErrOutboxRequiresTx):
		return "tx_required"
	case ent.IsNotFound(err):
		return "not_found"
	case ent.IsConstraintError(err):
		return "constraint"
	case ent.IsValidationError(err):
		return "validation"
	case ent.IsNotSingular(err):
		return "not_singular"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	default:
		return "internal"
	}
}
