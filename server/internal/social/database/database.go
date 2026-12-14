// Package database opens the social database. Each domain (posts,
// integration, organizations, ...) lives in a subpackage holding its
// repository and service, the Go form of the original app's DatabaseModule.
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
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/hooks"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database/interceptors"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	_ "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent/runtime"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/telemetry"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"
)

type Database struct {
	Client            *ent.Client
	SQL               *stdsql.DB
	shared            bool
	unregisterMetrics func() error
}

// ClientOption configures a social Ent client constructed via NewClient.
type ClientOption func(*clientConfig)

type clientConfig struct {
	entOptions      []ent.Option
	hooks           []ent.Hook
	interceptors    []ent.Interceptor
	debug           bool
	disableDefaults bool
}

// WithEntOptions forwards raw ent.Option values to ent.NewClient.
func WithEntOptions(opts ...ent.Option) ClientOption {
	return func(c *clientConfig) {
		c.entOptions = append(c.entOptions, opts...)
	}
}

// WithHooks registers runtime mutation hooks on the constructed client via client.Use.
func WithHooks(hks ...ent.Hook) ClientOption {
	return func(c *clientConfig) {
		for _, h := range hks {
			if h != nil {
				c.hooks = append(c.hooks, h)
			}
		}
	}
}

// WithInterceptors registers runtime query interceptors on the constructed client via client.Intercept.
func WithInterceptors(ics ...ent.Interceptor) ClientOption {
	return func(c *clientConfig) {
		for _, ic := range ics {
			if ic != nil {
				c.interceptors = append(c.interceptors, ic)
			}
		}
	}
}

// WithoutDefaultMiddleware disables DefaultClientOptions (default runtime hooks
// and interceptors) for isolated unit tests that register a custom middleware stack.
func WithoutDefaultMiddleware() ClientOption {
	return func(c *clientConfig) {
		c.disableDefaults = true
	}
}

// WithDebug enables Ent SQL debug logging on the constructed client.
func WithDebug() ClientOption {
	return func(c *clientConfig) {
		c.debug = true
	}
}

// DefaultClientOptions returns the canonical runtime options applied to every
// social *ent.Client constructed via NewClient (production Open, WrapSQL, and
// test harnesses). Runtime observability, input hygiene, tenant boundary,
// Integration lifecycle, SSRF validation, soft-delete, security audit, default
// limit, and read-only guard middleware are wired here so every client executes
// the exact same pipeline.
//
// During Wave 2 rollout, soft-delete rewriting/filtering on Integration and
// Subscription is scoped to TenantViewer contexts so legacy repository/backfill
// flows that hard-delete or inspect soft-deleted tombstones continue working
// unchanged until Wave 3 adds explicit SystemViewer/IncludeSoftDeleted markers.
func DefaultClientOptions() []ClientOption {
	return []ClientOption{
		WithHooks(hooks.DefaultHooks(
			hooks.WithSoftDeleteTenantScopedOnly(ent.TypeIntegration, ent.TypeSubscription),
		)...),
		WithInterceptors(interceptors.DefaultInterceptors(
			interceptors.WithSoftDeleteTenantScopedOnly(ent.TypeIntegration, ent.TypeSubscription),
		)...),
	}
}

// NewClient constructs the canonical social Ent client over driver, ensuring
// social ent/runtime schema registration is wired and applying DefaultClientOptions
// plus any caller-supplied ClientOptions. Production Open, WrapSQL, and test
// helpers construct clients through NewClient so runtime behavior stays identical
// everywhere.
func NewClient(driver dialect.Driver, opts ...ClientOption) *ent.Client {
	var callerCfg clientConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&callerCfg)
		}
	}

	var cfg clientConfig
	if !callerCfg.disableDefaults {
		for _, opt := range DefaultClientOptions() {
			if opt != nil {
				opt(&cfg)
			}
		}
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	entOpts := make([]ent.Option, 0, len(cfg.entOptions)+2)
	entOpts = append(entOpts, ent.Driver(driver))
	if cfg.debug {
		entOpts = append(entOpts, ent.Debug())
	}
	entOpts = append(entOpts, cfg.entOptions...)

	client := ent.NewClient(entOpts...)
	if len(cfg.hooks) > 0 {
		client.Use(cfg.hooks...)
	}
	if len(cfg.interceptors) > 0 {
		client.Intercept(cfg.interceptors...)
	}
	return client
}

// WrapSQL creates a social Ent client backed by an existing shared SQL pool.
// Closing the returned Database is a no-op; the pool owner closes db.
func WrapSQL(db *stdsql.DB, opts ...ClientOption) *Database {
	return &Database{
		Client: NewClient(entsql.OpenDB(dialect.Postgres, db), opts...),
		SQL:    db,
		shared: true,
	}
}

