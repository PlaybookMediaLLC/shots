package database

import (
	"context"
	stdsql "database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/hooks"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/interceptors"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/jackc/pgx/v5/pgconn"
)

// fakeDriver is a lightweight in-memory dialect.Driver + BeginTx implementation
// for deterministic unit tests of transaction lifecycle, hooks, and timeouts.
type fakeDriver struct {
	mu           sync.Mutex
	beginCalls   int
	lastTxOpts   *stdsql.TxOptions
	beginErr     error
	nextTxs      []*fakeTx
	createdTxs   []*fakeTx
	execQueries  []string
	queryQueries []string
}

func (d *fakeDriver) Dialect() string { return dialect.Postgres }
func (d *fakeDriver) Close() error    { return nil }

func (d *fakeDriver) Exec(_ context.Context, query string, _, _ any) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.execQueries = append(d.execQueries, query)
	return nil
}

func (d *fakeDriver) Query(_ context.Context, query string, _, _ any) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.queryQueries = append(d.queryQueries, query)
	return nil
}

func (d *fakeDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	return d.BeginTx(ctx, nil)
}

func (d *fakeDriver) BeginTx(_ context.Context, opts *entsql.TxOptions) (dialect.Tx, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.beginCalls++
	d.lastTxOpts = opts
	if d.beginErr != nil {
		return nil, d.beginErr
	}
	var tx *fakeTx
	if len(d.nextTxs) > 0 {
		tx = d.nextTxs[0]
		d.nextTxs = d.nextTxs[1:]
	} else {
		tx = &fakeTx{}
	}
	d.createdTxs = append(d.createdTxs, tx)
	return tx, nil
}

type fakeTx struct {
	mu           sync.Mutex
	committed    int
	rolledBack   int
	commitErr    error
	rollbackErr  error
	execCtxErr   error
	execCtxCalls []string
}

func (t *fakeTx) Exec(_ context.Context, _ string, _, _ any) error  { return nil }
func (t *fakeTx) Query(_ context.Context, _ string, _, _ any) error { return nil }

func (t *fakeTx) ExecContext(_ context.Context, query string, _ ...any) (stdsql.Result, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.execCtxCalls = append(t.execCtxCalls, query)
	if t.execCtxErr != nil {
		return nil, t.execCtxErr
	}
	return fakeSQLResult{}, nil
}

func (t *fakeTx) Commit() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.committed++
	return t.commitErr
}

func (t *fakeTx) Rollback() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.rolledBack++
	return t.rollbackErr
}

type fakeSQLResult struct{}

func (fakeSQLResult) LastInsertId() (int64, error) { return 0, nil }
func (fakeSQLResult) RowsAffected() (int64, error) { return 0, nil }

type customSQLStateErr struct {
	code string
	msg  string
}

func (e customSQLStateErr) Error() string    { return e.msg }
func (e customSQLStateErr) SQLState() string { return e.code }

func TestNewClientAppliesHooksInterceptorsAndPrismaJSON(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{}
	var hookCalled bool
	var interceptorCalled bool

	hookErr := errors.New("stop in hook")
	interceptErr := errors.New("stop in interceptor")

	client := NewClient(
		drv,
		nil, // nil option must be safely ignored
		WithHooks(func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
				hookCalled = true
				return nil, hookErr
			})
		}),
		WithInterceptors(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
				interceptorCalled = true
				return nil, interceptErr
			})
		})),
	)

	sysCtx := tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{Reason: "test:social-db"})
	_, err := client.Organization.Create().SetName("Acme").Save(sysCtx)
	if !errors.Is(err, hookErr) || !hookCalled {
		t.Fatalf("expected hook to execute and return %v, got err=%v called=%v", hookErr, err, hookCalled)
	}

	_, err = client.Organization.Query().All(sysCtx)
	if !errors.Is(err, interceptErr) || !interceptorCalled {
		t.Fatalf("expected interceptor to execute and return %v, got err=%v called=%v", interceptErr, err, interceptorCalled)
	}

	// Verify prismajson template stays intact and omits sensitive fields.
	sample := &ent.Integration{
		ID:                 "int_1",
		OrganizationID:     "org_1",
		InternalID:         "ext_1",
		Name:               "X",
		ProviderIdentifier: "x",
		Type:               "social",
		Token:              "super-secret-token",
	}
	raw, err := json.Marshal(sample)
	if err != nil {
		t.Fatalf("MarshalJSON failed: %v", err)
	}
	s := string(raw)
	if !strings.Contains(s, `"organizationId":"org_1"`) {
		t.Fatalf("expected camelCase prismajson output, got %s", s)
	}
	if strings.Contains(s, "super-secret-token") || strings.Contains(s, `"token"`) {
		t.Fatalf("sensitive token leaked into prismajson: %s", s)
	}
}

