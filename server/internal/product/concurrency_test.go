package product

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/collab"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/quota"
)

type recordingMeter struct {
	mu    sync.Mutex
	total int64
	calls int
}

func (m *recordingMeter) Meter(_ context.Context, _ string, amount, limit int64) (quota.MonthlyUsage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	m.total += amount
	return quota.MonthlyUsage{Used: m.total, Reached: m.total > limit}, nil
}

// TestConcurrencySingleUseQuotaRefund verifies REG-09 / INV-05 under -race:
// 100 concurrent goroutines calling the production singleUseRefund closure used by
// ChargeMonthlyQuota decrement the meter at most ONCE, never driving the counter negative.
func TestConcurrencySingleUseQuotaRefund(t *testing.T) {
	meter := &recordingMeter{}
	cfg := NewConfiguration(nil)
	cfg.meter = meter

	now := time.Now().UTC()
	if _, err := meter.Meter(context.Background(), monthlyMeterKey(QuotaPosts, "org-1", now), 5, 10); err != nil {
		t.Fatal(err)
	}
	refund := singleUseRefund(func() { cfg.refundMonthly("org-1", QuotaPosts, 5, now) })

	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			refund()
		}()
	}
	close(start)
	wg.Wait()

	meter.mu.Lock()
	defer meter.mu.Unlock()
	if meter.total != 0 {
		t.Fatalf("expected net meter total 0 after 100 concurrent refunds, got %d (calls=%d)", meter.total, meter.calls)
	}
	if meter.calls != 2 {
		t.Fatalf("expected exactly 2 meter calls (1 charge + 1 refund), got %d", meter.calls)
	}
}

// TestConcurrencyCollabMemoryEpochs verifies collab.MemoryEpochs is race-free
// and strictly monotonic under concurrent Bump and Read calls.
func TestConcurrencyCollabMemoryEpochs(t *testing.T) {
	epochs := collab.NewMemoryEpochs()
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 40 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = epochs.Bump(ctx, "org-1")
		}()
		go func() {
			defer wg.Done()
			_, _, _ = epochs.Read(ctx, []string{"org-1"})
		}()
	}
	wg.Wait()
	_, orgs, err := epochs.Read(ctx, []string{"org-1"})
	if err != nil {
		t.Fatal(err)
	}
	if orgs["org-1"] != 40 {
		t.Fatalf("expected final epoch 40 after 40 concurrent bumps, got %d", orgs["org-1"])
	}
}
