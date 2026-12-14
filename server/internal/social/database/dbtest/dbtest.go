// Package dbtest gives tests a migrated, empty social database. Set
// SOCIAL_TEST_DATABASE_URL to a disposable server database (its name must
// contain "test"); tests skip when it is unset.
package dbtest

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/migrations"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/lucsky/cuid"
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

// Open creates a fresh database for the test, applies the social migrations,
// and drops it when the test ends.
func Open(t *testing.T) *ent.Client {
	t.Helper()
	return OpenWithOptions(t)
}

// OpenWithOptions creates a fresh migrated test database and constructs its
// Ent client through database.OpenWithOptions -> database.NewClient.
func OpenWithOptions(t *testing.T, opts ...database.ClientOption) *ent.Client {
	t.Helper()
	base := os.Getenv("SOCIAL_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("SOCIAL_TEST_DATABASE_URL is not set")
	}
	if !strings.Contains(base, "test") {
		t.Fatal("SOCIAL_TEST_DATABASE_URL must name a disposable test database")
	}
	if os.Getenv("PLATFORM_SOCIAL_ENCRYPTION_KEY") == "" {
		t.Setenv("PLATFORM_SOCIAL_ENCRYPTION_KEY", "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=")
	}
	ctx := context.Background()
	admin, err := database.Open(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := "social_test_" + strings.ToLower(cuid.New())
	if _, err := admin.SQL.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	url := replaceDatabase(base, name)
	db, err := database.OpenWithOptions(ctx, url, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, db.SQL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		_, _ = admin.SQL.ExecContext(context.Background(), fmt.Sprintf("DROP DATABASE IF EXISTS %s WITH (FORCE)", name))
		admin.Close()
	})
	return db.Client
}

func replaceDatabase(url, name string) string {
	query := ""
	if i := strings.Index(url, "?"); i >= 0 {
		url, query = url[:i], url[i:]
	}
	return url[:strings.LastIndex(url, "/")+1] + name + query
}
