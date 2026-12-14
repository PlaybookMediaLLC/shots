package database

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	entgo "entgo.io/ent"
	"entgo.io/ent/dialect"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeDriver struct {
	mu           sync.Mutex
	beginCalls   int
	lastOpts     *stdsql.TxOptions
	beginErr     error
	nextTx       func() *fakeTx
	executedSQLs []string
}

func (d *fakeDriver) Exec(_ context.Context, query string, _, _ any) error {
	d.mu.Lock()
	d.executedSQLs = append(d.executedSQLs, query)
	d.mu.Unlock()
	return nil
}

func (d *fakeDriver) Query(_ context.Context, query string, _, _ any) error {
	d.mu.Lock()
	d.executedSQLs = append(d.executedSQLs, query)
	d.mu.Unlock()
	return nil
}

func (d *fakeDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	return d.BeginTx(ctx, nil)
}

func (d *fakeDriver) BeginTx(_ context.Context, opts *stdsql.TxOptions) (dialect.Tx, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.beginCalls++
	d.lastOpts = opts
	if d.beginErr != nil {
		return nil, d.beginErr
	}
	if d.nextTx != nil {
		return d.nextTx(), nil
	}
	return &fakeTx{driver: d}, nil
}

func (d *fakeDriver) Close() error    { return nil }
func (d *fakeDriver) Dialect() string { return dialect.Postgres }

type fakeTx struct {
	driver      *fakeDriver
	mu          sync.Mutex
	committed   int
	rolledBack  int
	commitErr   error
	rollbackErr error
	execErr     error
	execSQLs    []string
}

func (t *fakeTx) Exec(_ context.Context, query string, _, _ any) error {
	t.mu.Lock()
	t.execSQLs = append(t.execSQLs, query)
	err := t.execErr
	t.mu.Unlock()
	if t.driver != nil {
		t.driver.mu.Lock()
		t.driver.executedSQLs = append(t.driver.executedSQLs, query)
		t.driver.mu.Unlock()
	}
	return err
}

func (t *fakeTx) Query(_ context.Context, _ string, _, _ any) error { return nil }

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