func envPositiveInt(name string, fallback int) int {
	n, err := strconv.Atoi(os.Getenv(name))
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func envPositiveDuration(name string, fallback time.Duration) time.Duration {
	d, err := time.ParseDuration(os.Getenv(name))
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

func socialSessionTimeoutSQL(config *pgx.ConnConfig) string {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("DB_POOLER_MODE")), "transaction") {
		return ""
	}
	var statements []string
	if !dsnSetsParam(config, "statement_timeout") {
		ms := max(int64(1), envPositiveDuration("DB_STATEMENT_TIMEOUT", 30*time.Second).Milliseconds())
		statements = append(statements, fmt.Sprintf("SET statement_timeout = %d", ms))
	}
	if !dsnSetsParam(config, "idle_in_transaction_session_timeout") {
		ms := max(int64(1), envPositiveDuration("DB_IDLE_IN_TX_TIMEOUT", 30*time.Second).Milliseconds())
		statements = append(statements, fmt.Sprintf("SET idle_in_transaction_session_timeout = %d", ms))
	}
	if !dsnSetsParam(config, "lock_timeout") {
		ms := max(int64(1), envPositiveDuration("DB_LOCK_TIMEOUT", 5*time.Second).Milliseconds())
		statements = append(statements, fmt.Sprintf("SET lock_timeout = %d", ms))
	}
	return strings.Join(statements, "; ")
}

func applySocialQueryExecMode(config *pgx.ConnConfig, databaseURL string) {
	if config == nil || strings.Contains(strings.ToLower(databaseURL), "default_query_exec_mode=") {
		return
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DB_QUERY_EXEC_MODE"))) {
	case "cache_statement":
		config.DefaultQueryExecMode = pgx.QueryExecModeCacheStatement
	case "cache_describe":
		config.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
	case "describe_exec":
		config.DefaultQueryExecMode = pgx.QueryExecModeDescribeExec
	case "exec":
		config.DefaultQueryExecMode = pgx.QueryExecModeExec
	case "simple_protocol":
		config.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	default:
		if strings.EqualFold(strings.TrimSpace(os.Getenv("DB_POOLER_MODE")), "transaction") {
			config.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
		}
	}
}

func Open(ctx context.Context, databaseURL string) (*Database, error) {
	return OpenWithOptions(ctx, databaseURL)
}

// OpenWithOptions opens the social PostgreSQL pool and constructs its Ent client
// through the canonical NewClient factory with the provided ClientOptions.
func OpenWithOptions(ctx context.Context, databaseURL string, opts ...ClientOption) (*Database, error) {
	config, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if config.ConnectTimeout == 0 {
		config.ConnectTimeout = 5 * time.Second
	}
	applySocialQueryExecMode(config, databaseURL)
	timeoutSQL := socialSessionTimeoutSQL(config)
	maxOpen := envPositiveInt("DB_MAX_OPEN_CONNS", 15)
	maxIdle := min(envPositiveInt("DB_MAX_IDLE_CONNS", 5), maxOpen)
	db, unregisterMetrics := telemetry.OpenDBWithMetrics("social", stdlib.GetConnector(*config, stdlib.OptionAfterConnect(func(connCtx context.Context, conn *pgx.Conn) error {
		RegisterUTCTimestamps(conn.TypeMap())
		if timeoutSQL != "" {
			if _, err := conn.Exec(connCtx, timeoutSQL); err != nil {
				return fmt.Errorf("configure social session timeouts: %w", err)
			}
		}
		return nil
	})))
	db.SetConnMaxIdleTime(envPositiveDuration("DB_CONN_MAX_IDLE_TIME", 5*time.Minute))
	db.SetConnMaxLifetime(envPositiveDuration("DB_CONN_MAX_LIFETIME", 30*time.Minute))
	db.SetMaxIdleConns(maxIdle)
	db.SetMaxOpenConns(maxOpen)
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = unregisterMetrics()
		db.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &Database{
		Client:            NewClient(entsql.OpenDB(dialect.Postgres, db), opts...),
		SQL:               db,
		unregisterMetrics: unregisterMetrics,
	}, nil
}

func (d *Database) Close() error {
	if d == nil || d.shared {
		return nil
	}
	if d.unregisterMetrics != nil {
		_ = d.unregisterMetrics()
	}
	return d.Client.Close()
}

// the original app's columns are Prisma `timestamp(3)` (no time zone) holding UTC wall
// time. pgx writes a time.Time's wall clock in its own location, so a process
// whose local zone is not UTC would store shifted values. Converting every
// written timestamp to UTC keeps the stored values correct whatever the
// process time zone; reads already come back as UTC.
func RegisterUTCTimestamps(m *pgtype.Map) {
	m.RegisterType(&pgtype.Type{Name: "timestamp", OID: pgtype.TimestampOID, Codec: &utcTimestampCodec{}})
}

type utcTimestampCodec struct{ pgtype.TimestampCodec }

func (c *utcTimestampCodec) PlanEncode(m *pgtype.Map, oid uint32, format int16, value any) pgtype.EncodePlan {
	next := c.TimestampCodec.PlanEncode(m, oid, format, value)
	if next == nil {
		return nil
	}
	return utcEncodePlan{next: next}
}

type utcEncodePlan struct{ next pgtype.EncodePlan }

func (p utcEncodePlan) Encode(value any, buf []byte) ([]byte, error) {
	// pgx hands the codec a TimestampValuer (time.Time is wrapped first).
	if v, ok := value.(pgtype.TimestampValuer); ok {
		ts, err := v.TimestampValue()
		if err != nil {
			return nil, err
		}
		if ts.Valid && ts.InfinityModifier == pgtype.Finite {
			ts.Time = ts.Time.UTC()
		}
		value = ts
	}
	return p.next.Encode(value, buf)
}
