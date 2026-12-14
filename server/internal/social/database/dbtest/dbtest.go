// Package dbtest gives tests a migrated, empty social database. Set
// SOCIAL_TEST_DATABASE_URL to a disposable server database (its name must
// contain "test"); tests skip when it is unset.
//
// Each test receives its own database cloned via PostgreSQL
// `CREATE DATABASE <clone> TEMPLATE <tpl>` from a once-per-process migrated
// template database, avoiding full migration replay per test.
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
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/migrations"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

const (
	pgErrCodeObjectInUse  = "55006"
	cloneRetryMaxAttempts = 6
	maxPGIdentifierLen    = 63
)

// SystemContext returns a context carrying an audited SystemViewer for test
// fixtures and cross-org repository setup.
func SystemContext(reason string) context.Context {
	if strings.TrimSpace(reason) == "" {
		reason = "social:dbtest"
	}
	return tenantctx.WithSystemViewer(context.Background(), tenantctx.SystemViewer{
		Reason: reason,
		Source: "dbtest",
	})
}

// TenantContext returns a context carrying a TenantViewer scoped to the given
// social organization ID (goOrganizationId).
func TenantContext(socialOrgID string) context.Context {
	return tenantctx.WithTenantViewer(context.Background(), tenantctx.TenantViewer{
		SocialOrganizationID: socialOrgID,
		ActorKind:            tenantctx.ActorKindSession,
		UserID:               "dbtest-user",
		Source:               "dbtest",
	})
}

func init() {
	// Set once before test workers start; rewriting time.Local during gRPC polling races.
	time.Local = time.UTC
}

// NewClient constructs a social Ent client over an arbitrary test driver
// through the canonical database.NewClient factory so runtime hooks,
// interceptors, and schema registration match production.
func NewClient(driver dialect.Driver, opts ...database.ClientOption) *ent.Client {
	return database.NewClient(driver, opts...)
}

type socialTemplateEntry struct {
	once       sync.Once
	cloneMu    sync.Mutex
	baseURL    string
	templateDB string
	initErr    error
}

type socialTemplateManager struct {
	mu         sync.Mutex
	templates  map[string]*socialTemplateEntry
	adminMu    sync.Mutex
	adminPools map[string]*stdsql.DB
	seq        atomic.Uint64
	pid        int
}

var defaultManager = &socialTemplateManager{
	templates:  make(map[string]*socialTemplateEntry),
	adminPools: make(map[string]*stdsql.DB),
	pid:        os.Getpid(),
}

// Open creates a fresh database for the test by cloning a once-per-process
// migrated social template database, and drops the clone when the test ends.
func Open(t *testing.T) *ent.Client {
	t.Helper()
	return OpenWithOptions(t)
}

// OpenWithOptions creates a fresh migrated test database (via template cloning)
// and constructs its Ent client through database.OpenWithOptions -> database.NewClient.
func OpenWithOptions(t *testing.T, opts ...database.ClientOption) *ent.Client {
	t.Helper()
	base := strings.TrimSpace(os.Getenv("SOCIAL_TEST_DATABASE_URL"))
	if base == "" {
		t.Skip("SOCIAL_TEST_DATABASE_URL is not set")
	}
	if err := validateSocialTestURL(base); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("PLATFORM_SOCIAL_ENCRYPTION_KEY") == "" {
		t.Setenv("PLATFORM_SOCIAL_ENCRYPTION_KEY", "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=")
	}

	ctx := context.Background()
	entry, err := defaultManager.getOrCreateTemplate(ctx, base)
	if err != nil {
		t.Fatal(err)
	}

	nonce, err := randomHexNonce(4)
	if err != nil {
		t.Fatal(err)
	}
	cloneName := fmt.Sprintf("social_test_%d_%d_%s", defaultManager.pid, defaultManager.seq.Add(1), nonce)
	if err := validateIdentifier(cloneName); err != nil {
		t.Fatal(err)
	}

	// Serialize CREATE DATABASE ... TEMPLATE per template so parallel tests
	// never collide on PostgreSQL SQLSTATE 55006 (source database in use).
	entry.cloneMu.Lock()
	cloneErr := defaultManager.cloneFromTemplate(ctx, base, cloneName, entry.templateDB)
	entry.cloneMu.Unlock()
	if cloneErr != nil {
		t.Fatal(cloneErr)
	}

	cloneURL, err := replaceDatabase(base, cloneName)
	if err != nil {
		_ = defaultManager.dropDatabase(context.Background(), base, cloneName)
		t.Fatal(err)
	}
	db, err := database.OpenWithOptions(ctx, cloneURL, opts...)
	if err != nil {
		_ = defaultManager.dropDatabase(context.Background(), base, cloneName)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		dropCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = defaultManager.dropDatabase(dropCtx, base, cloneName)
	})
	return db.Client
}

