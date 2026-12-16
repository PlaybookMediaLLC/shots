package database

import (
	"context"
	"crypto/rand"
	stdsql "database/sql"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/jackc/pgx/v5/pgconn"
)

// PostgreSQL transient concurrency SQLSTATE codes eligible for retry inside
// WithRetryableTx (strictly for pure, idempotent DB-only transactions).
const (
	pgSQLStateSerializationFailure = "40001"
	pgSQLStateDeadlockDetected     = "40P01"
)

// Sentinel errors returned by transaction helpers.
var (
	ErrNilClient           = errors.New("database: nil ent client")
	ErrNilTx               = errors.New("database: nil ent transaction")
	ErrNilTxFunc           = errors.New("database: nil transaction callback")
	ErrInvalidTimeout      = errors.New("database: timeout duration must be positive")
	ErrNestedTxWithOptions = errors.New("database: cannot apply custom TxOptions inside an existing transaction")
)

type txContextKey struct{}

// ContextWithTx attaches an active *ent.Tx to ctx so reentrant helpers
// (WithinTx, ClientFromContext) reuse the open transaction instead of checking
// out a second connection from the pool.
func ContextWithTx(ctx context.Context, tx *ent.Tx) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, txContextKey{}, tx)
}

// TxFromContext extracts an active *ent.Tx attached to ctx, if any.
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

// WithTx executes fn inside a new database transaction with default options.
// It guarantees rollback on both returned errors (joining any rollback error
// via errors.Join) and panics (recovering, rolling back, and re-panicking).
func WithTx(ctx context.Context, client *ent.Client, fn func(tx *ent.Tx) error) error {
	return WithTxOptions(ctx, client, nil, fn)
}

// WithTxOptions executes fn inside a new database transaction configured with
// opts (such as ReadOnly or sql.LevelRepeatableRead / sql.LevelSerializable).
// It guarantees panic-safe rollback and joins rollback errors via errors.Join
// without masking the original callback error.
func WithTxOptions(ctx context.Context, client *ent.Client, opts *stdsql.TxOptions, fn func(tx *ent.Tx) error) error {
	if client == nil {
		return ErrNilClient
	}
	if fn == nil {
		return ErrNilTxFunc
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var (
		tx  *ent.Tx
		err error
	)
	if opts != nil {
		tx, err = client.BeginTx(ctx, opts)
	} else {
		tx, err = client.Tx(ctx)
	}
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}

	committed := false
	defer func() {
		if r := recover(); r != nil {
			if !committed {
				_ = tx.Rollback()
			}
			panic(r)
		}
	}()

	if err := fn(tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			return errors.Join(err, fmt.Errorf("rollback tx: %w", rbErr))
		}
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	committed = true
	return nil
}

// WithinTx executes fn inside the active transaction on ctx if one exists, or
// opens a new transaction via WithTx and attaches it to the context passed to
// fn. When reusing an outer transaction, commit/rollback remain owned by the
// outermost caller.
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
		return ErrNilTxFunc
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

// AfterCommit registers fn to run via tx.OnCommit strictly after the database
// transaction commits successfully. If the transaction rolls back or fails to
// commit, fn is never invoked.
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

// AfterRollback registers fn to run via tx.OnRollback after the database
// transaction rolls back (whether triggered by a returned error or a panic).
// Any error returned by fn is joined with the rollback error via errors.Join.
func AfterRollback(tx *ent.Tx, fn func(context.Context) error) {
	if tx == nil || fn == nil {
		return
	}
	tx.OnRollback(func(next ent.Rollbacker) ent.Rollbacker {
		return ent.RollbackFunc(func(ctx context.Context, tx *ent.Tx) error {
			rbErr := next.Rollback(ctx, tx)
			cbErr := fn(ctx)
			return errors.Join(rbErr, cbErr)
		})
	})
}

// SetLocalLockTimeout sets PostgreSQL lock_timeout for the current transaction
// only using SET LOCAL (safe under PgBouncer DB_POOLER_MODE=transaction).
// Sub-millisecond positive durations are clamped to 1ms so Postgres never
// receives 0 (which disables timeouts).
func SetLocalLockTimeout(ctx context.Context, tx *ent.Tx, d time.Duration) error {
	return setLocalTimeout(ctx, tx, "lock_timeout", d)
}

// SetLocalStatementTimeout sets PostgreSQL statement_timeout for the current
// transaction only using SET LOCAL (safe under PgBouncer
// DB_POOLER_MODE=transaction). Sub-millisecond positive durations are clamped
// to 1ms so Postgres never receives 0 (which disables timeouts).
func SetLocalStatementTimeout(ctx context.Context, tx *ent.Tx, d time.Duration) error {
	return setLocalTimeout(ctx, tx, "statement_timeout", d)
}

