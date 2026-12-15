package database

import (
	"context"
	"crypto/rand"
	stdsql "database/sql"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// pgSQLStateSerializationFailure is PostgreSQL SQLSTATE 40001 (serialization_failure).
	pgSQLStateSerializationFailure = "40001"
	// pgSQLStateDeadlockDetected is PostgreSQL SQLSTATE 40P01 (deadlock_detected).
	pgSQLStateDeadlockDetected = "40P01"

	// DefaultRetryMaxAttempts is the default total attempts for WithRetryableTx.
	DefaultRetryMaxAttempts = 3
	// DefaultRetryBaseBackoff is the initial exponential backoff delay for WithRetryableTx.
	DefaultRetryBaseBackoff = 25 * time.Millisecond
	// DefaultRetryMaxBackoff caps exponential backoff for WithRetryableTx.
	DefaultRetryMaxBackoff = 500 * time.Millisecond
)

// Sentinel errors returned by social database transaction helpers.
var (
	ErrNestedTxWithOptions = errors.New("social database: cannot apply custom TxOptions inside an existing transaction")
)

type txContextKey struct{}

// ContextWithTx attaches an active social Ent transaction to ctx for reentrant
// helpers using TxFromContext / WithinTx / ClientFromContext.
func ContextWithTx(ctx context.Context, tx *ent.Tx) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if tx == nil {
		return ctx
	}
	return context.WithValue(ctx, txContextKey{}, tx)
}

// TxFromContext returns the active *ent.Tx attached to ctx, if present.
func TxFromContext(ctx context.Context) (*ent.Tx, bool) {
	if ctx == nil {
		return nil, false
	}
	tx, ok := ctx.Value(txContextKey{}).(*ent.Tx)
	return tx, ok && tx != nil
}

// ClientFromContext returns tx.Client() when an active transaction is present
// in ctx, or fallback otherwise. Using ClientFromContext prevents two-connection
// pool deadlocks inside transactions.
func ClientFromContext(ctx context.Context, fallback *ent.Client) *ent.Client {
	if tx, ok := TxFromContext(ctx); ok {
		return tx.Client()
	}
	return fallback
}

// WithinTx executes fn inside the active transaction bound to ctx when present;
// otherwise starts a new transaction via WithTx and attaches it to the context
// passed to fn so nested WithinTx / ClientFromContext calls reuse the same
// transaction without opening a second pool connection.
func WithinTx(ctx context.Context, client *ent.Client, fn func(ctx context.Context, tx *ent.Tx) error) error {
	return WithinTxOptions(ctx, client, nil, fn)
}

// WithinTxOptions is the options-aware reentrant counterpart to WithinTx.
// If ctx already carries an active transaction and opts is nil, it reuses that
// transaction; if opts is non-nil while already inside a transaction, it fails
// closed with ErrNestedTxWithOptions so isolation/read-only guarantees are not
// silently dropped.
func WithinTxOptions(ctx context.Context, client *ent.Client, opts *stdsql.TxOptions, fn func(ctx context.Context, tx *ent.Tx) error) error {
	if fn == nil {
		return errors.New("social database: nil transaction function")
	}
	if existing, ok := TxFromContext(ctx); ok {
		if opts != nil {
			return ErrNestedTxWithOptions
		}
		return fn(ctx, existing)
	}
	return WithTxOptions(ctx, client, opts, func(tx *ent.Tx) error {
		return fn(ContextWithTx(ctx, tx), tx)
	})
}

// WithTx executes fn within a social Ent transaction using default options.
// It guarantees rollback on error or panic (re-panicking after rollback) and
// joins any rollback error with the original error via errors.Join.
func WithTx(ctx context.Context, client *ent.Client, fn func(tx *ent.Tx) error) error {
	return WithTxOptions(ctx, client, nil, fn)
}

