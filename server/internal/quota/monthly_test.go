package quota

import (
	"context"
	"errors"
	"testing"

	memorystore "github.com/ulule/limiter/v3/drivers/store/memory"
)

func TestMonthlyMeterRejectsNegativeLimit(t *testing.T) {
	meter := &MonthlyMeter{store: memorystore.NewStore()}
	if _, err := meter.Meter(context.Background(), "org-1:2026-12", 1, -1); !errors.Is(err, ErrInvalidLimit) {
		t.Fatalf("expected ErrInvalidLimit, got %v", err)
	}
}

func TestMonthlyMeterRefundClampsWithoutUnderflowAndNeverTruncates(t *testing.T) {
	meter := &MonthlyMeter{store: memorystore.NewStore()}
	ctx := context.Background()

	// 1. Over-refund clamps at 0 and does not leave a negative stored counter.
	if _, err := meter.Meter(ctx, "org-overrefund", 3, 10); err != nil {
		t.Fatalf("charge: %v", err)
	}
	usage, err := meter.Meter(ctx, "org-overrefund", -10, 10)
	if err != nil {
		t.Fatalf("over-refund: %v", err)
	}
	if usage.Used != 0 || usage.Remaining != 10 {
		t.Fatalf("expected Used=0 Remaining=10 after clamped over-refund, got %+v", usage)
	}
	// Follow-up charge of +1 must yield Used=1, proving stored counter was 0 (not -7).
	after, err := meter.Meter(ctx, "org-overrefund", 1, 10)
	if err != nil {
		t.Fatalf("follow-up charge: %v", err)
	}
	if after.Used != 1 || after.Remaining != 9 {
		t.Fatalf("expected Used=1 Remaining=9 after +1 charge, got %+v", after)
	}

	// 2. Multi-unit refund passed with small caller limit (e.g. limit=1) must not truncate to 1.
	if _, err := meter.Meter(ctx, "org-multi", 5, 10); err != nil {
		t.Fatalf("charge 5: %v", err)
	}
	if _, err := meter.Meter(ctx, "org-multi", -5, 1); err != nil {
		t.Fatalf("refund 5 with limit=1: %v", err)
	}
	peekMulti, err := meter.Meter(ctx, "org-multi", 0, 10)
	if err != nil {
		t.Fatalf("peek multi: %v", err)
	}
	if peekMulti.Used != 0 || peekMulti.Remaining != 10 {
		t.Fatalf("expected full 5-unit refund (Used=0 Remaining=10), got %+v", peekMulti)
	}

	// 3. Rejected overrun (15 against limit=10) refunded by -15 must restore counter to 0.
	if _, err := meter.Meter(ctx, "org-overrun", 15, 10); err != nil {
		t.Fatalf("charge overrun 15: %v", err)
	}
	if _, err := meter.Meter(ctx, "org-overrun", -15, 10); err != nil {
		t.Fatalf("refund overrun 15: %v", err)
	}
	peekOverrun, err := meter.Meter(ctx, "org-overrun", 0, 10)
	if err != nil {
		t.Fatalf("peek overrun: %v", err)
	}
	if peekOverrun.Used != 0 || peekOverrun.Remaining != 10 {
		t.Fatalf("expected full 15-unit overrun refund (Used=0 Remaining=10), got %+v", peekOverrun)
	}
}