func TestWithTxCommitAndOptions(t *testing.T) {
	var createdTx *fakeTx
	drv := &fakeDriver{
		nextTx: func() *fakeTx {
			createdTx = &fakeTx{}
			return createdTx
		},
	}
	client := NewClient(drv)

	opts := &stdsql.TxOptions{Isolation: stdsql.LevelSerializable, ReadOnly: true}
	var ran bool
	err := WithTxOptions(context.Background(), client, opts, func(tx *ent.Tx) error {
		ran = true
		if tx == nil {
			t.Fatal("expected non-nil tx")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WithTxOptions failed: %v", err)
	}
	if !ran {
		t.Fatal("callback did not run")
	}
	if drv.lastOpts != opts {
		t.Fatalf("TxOptions not forwarded: got %+v, want %+v", drv.lastOpts, opts)
	}
	if createdTx.committed != 1 || createdTx.rolledBack != 0 {
		t.Fatalf("expected 1 commit and 0 rollbacks, got commit=%d rollback=%d", createdTx.committed, createdTx.rolledBack)
	}
}

func TestWithTxValidationErrors(t *testing.T) {
	client := NewClient(&fakeDriver{})
	if err := WithTx(context.Background(), nil, func(*ent.Tx) error { return nil }); !errors.Is(err, ErrNilClient) {
		t.Fatalf("expected ErrNilClient, got %v", err)
	}
	if err := WithTx(context.Background(), client, nil); !errors.Is(err, ErrNilTxFunc) {
		t.Fatalf("expected ErrNilTxFunc, got %v", err)
	}
}

func TestWithTxRollbackAndErrorJoin(t *testing.T) {
	opErr := errors.New("domain write failed")
	rbErr := errors.New("connection reset during rollback")

	ftx := &fakeTx{rollbackErr: rbErr}
	drv := &fakeDriver{nextTx: func() *fakeTx { return ftx }}
	client := NewClient(drv)

	err := WithTx(context.Background(), client, func(tx *ent.Tx) error {
		return opErr
	})
	if !errors.Is(err, opErr) {
		t.Fatalf("expected original error preserved, got %v", err)
	}
	if !errors.Is(err, rbErr) {
		t.Fatalf("expected rollback error joined, got %v", err)
	}
	if ftx.rolledBack != 1 || ftx.committed != 0 {
		t.Fatalf("expected 1 rollback and 0 commits, got rollback=%d commit=%d", ftx.rolledBack, ftx.committed)
	}
}

func TestWithTxPanicSafeRollbackAndAfterRollbackRuns(t *testing.T) {
	ftx := &fakeTx{}
	drv := &fakeDriver{nextTx: func() *fakeTx { return ftx }}
	client := NewClient(drv)

	afterCommitCalled := false
	afterRollbackCalled := false

	var recovered any
	func() {
		defer func() {
			recovered = recover()
		}()
		_ = WithTx(context.Background(), client, func(tx *ent.Tx) error {
			AfterCommit(tx, func(context.Context) error {
				afterCommitCalled = true
				return nil
			})
			AfterRollback(tx, func(context.Context) error {
				afterRollbackCalled = true
				return nil
			})
			panic("unexpected invariant panic")
		})
	}()

	if recovered != "unexpected invariant panic" {
		t.Fatalf("expected panic re-thrown verbatim, got %v", recovered)
	}
	if ftx.rolledBack != 1 || ftx.committed != 0 {
		t.Fatalf("expected panic to trigger exactly 1 rollback and 0 commits, got rollback=%d commit=%d", ftx.rolledBack, ftx.committed)
	}
	if afterCommitCalled {
		t.Fatal("AfterCommit must not run when transaction panics")
	}
	if !afterRollbackCalled {
		t.Fatal("AfterRollback must run when transaction panics")
	}
}

func TestAfterCommitAndAfterRollbackHooks(t *testing.T) {
	t.Run("AfterCommit runs only after successful commit", func(t *testing.T) {
		ftx := &fakeTx{}
		client := NewClient(&fakeDriver{nextTx: func() *fakeTx { return ftx }})

		var events []string
		err := WithTx(context.Background(), client, func(tx *ent.Tx) error {
			AfterCommit(tx, func(context.Context) error {
				if ftx.committed != 1 {
					t.Fatalf("AfterCommit ran before DB commit (committed=%d)", ftx.committed)
				}
				events = append(events, "after-commit")
				return nil
			})
			AfterRollback(tx, func(context.Context) error {
				events = append(events, "after-rollback")
				return nil
			})
			events = append(events, "body")
			return nil
		})
		if err != nil {
			t.Fatalf("WithTx failed: %v", err)
		}
		if len(events) != 2 || events[0] != "body" || events[1] != "after-commit" {
			t.Fatalf("unexpected event order: %v", events)
		}
	})

	t.Run("AfterCommit skipped when DB commit fails", func(t *testing.T) {
		commitErr := errors.New("commit rejected")
		ftx := &fakeTx{commitErr: commitErr}
		client := NewClient(&fakeDriver{nextTx: func() *fakeTx { return ftx }})

		called := false
		err := WithTx(context.Background(), client, func(tx *ent.Tx) error {
			AfterCommit(tx, func(context.Context) error {
				called = true
				return nil
			})
			return nil
		})
		if !errors.Is(err, commitErr) {
			t.Fatalf("expected commitErr, got %v", err)
		}
		if called {
			t.Fatal("AfterCommit must not run when DB commit fails")
		}
	})

	t.Run("AfterRollback runs on error and joins hook error", func(t *testing.T) {
		opErr := errors.New("write error")
		hookErr := errors.New("refund cleanup error")
		ftx := &fakeTx{}
		client := NewClient(&fakeDriver{nextTx: func() *fakeTx { return ftx }})

		var rollbackRan bool
		err := WithTx(context.Background(), client, func(tx *ent.Tx) error {
			AfterCommit(tx, func(context.Context) error {
				t.Fatal("AfterCommit must not run on error")
				return nil
			})
			AfterRollback(tx, func(context.Context) error {
				rollbackRan = true
				return hookErr
			})
			return opErr
		})
		if !rollbackRan {
			t.Fatal("expected AfterRollback to run")
		}
		if !errors.Is(err, opErr) || !errors.Is(err, hookErr) {
			t.Fatalf("expected joined opErr and hookErr, got %v", err)
		}
	})
}

func TestWithinTxReentrancyAndClientFromContext(t *testing.T) {
	drv := &fakeDriver{}
	client := NewClient(drv)

	if got := ClientFromContext(context.Background(), client); got != client {
		t.Fatal("ClientFromContext without tx should return fallback client")
	}

	err := WithinTx(context.Background(), client, func(ctx context.Context, outer *ent.Tx) error {
		if got, ok := TxFromContext(ctx); !ok || got != outer {
			t.Fatal("TxFromContext did not return outer tx")
		}
		if got := ClientFromContext(ctx, client); got != outer.Client() {
			t.Fatal("ClientFromContext did not return tx.Client()")
		}

		// Nested WithinTx must reuse outer tx instead of opening a second DB transaction.
		if err := WithinTx(ctx, client, func(innerCtx context.Context, inner *ent.Tx) error {
			if inner != outer {
				t.Fatal("nested WithinTx opened a new tx instead of reusing outer tx")
			}
			// Nested WithinTxOptions with explicit non-nil opts must fail closed.
			if optErr := WithinTxOptions(innerCtx, client, &stdsql.TxOptions{ReadOnly: true}, func(context.Context, *ent.Tx) error {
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
		t.Fatalf("WithinTx failed: %v", err)
	}
	if drv.beginCalls != 1 {
		t.Fatalf("expected exactly 1 BeginTx call for nested WithinTx, got %d", drv.beginCalls)
	}
}

func TestSetLocalTimeoutsEmitSetLocalAndValidateBounds(t *testing.T) {
	ftx := &fakeTx{}
	client := NewClient(&fakeDriver{nextTx: func() *fakeTx { return ftx }})

	if err := SetLocalLockTimeout(context.Background(), nil, time.Second); !errors.Is(err, ErrNilTx) {
		t.Fatalf("expected ErrNilTx, got %v", err)
	}

	err := WithTx(context.Background(), client, func(tx *ent.Tx) error {
		if err := SetLocalLockTimeout(context.Background(), tx, 0); !errors.Is(err, ErrInvalidTimeout) {
			t.Fatalf("expected ErrInvalidTimeout for 0, got %v", err)
		}
		if err := SetLocalStatementTimeout(context.Background(), tx, -5*time.Second); !errors.Is(err, ErrInvalidTimeout) {
			t.Fatalf("expected ErrInvalidTimeout for negative, got %v", err)
		}
		// Sub-millisecond positive values must clamp to 1ms, never 0.
		if err := SetLocalLockTimeout(context.Background(), tx, 200*time.Microsecond); err != nil {
			return err
		}
		if err := SetLocalLockTimeout(context.Background(), tx, 2500*time.Millisecond); err != nil {
			return err
		}
		if err := SetLocalStatementTimeout(context.Background(), tx, 15*time.Second); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WithTx failed: %v", err)
	}

	want := []string{
		"SET LOCAL lock_timeout = 1",
		"SET LOCAL lock_timeout = 2500",
		"SET LOCAL statement_timeout = 15000",
	}
	if len(ftx.execSQLs) != len(want) {
		t.Fatalf("got SQLs %v, want %v", ftx.execSQLs, want)
	}
	for i := range want {
		if ftx.execSQLs[i] != want[i] {
			t.Fatalf("SQL[%d] = %q, want %q", i, ftx.execSQLs[i], want[i])
		}
	}
}

func TestWithRetryableTxRetriesOnly40001And40P01(t *testing.T) {
	t.Run("retries 40001 and 40P01 then succeeds", func(t *testing.T) {
		drv := &fakeDriver{}
		client := NewClient(drv)

		attempts := 0
		err := WithRetryableTx(
			context.Background(),
			client,
			&stdsql.TxOptions{Isolation: stdsql.LevelSerializable},
			func(tx *ent.Tx) error {
				attempts++
				switch attempts {
				case 1:
					return fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: "40001", Message: "could not serialize access"})
				case 2:
					return &pgconn.PgError{Code: "40P01", Message: "deadlock detected"}
				default:
					return nil
				}
			},
			WithMaxAttempts(4),
			WithBaseDelay(time.Millisecond),
			WithMaxDelay(5*time.Millisecond),
		)
		if err != nil {
			t.Fatalf("expected eventual success, got %v", err)
		}
		if attempts != 3 || drv.beginCalls != 3 {
			t.Fatalf("expected 3 attempts and 3 txs, got attempts=%d beginCalls=%d", attempts, drv.beginCalls)
		}
	})

	t.Run("retries 40001 returned from Commit", func(t *testing.T) {
		attempt := 0
		drv := &fakeDriver{
			nextTx: func() *fakeTx {
				attempt++
				if attempt == 1 {
					return &fakeTx{commitErr: &pgconn.PgError{Code: "40001", Message: "serialization failure on commit"}}
				}
				return &fakeTx{}
			},
		}
		client := NewClient(drv)

		err := WithRetryableTx(
			context.Background(),
			client,
			nil,
			func(tx *ent.Tx) error { return nil },
			WithMaxAttempts(3),
			WithBaseDelay(time.Millisecond),
			WithMaxDelay(2*time.Millisecond),
		)
		if err != nil {
			t.Fatalf("expected retry on commit 40001 to succeed, got %v", err)
		}
		if attempt != 2 {
			t.Fatalf("expected 2 attempts, got %d", attempt)
		}
	})

	t.Run("does not retry non-retryable PG SQLSTATE or generic errors", func(t *testing.T) {
		nonRetryable := []struct {
			name string
			err  error
		}{
			{name: "unique_violation 23505", err: &pgconn.PgError{Code: "23505", Message: "duplicate key"}},
			{name: "check_violation 23514", err: &pgconn.PgError{Code: "23514", Message: "check failed"}},
			{name: "lock_not_available 55P03", err: &pgconn.PgError{Code: "55P03", Message: "lock timeout"}},
			{name: "generic error", err: errors.New("validation failed")},
		}

		for _, tc := range nonRetryable {
			t.Run(tc.name, func(t *testing.T) {
				if IsRetryableTxError(tc.err) {
					t.Fatalf("IsRetryableTxError(%v) = true, want false", tc.err)
				}
				drv := &fakeDriver{}
				client := NewClient(drv)
				attempts := 0
				err := WithRetryableTx(
					context.Background(),
					client,
					nil,
					func(tx *ent.Tx) error {
						attempts++
						return tc.err
					},
					WithMaxAttempts(4),
					WithBaseDelay(time.Millisecond),
				)
				if !errors.Is(err, tc.err) {
					t.Fatalf("got err %v, want %v", err, tc.err)
				}
				if attempts != 1 {
					t.Fatalf("non-retryable error must not retry, got %d attempts", attempts)
				}
			})
		}
	})

	t.Run("stops after maxAttempts", func(t *testing.T) {
		drv := &fakeDriver{}
		client := NewClient(drv)
		serErr := &pgconn.PgError{Code: "40001", Message: "serialization failure"}
		attempts := 0
		err := WithRetryableTx(
			context.Background(),
			client,
			nil,
			func(tx *ent.Tx) error {
				attempts++
				return serErr
			},
			WithMaxAttempts(3),
			WithBaseDelay(time.Millisecond),
			WithMaxDelay(2*time.Millisecond),
		)
		if !errors.Is(err, serErr) {
			t.Fatalf("expected serErr, got %v", err)
		}
		if attempts != 3 {
			t.Fatalf("expected 3 attempts, got %d", attempts)
		}
	})

	t.Run("honors context cancellation during retry", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		drv := &fakeDriver{}
		client := NewClient(drv)
		attempts := 0
		err := WithRetryableTx(
			ctx,
			client,
			nil,
			func(tx *ent.Tx) error {
				attempts++
				cancel()
				return &pgconn.PgError{Code: "40P01", Message: "deadlock"}
			},
			WithMaxAttempts(5),
			WithBaseDelay(50*time.Millisecond),
		)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if attempts != 1 {
			t.Fatalf("expected 1 attempt before cancel, got %d", attempts)
		}
	})
}

func TestJitteredBackoffBounds(t *testing.T) {
	base := 10 * time.Millisecond
	maxD := 50 * time.Millisecond
	for attempt := 0; attempt < 8; attempt++ {
		for i := 0; i < 20; i++ {
			d := jitteredBackoff(attempt, base, maxD)
			if d < base/2 || d > maxD {
				t.Fatalf("attempt=%d backoff=%v out of [%v, %v]", attempt, d, base/2, maxD)
			}
		}
	}
}

func TestNewClientAppliesHooksAndInterceptors(t *testing.T) {
	sentinelHookErr := errors.New("hook intercepted")
	sentinelQueryErr := errors.New("interceptor intercepted")

	hookCalled := false
	interceptorCalled := false

	client := NewClient(
		&fakeDriver{},
		WithHooks(func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
				hookCalled = true
				return nil, sentinelHookErr
			})
		}),
		WithInterceptors(entgo.InterceptFunc(func(next entgo.Querier) entgo.Querier {
			return entgo.QuerierFunc(func(ctx context.Context, q entgo.Query) (entgo.Value, error) {
				interceptorCalled = true
				return nil, sentinelQueryErr
			})
		})),
	)

	ctx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{OrganizationID: "org_1"})
	if _, err := client.Campaign.Query().All(ctx); !errors.Is(err, sentinelQueryErr) {
		t.Fatalf("expected interceptor error, got %v", err)
	}
	if !interceptorCalled {
		t.Fatal("expected WithInterceptors interceptor to be invoked")
	}

	_, err := client.Campaign.Create().
		SetID("camp_1").
		SetOrganizationID("org_1").
		SetName("Launch").
		SetObjective("Grow").
		Save(ctx)
	if !errors.Is(err, sentinelHookErr) {
		t.Fatalf("expected hook error, got %v", err)
	}
	if !hookCalled {
		t.Fatal("expected WithHooks hook to be invoked")
	}
}