// CleanupTemplates drops all process-level social template databases and closes
// cached admin pools. Suitable for use in TestMain.
func CleanupTemplates() error {
	return defaultManager.cleanupTemplates()
}

func (m *socialTemplateManager) getAdminPool(ctx context.Context, baseURL string) (*stdsql.DB, error) {
	m.adminMu.Lock()
	if db, ok := m.adminPools[baseURL]; ok {
		m.adminMu.Unlock()
		return db, nil
	}
	m.adminMu.Unlock()

	cfg, err := pgx.ParseConfig(baseURL)
	if err != nil {
		return nil, fmt.Errorf("social dbtest: parse admin URL: %w", err)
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
		return nil, fmt.Errorf("social dbtest: ping admin database: %w", err)
	}

	m.adminMu.Lock()
	if existing, ok := m.adminPools[baseURL]; ok {
		m.adminMu.Unlock()
		_ = db.Close()
		return existing, nil
	}
	m.adminPools[baseURL] = db
	m.adminMu.Unlock()
	return db, nil
}

func (m *socialTemplateManager) getOrCreateTemplate(ctx context.Context, baseURL string) (*socialTemplateEntry, error) {
	m.mu.Lock()
	entry, ok := m.templates[baseURL]
	if !ok {
		entry = &socialTemplateEntry{baseURL: baseURL}
		m.templates[baseURL] = entry
	}
	m.mu.Unlock()

	entry.once.Do(func() {
		tplName, err := m.createTemplate(ctx, baseURL)
		if err != nil {
			entry.initErr = err
			return
		}
		entry.cloneMu.Lock()
		entry.templateDB = tplName
		entry.cloneMu.Unlock()
	})

	if entry.initErr != nil {
		m.mu.Lock()
		if m.templates[baseURL] == entry {
			delete(m.templates, baseURL)
		}
		m.mu.Unlock()
		return nil, entry.initErr
	}
	return entry, nil
}

func (m *socialTemplateManager) createTemplate(ctx context.Context, baseURL string) (string, error) {
	adminDB, err := m.getAdminPool(ctx, baseURL)
	if err != nil {
		return "", err
	}
	nonce, err := randomHexNonce(6)
	if err != nil {
		return "", err
	}
	tplName := fmt.Sprintf("social_tpl_%d_%s", m.pid, nonce)
	if err := validateIdentifier(tplName); err != nil {
		return "", err
	}
	createSQL, err := buildSocialCreateDBSQL(tplName, "")
	if err != nil {
		return "", err
	}
	if _, err := adminDB.ExecContext(ctx, createSQL); err != nil {
		return "", fmt.Errorf("social dbtest: create template database %q: %w", tplName, err)
	}

	cleanupPartial := func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = m.dropDatabase(dropCtx, baseURL, tplName)
	}

	tplURL, err := replaceDatabase(baseURL, tplName)
	if err != nil {
		cleanupPartial()
		return "", err
	}
	tplDB, err := database.Open(ctx, tplURL)
	if err != nil {
		cleanupPartial()
		return "", fmt.Errorf("social dbtest: open template database %q: %w", tplName, err)
	}
	if err := migrations.Apply(ctx, tplDB.SQL); err != nil {
		_ = tplDB.Close()
		cleanupPartial()
		return "", fmt.Errorf("social dbtest: apply social migrations on template %q: %w", tplName, err)
	}
	if err := tplDB.Close(); err != nil {
		cleanupPartial()
		return "", fmt.Errorf("social dbtest: close template database %q: %w", tplName, err)
	}
	terminateBackends(ctx, adminDB, tplName)
	return tplName, nil
}

func (m *socialTemplateManager) cloneFromTemplate(ctx context.Context, baseURL, cloneName, templateName string) error {
	adminDB, err := m.getAdminPool(ctx, baseURL)
	if err != nil {
		return err
	}
	cloneSQL, err := buildSocialCreateDBSQL(cloneName, templateName)
	if err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; attempt < cloneRetryMaxAttempts; attempt++ {
		if _, err := adminDB.ExecContext(ctx, cloneSQL); err == nil {
			return nil
		} else if !isPGObjectInUse(err) {
			return fmt.Errorf("social dbtest: clone %q from template %q: %w", cloneName, templateName, err)
		} else {
			lastErr = err
		}
		terminateBackends(ctx, adminDB, templateName)
		backoff := time.Duration(attempt+1) * 25 * time.Millisecond
		select {
		case <-ctx.Done():
			return fmt.Errorf("social dbtest: clone %q canceled: %w", cloneName, ctx.Err())
		case <-time.After(backoff):
		}
	}
	return fmt.Errorf("social dbtest: clone %q from template %q after retries: %w", cloneName, templateName, lastErr)
}

