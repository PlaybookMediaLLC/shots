package collab

import (
	"context"
	"strconv"
	"testing"
	"time"
)

func TestMemoryEpochsCountPerWorkspaceAndGlobally(t *testing.T) {
	ctx := context.Background()
	epochs := NewMemoryEpochs()
	for _, organization := range []string{"a", "a", "", "b"} {
		if err := epochs.Bump(ctx, organization); err != nil {
			t.Fatal(err)
		}
	}
	global, counts, err := epochs.Read(ctx, []string{"a", "b", "c"})
	if err != nil {
		t.Fatal(err)
	}
	if global != 1 || counts["a"] != 2 || counts["b"] != 1 || counts["c"] != 0 {
		t.Fatalf("global=%d counts=%v", global, counts)
	}
}

func TestMemoryEpochsEvictsExpiredAndCapsActiveOrgs(t *testing.T) {
	ctx := context.Background()
	epochs := NewMemoryEpochs()
	stale := time.Now().Add(-epochKeyTTL - time.Hour)
	epochs.mu.Lock()
	for i := range 4096 {
		epochs.organizations["stale-"+strconv.Itoa(i)] = memoryOrgEpoch{count: 1, updatedAt: stale}
	}
	epochs.mu.Unlock()

	if err := epochs.Bump(ctx, "fresh"); err != nil {
		t.Fatal(err)
	}
	epochs.mu.Lock()
	afterStaleSweep := len(epochs.organizations)
	epochs.mu.Unlock()
	if afterStaleSweep != 1 {
		t.Fatalf("expected 1 org after stale sweep, got %d", afterStaleSweep)
	}

	// Fill with fresh entries and ensure hard cap bumps global epoch safely.
	now := time.Now()
	epochs.mu.Lock()
	epochs.lastSweep = time.Time{}
	for i := range 4096 {
		epochs.organizations["live-"+strconv.Itoa(i)] = memoryOrgEpoch{count: 1, updatedAt: now}
	}
	epochs.mu.Unlock()

	if err := epochs.Bump(ctx, "overflow"); err != nil {
		t.Fatal(err)
	}
	global, counts, err := epochs.Read(ctx, []string{"overflow"})
	if err != nil {
		t.Fatal(err)
	}
	if global != 1 || counts["overflow"] != 1 {
		t.Fatalf("expected global=1 overflow=1 after hard-cap reset, got global=%d counts=%v", global, counts)
	}
}
