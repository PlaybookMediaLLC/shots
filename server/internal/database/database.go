package database

import (
	"context"
	stdsql "database/sql"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	_ "github.com/PlaybookMediaLLC/screenshot-studio/services/ent/runtime"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/hooks"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/interceptors"
	socialdatabase "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/telemetry"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// Product timestamps are timezone-less columns holding UTC (Prisma's
// timestamp(3)). Ent's time.Now defaults and pgx encode wall-clock time, so
// every process that opens the database must run on UTC.
func init() { time.Local = time.UTC }

// PoolConfig configures connection pool limits and session timeouts for OpenWithOptions.
type PoolConfig struct {
	MaxOpenConns      int
	MaxIdleConns      int
	ConnMaxLifetime   time.Duration
	ConnMaxIdleTime   time.Duration
	StatementTimeout  time.Duration
	IdleInTxTimeout   time.Duration
	LockTimeout       time.Duration
	QueryExecMode     pgx.QueryExecMode
	TransactionPooler bool
}

// DefaultPoolConfig returns the default pool settings, overridden by
// DB_MAX_OPEN_CONNS, DB_MAX_IDLE_CONNS, DB_CONN_MAX_LIFETIME,
// DB_CONN_MAX_IDLE_TIME, DB_STATEMENT_TIMEOUT, DB_IDLE_IN_TX_TIMEOUT,
// DB_LOCK_TIMEOUT, DB_QUERY_EXEC_MODE, and DB_POOLER_MODE when set to valid values.
func DefaultPoolConfig() PoolConfig {
	return PoolConfigFromEnv(15, 15)
}

// PoolConfigFromEnv builds a PoolConfig with caller-specified defaults,
// honoring DB_MAX_OPEN_CONNS, DB_MAX_IDLE_CONNS, DB_CONN_MAX_LIFETIME,
// DB_CONN_MAX_IDLE_TIME, DB_STATEMENT_TIMEOUT, DB_IDLE_IN_TX_TIMEOUT,
// DB_LOCK_TIMEOUT, DB_QUERY_EXEC_MODE, and DB_POOLER_MODE overrides when present.
func PoolConfigFromEnv(defaultOpen, defaultIdle int) PoolConfig {
	txPooler := strings.EqualFold(strings.TrimSpace(os.Getenv("DB_POOLER_MODE")), "transaction")
	cfg := PoolConfig{
		MaxOpenConns:      envPositiveInt("DB_MAX_OPEN_CONNS", defaultOpen),
		MaxIdleConns:      envPositiveInt("DB_MAX_IDLE_CONNS", defaultIdle),
		ConnMaxLifetime:   envPositiveDuration("DB_CONN_MAX_LIFETIME", 30*time.Minute),
		ConnMaxIdleTime:   envPositiveDuration("DB_CONN_MAX_IDLE_TIME", 5*time.Minute),
		StatementTimeout:  envPositiveDuration("DB_STATEMENT_TIMEOUT", 30*time.Second),
		IdleInTxTimeout:   envPositiveDuration("DB_IDLE_IN_TX_TIMEOUT", 30*time.Second),
		LockTimeout:       envPositiveDuration("DB_LOCK_TIMEOUT", 5*time.Second),
		QueryExecMode:     envQueryExecMode(txPooler),
		TransactionPooler: txPooler,
	}
	if cfg.MaxIdleConns > cfg.MaxOpenConns {
		cfg.MaxIdleConns = cfg.MaxOpenConns
	}
	return cfg
}

func envQueryExecMode(txPooler bool) pgx.QueryExecMode {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DB_QUERY_EXEC_MODE"))) {
	case "cache_statement":
		return pgx.QueryExecModeCacheStatement
	case "cache_describe":
		return pgx.QueryExecModeCacheDescribe
	case "describe_exec":
		return pgx.QueryExecModeDescribeExec
	case "exec":
		return pgx.QueryExecModeExec
	case "simple_protocol":
		return pgx.QueryExecModeSimpleProtocol
	}
	// Under PgBouncer transaction pooling, unnamed statements with cached server
	// parameter descriptions stay transaction-pooler safe while preserving exact
	// ParamOIDs (required for RegisterUTCTimestamps and JSONB encoding).
	if txPooler {
		return pgx.QueryExecModeCacheDescribe
	}
	return 0
}

