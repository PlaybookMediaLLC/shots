package dbtest

import (
	"context"
	"crypto/rand"
	stdsql "database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/platformmigrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

const (
	maxPGIdentifierLen    = 63
	defaultMaxLogLines    = 4096
	pgErrCodeObjectInUse  = "55006"
	cloneRetryMaxAttempts = 6
)

// ValidateTestDatabaseURL parses rawURL with pgx and ensures the target
// database name is non-empty and contains "test" (case-insensitive) so test
// harnesses never mutate or drop a non-test database.
func ValidateTestDatabaseURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("dbtest: database URL is empty")
	}
	cfg, err := pgx.ParseConfig(trimmed)
	if err != nil {
		return "", fmt.Errorf("dbtest: parse database URL: %w", err)
	}
	dbName := strings.TrimSpace(cfg.Database)
	if dbName == "" {
		return "", errors.New("dbtest: database URL must specify a database name")
	}
	if !strings.Contains(strings.ToLower(dbName), "test") {
		return "", fmt.Errorf("dbtest: refusing non-test database %q (name must contain \"test\")", dbName)
	}
	return dbName, nil
}

// SanitizeIdentifierPart converts raw into a lowercase PostgreSQL-safe
// identifier fragment containing only [a-z0-9_], truncated to maxLen.
func SanitizeIdentifierPart(raw string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxLen))
	prevUnderscore := true
	for i := 0; i < len(raw) && b.Len() < maxLen; i++ {
		c := raw[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
			prevUnderscore = false
			continue
		}
		if !prevUnderscore {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	return strings.Trim(b.String(), "_")
}

// ValidatePGIdentifier validates that name is a safe, lowercase PostgreSQL
// identifier (1..63 bytes, starting with a-z, containing only a-z, 0-9, and _).
func ValidatePGIdentifier(name string) error {
	if len(name) == 0 || len(name) > maxPGIdentifierLen {
		return fmt.Errorf("dbtest: invalid PostgreSQL identifier length %d for %q", len(name), name)
	}
	if name[0] < 'a' || name[0] > 'z' {
		return fmt.Errorf("dbtest: PostgreSQL identifier %q must start with a lowercase letter", name)
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return fmt.Errorf("dbtest: PostgreSQL identifier %q contains invalid byte %q", name, c)
		}
	}
	return nil
}

// ReplaceDatabaseInURL returns rawURL rewritten to target targetDB.
// Both URI form (postgres:// / postgresql://) and libpq key=value DSNs are supported.
func ReplaceDatabaseInURL(rawURL, targetDB string) (string, error) {
	if err := ValidatePGIdentifier(targetDB); err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("dbtest: database URL is empty")
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", fmt.Errorf("dbtest: parse URL: %w", err)
		}
		u.Path = "/" + targetDB
		u.RawPath = ""
		return u.String(), nil
	}
	rewritten := replaceLibpqDBName(trimmed, targetDB)
	cfg, err := pgx.ParseConfig(rewritten)
	if err != nil {
		return "", fmt.Errorf("dbtest: rewrite DSN database: %w", err)
	}
	if cfg.Database != targetDB {
		return "", fmt.Errorf("dbtest: failed to rewrite DSN database to %q (got %q)", targetDB, cfg.Database)
	}
	return rewritten, nil
}

func replaceLibpqDBName(dsn, targetDB string) string {
	fields := strings.Fields(dsn)
	replaced := false
	for i, field := range fields {
		if key, _, ok := strings.Cut(field, "="); ok && strings.EqualFold(key, "dbname") {
			fields[i] = "dbname=" + targetDB
			replaced = true
		}
	}
	if !replaced {
		fields = append(fields, "dbname="+targetDB)
	}
	return strings.Join(fields, " ")
}

func buildTemplateDBName(namespace string, pid int, nonce string) (string, error) {
	cleanNonce := SanitizeIdentifierPart(nonce, 16)
	if cleanNonce == "" {
		return "", errors.New("dbtest: template nonce is empty")
	}
	nsPart := SanitizeIdentifierPart(namespace, 16)
	var name string
	if nsPart != "" {
		name = fmt.Sprintf("shots_tpl_%s_%d_%s", nsPart, pid, cleanNonce)
	} else {
		name = fmt.Sprintf("shots_tpl_%d_%s", pid, cleanNonce)
	}
	if len(name) > maxPGIdentifierLen {
		name = name[:maxPGIdentifierLen]
		name = strings.TrimRight(name, "_")
	}
	if err := ValidatePGIdentifier(name); err != nil {
		return "", err
	}
	return name, nil
}

