package database

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	entgo "entgo.io/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/hooks"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/interceptors"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/jackc/pgx/v5"
)

func TestPoolConfigFromEnvDefaultsAndOverrides(t *testing.T) {
	t.Setenv("DB_MAX_OPEN_CONNS", "")
	t.Setenv("DB_MAX_IDLE_CONNS", "")
	t.Setenv("DB_CONN_MAX_LIFETIME", "")
	t.Setenv("DB_CONN_MAX_IDLE_TIME", "")
	t.Setenv("DB_STATEMENT_TIMEOUT", "")
	t.Setenv("DB_IDLE_IN_TX_TIMEOUT", "")
	t.Setenv("DB_LOCK_TIMEOUT", "")

	cfg := PoolConfigFromEnv(15, 10)
	if cfg.MaxOpenConns != 15 || cfg.MaxIdleConns != 10 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.ConnMaxLifetime != 30*time.Minute || cfg.ConnMaxIdleTime != 5*time.Minute {
		t.Fatalf("unexpected default durations: %+v", cfg)
	}
	if cfg.StatementTimeout != 30*time.Second || cfg.IdleInTxTimeout != 30*time.Second || cfg.LockTimeout != 5*time.Second {
		t.Fatalf("unexpected default session timeouts: %+v", cfg)
	}

	t.Setenv("DB_MAX_OPEN_CONNS", "8")
	t.Setenv("DB_MAX_IDLE_CONNS", "12")
	t.Setenv("DB_CONN_MAX_LIFETIME", "15m")
	t.Setenv("DB_CONN_MAX_IDLE_TIME", "2m")
	t.Setenv("DB_STATEMENT_TIMEOUT", "45s")
	t.Setenv("DB_IDLE_IN_TX_TIMEOUT", "15s")
	t.Setenv("DB_LOCK_TIMEOUT", "3s")

	cfg = PoolConfigFromEnv(15, 10)
	if cfg.MaxOpenConns != 8 || cfg.MaxIdleConns != 8 {
		t.Fatalf("expected idle clamped to max open (8): %+v", cfg)
	}
	if cfg.ConnMaxLifetime != 15*time.Minute || cfg.ConnMaxIdleTime != 2*time.Minute {
		t.Fatalf("unexpected overridden durations: %+v", cfg)
	}
	if cfg.StatementTimeout != 45*time.Second || cfg.IdleInTxTimeout != 15*time.Second || cfg.LockTimeout != 3*time.Second {
		t.Fatalf("unexpected overridden session timeouts: %+v", cfg)
	}

	t.Setenv("DB_MAX_OPEN_CONNS", "-5")
	t.Setenv("DB_MAX_IDLE_CONNS", "abc")
	t.Setenv("DB_CONN_MAX_LIFETIME", "bad")
	t.Setenv("DB_CONN_MAX_IDLE_TIME", "0s")
	t.Setenv("DB_STATEMENT_TIMEOUT", "500us")
	t.Setenv("DB_IDLE_IN_TX_TIMEOUT", "-1s")
	t.Setenv("DB_LOCK_TIMEOUT", "500us")

	cfg = PoolConfigFromEnv(12, 6)
	if cfg.MaxOpenConns != 12 || cfg.MaxIdleConns != 6 || cfg.ConnMaxLifetime != 30*time.Minute || cfg.ConnMaxIdleTime != 5*time.Minute ||
		cfg.StatementTimeout != 30*time.Second || cfg.IdleInTxTimeout != 30*time.Second || cfg.LockTimeout != 5*time.Second {
		t.Fatalf("invalid or sub-ms env should fall back to defaults: %+v", cfg)
	}
}

func TestSessionTimeoutSQLPreservesDSNAndBoundsSubMillisecond(t *testing.T) {
	cfg, err := pgx.ParseConfig("postgres://user:pass@localhost:5432/db")
	if err != nil {
		t.Fatal(err)
	}
	if got := sessionTimeoutSQL(cfg, PoolConfig{}); got != "SET statement_timeout = 30000; SET idle_in_transaction_session_timeout = 30000; SET lock_timeout = 5000" {
		t.Fatalf("unexpected default SQL: %q", got)
	}

	// Sub-millisecond positive values clamp to 1ms, never 0 (which disables timeouts in Postgres).
	if got := sessionTimeoutSQL(&pgx.ConnConfig{}, PoolConfig{StatementTimeout: 500 * time.Microsecond, IdleInTxTimeout: -1, LockTimeout: -1}); got != "SET statement_timeout = 1" {
		t.Fatalf("unexpected clamped/opt-out SQL: %q", got)
	}

	// DSN RuntimeParams and options=-c overrides take precedence.
	explicit, err := pgx.ParseConfig("postgres://user:pass@localhost:5432/db?statement_timeout=120000&idle_in_transaction_session_timeout=60000&lock_timeout=2000")
	if err != nil {
		t.Fatal(err)
	}
	if got := sessionTimeoutSQL(explicit, PoolConfig{StatementTimeout: 30 * time.Second, IdleInTxTimeout: 10 * time.Second, LockTimeout: 5 * time.Second}); got != "" {
		t.Fatalf("DSN params must suppress SET SQL, got %q", got)
	}

	viaOptions, err := pgx.ParseConfig("postgres://user:pass@localhost:5432/db?options=-c%20statement_timeout%3D90000")
	if err != nil {
		t.Fatal(err)
	}
	if got := sessionTimeoutSQL(viaOptions, PoolConfig{StatementTimeout: 30 * time.Second, IdleInTxTimeout: 10 * time.Second, LockTimeout: -1}); got != "SET idle_in_transaction_session_timeout = 10000" {
		t.Fatalf("DSN options=-c statement_timeout must suppress statement_timeout only, got %q", got)
	}
}