func TestNewClientWiresDefaultHooksAndInterceptorsEndToEnd(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{}
	client := NewClient(drv)

	// 1. Default SSRF hook blocks private webhook URL before touching DB.
	_, err := client.Webhooks.Create().
		SetOrganizationID("soc_1").
		SetName("internal").
		SetURL("http://127.0.0.1:8080/admin").
		Save(context.Background())
	if !errors.Is(err, hooks.ErrBlockedURL) {
		t.Fatalf("expected default SSRF hook to block private webhook, got %v", err)
	}

	// 2. Default tenant guard blocks mismatched SocialOrganizationID on org_id table (Tags).
	ctxA := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		OrganizationID:       "plat_A",
		SocialOrganizationID: "soc_A",
	})
	_, err = client.Tags.Create().
		SetName("release").
		SetColor("#fff").
		SetOrgID("soc_B").
		Save(ctxA)
	if !errors.Is(err, hooks.ErrTenantMismatch) {
		t.Fatalf("expected default tenant hook to block cross-tenant Tags create, got %v", err)
	}

	// 3. Default interceptors block queries during maintenance pause and cap unbounded queries.
	pausedCtx := interceptors.WithMaintenancePaused(ctxA, "MAINTENANCE_PAUSED")
	if _, err := client.Post.Query().All(pausedCtx); !errors.Is(err, interceptors.ErrMaintenancePaused) {
		t.Fatalf("expected default ReadOnlyGuardInterceptor to block paused query, got %v", err)
	}

	// 4. DefaultClientOptions returns non-empty canonical options.
	if len(DefaultClientOptions()) == 0 {
		t.Fatal("expected DefaultClientOptions to return non-empty runtime middleware options")
	}

	// 5. WithoutDefaultMiddleware allows isolated unit tests to bypass default runtime chains.
	sentinel := errors.New("reached custom interceptor directly")
	bareClient := NewClient(&fakeDriver{},
		WithoutDefaultMiddleware(),
		WithInterceptors(ent.InterceptFunc(func(ent.Querier) ent.Querier {
			return ent.QuerierFunc(func(context.Context, ent.Query) (ent.Value, error) {
				return nil, sentinel
			})
		})),
	)
	if _, err := bareClient.Post.Query().All(pausedCtx); !errors.Is(err, sentinel) {
		t.Fatalf("expected WithoutDefaultMiddleware to bypass default maintenance guard and hit sentinel, got %v", err)
	}
}