// WithTxOptions executes fn within a social Ent transaction configured with opts
// (such as &sql.TxOptions{ReadOnly: true} or sql.LevelSerializable).
// It guarantees rollback on error or panic (re-panicking after rollback) and
// preserves both the original error and any rollback failure via errors.Join.
func WithTxOptions(ctx context.Context, client *ent.Client, opts *stdsql.TxOptions, fn func(tx *ent.Tx) error) error {
	if client == nil {
		return errors.New("social database: nil ent client")
	}
	if fn == nil {
		return errors.New("social database: nil transaction function")
	}

	var (
		tx  *ent.Tx
		err error
	)
	if opts == nil {
		tx, err = client.Tx(ctx)
	} else {
		tx, err = client.BeginTx(ctx, opts)
	}
	if err != nil {
		return err
	}

	committed := false
	defer func() {
		if p := recover(); p != nil {
			if !committed {
				_ = tx.Rollback()
			}
			panic(p)
		}
	}()

	if err := fn(tx); err != nil {
		if rerr := tx.Rollback(); rerr != nil {
			return errors.Join(err, fmt.Errorf("rollback tx: %w", rerr))
		}
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	committed = true
	return nil
}

// AfterCommit registers fn to run strictly after tx successfully commits.
// If Commit fails, fn is never invoked. Wraps Ent's tx.OnCommit middleware.
func AfterCommit(tx *ent.Tx, fn func(context.Context) error) {
	if tx == nil || fn == nil {
		return
	}
	tx.OnCommit(func(next ent.Committer) ent.Committer {
		return ent.CommitFunc(func(ctx context.Context, tx *ent.Tx) error {
			if err := next.Commit(ctx, tx); err != nil {
				return err
			}
			return fn(ctx)
		})
	})
}

// AfterRollback registers fn to run after tx rolls back. Even if the underlying
// rollback returns an error, fn is invoked and both errors are combined via
// errors.Join. Wraps Ent's tx.OnRollback middleware.
func AfterRollback(tx *ent.Tx, fn func(context.Context) error) {
	if tx == nil || fn == nil {
		return
	}
	tx.OnRollback(func(next ent.Rollbacker) ent.Rollbacker {
		return ent.RollbackFunc(func(ctx context.Context, tx *ent.Tx) error {
			rerr := next.Rollback(ctx, tx)
			cbErr := fn(ctx)
			return errors.Join(rerr, cbErr)
		})
	})
}

// SetLocalLockTimeout sets PostgreSQL lock_timeout for the current transaction
// using SET LOCAL, which is safe under PgBouncer transaction pooling.
func SetLocalLockTimeout(ctx context.Context, tx *ent.Tx, d time.Duration) error {
	return setLocalTimeout(ctx, tx, "lock_timeout", d)
}

// SetLocalStatementTimeout sets PostgreSQL statement_timeout for the current
// transaction using SET LOCAL, which is safe under PgBouncer transaction pooling.
func SetLocalStatementTimeout(ctx context.Context, tx *ent.Tx, d time.Duration) error {
	return setLocalTimeout(ctx, tx, "statement_timeout", d)
}

func setLocalTimeout(ctx context.Context, tx *ent.Tx, setting string, d time.Duration) error {
	if tx == nil {
		return errors.New("social database: nil transaction")
	}
	if d <= 0 {
		return fmt.Errorf("social database: %s duration must be positive, got %s", setting, d)
	}
	ms := max(int64(1), d.Milliseconds())
	query := "SET LOCAL " + setting + " = " + strconv.FormatInt(ms, 10)
	if _, err := tx.ExecContext(ctx, query); err != nil {
		return fmt.Errorf("social database: set local %s: %w", setting, err)
	}
	return nil
}

// RetryTxOptions configures WithRetryableTx.
//
// WARNING (ADR-0008 / INV-07): WithRetryableTx MUST ONLY wrap pure, idempotent
// database transactions. NEVER invoke external social/provider HTTP calls or
// non-idempotent side effects inside fn.
type RetryTxOptions struct {
	TxOptions   *stdsql.TxOptions
	MaxAttempts int
	BaseBackoff time.Duration
	MaxBackoff  time.Duration
}

// IsRetryableTxError reports whether err is a transient PostgreSQL transaction
// conflict safe to retry for pure DB-only idempotent operations:
//   - 40001 (serialization_failure)
//   - 40P01 (deadlock_detected)
func IsRetryableTxError(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return isRetryableSQLState(pgErr.Code)
	}
	var sqlStater interface{ SQLState() string }
	if errors.As(err, &sqlStater) {
		return isRetryableSQLState(sqlStater.SQLState())
	}
	return false
}

func isRetryableSQLState(code string) bool {
	return code == pgSQLStateSerializationFailure || code == pgSQLStateDeadlockDetected
}

// WithRetryableTx executes fn in a transaction and retries ONLY on transient
// PostgreSQL serialization failures (SQLSTATE 40001) and deadlocks (SQLSTATE
// 40P01) with bounded jittered exponential backoff.
//
// WARNING (ADR-0008 / INV-07): fn MUST be a pure, idempotent database
// transaction with zero external provider/HTTP side effects.
func WithRetryableTx(ctx context.Context, client *ent.Client, opts *RetryTxOptions, fn func(tx *ent.Tx) error) error {
	if client == nil {
		return errors.New("social database: nil ent client")
	}
	if fn == nil {
		return errors.New("social database: nil transaction function")
	}

	maxAttempts := DefaultRetryMaxAttempts
	baseBackoff := DefaultRetryBaseBackoff
	maxBackoff := DefaultRetryMaxBackoff
	var txOpts *stdsql.TxOptions
	if opts != nil {
		txOpts = opts.TxOptions
		if opts.MaxAttempts > 0 {
			maxAttempts = opts.MaxAttempts
		}
		if opts.BaseBackoff > 0 {
			baseBackoff = opts.BaseBackoff
		}
		if opts.MaxBackoff > 0 {
			maxBackoff = opts.MaxBackoff
		}
	}
	if maxBackoff < baseBackoff {
		maxBackoff = baseBackoff
	}

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := WithTxOptions(ctx, client, txOpts, fn)
		if err == nil {
			return nil
		}
		lastErr = err
		if !IsRetryableTxError(err) || attempt == maxAttempts {
			return err
		}
		delay := jitteredBackoff(attempt, baseBackoff, maxBackoff)
		if sleepErr := sleepWithContext(ctx, delay); sleepErr != nil {
			return sleepErr
		}
	}
	return lastErr
}

func jitteredBackoff(attempt int, base, maxDelay time.Duration) time.Duration {
	delay := base
	for i := 1; i < attempt; i++ {
		if delay >= maxDelay/2 {
			delay = maxDelay
			break
		}
		delay *= 2
	}
	if delay > maxDelay {
		delay = maxDelay
	}
	// Equal jitter in [delay/2, delay] using crypto/rand.
	half := delay / 2
	if half <= 0 {
		return delay
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(half)+1))
	if err != nil {
		return delay
	}
	return half + time.Duration(n.Int64())
}

// sleepWithContext waits for d or returns ctx.Err() if ctx is canceled first.
// Package variable to allow deterministic unit tests without real wall sleeps.
var sleepWithContext = func(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
