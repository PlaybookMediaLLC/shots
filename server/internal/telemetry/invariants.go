package telemetry

import (
	"context"
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

var (
	invariantOnce             sync.Once
	maintenanceRunsCounter    metric.Int64Counter
	maintenanceDurationHist   metric.Float64Histogram
	unknownDeliveryCounter    metric.Int64Counter
	quotaRefundFailedCounter  metric.Int64Counter
	tenantInvariantViolations metric.Int64Counter
)

func initInvariantMetrics() {
	invariantOnce.Do(func() {
		meter := otel.Meter("screenshot-studio/invariants")
		maintenanceRunsCounter, _ = meter.Int64Counter(
			"shots.maintenance.job.runs",
			metric.WithDescription("Total maintenance scheduler job executions by job and outcome"),
		)
		maintenanceDurationHist, _ = meter.Float64Histogram(
			"shots.maintenance.job.duration",
			metric.WithUnit("s"),
			metric.WithDescription("Duration of maintenance scheduler job executions in seconds"),
		)
		unknownDeliveryCounter, _ = meter.Int64Counter(
			"shots.publishing.unknown_delivery",
			metric.WithDescription("Posts transitioned to UNKNOWN_DELIVERY after ambiguous provider submission"),
		)
		quotaRefundFailedCounter, _ = meter.Int64Counter(
			"shots.quota.refund_failed",
			metric.WithDescription("Monthly quota refund attempts that failed against Redis"),
		)
		tenantInvariantViolations, _ = meter.Int64Counter(
			"shots.security.tenant_invariant_violation",
			metric.WithDescription("Blocked or detected cross-tenant or unscoped data-layer invariant violations"),
		)
	})
}

// RecordMaintenanceJob records a single maintenance scheduler execution's outcome and duration.
func RecordMaintenanceJob(ctx context.Context, job, outcome string, durationSeconds float64) {
	initInvariantMetrics()
	attrs := metric.WithAttributes(
		attribute.String("maintenance.job", job),
		attribute.String("maintenance.outcome", outcome),
	)
	if maintenanceRunsCounter != nil {
		maintenanceRunsCounter.Add(ctx, 1, attrs)
	}
	if maintenanceDurationHist != nil {
		maintenanceDurationHist.Record(ctx, durationSeconds, attrs)
	}
}

// RecordUnknownDelivery increments the UNKNOWN_DELIVERY invariant counter.
func RecordUnknownDelivery(ctx context.Context, provider string) {
	initInvariantMetrics()
	if unknownDeliveryCounter != nil {
		unknownDeliveryCounter.Add(ctx, 1, metric.WithAttributes(attribute.String("provider", provider)))
	}
}

// RecordQuotaRefundFailed increments the failed quota refund counter.
func RecordQuotaRefundFailed(ctx context.Context, quotaName string) {
	initInvariantMetrics()
	if quotaRefundFailedCounter != nil {
		quotaRefundFailedCounter.Add(ctx, 1, metric.WithAttributes(attribute.String("quota", quotaName)))
	}
}

// RecordTenantInvariantViolation increments the tenant isolation invariant violation counter.
func RecordTenantInvariantViolation(ctx context.Context, entity, reason string) {
	initInvariantMetrics()
	if tenantInvariantViolations != nil {
		tenantInvariantViolations.Add(ctx, 1, metric.WithAttributes(
			attribute.String("entity", entity),
			attribute.String("reason", reason),
		))
	}
}
