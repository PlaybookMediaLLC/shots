// Package entunit provides a fast, zero-Docker, t.Parallel()-safe in-memory
// SQLite Ent testing helper backed by pure-Go modernc.org/sqlite and Ent's
// generated ent/enttest package.
//
// Scope & ADR-0006 boundary:
//   - STRICTLY for fast unit tests of Ent hooks, interceptors, generated
//     templates, and GraphQL resolvers — NEVER import this package from cmd/ or
//     production internal/ packages.
//   - NEVER use entunit as a substitute for real PostgreSQL 16 verification of
//     reviewed SQL migrations (platformmigrations/sql), CHECK/UNIQUE SQLSTATEs,
//     EXPLAIN plans, advisory locks, or tenant-isolation E2E tests. Use
//     dbtest.OpenTemplateCloned / dbtest.OpenSharedPool for PostgreSQL tests.
package entunit

import (
	"context"
	"crypto/rand"
	stdsql "database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/enttest"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/dbtest"
	"modernc.org/sqlite"
)

var dsnSeq atomic.Uint64

func init() {
	// Match server/internal/database UTC wall-clock semantics.
	time.Local = time.UTC
	// Bridge modernc.org/sqlite ("sqlite") to Ent's dialect.SQLite ("sqlite3")
	// so generated enttest.Open(t, dialect.SQLite, ...) works out of the box
	// with CGO_ENABLED=0.
	if !slices.Contains(stdsql.Drivers(), dialect.SQLite) {
		stdsql.Register(dialect.SQLite, &sqlite.Driver{})
	}
}

// MemoryDSN returns a unique, t.Parallel()-safe in-memory SQLite DSN with
// foreign keys enabled and a busy timeout configured.
func MemoryDSN(prefix string) string {
	cleanPrefix := dbtest.SanitizeIdentifierPart(prefix, 24)
	if cleanPrefix == "" {
		cleanPrefix = "entunit"
	}
	nonce := randomHex(4)
	id := fmt.Sprintf("%s_%d_%d_%s", cleanPrefix, os.Getpid(), dsnSeq.Add(1), nonce)
	return fmt.Sprintf("file:%s?mode=memory&cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", id)
}

