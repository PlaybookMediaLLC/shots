package redis

import (
	"context"
	"strconv"
	"testing"
	"time"
)

func TestMemorySweepEvictsExpiredAndPreservesPersistentKeys(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()

	if err := m.Set(ctx, "persist", "keep", 0); err != nil {
		t.Fatal(err)
	}
	if err := m.Set(ctx, "fresh", "alive", time.Hour); err != nil {
		t.Fatal(err)
	}

	expired := time.Now().Add(-time.Second)
	m.mu.Lock()
	for i := range memorySweepThreshold {
		m.data["exp-"+strconv.Itoa(i)] = &entry{value: "x", expires: expired}
	}
	m.mu.Unlock()

	if err := m.Set(ctx, "trigger", "ok", time.Hour); err != nil {
		t.Fatal(err)
	}

	if got, ok, _ := m.Get(ctx, "persist"); !ok || got != "keep" {
		t.Fatalf("persistent key lost: ok=%v got=%q", ok, got)
	}
	if got, ok, _ := m.Get(ctx, "fresh"); !ok || got != "alive" {
		t.Fatalf("fresh key lost: ok=%v got=%q", ok, got)
	}
	m.mu.Lock()
	remaining := len(m.data)
	m.mu.Unlock()
	if remaining != 3 {
		t.Fatalf("expected 3 remaining entries after sweep, got %d", remaining)
	}
}

func TestMemoryCapEvictsSoonestExpiringWithoutWipingPersistentKeys(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	if err := m.Set(ctx, "persist", "keep", 0); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	m.mu.Lock()
	for i := range memoryMaxEntries {
		m.data["k-"+strconv.Itoa(i)] = &entry{
			value:   "v",
			expires: now.Add(time.Duration(i+1) * time.Second),
		}
	}
	m.mu.Unlock()

	if err := m.Set(ctx, "newest", "ok", 24*time.Hour); err != nil {
		t.Fatal(err)
	}

	if got, ok, _ := m.Get(ctx, "persist"); !ok || got != "keep" {
		t.Fatalf("persistent key wiped at cap: ok=%v got=%q", ok, got)
	}
	if got, ok, _ := m.Get(ctx, "newest"); !ok || got != "ok" {
		t.Fatalf("newest key missing after cap eviction: ok=%v got=%q", ok, got)
	}
	if _, ok, _ := m.Get(ctx, "k-0"); ok {
		t.Fatalf("expected soonest-expiring key k-0 to be evicted")
	}
	if got, ok, _ := m.Get(ctx, "k-49999"); !ok || got != "v" {
		t.Fatalf("expected furthest-expiring key k-49999 to be preserved: ok=%v got=%q", ok, got)
	}
	m.mu.Lock()
	size := len(m.data)
	m.mu.Unlock()
	if size >= memoryMaxEntries {
		t.Fatalf("expected map size below cap %d, got %d", memoryMaxEntries, size)
	}
}