func setLocalTimeout(ctx context.Context, tx *ent.Tx, setting string, d time.Duration) error {
	if tx == nil {
		return ErrNilTx
	}
	if d <= 0 {
		return ErrInvalidTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ms := max(int64(1), d.Milliseconds())
	stmt := fmt.Sprintf("SET LOCAL %s = %d", setting, ms)
	if _, err := tx.PlatformExec(ctx, stmt); err != nil {
		return fmt.Errorf("set local %s: %w", setting, err)
	}
	return nil
}

// IsRetryableTxError reports whether err (or any wrapped error in its chain) is
// a transient PostgreSQL serialization failure (SQLSTATE 40001) or deadlock
// detected error (SQLSTATE 40P01).
func IsRetryableTxError(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr == nil {
		return false
	}
	return pgErr.Code == pgSQLStateSerializationFailure || pgErr.Code == pgSQLStateDeadlockDetected
}

// RetryOption configures bounded jittered retries for WithRetryableTx.
type RetryOption func(*retryConfig)

type retryConfig struct {
	maxAttempts int
	baseDelay   time.Duration
	maxDelay    time.Duration
	sleepFn     func(context.Context, time.Duration) error
}

func defaultRetryConfig() retryConfig {
	return retryConfig{
		maxAttempts: 4,
		baseDelay:   20 * time.Millisecond,
		maxDelay:    250 * time.Millisecond,
		sleepFn:     sleepWithContext,
	}
}

// WithMaxAttempts sets the maximum number of total attempts (>= 1) for
// WithRetryableTx. Non-positive values are ignored.
func WithMaxAttempts(n int) RetryOption {
	return func(c *retryConfig) {
		if n >= 1 {
			c.maxAttempts = n
		}
	}
}

// WithBaseDelay sets the initial backoff delay for WithRetryableTx.
// Non-positive values are ignored.
func WithBaseDelay(d time.Duration) RetryOption {
	return func(c *retryConfig) {
		if d > 0 {
			c.baseDelay = d
		}
	}
}

// WithMaxDelay sets the maximum capped backoff delay for WithRetryableTx.
// Non-positive values are ignored.
func WithMaxDelay(d time.Duration) RetryOption {
	return func(c *retryConfig) {
		if d > 0 {
			c.maxDelay = d
		}
	}
}

// WithRetryableTx executes fn inside a transaction and retries ONLY on
// PostgreSQL serialization failures (SQLSTATE 40001) or deadlocks (SQLSTATE
// 40P01) using bounded exponential backoff with jitter.
//
// WARNING (ADR-0008 / INV-07): WithRetryableTx MUST ONLY wrap pure, idempotent
// database-only operations. NEVER call external social providers, webhooks,
// email delivery, or any non-idempotent side effect inside fn.
func WithRetryableTx(ctx context.Context, client *ent.Client, opts *stdsql.TxOptions, fn func(tx *ent.Tx) error, retryOpts ...RetryOption) error {
	if client == nil {
		return ErrNilClient
	}
	if fn == nil {
		return ErrNilTxFunc
	}
	if ctx == nil {
		ctx = context.Background()
	}

	cfg := defaultRetryConfig()
	for _, opt := range retryOpts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.maxDelay < cfg.baseDelay {
		cfg.maxDelay = cfg.baseDelay
	}

	var lastErr error
	for attempt := 0; attempt < cfg.maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			if lastErr != nil {
				return errors.Join(lastErr, err)
			}
			return err
		}

		err := WithTxOptions(ctx, client, opts, fn)
		if err == nil {
			return nil
		}
		lastErr = err
		if !IsRetryableTxError(err) || attempt+1 >= cfg.maxAttempts {
			return err
		}

		delay := jitteredBackoff(attempt, cfg.baseDelay, cfg.maxDelay)
		if sleepErr := cfg.sleepFn(ctx, delay); sleepErr != nil {
			return errors.Join(lastErr, sleepErr)
		}
	}
	return lastErr
}

// jitteredBackoff computes an equal-jitter exponential delay bounded by
// [ceiling/2, ceiling] where ceiling = min(maxDelay, baseDelay * 2^attempt).
func jitteredBackoff(attempt int, baseDelay, maxDelay time.Duration) time.Duration {
	if baseDelay <= 0 {
		return 0
	}
	ceiling := baseDelay
	for i := 0; i < attempt; i++ {
		if ceiling >= maxDelay/2 {
			ceiling = maxDelay
			break
		}
		ceiling *= 2
	}
	if ceiling > maxDelay {
		ceiling = maxDelay
	}
	half := ceiling / 2
	if half <= 0 {
		return ceiling
	}
	return half + cryptoRandDuration(ceiling-half+1)
}

func cryptoRandDuration(limit time.Duration) time.Duration {
	if limit <= 1 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(limit)))
	if err != nil {
		return limit / 2
	}
	return time.Duration(v.Int64())
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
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
