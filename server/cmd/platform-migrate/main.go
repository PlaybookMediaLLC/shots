// Command platform-migrate applies the Screenshot Studio product schema.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/authstore"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/platformmigrations"
)

func main() {
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	ctx = tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{Reason: "cmd:platform-migrate", Source: "platform-migrate"})
	migratePool := database.PoolConfig{
		MaxOpenConns:     2,
		MaxIdleConns:     1,
		StatementTimeout: 5 * time.Minute,
		IdleInTxTimeout:  5 * time.Minute,
		LockTimeout:      -1,
	}
	db, err := database.OpenWithOptions(ctx, os.Getenv("DATABASE_URL"), migratePool)
	if err != nil {
		slog.Error("platform database unavailable", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	if err := platformmigrations.Apply(ctx, db.SQL); err != nil {
		slog.Error("platform migration failed", "error", err)
		os.Exit(1)
	}
	if err := authstore.ConfigureFounderHubWeb(ctx, db.SQL, os.Getenv("FOUNDER_HUB_WEB_ORIGIN")); err != nil {
		slog.Error("Founder Hub client configuration failed", "error", err)
		os.Exit(1)
	}
	slog.Info("platform migrations applied")
}
