// Command social-migrate applies the social schema before the API and workers start.
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/migrations"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ctx = tenantctx.WithSystemViewer(ctx, tenantctx.SystemViewer{
		Reason: "social:migration-bootstrap",
		Source: "cmd/social-migrate",
	})

	db, err := database.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		slog.Error("Social database unavailable", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	if err := migrations.Apply(ctx, db.SQL); err != nil {
		slog.Error("Social migration failed", "error", err)
		os.Exit(1)
	}
	slog.Info("Social migrations applied")
}