func envPositiveInt(name string, fallback int) int {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func envPositiveDuration(name string, fallback time.Duration) time.Duration {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < time.Millisecond {
		return fallback
	}
	return d
}

func dsnSetsParam(config *pgx.ConnConfig, name string) bool {
	if config == nil || config.RuntimeParams == nil {
		return false
	}
	if _, ok := config.RuntimeParams[name]; ok {
		return true
	}
	return strings.Contains(config.RuntimeParams["options"], name)
}

func applyQueryExecMode(config *pgx.ConnConfig, databaseURL string, mode pgx.QueryExecMode) {
	if config == nil || mode == 0 || strings.Contains(strings.ToLower(databaseURL), "default_query_exec_mode=") {
		return
	}
	config.DefaultQueryExecMode = mode
}

// sessionTimeoutSQL builds a single multi-statement SET command for session
// timeouts not already supplied in the DSN. Under PgBouncer transaction pooling,
// autocommit session SET leaks across shared backends and does not stick to
// subsequent transactions, so timeouts must be configured at the DB role or
// pooler level instead.
func sessionTimeoutSQL(config *pgx.ConnConfig, pool PoolConfig) string {
	if pool.TransactionPooler {
		return ""
	}
	var statements []string
	stmtTimeout := pool.StatementTimeout
	if stmtTimeout == 0 {
		stmtTimeout = 30 * time.Second
	}
	if stmtTimeout > 0 && !dsnSetsParam(config, "statement_timeout") {
		ms := max(int64(1), stmtTimeout.Milliseconds())
		statements = append(statements, fmt.Sprintf("SET statement_timeout = %d", ms))
	}
	idleTxTimeout := pool.IdleInTxTimeout
	if idleTxTimeout == 0 {
		idleTxTimeout = 30 * time.Second
	}
	if idleTxTimeout > 0 && !dsnSetsParam(config, "idle_in_transaction_session_timeout") {
		ms := max(int64(1), idleTxTimeout.Milliseconds())
		statements = append(statements, fmt.Sprintf("SET idle_in_transaction_session_timeout = %d", ms))
	}
	lockTimeout := pool.LockTimeout
	if lockTimeout == 0 {
		lockTimeout = 5 * time.Second
	}
	if lockTimeout > 0 && !dsnSetsParam(config, "lock_timeout") {
		ms := max(int64(1), lockTimeout.Milliseconds())
		statements = append(statements, fmt.Sprintf("SET lock_timeout = %d", ms))
	}
	return strings.Join(statements, "; ")
}

type Database struct {
	Client            *ent.Client
	SQL               *stdsql.DB
	unregisterMetrics func() error
}

// ClientOption configures an *ent.Client constructed by NewClient.
type ClientOption func(*clientOptions)

type clientOptions struct {
	entOpts      []ent.Option
	hooks        []ent.Hook
	interceptors []ent.Interceptor
}

// WithEntOptions appends low-level ent.Option values to NewClient.
func WithEntOptions(opts ...ent.Option) ClientOption {
	return func(c *clientOptions) {
		c.entOpts = append(c.entOpts, opts...)
	}
}

// WithHooks registers runtime mutation hooks on the constructed *ent.Client.
func WithHooks(hooks ...ent.Hook) ClientOption {
	return func(c *clientOptions) {
		for _, h := range hooks {
			if h != nil {
				c.hooks = append(c.hooks, h)
			}
		}
	}
}

// WithInterceptors registers runtime query interceptors on the constructed *ent.Client.
func WithInterceptors(interceptors ...ent.Interceptor) ClientOption {
	return func(c *clientOptions) {
		for _, ic := range interceptors {
			if ic != nil {
				c.interceptors = append(c.interceptors, ic)
			}
		}
	}
}

// DefaultClientOptions returns the canonical runtime options applied to every
// platform *ent.Client built via NewClient (production servers, workers, and
// test harnesses). Runtime telemetry, tenant, immutability, hygiene, SSRF,
// transition, soft-delete, and limit hooks/interceptors are wired here so every
// client executes the exact same middleware stack.
func DefaultClientOptions() []ClientOption {
	return []ClientOption{
		WithHooks(hooks.DefaultHooks()...),
		WithInterceptors(interceptors.DefaultInterceptors()...),
	}
}

// NewClient constructs the canonical platform *ent.Client for driver so
// production servers, workers, and test harnesses run identical schema
// runtime hooks, interceptors, and privacy policies.
func NewClient(driver dialect.Driver, opts ...ClientOption) *ent.Client {
	cfg := &clientOptions{}
	for _, opt := range DefaultClientOptions() {
		if opt != nil {
			opt(cfg)
		}
	}
	for _, opt := range opts {
		if opt != nil {
			opt(cfg)
		}
	}
	entOpts := make([]ent.Option, 0, 1+len(cfg.entOpts))
	entOpts = append(entOpts, ent.Driver(driver))
	entOpts = append(entOpts, cfg.entOpts...)
	client := ent.NewClient(entOpts...)
	if len(cfg.hooks) > 0 {
		client.Use(cfg.hooks...)
	}
	if len(cfg.interceptors) > 0 {
		client.Intercept(cfg.interceptors...)
	}
	return client
}

func Open(ctx context.Context, databaseURL string) (*Database, error) {
	return OpenWithOptions(ctx, databaseURL, DefaultPoolConfig())
}

func OpenWithOptions(ctx context.Context, databaseURL string, pool PoolConfig) (*Database, error) {
	config, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if config.ConnectTimeout == 0 {
		config.ConnectTimeout = 5 * time.Second
	}
	applyQueryExecMode(config, databaseURL, pool.QueryExecMode)
	timeoutSQL := sessionTimeoutSQL(config, pool)
	if pool.MaxOpenConns <= 0 {
		pool.MaxOpenConns = 15
	}
	if pool.MaxIdleConns <= 0 {
		pool.MaxIdleConns = min(10, pool.MaxOpenConns)
	}
	if pool.MaxIdleConns > pool.MaxOpenConns {
		pool.MaxIdleConns = pool.MaxOpenConns
	}
	if pool.ConnMaxIdleTime <= 0 {
		pool.ConnMaxIdleTime = 5 * time.Minute
	}
	if pool.ConnMaxLifetime <= 0 {
		pool.ConnMaxLifetime = 30 * time.Minute
	}
	db, unregisterMetrics := telemetry.OpenDBWithMetrics("product", stdlib.GetConnector(*config, stdlib.OptionAfterConnect(func(connCtx context.Context, conn *pgx.Conn) error {
		socialdatabase.RegisterUTCTimestamps(conn.TypeMap())
		if timeoutSQL != "" {
			if _, err := conn.Exec(connCtx, timeoutSQL); err != nil {
				return fmt.Errorf("configure session timeouts: %w", err)
			}
		}
		return nil
	})))
	db.SetConnMaxIdleTime(pool.ConnMaxIdleTime)
	db.SetConnMaxLifetime(pool.ConnMaxLifetime)
	db.SetMaxIdleConns(pool.MaxIdleConns)
	db.SetMaxOpenConns(pool.MaxOpenConns)

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = unregisterMetrics()
		db.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}

	driver := entsql.OpenDB(dialect.Postgres, db)
	return &Database{Client: NewClient(driver), SQL: db, unregisterMetrics: unregisterMetrics}, nil
}

func (d *Database) Close() error {
	if d == nil {
		return nil
	}
	if d.unregisterMetrics != nil {
		_ = d.unregisterMetrics()
	}
	return d.Client.Close()
}