func TestQueryExecModeHonorsEnvPoolerAndDSN(t *testing.T) {
	t.Setenv("DB_QUERY_EXEC_MODE", "")
	t.Setenv("DB_POOLER_MODE", "")
	cfg := PoolConfigFromEnv(15, 10)
	if cfg.QueryExecMode != 0 || cfg.TransactionPooler {
		t.Fatalf("expected unset query exec mode by default, got %+v", cfg)
	}

	t.Setenv("DB_POOLER_MODE", "transaction")
	cfg = PoolConfigFromEnv(15, 10)
	if cfg.QueryExecMode != pgx.QueryExecModeCacheDescribe || !cfg.TransactionPooler {
		t.Fatalf("expected DB_POOLER_MODE=transaction to select QueryExecModeCacheDescribe, got %+v", cfg)
	}
	if got := sessionTimeoutSQL(&pgx.ConnConfig{}, cfg); got != "" {
		t.Fatalf("expected TransactionPooler to skip autocommit session SET, got %q", got)
	}

	t.Setenv("DB_QUERY_EXEC_MODE", "simple_protocol")
	if got := PoolConfigFromEnv(15, 10).QueryExecMode; got != pgx.QueryExecModeSimpleProtocol {
		t.Fatalf("expected explicit DB_QUERY_EXEC_MODE to override DB_POOLER_MODE, got %v", got)
	}

	dsn := "postgres://user:pass@localhost:5432/db"
	connCfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	applyQueryExecMode(connCfg, dsn, pgx.QueryExecModeCacheDescribe)
	if connCfg.DefaultQueryExecMode != pgx.QueryExecModeCacheDescribe {
		t.Fatalf("expected QueryExecModeCacheDescribe applied, got %v", connCfg.DefaultQueryExecMode)
	}

	explicitDSN := "postgres://user:pass@localhost:5432/db?default_query_exec_mode=describe_exec"
	explicitCfg, err := pgx.ParseConfig(explicitDSN)
	if err != nil {
		t.Fatal(err)
	}
	applyQueryExecMode(explicitCfg, explicitDSN, pgx.QueryExecModeCacheDescribe)
	if explicitCfg.DefaultQueryExecMode != pgx.QueryExecModeDescribeExec {
		t.Fatalf("DSN default_query_exec_mode must take precedence, got %v", explicitCfg.DefaultQueryExecMode)
	}
}

func TestNewClientWiresDefaultHooksAndInterceptors(t *testing.T) {
	drv := &fakeDriver{}
	client := NewClient(drv)

	// 1. Default hooks block cross-org writes when TenantViewer is active.
	ctxA := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{OrganizationID: "org_a"})
	_, err := client.Campaign.Create().SetOrganizationID("org_b").SetName("X").SetObjective("Y").Save(ctxA)
	if !errors.Is(err, hooks.ErrTenantBoundary) {
		t.Fatalf("expected DefaultHooks ErrTenantBoundary from NewClient, got %v", err)
	}

	// 2. Default hooks fast-fail AuditLog update before hitting DB.
	_, err = client.AuditLog.Update().SetAction("bad").Save(ctxA)
	if err == nil || (!errors.Is(err, hooks.ErrImmutableMutation) && !strings.Contains(err.Error(), "immutable")) {
		t.Fatalf("expected immutable error on AuditLog.Update from NewClient, got %v", err)
	}

	// 3. Default interceptors block empty-org TenantViewer queries.
	emptyCtx := tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{})
	if _, err := client.Campaign.Query().All(emptyCtx); !errors.Is(err, interceptors.ErrMissingTenantOrganizationID) {
		t.Fatalf("expected DefaultInterceptors ErrMissingTenantOrganizationID from NewClient, got %v", err)
	}

	// 4. Ad-hoc per-entity fault-injection hooks continue to work cleanly.
	fault := errors.New("fault injection")
	client.Campaign.Use(func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(context.Context, entgo.Mutation) (entgo.Value, error) {
			return nil, fault
		})
	})
	_, err = client.Campaign.Create().SetOrganizationID("org_a").SetName("X").SetObjective("Y").Save(ctxA)
	if !errors.Is(err, fault) {
		t.Fatalf("expected per-entity fault injection hook to run, got %v", err)
	}
}