func randomHex(numBytes int) string {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

// DB holds an isolated in-memory SQLite Ent client together with its
// underlying *sql.DB, recorded Ent dialect.Driver, and QueryRecorder.
type DB struct {
	Client   *ent.Client
	SQL      *stdsql.DB
	Driver   dialect.Driver
	Recorder *dbtest.QueryRecorder
	DSN      string
}

// Option configures Open and OpenRecorded.
type Option func(*config)

type config struct {
	namePrefix   string
	alwaysLog    bool
	alwaysLogSet bool
	maxLogLines  int
	entOpts      []ent.Option
	migrateOpts  []schema.MigrateOption
	enttestOpts  []enttest.Option
}

// WithNamePrefix sets the prefix used in the unique in-memory SQLite DSN.
func WithNamePrefix(prefix string) Option {
	return func(c *config) {
		c.namePrefix = strings.TrimSpace(prefix)
	}
}

// WithEntOptions forwards ent.Option values to enttest.WithOptions.
func WithEntOptions(opts ...ent.Option) Option {
	return func(c *config) {
		c.entOpts = append(c.entOpts, opts...)
	}
}

// WithMigrateOptions forwards schema.MigrateOption values to
// enttest.WithMigrateOptions (for example, migrate.WithForeignKeys(true)).
func WithMigrateOptions(opts ...schema.MigrateOption) Option {
	return func(c *config) {
		c.migrateOpts = append(c.migrateOpts, opts...)
	}
}

// WithEnttestOptions forwards raw enttest.Option values directly.
func WithEnttestOptions(opts ...enttest.Option) Option {
	return func(c *config) {
		c.enttestOpts = append(c.enttestOpts, opts...)
	}
}

// WithAlwaysLogSQL flushes buffered Ent SQL debug logs even when the test passes.
func WithAlwaysLogSQL() Option {
	return func(c *config) {
		c.alwaysLog = true
		c.alwaysLogSet = true
	}
}

// WithVerboseSQL explicitly enables or disables flushing Ent SQL debug logs on
// passing tests (overriding the DBTEST_LOG_SQL environment variable).
func WithVerboseSQL(enabled bool) Option {
	return func(c *config) {
		c.alwaysLog = enabled
		c.alwaysLogSet = true
	}
}

// WithMaxLogLines sets the maximum number of buffered Ent SQL log lines.
func WithMaxLogLines(maxLines int) Option {
	return func(c *config) {
		c.maxLogLines = maxLines
	}
}

func envTruthy(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

type txOptionsStarter interface {
	BeginTx(context.Context, *stdsql.TxOptions) (dialect.Tx, error)
}

type nonClosingDriver struct {
	dialect.Driver
}

func (nonClosingDriver) Close() error { return nil }

func (d nonClosingDriver) BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error) {
	starter, ok := d.Driver.(txOptionsStarter)
	if !ok {
		if opts != nil {
			return nil, errors.New("entunit: underlying driver does not support BeginTx options")
		}
		return d.Tx(ctx)
	}
	return starter.BeginTx(ctx, opts)
}

// Open returns an isolated, migrated in-memory SQLite *ent.Client backed by
// modernc.org/sqlite and ent/enttest. Closing and failure-only SQL log
// flushing are wired automatically via t.Cleanup.
func Open(t testing.TB, opts ...Option) *ent.Client {
	t.Helper()
	return OpenRecorded(t, opts...).Client
}

// OpenRecorded creates an isolated, migrated in-memory SQLite Ent database
// with a dbtest.QueryRecorder and failure-only SQL log buffer. The returned
// Driver is non-closing and can be passed directly into GraphQL or domain
// constructors while OpenRecorded retains ownership of closing SQL on t.Cleanup.
func OpenRecorded(t testing.TB, opts ...Option) *DB {
	t.Helper()
	var cfg config
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	alwaysLog := cfg.alwaysLog
	if !cfg.alwaysLogSet {
		alwaysLog = envTruthy("DBTEST_LOG_SQL")
	}

	dsn := MemoryDSN(cfg.namePrefix)
	sqlDB, err := stdsql.Open(dialect.SQLite, dsn)
	if err != nil {
		t.Fatalf("entunit: open sqlite memory db: %v", err)
	}
	// Pin a single connection for the shared-cache in-memory DB so it stays
	// alive for the full test and avoids SQLITE_BUSY write contention.
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	baseDrv := entsql.OpenDB(dialect.SQLite, sqlDB)
	recDrv, recorder := dbtest.NewRecordingDriver(nonClosingDriver{Driver: baseDrv})

	logBuf := dbtest.NewFailureLogBuffer(cfg.maxLogLines)
	t.Cleanup(func() {
		logBuf.Flush(t, alwaysLog)
	})

	entOpts := make([]ent.Option, 0, 3+len(cfg.entOpts))
	entOpts = append(entOpts, ent.Driver(recDrv), ent.Debug(), ent.Log(logBuf.Log))
	entOpts = append(entOpts, cfg.entOpts...)

	enttestOpts := make([]enttest.Option, 0, 2+len(cfg.enttestOpts))
	enttestOpts = append(enttestOpts, enttest.WithOptions(entOpts...))
	if len(cfg.migrateOpts) > 0 {
		enttestOpts = append(enttestOpts, enttest.WithMigrateOptions(cfg.migrateOpts...))
	}
	enttestOpts = append(enttestOpts, cfg.enttestOpts...)

	client := enttest.NewClient(t, enttestOpts...)
	// Reset recorder & log buffer after auto-migration so query counts and
	// failure traces reflect only the test's own statements.
	recorder.Reset()
	logBuf.Reset()

	return &DB{
		Client:   client,
		SQL:      sqlDB,
		Driver:   recDrv,
		Recorder: recorder,
		DSN:      dsn,
	}
}

// OpenWithEnttest wraps generated enttest.Open(t, dialect.SQLite, ...) directly
// with a unique parallel-safe memory DSN, failure-only SQL debug logging, and
// automatic t.Cleanup closure.
func OpenWithEnttest(t testing.TB, opts ...enttest.Option) *ent.Client {
	t.Helper()
	logBuf := dbtest.NewFailureLogBuffer(0)
	alwaysLog := envTruthy("DBTEST_LOG_SQL")
	t.Cleanup(func() {
		logBuf.Flush(t, alwaysLog)
	})

	allOpts := make([]enttest.Option, 0, 1+len(opts))
	allOpts = append(allOpts, enttest.WithOptions(ent.Debug(), ent.Log(logBuf.Log)))
	allOpts = append(allOpts, opts...)

	client := enttest.Open(t, dialect.SQLite, MemoryDSN("enttest"), allOpts...)
	logBuf.Reset()
	t.Cleanup(func() {
		_ = client.Close()
	})
	return client
}
