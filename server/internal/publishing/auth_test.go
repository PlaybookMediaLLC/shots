package publishing

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
)

func TestAuthorizeVerifiedAPIKeyRejectsInvalidInputs(t *testing.T) {
	repo := &Repository{}
	disabled := false
	expired := time.Now().UTC().Add(-time.Minute)
	cases := map[string]*ent.Apikey{
		"nil":         nil,
		"missing id":  {ReferenceID: "org-1"},
		"missing org": {ID: "key-1"},
		"disabled":    {ID: "key-1", ReferenceID: "org-1", Enabled: &disabled},
		"expired":     {ID: "key-1", ReferenceID: "org-1", ExpiresAt: &expired},
	}
	for name, key := range cases {
		if err := repo.AuthorizeVerifiedAPIKey(context.Background(), key); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("%s: expected ErrUnauthorized, got %v", name, err)
		}
	}
}

func TestAuthorizationMemoReplaysAPIKeyOnceAndChecksExpiry(t *testing.T) {
	client := &ent.Client{}
	repo := &Repository{client: client}
	future := time.Now().UTC().Add(time.Hour)
	key := &ent.Apikey{ID: "key-1", ReferenceID: "org-1", ExpiresAt: &future}

	memo := &AuthorizationMemo{}
	memo.apiKey.Store(&authorizedAPIKey{
		client:         client,
		organizationID: "org-1",
		keyID:          "key-1",
		key:            key,
	})
	ctx := ReplayAuthorization(context.Background(), memo)
	got, err := repo.apiKey(ctx, "org-1", "key-1")
	if err != nil || got != key {
		t.Fatalf("first replay: got=%v err=%v", got, err)
	}
	if memo.apiKey.Load() != nil {
		t.Fatal("expected one-shot Swap(nil) to consume memoized API key")
	}

	expired := time.Now().UTC().Add(-time.Second)
	expiredKey := &ent.Apikey{ID: "key-2", ReferenceID: "org-1", ExpiresAt: &expired}
	memo.apiKey.Store(&authorizedAPIKey{
		client:         client,
		organizationID: "org-1",
		keyID:          "key-2",
		key:            expiredKey,
	})
	if _, err := repo.apiKey(ctx, "org-1", "key-2"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized on expired memoized API key, got %v", err)
	}
}

func TestAuthorizationMemoReplaysSupportGrantOnceAndChecksExpiry(t *testing.T) {
	client := &ent.Client{}
	repo := &Repository{client: client}
	memo := &AuthorizationMemo{}
	memo.support.Store(&authorizedSupportGrant{
		client:         client,
		organizationID: "org-1",
		userID:         "user-1",
		grantID:        "grant-1",
		expiresAt:      time.Now().UTC().Add(time.Hour),
	})
	ctx := ReplayAuthorization(context.Background(), memo)
	if err := repo.AuthorizeSupportGrant(ctx, "org-1", "user-1", "grant-1"); err != nil {
		t.Fatalf("first support replay failed: %v", err)
	}
	if memo.support.Load() != nil {
		t.Fatal("expected one-shot Swap(nil) to consume memoized support grant")
	}

	memo.support.Store(&authorizedSupportGrant{
		client:         client,
		organizationID: "org-1",
		userID:         "user-1",
		grantID:        "grant-2",
		expiresAt:      time.Now().UTC().Add(-time.Second),
	})
	if err := repo.AuthorizeSupportGrant(ctx, "org-1", "user-1", "grant-2"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden on expired memoized support grant, got %v", err)
	}
}

// TestConcurrencyAuthorizationMemoSingleConsumer proves under -race that a
// populated AuthorizationMemo entry is claimed by strictly 1 of 32 concurrent
// goroutines via atomic Swap(nil).
func TestConcurrencyAuthorizationMemoSingleConsumer(t *testing.T) {
	client := &ent.Client{}
	repo := &Repository{client: client}
	memo := &AuthorizationMemo{}
	memo.support.Store(&authorizedSupportGrant{
		client:         client,
		organizationID: "org-1",
		userID:         "user-1",
		grantID:        "grant-race-1",
		expiresAt:      time.Now().UTC().Add(time.Hour),
	})
	ctx := ReplayAuthorization(context.Background(), memo)

	var wg sync.WaitGroup
	var winners atomic.Int64
	start := make(chan struct{})
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { _ = recover() }() // Losers fall through to uninitialized ent.Client{}.
			<-start
			if err := repo.AuthorizeSupportGrant(ctx, "org-1", "user-1", "grant-race-1"); err == nil {
				winners.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := winners.Load(); got != 1 {
		t.Fatalf("expected strictly 1 goroutine to consume memoized support grant, got %d", got)
	}
	if memo.support.Load() != nil {
		t.Fatal("memoized support grant remained populated after concurrent consumption")
	}
}