func (m *socialTemplateManager) dropDatabase(ctx context.Context, baseURL, name string) error {
	dropSQL, err := buildSocialDropDBSQL(name)
	if err != nil {
		return err
	}
	m.adminMu.Lock()
	adminDB, ok := m.adminPools[baseURL]
	m.adminMu.Unlock()
	if ok {
		_, err := adminDB.ExecContext(ctx, dropSQL)
		return err
	}
	cfg, err := pgx.ParseConfig(baseURL)
	if err != nil {
		return err
	}
	tempDB := stdsql.OpenDB(stdlib.GetConnector(*cfg))
	defer func() { _ = tempDB.Close() }()
	_, err = tempDB.ExecContext(ctx, dropSQL)
	return err
}

func (m *socialTemplateManager) cleanupTemplates() error {
	m.mu.Lock()
	entries := make([]*socialTemplateEntry, 0, len(m.templates))
	for k, entry := range m.templates {
		entries = append(entries, entry)
		delete(m.templates, k)
	}
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var errs []error
	for _, entry := range entries {
		entry.cloneMu.Lock()
		tplName := entry.templateDB
		baseURL := entry.baseURL
		entry.cloneMu.Unlock()
		if tplName == "" {
			continue
		}
		if err := m.dropDatabase(ctx, baseURL, tplName); err != nil {
			errs = append(errs, fmt.Errorf("drop social template %q: %w", tplName, err))
		}
	}

	m.adminMu.Lock()
	pools := make([]*stdsql.DB, 0, len(m.adminPools))
	for k, db := range m.adminPools {
		pools = append(pools, db)
		delete(m.adminPools, k)
	}
	m.adminMu.Unlock()

	for _, db := range pools {
		if err := db.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func terminateBackends(ctx context.Context, adminDB *stdsql.DB, targetDB string) {
	_, _ = adminDB.ExecContext(ctx,
		`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`,
		targetDB,
	)
}

func isPGObjectInUse(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgErrCodeObjectInUse
}

func validateSocialTestURL(rawURL string) error {
	cfg, err := pgx.ParseConfig(rawURL)
	if err != nil {
		return fmt.Errorf("SOCIAL_TEST_DATABASE_URL is invalid: %w", err)
	}
	if !strings.Contains(strings.ToLower(cfg.Database), "test") {
		return fmt.Errorf("SOCIAL_TEST_DATABASE_URL must name a disposable test database (got %q)", cfg.Database)
	}
	return nil
}

func validateIdentifier(name string) error {
	if len(name) == 0 || len(name) > maxPGIdentifierLen {
		return fmt.Errorf("social dbtest: invalid PostgreSQL identifier length %d for %q", len(name), name)
	}
	if name[0] < 'a' || name[0] > 'z' {
		return fmt.Errorf("social dbtest: PostgreSQL identifier %q must start with a lowercase letter", name)
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return fmt.Errorf("social dbtest: PostgreSQL identifier %q contains invalid byte %q", name, c)
		}
	}
	return nil
}

func buildSocialCreateDBSQL(name, template string) (string, error) {
	if err := validateIdentifier(name); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("CREATE DATABASE ")
	b.WriteString(pgx.Identifier{name}.Sanitize())
	if template != "" {
		if err := validateIdentifier(template); err != nil {
			return "", err
		}
		b.WriteString(" TEMPLATE ")
		b.WriteString(pgx.Identifier{template}.Sanitize())
	}
	return b.String(), nil
}

func buildSocialDropDBSQL(name string) (string, error) {
	if err := validateIdentifier(name); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("DROP DATABASE IF EXISTS ")
	b.WriteString(pgx.Identifier{name}.Sanitize())
	b.WriteString(" WITH (FORCE)")
	return b.String(), nil
}

func randomHexNonce(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("social dbtest: generate random nonce: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func replaceDatabase(rawURL, name string) (string, error) {
	if err := validateIdentifier(name); err != nil {
		return "", err
	}
	lower := strings.ToLower(rawURL)
	if strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://") {
		u, err := url.Parse(rawURL)
		if err != nil {
			return "", fmt.Errorf("social dbtest: parse URL: %w", err)
		}
		u.Path = "/" + name
		u.RawPath = ""
		return u.String(), nil
	}
	fields := strings.Fields(rawURL)
	replaced := false
	for i, field := range fields {
		if key, _, ok := strings.Cut(field, "="); ok && strings.EqualFold(key, "dbname") {
			fields[i] = "dbname=" + name
			replaced = true
		}
	}
	if !replaced {
		fields = append(fields, "dbname="+name)
	}
	return strings.Join(fields, " "), nil
}