func TestWithTxCommitAndRollbackBehavior(t *testing.T) {
	t.Parallel()

	t.Run("nil guards", func(t *testing.T) {
		t.Parallel()
		drv := &fakeDriver{}
		client := NewClient(drv)
		if err := WithTx(context.Background(), nil, func(*ent.Tx) error { return nil }); err == nil {
			t.Fatal("expected error for nil client")
		}
		if err := WithTx(context.Background(), client, nil); err == nil {
			t.Fatal("expected error for nil fn")
		}
	})

	t.Run("commits on nil error", func(t *testing.T) {
		t.Parallel()
		drv := &fakeDriver{}
		client := NewClient(drv)
		if err := WithTx(context.Background(), client, func(tx *ent.Tx) error {
			if tx == nil {
				t.Fatal("expected non-nil tx")
			}
			return nil
		}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(drv.createdTxs) != 1 || drv.createdTxs[0].committed != 1 || drv.createdTxs[0].rolledBack != 0 {
			t.Fatalf("unexpected tx counts: %+v", drv.createdTxs)
		}
	})

	t.Run("rolls back on fn error", func(t *testing.T) {
		t.Parallel()
		drv := &fakeDriver{}
		client := NewClient(drv)
		origErr := errors.New("boom")
		err := WithTx(context.Background(), client, func(*ent.Tx) error { return origErr })
		if !errors.Is(err, origErr) {
			t.Fatalf("expected %v, got %v", origErr, err)
		}
		if drv.createdTxs[0].committed != 0 || drv.createdTxs[0].rolledBack != 1 {
			t.Fatalf("expected rollback=1 commit=0, got %+v", drv.createdTxs[0])
		}
	})

	t.Run("joins rollback error without masking original error", func(t *testing.T) {
		t.Parallel()
		rbErr := errors.New("connection lost on rollback")
		drv := &fakeDriver{nextTxs: []*fakeTx{{rollbackErr: rbErr}}}
		client := NewClient(drv)
		origErr := errors.New("constraint failed")

		err := WithTx(context.Background(), client, func(*ent.Tx) error { return origErr })
		if !errors.Is(err, origErr) {
			t.Fatalf("expected joined error to match origErr, got %v", err)
		}
		if !errors.Is(err, rbErr) {
			t.Fatalf("expected joined error to match rollback error, got %v", err)
		}
	})

	t.Run("rolls back and re-panics on panic", func(t *testing.T) {
		t.Parallel()
		drv := &fakeDriver{}
		client := NewClient(drv)

		var recovered any
		func() {
			defer func() { recovered = recover() }()
			_ = WithTx(context.Background(), client, func(*ent.Tx) error {
				panic("unexpected invariant panic")
			})
		}()

		if recovered != "unexpected invariant panic" {
			t.Fatalf("expected original panic value, got %v", recovered)
		}
		if len(drv.createdTxs) != 1 || drv.createdTxs[0].rolledBack != 1 || drv.createdTxs[0].committed != 0 {
			t.Fatalf("expected rollback=1 commit=0 on panic, got %+v", drv.createdTxs[0])
		}
	})

	t.Run("returns wrapped commit error", func(t *testing.T) {
		t.Parallel()
		commitErr := errors.New("commit failed")
		drv := &fakeDriver{nextTxs: []*fakeTx{{commitErr: commitErr}}}
		client := NewClient(drv)

		err := WithTx(context.Background(), client, func(*ent.Tx) error { return nil })
		if !errors.Is(err, commitErr) {
			t.Fatalf("expected commit error, got %v", err)
		}
	})
}

func TestWithTxOptionsForwardsSQLTxOptions(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{}
	client := NewClient(drv)
	opts := &stdsql.TxOptions{
		Isolation: stdsql.LevelSerializable,
		ReadOnly:  true,
	}

	if err := WithTxOptions(context.Background(), client, opts, func(*ent.Tx) error { return nil }); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if drv.lastTxOpts == nil || drv.lastTxOpts.Isolation != stdsql.LevelSerializable || !drv.lastTxOpts.ReadOnly {
		t.Fatalf("expected serializable read-only opts, got %+v", drv.lastTxOpts)
	}
}

func TestWithinTxReusesActiveContextTransaction(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{}
	client := NewClient(drv)

	if got := ClientFromContext(context.Background(), client); got != client {
		t.Fatal("ClientFromContext without tx should return fallback client")
	}

	err := WithinTx(context.Background(), client, func(txCtx context.Context, outer *ent.Tx) error {
		got, ok := TxFromContext(txCtx)
		if !ok || got != outer {
			t.Fatalf("WithinTx did not attach outer tx to context")
		}
		if ClientFromContext(txCtx, client) == client {
			t.Fatal("ClientFromContext inside tx should return transactional client")
		}
		if err := WithinTx(txCtx, client, func(innerCtx context.Context, inner *ent.Tx) error {
			if inner != outer {
				t.Fatalf("nested WithinTx started a new tx instead of reusing outer tx")
			}
			if optErr := WithinTxOptions(innerCtx, client, &stdsql.TxOptions{ReadOnly: true}, func(context.Context, *ent.Tx) error {
				t.Fatal("nested WithinTxOptions with custom opts must not execute")
				return nil
			}); !errors.Is(optErr, ErrNestedTxWithOptions) {
				t.Fatalf("expected ErrNestedTxWithOptions, got %v", optErr)
			}
			return nil
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if drv.beginCalls != 1 {
		t.Fatalf("expected exactly 1 BeginTx call for nested WithinTx, got %d", drv.beginCalls)
	}

	// Without a tx in ctx, WithinTx starts one via WithTx.
	if err := WithinTx(context.Background(), client, func(context.Context, *ent.Tx) error { return nil }); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if drv.beginCalls != 2 {
		t.Fatalf("expected 2 total BeginTx calls, got %d", drv.beginCalls)
	}
}

func TestAfterCommitAndAfterRollbackHooks(t *testing.T) {
	t.Parallel()

	t.Run("AfterCommit runs after commit and not on rollback", func(t *testing.T) {
		t.Parallel()
		drv := &fakeDriver{}
		client := NewClient(drv)

		var committedRan, rollbackRan bool
		err := WithTx(context.Background(), client, func(tx *ent.Tx) error {
			AfterCommit(tx, func(context.Context) error {
				committedRan = true
				return nil
			})
			AfterRollback(tx, func(context.Context) error {
				rollbackRan = true
				return nil
			})
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !committedRan {
			t.Fatal("expected AfterCommit callback to run")
		}
		if rollbackRan {
			t.Fatal("did not expect AfterRollback callback to run on commit")
		}
	})

	t.Run("AfterCommit does not run when Commit fails", func(t *testing.T) {
		t.Parallel()
		commitErr := errors.New("disk full")
		drv := &fakeDriver{nextTxs: []*fakeTx{{commitErr: commitErr}}}
		client := NewClient(drv)

		var committedRan bool
		err := WithTx(context.Background(), client, func(tx *ent.Tx) error {
			AfterCommit(tx, func(context.Context) error {
				committedRan = true
				return nil
			})
			return nil
		})
		if !errors.Is(err, commitErr) {
			t.Fatalf("expected %v, got %v", commitErr, err)
		}
		if committedRan {
			t.Fatal("AfterCommit MUST NOT run when Commit fails")
		}
	})

	t.Run("AfterRollback runs on error and joins callback error", func(t *testing.T) {
		t.Parallel()
		drv := &fakeDriver{}
		client := NewClient(drv)

		origErr := errors.New("fn failed")
		cbErr := errors.New("compensation failed")
		var commitRan, rollbackRan bool

		err := WithTx(context.Background(), client, func(tx *ent.Tx) error {
			AfterCommit(tx, func(context.Context) error {
				commitRan = true
				return nil
			})
			AfterRollback(tx, func(context.Context) error {
				rollbackRan = true
				return cbErr
			})
			return origErr
		})
		if !errors.Is(err, origErr) || !errors.Is(err, cbErr) {
			t.Fatalf("expected joined error matching both origErr and cbErr, got %v", err)
		}
		if commitRan {
			t.Fatal("AfterCommit must not run on rollback")
		}
		if !rollbackRan {
			t.Fatal("AfterRollback must run on rollback")
		}
	})

	t.Run("AfterRollback runs on panic", func(t *testing.T) {
		t.Parallel()
		drv := &fakeDriver{}
		client := NewClient(drv)

		var rollbackRan bool
		func() {
			defer func() { _ = recover() }()
			_ = WithTx(context.Background(), client, func(tx *ent.Tx) error {
				AfterRollback(tx, func(context.Context) error {
					rollbackRan = true
					return nil
				})
				panic("boom")
			})
		}()
		if !rollbackRan {
			t.Fatal("expected AfterRollback to run when fn panics")
		}
	})
}

func TestSetLocalTimeouts(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{}
	client := NewClient(drv)

	err := WithTx(context.Background(), client, func(tx *ent.Tx) error {
		if err := SetLocalLockTimeout(context.Background(), tx, 2500*time.Millisecond); err != nil {
			return err
		}
		if err := SetLocalStatementTimeout(context.Background(), tx, 5*time.Second); err != nil {
			return err
		}
		// Sub-millisecond positive duration clamps to 1ms (never 0ms/infinite).
		if err := SetLocalLockTimeout(context.Background(), tx, 500*time.Microsecond); err != nil {
			return err
		}
		if err := SetLocalLockTimeout(context.Background(), tx, 0); err == nil {
			t.Fatal("expected error for zero lock timeout")
		}
		if err := SetLocalStatementTimeout(context.Background(), tx, -time.Second); err == nil {
			t.Fatal("expected error for negative statement timeout")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := SetLocalLockTimeout(context.Background(), nil, time.Second); err == nil {
		t.Fatal("expected error for nil tx")
	}

	got := drv.createdTxs[0].execCtxCalls
	want := []string{
		"SET LOCAL lock_timeout = 2500",
		"SET LOCAL statement_timeout = 5000",
		"SET LOCAL lock_timeout = 1",
	}
	if len(got) != len(want) {
		t.Fatalf("got queries %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("query[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestIsRetryableTxError(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "40001 pgconn", err: &pgconn.PgError{Code: "40001"}, want: true},
		{name: "40P01 pgconn", err: &pgconn.PgError{Code: "40P01"}, want: true},
		{name: "wrapped 40001", err: errors.Join(errors.New("outer"), &pgconn.PgError{Code: "40001"}), want: true},
		{name: "custom SQLState 40P01", err: customSQLStateErr{code: "40P01", msg: "deadlock"}, want: true},
		{name: "unique violation 23505", err: &pgconn.PgError{Code: "23505"}, want: false},
		{name: "fk violation 23503", err: &pgconn.PgError{Code: "23503"}, want: false},
		{name: "lock not available 55P03", err: &pgconn.PgError{Code: "55P03"}, want: false},
		{name: "context canceled", err: context.Canceled, want: false},
		{name: "generic error", err: errors.New("boom"), want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := IsRetryableTxError(tc.err); got != tc.want {
				t.Errorf("IsRetryableTxError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestWithRetryableTx(t *testing.T) {
	// Not parallel because we swap package-level sleepWithContext for deterministic fast tests.
	origSleep := sleepWithContext
	t.Cleanup(func() { sleepWithContext = origSleep })

	var recordedDelays []time.Duration
	sleepWithContext = func(ctx context.Context, d time.Duration) error {
		recordedDelays = append(recordedDelays, d)
		return ctx.Err()
	}

	t.Run("retries 40001 then succeeds", func(t *testing.T) {
		recordedDelays = nil
		drv := &fakeDriver{}
		client := NewClient(drv)

		attempts := 0
		err := WithRetryableTx(context.Background(), client, &RetryTxOptions{
			MaxAttempts: 3,
			BaseBackoff: 10 * time.Millisecond,
			MaxBackoff:  100 * time.Millisecond,
		}, func(*ent.Tx) error {
			attempts++
			if attempts < 3 {
				return &pgconn.PgError{Code: "40001", Message: "could not serialize access"}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("expected retry to succeed, got %v", err)
		}
		if attempts != 3 || drv.beginCalls != 3 {
			t.Fatalf("expected 3 attempts, got attempts=%d beginCalls=%d", attempts, drv.beginCalls)
		}
		if len(recordedDelays) != 2 {
			t.Fatalf("expected 2 backoff sleeps, got %d (%v)", len(recordedDelays), recordedDelays)
		}
		for _, d := range recordedDelays {
			if d < 5*time.Millisecond || d > 100*time.Millisecond {
				t.Errorf("backoff delay %v out of expected jitter bounds [5ms, 100ms]", d)
			}
		}
	})

	t.Run("retries 40P01 deadlock on Commit then succeeds", func(t *testing.T) {
		recordedDelays = nil
		drv := &fakeDriver{
			nextTxs: []*fakeTx{
				{commitErr: &pgconn.PgError{Code: "40P01", Message: "deadlock detected"}},
				{},
			},
		}
		client := NewClient(drv)

		attempts := 0
		err := WithRetryableTx(context.Background(), client, nil, func(*ent.Tx) error {
			attempts++
			return nil
		})
		if err != nil {
			t.Fatalf("expected deadlock retry to succeed, got %v", err)
		}
		if attempts != 2 {
			t.Fatalf("expected 2 attempts, got %d", attempts)
		}
	})

	t.Run("does not retry non-retryable PG error", func(t *testing.T) {
		recordedDelays = nil
		drv := &fakeDriver{}
		client := NewClient(drv)

		uniqErr := &pgconn.PgError{Code: "23505", Message: "duplicate key"}
		attempts := 0
		err := WithRetryableTx(context.Background(), client, &RetryTxOptions{MaxAttempts: 4}, func(*ent.Tx) error {
			attempts++
			return uniqErr
		})
		if !errors.Is(err, uniqErr) {
			t.Fatalf("expected %v, got %v", uniqErr, err)
		}
		if attempts != 1 {
			t.Fatalf("expected exactly 1 attempt for non-retryable error, got %d", attempts)
		}
		if len(recordedDelays) != 0 {
			t.Fatalf("expected 0 sleeps for non-retryable error, got %v", recordedDelays)
		}
	})

	t.Run("returns last retryable error when MaxAttempts exhausted", func(t *testing.T) {
		recordedDelays = nil
		drv := &fakeDriver{}
		client := NewClient(drv)

		serErr := &pgconn.PgError{Code: "40001"}
		attempts := 0
		err := WithRetryableTx(context.Background(), client, &RetryTxOptions{MaxAttempts: 2}, func(*ent.Tx) error {
			attempts++
			return serErr
		})
		if !errors.Is(err, serErr) {
			t.Fatalf("expected %v, got %v", serErr, err)
		}
		if attempts != 2 {
			t.Fatalf("expected 2 attempts, got %d", attempts)
		}
	})

	t.Run("stops immediately when context is canceled during backoff", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		sleepWithContext = func(c context.Context, _ time.Duration) error {
			cancel()
			return c.Err()
		}
		drv := &fakeDriver{}
		client := NewClient(drv)

		attempts := 0
		err := WithRetryableTx(ctx, client, &RetryTxOptions{MaxAttempts: 5}, func(*ent.Tx) error {
			attempts++
			return &pgconn.PgError{Code: "40001"}
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if attempts != 1 {
			t.Fatalf("expected 1 attempt before cancel, got %d", attempts)
		}
	})
}