func buildCloneDBName(prefix string, pid int, seq uint64, nonce string) (string, error) {
	cleanNonce := SanitizeIdentifierPart(nonce, 12)
	if cleanNonce == "" {
		return "", errors.New("dbtest: clone nonce is empty")
	}
	cleanPrefix := SanitizeIdentifierPart(prefix, 20)
	if cleanPrefix == "" {
		cleanPrefix = "shots_test"
	}
	if !strings.Contains(cleanPrefix, "test") {
		cleanPrefix = cleanPrefix + "_test"
	}
	if cleanPrefix[0] < 'a' || cleanPrefix[0] > 'z' {
		cleanPrefix = "t_" + cleanPrefix
	}
	name := fmt.Sprintf("%s_%d_%d_%s", cleanPrefix, pid, seq, cleanNonce)
	if len(name) > maxPGIdentifierLen {
		name = name[:maxPGIdentifierLen]
		name = strings.TrimRight(name, "_")
	}
	if err := ValidatePGIdentifier(name); err != nil {
		return "", err
	}
	return name, nil
}

func randomHexNonce(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("dbtest: generate random nonce: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func buildCreateDatabaseSQL(name, template string) (string, error) {
	if err := ValidatePGIdentifier(name); err != nil {
		return "", err
	}
	quotedName := pgx.Identifier{name}.Sanitize()
	if template == "" {
		return "CREATE DATABASE " + quotedName, nil
	}
	if err := ValidatePGIdentifier(template); err != nil {
		return "", err
	}
	quotedTemplate := pgx.Identifier{template}.Sanitize()
	return "CREATE DATABASE " + quotedName + " TEMPLATE " + quotedTemplate, nil
}

func buildDropDatabaseSQL(name string) (string, error) {
	if err := ValidatePGIdentifier(name); err != nil {
		return "", err
	}
	return "DROP DATABASE IF EXISTS " + pgx.Identifier{name}.Sanitize() + " WITH (FORCE)", nil
}

func defaultTestPoolConfig() database.PoolConfig {
	return database.PoolConfig{
		MaxOpenConns:     4,
		MaxIdleConns:     2,
		ConnMaxLifetime:  5 * time.Minute,
		ConnMaxIdleTime:  1 * time.Minute,
		StatementTimeout: 30 * time.Second,
		IdleInTxTimeout:  30 * time.Second,
		LockTimeout:      5 * time.Second,
	}
}

// TemplateOption customizes OpenTemplateCloned.
type TemplateOption func(*templateConfig)

type templateConfig struct {
	namespace   string
	migrateFn   func(ctx context.Context, db *stdsql.DB) error
	poolConfig  database.PoolConfig
	clonePrefix string
}

// WithNamespace isolates the cached template database by logical namespace
// (for example, when using a custom migration or seed function).
func WithNamespace(namespace string) TemplateOption {
	return func(c *templateConfig) {
		c.namespace = strings.TrimSpace(namespace)
	}
}

// WithMigrateFunc overrides the schema migration function applied once to the
// disposable template database. Defaults to platformmigrations.Apply.
func WithMigrateFunc(fn func(ctx context.Context, db *stdsql.DB) error) TemplateOption {
	return func(c *templateConfig) {
		if fn != nil {
			c.migrateFn = fn
		}
	}
}

// WithPoolConfig overrides the right-sized connection pool configuration used
// for each cloned per-test database.
func WithPoolConfig(cfg database.PoolConfig) TemplateOption {
	return func(c *templateConfig) {
		c.poolConfig = cfg
	}
}

// WithClonePrefix sets the prefix used when naming cloned test databases.
// The resulting database name always contains "test".
func WithClonePrefix(prefix string) TemplateOption {
	return func(c *templateConfig) {
		c.clonePrefix = strings.TrimSpace(prefix)
	}
}

type templateKey struct {
	baseURL   string
	namespace string
}

type templateEntry struct {
	once       sync.Once
	cloneMu    sync.Mutex
	baseURL    string
	namespace  string
	templateDB string
	initErr    error
}

type templateBackend interface {
	createTemplate(ctx context.Context, baseURL, templateDB string, migrateFn func(context.Context, *stdsql.DB) error) error
	cloneDatabase(ctx context.Context, baseURL, cloneDB, templateDB string) error
	dropDatabase(ctx context.Context, baseURL, dbName string) error
	openCloned(ctx context.Context, cloneURL string, poolCfg database.PoolConfig) (*database.Database, error)
	closeAdminPools() error
}

type templateRegistry struct {
	mu      sync.Mutex
	entries map[templateKey]*templateEntry
	seq     atomic.Uint64
	pid     int
	backend templateBackend
}

func newTemplateRegistry(backend templateBackend) *templateRegistry {
	return &templateRegistry{
		entries: make(map[templateKey]*templateEntry),
		pid:     os.Getpid(),
		backend: backend,
	}
}

func (r *templateRegistry) getOrCreateTemplate(ctx context.Context, baseURL, namespace string, migrateFn func(context.Context, *stdsql.DB) error) (*templateEntry, error) {
	key := templateKey{baseURL: baseURL, namespace: namespace}
	r.mu.Lock()
	entry, ok := r.entries[key]
	if !ok {
		entry = &templateEntry{baseURL: baseURL, namespace: namespace}
		r.entries[key] = entry
	}
	r.mu.Unlock()

	entry.once.Do(func() {
		nonce, err := randomHexNonce(6)
		if err != nil {
			entry.initErr = err
			return
		}
		tplName, err := buildTemplateDBName(namespace, r.pid, nonce)
		if err != nil {
			entry.initErr = err
			return
		}
		if err := r.backend.createTemplate(ctx, baseURL, tplName, migrateFn); err != nil {
			entry.initErr = err
			return
		}
		entry.cloneMu.Lock()
		entry.templateDB = tplName
		entry.cloneMu.Unlock()
	})

	if entry.initErr != nil {
		r.mu.Lock()
		if r.entries[key] == entry {
			delete(r.entries, key)
		}
		r.mu.Unlock()
		return nil, entry.initErr
	}
	return entry, nil
}

func (r *templateRegistry) openClone(ctx context.Context, baseURL string, cfg templateConfig) (*database.Database, string, error) {
	if _, err := ValidateTestDatabaseURL(baseURL); err != nil {
		return nil, "", err
	}
	entry, err := r.getOrCreateTemplate(ctx, baseURL, cfg.namespace, cfg.migrateFn)
	if err != nil {
		return nil, "", err
	}
	nonce, err := randomHexNonce(4)
	if err != nil {
		return nil, "", err
	}
	seq := r.seq.Add(1)
	cloneName, err := buildCloneDBName(cfg.clonePrefix, r.pid, seq, nonce)
	if err != nil {
		return nil, "", err
	}
	// Serialize CREATE DATABASE ... TEMPLATE per template entry so parallel tests
	// never collide on PostgreSQL SQLSTATE 55006 (source database in use).
	entry.cloneMu.Lock()
	cloneErr := r.backend.cloneDatabase(ctx, baseURL, cloneName, entry.templateDB)
	entry.cloneMu.Unlock()
	if cloneErr != nil {
		return nil, "", cloneErr
	}
	cloneURL, err := ReplaceDatabaseInURL(baseURL, cloneName)
	if err != nil {
		_ = r.backend.dropDatabase(context.Background(), baseURL, cloneName)
		return nil, "", err
	}
	db, err := r.backend.openCloned(ctx, cloneURL, cfg.poolConfig)
	if err != nil {
		_ = r.backend.dropDatabase(context.Background(), baseURL, cloneName)
		return nil, "", err
	}
	return db, cloneName, nil
}

func (r *templateRegistry) dropClone(baseURL, cloneName string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return r.backend.dropDatabase(ctx, baseURL, cloneName)
}

func (r *templateRegistry) cleanupTemplates() error {
	r.mu.Lock()
	snapshot := make([]*templateEntry, 0, len(r.entries))
	for k, entry := range r.entries {
		snapshot = append(snapshot, entry)
		delete(r.entries, k)
	}
	r.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var errs []error
	for _, entry := range snapshot {
		entry.cloneMu.Lock()
		tplName := entry.templateDB
		baseURL := entry.baseURL
		entry.cloneMu.Unlock()
		if tplName == "" {
			continue
		}
		if err := r.backend.dropDatabase(ctx, baseURL, tplName); err != nil {
			errs = append(errs, fmt.Errorf("drop template %q: %w", tplName, err))
		}
	}
	if err := r.backend.closeAdminPools(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

type pgTemplateBackend struct {
	adminMu    sync.Mutex
	adminPools map[string]*stdsql.DB
}

func newPGTemplateBackend() *pgTemplateBackend {
	return &pgTemplateBackend{
		adminPools: make(map[string]*stdsql.DB),
	}
}

func (b *pgTemplateBackend) getAdminPool(ctx context.Context, baseURL string) (*stdsql.DB, error) {
	b.adminMu.Lock()
	if db, ok := b.adminPools[baseURL]; ok {
		b.adminMu.Unlock()
		return db, nil
	}
	b.adminMu.Unlock()

	cfg, err := pgx.ParseConfig(baseURL)
	if err != nil {
		return nil, fmt.Errorf("dbtest: parse admin database URL: %w", err)
	}
	if cfg.ConnectTimeout == 0 {
		cfg.ConnectTimeout = 5 * time.Second
	}
	db := stdsql.OpenDB(stdlib.GetConnector(*cfg))
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxIdleTime(2 * time.Minute)
	db.SetConnMaxLifetime(15 * time.Minute)

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("dbtest: ping admin database: %w", err)
	}

	b.adminMu.Lock()
	if existing, ok := b.adminPools[baseURL]; ok {
		b.adminMu.Unlock()
		_ = db.Close()
		return existing, nil
	}
	b.adminPools[baseURL] = db
	b.adminMu.Unlock()
	return db, nil
}

func (b *pgTemplateBackend) terminateBackends(ctx context.Context, adminDB *stdsql.DB, targetDB string) {
	_, _ = adminDB.ExecContext(ctx,
		`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`,
		targetDB,
	)
}

func (b *pgTemplateBackend) createTemplate(ctx context.Context, baseURL, templateDB string, migrateFn func(context.Context, *stdsql.DB) error) error {
	adminDB, err := b.getAdminPool(ctx, baseURL)
	if err != nil {
		return err
	}
	createSQL, err := buildCreateDatabaseSQL(templateDB, "")
	if err != nil {
		return err
	}
	if _, err := adminDB.ExecContext(ctx, createSQL); err != nil {
		return fmt.Errorf("dbtest: create template database %q: %w", templateDB, err)
	}

	cleanupPartial := func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = b.dropDatabase(dropCtx, baseURL, templateDB)
	}

	tplURL, err := ReplaceDatabaseInURL(baseURL, templateDB)
	if err != nil {
		cleanupPartial()
		return err
	}
	tplPoolCfg := defaultTestPoolConfig()
	tplPoolCfg.MaxOpenConns = 2
	tplPoolCfg.MaxIdleConns = 1
	tplDB, err := database.OpenWithOptions(ctx, tplURL, tplPoolCfg)
	if err != nil {
		cleanupPartial()
		return fmt.Errorf("dbtest: open template database %q: %w", templateDB, err)
	}
	if err := migrateFn(ctx, tplDB.SQL); err != nil {
		_ = tplDB.Close()
		cleanupPartial()
		return fmt.Errorf("dbtest: migrate template database %q: %w", templateDB, err)
	}
	if err := tplDB.Close(); err != nil {
		cleanupPartial()
		return fmt.Errorf("dbtest: close template database %q: %w", templateDB, err)
	}
	b.terminateBackends(ctx, adminDB, templateDB)
	return nil
}

func isPGObjectInUse(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgErrCodeObjectInUse
}

func (b *pgTemplateBackend) cloneDatabase(ctx context.Context, baseURL, cloneDB, templateDB string) error {
	adminDB, err := b.getAdminPool(ctx, baseURL)
	if err != nil {
		return err
	}
	cloneSQL, err := buildCreateDatabaseSQL(cloneDB, templateDB)
	if err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; attempt < cloneRetryMaxAttempts; attempt++ {
		if _, err := adminDB.ExecContext(ctx, cloneSQL); err == nil {
			return nil
		} else if !isPGObjectInUse(err) {
			return fmt.Errorf("dbtest: clone database %q from template %q: %w", cloneDB, templateDB, err)
		} else {
			lastErr = err
		}
		b.terminateBackends(ctx, adminDB, templateDB)
		backoff := time.Duration(attempt+1) * 25 * time.Millisecond
		select {
		case <-ctx.Done():
			return fmt.Errorf("dbtest: clone database %q canceled: %w", cloneDB, ctx.Err())
		case <-time.After(backoff):
		}
	}
	return fmt.Errorf("dbtest: clone database %q from template %q after retries: %w", cloneDB, templateDB, lastErr)
}

func (b *pgTemplateBackend) dropDatabase(ctx context.Context, baseURL, dbName string) error {
	dropSQL, err := buildDropDatabaseSQL(dbName)
	if err != nil {
		return err
	}
	b.adminMu.Lock()
	adminDB, ok := b.adminPools[baseURL]
	b.adminMu.Unlock()
	if ok {
		_, err = adminDB.ExecContext(ctx, dropSQL)
		return err
	}
	// Fallback when called after CleanupTemplates closed cached admin pools.
	cfg, err := pgx.ParseConfig(baseURL)
	if err != nil {
		return err
	}
	tempDB := stdsql.OpenDB(stdlib.GetConnector(*cfg))
	defer func() { _ = tempDB.Close() }()
	_, err = tempDB.ExecContext(ctx, dropSQL)
	return err
}

func (b *pgTemplateBackend) openCloned(ctx context.Context, cloneURL string, poolCfg database.PoolConfig) (*database.Database, error) {
	return database.OpenWithOptions(ctx, cloneURL, poolCfg)
}

func (b *pgTemplateBackend) closeAdminPools() error {
	b.adminMu.Lock()
	pools := make([]*stdsql.DB, 0, len(b.adminPools))
	for k, db := range b.adminPools {
		pools = append(pools, db)
		delete(b.adminPools, k)
	}
	b.adminMu.Unlock()

	var errs []error
	for _, db := range pools {
		if err := db.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

var defaultTemplateRegistry = newTemplateRegistry(newPGTemplateBackend())

// OpenTemplateCloned creates a fast, t.Parallel()-safe isolated PostgreSQL
// database for the test by cloning a once-per-process migrated template
// database via `CREATE DATABASE <clone> TEMPLATE <tpl>`.
//
// baseURL must name a disposable database containing "test". The cloned
// database pool is closed and dropped automatically via t.Cleanup. Call
// CleanupTemplates from TestMain to drop process template databases on exit.
func OpenTemplateCloned(t testing.TB, baseURL string, opts ...TemplateOption) *database.Database {
	t.Helper()
	cfg := templateConfig{
		migrateFn:   platformmigrations.Apply,
		poolConfig:  defaultTestPoolConfig(),
		clonePrefix: "shots_test",
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	ctx := context.Background()
	db, cloneName, err := defaultTemplateRegistry.openClone(ctx, baseURL, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		_ = defaultTemplateRegistry.dropClone(baseURL, cloneName)
	})
	return db
}

// CleanupTemplates drops all process-level template databases created by
// OpenTemplateCloned and closes cached admin pools. Safe to call in TestMain
// and idempotent across repeated invocations.
func CleanupTemplates() error {
	return defaultTemplateRegistry.cleanupTemplates()
}

// SharedPoolOption customizes OpenSharedPool.
type SharedPoolOption func(*sharedPoolConfig)

type sharedPoolConfig struct {
	poolConfig *database.PoolConfig
}

// WithSharedPoolConfig overrides the pool configuration for OpenSharedPool.
func WithSharedPoolConfig(cfg database.PoolConfig) SharedPoolOption {
	return func(c *sharedPoolConfig) {
		copyCfg := cfg
		c.poolConfig = &copyCfg
	}
}

type sharedPoolKey struct {
	dsn               string
	customPool        bool
	maxOpenConns      int
	maxIdleConns      int
	connMaxLifetime   time.Duration
	connMaxIdleTime   time.Duration
	statementTimeout  time.Duration
	idleInTxTimeout   time.Duration
	lockTimeout       time.Duration
	queryExecMode     pgx.QueryExecMode
	transactionPooler bool
}

func makeSharedPoolKey(dsn string, cfg sharedPoolConfig) sharedPoolKey {
	k := sharedPoolKey{dsn: dsn}
	if cfg.poolConfig != nil {
		k.customPool = true
		k.maxOpenConns = cfg.poolConfig.MaxOpenConns
		k.maxIdleConns = cfg.poolConfig.MaxIdleConns
		k.connMaxLifetime = cfg.poolConfig.ConnMaxLifetime
		k.connMaxIdleTime = cfg.poolConfig.ConnMaxIdleTime
		k.statementTimeout = cfg.poolConfig.StatementTimeout
		k.idleInTxTimeout = cfg.poolConfig.IdleInTxTimeout
		k.lockTimeout = cfg.poolConfig.LockTimeout
		k.queryExecMode = cfg.poolConfig.QueryExecMode
		k.transactionPooler = cfg.poolConfig.TransactionPooler
	}
	return k
}

type sharedPoolEntry struct {
	once   sync.Once
	mu     sync.Mutex
	db     *database.Database
	err    error
	closed bool
}

type sharedPoolRegistry struct {
	mu      sync.Mutex
	entries map[sharedPoolKey]*sharedPoolEntry
	opener  func(ctx context.Context, dsn string, cfg sharedPoolConfig) (*database.Database, error)
}

func newSharedPoolRegistry(opener func(ctx context.Context, dsn string, cfg sharedPoolConfig) (*database.Database, error)) *sharedPoolRegistry {
	return &sharedPoolRegistry{
		entries: make(map[sharedPoolKey]*sharedPoolEntry),
		opener:  opener,
	}
}

func openVerifiedSharedPool(ctx context.Context, dsn string, cfg sharedPoolConfig) (*database.Database, error) {
	poolCfg := database.DefaultPoolConfig()
	if cfg.poolConfig != nil {
		poolCfg = *cfg.poolConfig
	}
	db, err := database.OpenWithOptions(ctx, dsn, poolCfg)
	if err != nil {
		return nil, err
	}
	var currentDB string
	if err := db.SQL.QueryRowContext(ctx, `SELECT current_database()`).Scan(&currentDB); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("dbtest: verify current_database(): %w", err)
	}
	if !strings.Contains(strings.ToLower(currentDB), "test") {
		_ = db.Close()
		return nil, fmt.Errorf("dbtest: refusing non-test database %q (name must contain \"test\")", currentDB)
	}
	return db, nil
}

func (r *sharedPoolRegistry) getOrOpen(ctx context.Context, dsn string, cfg sharedPoolConfig) (*database.Database, error) {
	if _, err := ValidateTestDatabaseURL(dsn); err != nil {
		return nil, err
	}
	key := makeSharedPoolKey(dsn, cfg)
	r.mu.Lock()
	entry, ok := r.entries[key]
	if !ok {
		entry = &sharedPoolEntry{}
		r.entries[key] = entry
	}
	r.mu.Unlock()

	entry.once.Do(func() {
		db, err := r.opener(ctx, dsn, cfg)
		entry.mu.Lock()
		if entry.closed && db != nil {
			entry.mu.Unlock()
			_ = db.Close()
			entry.err = errors.New("dbtest: shared pool closed during initialization")
			return
		}
		entry.db = db
		entry.err = err
		entry.mu.Unlock()
	})
	if entry.err != nil {
		r.mu.Lock()
		if r.entries[key] == entry {
			delete(r.entries, key)
		}
		r.mu.Unlock()
		return nil, entry.err
	}
	entry.mu.Lock()
	db := entry.db
	entry.mu.Unlock()
	return db, nil
}

func (r *sharedPoolRegistry) closeAll() error {
	r.mu.Lock()
	entries := make([]*sharedPoolEntry, 0, len(r.entries))
	for k, entry := range r.entries {
		entries = append(entries, entry)
		delete(r.entries, k)
	}
	r.mu.Unlock()

	var errs []error
	for _, entry := range entries {
		entry.mu.Lock()
		entry.closed = true
		db := entry.db
		entry.db = nil
		entry.mu.Unlock()
		if db != nil {
			if err := db.Close(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

var defaultSharedPools = newSharedPoolRegistry(openVerifiedSharedPool)

// OpenSharedPool returns a process-shared *database.Database pool for dsn,
// reusing one pool across all tests in the package without closing it on
// individual test cleanup. dsn must target a database whose name contains
// "test". Safe for concurrent use across t.Parallel() tests.
//
// Callers must not mutate pool-level settings (such as SetMaxOpenConns),
// register process-wide hooks/interceptors on Client, or close the returned
// pool; wrap SQL in a per-test ent.Client for hooks or open a dedicated pool
// when custom pool limits are required.
func OpenSharedPool(t testing.TB, dsn string, opts ...SharedPoolOption) *database.Database {
	t.Helper()
	var cfg sharedPoolConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	db, err := defaultSharedPools.getOrOpen(context.Background(), dsn, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// CloseSharedPools closes all pools cached by OpenSharedPool. Suitable for use
// at the end of TestMain.
func CloseSharedPools() error {
	return defaultSharedPools.closeAll()
}

// FailureLogBuffer buffers Ent debug SQL log lines and flushes them only when
// a test fails (or verbose SQL logging is explicitly requested). Safe for
// concurrent use.
type FailureLogBuffer struct {
	mu        sync.Mutex
	maxLines  int
	lines     []string
	truncated int
}

// NewFailureLogBuffer creates a FailureLogBuffer capped at maxLines (defaults
// to 4096 when maxLines <= 0).
func NewFailureLogBuffer(maxLines int) *FailureLogBuffer {
	if maxLines <= 0 {
		maxLines = defaultMaxLogLines
	}
	return &FailureLogBuffer{maxLines: maxLines}
}

// Log matches ent.Log's func(...any) signature and records one formatted line.
func (b *FailureLogBuffer) Log(args ...any) {
	line := strings.TrimRight(fmt.Sprintln(args...), "\n")
	b.mu.Lock()
	if len(b.lines) < b.maxLines {
		b.lines = append(b.lines, line)
	} else {
		b.truncated++
	}
	b.mu.Unlock()
}

// Entries returns a copy of all buffered log lines.
func (b *FailureLogBuffer) Entries() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, len(b.lines))
	copy(out, b.lines)
	return out
}

// Len returns the number of buffered log lines.
func (b *FailureLogBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.lines)
}

// Reset clears all buffered log lines and truncation counters.
func (b *FailureLogBuffer) Reset() {
	b.mu.Lock()
	b.lines = nil
	b.truncated = 0
	b.mu.Unlock()
}

// Flush writes buffered SQL log lines to t.Log only if always is true or
// t.Failed() is true.
func (b *FailureLogBuffer) Flush(t testing.TB, always bool) {
	t.Helper()
	b.FlushTo(func(msg string) { t.Log(msg) }, t.Failed(), always)
}

// FlushTo emits buffered SQL log lines to emit only when failed or always is
// true. Exported for deterministic unit testing without failing a real test.
func (b *FailureLogBuffer) FlushTo(emit func(string), failed, always bool) {
	if emit == nil || (!failed && !always) {
		return
	}
	b.mu.Lock()
	if len(b.lines) == 0 {
		b.mu.Unlock()
		return
	}
	lines := make([]string, len(b.lines))
	copy(lines, b.lines)
	truncated := b.truncated
	b.mu.Unlock()

	var sb strings.Builder
	sb.WriteString("Ent SQL log:\n")
	for _, line := range lines {
		sb.WriteString("  ")
		sb.WriteString(line)
		sb.WriteByte('\n')
	}
	if truncated > 0 {
		fmt.Fprintf(&sb, "  ... (%d additional SQL log lines truncated)\n", truncated)
	}
	emit(strings.TrimRight(sb.String(), "\n"))
}

// TestClientOption customizes NewTestClient.
type TestClientOption func(*testClientConfig)

type testClientConfig struct {
	alwaysLog    bool
	alwaysLogSet bool
	maxLogLines  int
	entOpts      []ent.Option
}

// WithAlwaysLogSQL flushes buffered Ent SQL logs even when the test passes.
func WithAlwaysLogSQL() TestClientOption {
	return func(c *testClientConfig) {
		c.alwaysLog = true
		c.alwaysLogSet = true
	}
}

// WithVerboseSQL explicitly controls whether buffered Ent SQL logs are flushed
// on passing tests (overriding the DBTEST_LOG_SQL environment variable).
func WithVerboseSQL(enabled bool) TestClientOption {
	return func(c *testClientConfig) {
		c.alwaysLog = enabled
		c.alwaysLogSet = true
	}
}

// WithMaxLogLines sets the maximum number of buffered Ent SQL log lines.
func WithMaxLogLines(maxLines int) TestClientOption {
	return func(c *testClientConfig) {
		c.maxLogLines = maxLines
	}
}

// WithEntOptions appends additional ent.Option values when constructing the
// test client.
func WithEntOptions(opts ...ent.Option) TestClientOption {
	return func(c *testClientConfig) {
		c.entOpts = append(c.entOpts, opts...)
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

// NewTestClient returns a recorded Ent client sharing d.SQL (matching
// NewRecordedClient's non-closing semantics) with Ent debug SQL logging
// buffered and flushed to t.Log ONLY when t.Failed() (or when WithAlwaysLogSQL
// / DBTEST_LOG_SQL=1 is enabled).
func NewTestClient(t testing.TB, d *database.Database, opts ...TestClientOption) (*ent.Client, *QueryRecorder) {
	t.Helper()
	if d == nil || d.SQL == nil {
		t.Fatal("dbtest: NewTestClient requires a non-nil *database.Database with an open SQL pool")
	}
	var cfg testClientConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	alwaysLog := cfg.alwaysLog
	if !cfg.alwaysLogSet {
		alwaysLog = envTruthy("DBTEST_LOG_SQL")
	}
	base := entsql.OpenDB(dialect.Postgres, d.SQL)
	driver, recorder := NewRecordingDriver(nonClosingDriver{Driver: base})
	logBuf := NewFailureLogBuffer(cfg.maxLogLines)
	t.Cleanup(func() {
		logBuf.Flush(t, alwaysLog)
	})

	entOpts := make([]ent.Option, 0, 3+len(cfg.entOpts))
	entOpts = append(entOpts, ent.Driver(driver), ent.Debug(), ent.Log(logBuf.Log))
	entOpts = append(entOpts, cfg.entOpts...)
	return ent.NewClient(entOpts...), recorder
}

// WithRollbackTx executes fn inside a PostgreSQL transaction that is always
// rolled back when fn returns (or panics / calls t.Fatal). Both the Ent client
// and raw *stdsql.Tx share the same underlying transaction, and nested
// client.Tx / client.BeginTx calls use PostgreSQL SAVEPOINTs so domain code
// that opens transactions works transparently while all changes roll back.
func WithRollbackTx(t testing.TB, d *database.Database, fn func(ctx context.Context, client *ent.Client, tx *stdsql.Tx)) {
	t.Helper()
	if d == nil || d.SQL == nil {
		t.Fatal("dbtest: WithRollbackTx requires a non-nil *database.Database with an open SQL pool")
	}
	if fn == nil {
		t.Fatal("dbtest: WithRollbackTx requires a non-nil callback")
	}
	ctx := t.Context()
	sqlTx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("dbtest: begin rollback tx: %v", err)
	}
	defer func() {
		if rbErr := sqlTx.Rollback(); rbErr != nil && !errors.Is(rbErr, stdsql.ErrTxDone) {
			t.Errorf("dbtest: rollback tx: %v", rbErr)
		}
	}()

	txBase := entsql.NewDriver(dialect.Postgres, entsql.Conn{ExecQuerier: sqlTx})
	drv := &savepointDriver{
		Driver: nonClosingDriver{Driver: txBase},
		sqlTx:  sqlTx,
	}
	logBuf := NewFailureLogBuffer(defaultMaxLogLines)
	alwaysLog := envTruthy("DBTEST_LOG_SQL")
	t.Cleanup(func() {
		logBuf.Flush(t, alwaysLog)
	})

	client := ent.NewClient(ent.Driver(drv), ent.Debug(), ent.Log(logBuf.Log))
	fn(ctx, client, sqlTx)
}

type savepointDriver struct {
	dialect.Driver
	sqlTx *stdsql.Tx
	seq   atomic.Uint64
}

func (d *savepointDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	return d.BeginTx(ctx, nil)
}

func (d *savepointDriver) BeginTx(ctx context.Context, _ *stdsql.TxOptions) (dialect.Tx, error) {
	name := fmt.Sprintf("dbtest_sp_%d", d.seq.Add(1))
	if _, err := d.sqlTx.ExecContext(ctx, "SAVEPOINT "+pgx.Identifier{name}.Sanitize()); err != nil {
		return nil, fmt.Errorf("dbtest: create savepoint %s: %w", name, err)
	}
	return &savepointTx{
		Driver: d.Driver,
		sqlTx:  d.sqlTx,
		name:   name,
	}, nil
}

type savepointTx struct {
	dialect.Driver
	sqlTx *stdsql.Tx
	name  string
	mu    sync.Mutex
	done  bool
}

func (s *savepointTx) Commit() error {
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return stdsql.ErrTxDone
	}
	s.done = true
	s.mu.Unlock()

	_, err := s.sqlTx.ExecContext(context.Background(), "RELEASE SAVEPOINT "+pgx.Identifier{s.name}.Sanitize())
	return err
}

func (s *savepointTx) Rollback() error {
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return stdsql.ErrTxDone
	}
	s.done = true
	s.mu.Unlock()

	quoted := pgx.Identifier{s.name}.Sanitize()
	if _, err := s.sqlTx.ExecContext(context.Background(), "ROLLBACK TO SAVEPOINT "+quoted); err != nil {
		return err
	}
	_, err := s.sqlTx.ExecContext(context.Background(), "RELEASE SAVEPOINT "+quoted)
	return err
}
