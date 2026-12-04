package capture

import (
	"context"
	"testing"
	"time"
)

func TestRedisBrowserSemaphoreConfigAndNilFallback(t *testing.T) {
	if SharedBrowserSlotKey != "shots:browser:slots" {
		t.Fatalf("unexpected SharedBrowserSlotKey: %q", SharedBrowserSlotKey)
	}
	t.Setenv("PLATFORM_BROWSER_GLOBAL_CONCURRENCY", "")
	if got := globalBrowserLimitFromEnv(); got != 6 {
		t.Fatalf("default limit=%d, want 6", got)
	}
	t.Setenv("PLATFORM_BROWSER_GLOBAL_CONCURRENCY", "12")
	if got := globalBrowserLimitFromEnv(); got != 12 {
		t.Fatalf("env limit=%d, want 12", got)
	}
	t.Setenv("PLATFORM_BROWSER_GLOBAL_CONCURRENCY", "999")
	if got := globalBrowserLimitFromEnv(); got != 6 {
		t.Fatalf("out-of-range env should fall back to 6, got %d", got)
	}

	// Nil Redis client fails open cleanly without blocking or panicking.
	sem := NewRedisBrowserSemaphore(nil, 2)
	rel, ok, err := sem.Acquire(context.Background(), time.Minute)
	if err != nil || !ok || rel == nil {
		t.Fatalf("nil-client Acquire: ok=%v err=%v", ok, err)
	}
	rel()
}
