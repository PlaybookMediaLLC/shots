package platformmigrations

import (
	"context"
	"database/sql"
	"testing"
)

func TestNotificationUpgradePreservesHistoricalRows(t *testing.T) {
	RunDataMigrationTest(t, DataMigrationTestSpec{
		SpecificEnvVar:        "PLATFORM_MIGRATION_UPGRADE_TEST_DATABASE_URL",
		StopBeforeFile:        "20261026090000",
		ApplySocialBeforeSeed: true,
		Seed: func(t *testing.T, ctx context.Context, db *sql.DB) {
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := db.ExecContext(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`INSERT INTO organization(id,name,slug,"createdAt") VALUES('upgrade-workspace','Upgrade','upgrade-workspace',now())`)
			exec(`INSERT INTO "user"(id,name,email,"emailVerified","createdAt","updatedAt") VALUES('upgrade-person','Person','fixture@example.test',true,now(),now())`)
			exec(`INSERT INTO member(id,"organizationId","userId",role,"createdAt") VALUES('upgrade-member','upgrade-workspace','upgrade-person','owner',now())`)
			exec(`INSERT INTO outbox_event(id,"organizationId",type,"aggregateType","aggregateId",payload,"idempotencyKey",attempts) VALUES('upgrade-review','upgrade-workspace','campaign_posts.submitted','campaign','old-campaign','{}','upgrade-review',2)`)
			exec(`INSERT INTO integration_connection(id,"organizationId",provider,"externalId","displayName","encryptedCredentials",scopes,"createdAt","updatedAt") VALUES('upgrade-slack','upgrade-workspace','SLACK','T123','Slack','v1.original-ciphertext','[]',now(),now())`)
			exec(`INSERT INTO "Organization"(id,name,"updatedAt") VALUES('upgrade-social','Legacy',now())`)
			exec(`INSERT INTO "User"(id,email,"providerName",timezone,"updatedAt","sendSuccessEmails","lastReadNotifications") VALUES('upgrade-legacy-person','legacy@example.test','LOCAL',0,now(),false,now())`)
			exec(`INSERT INTO "Notifications"(id,"organizationId",content,"createdAt","updatedAt") VALUES('upgrade-notification','upgrade-social','Preserve uncertain read status',now()-interval '1 day',now())`)
		},
		Verify: func(t *testing.T, ctx context.Context, db *sql.DB) {
			var version, attempts, inboxes, deliveries int
			var ciphertext, content string
			var successEmail bool
			if err := db.QueryRowContext(ctx, `SELECT notification_version,attempts FROM outbox_event WHERE id='upgrade-review'`).Scan(&version, &attempts); err != nil || version != 0 || attempts != 2 {
				t.Fatalf("historical review changed: %d %d %v", version, attempts, err)
			}
			if err := db.QueryRowContext(ctx, `SELECT "encryptedCredentials" FROM integration_connection WHERE id='upgrade-slack'`).Scan(&ciphertext); err != nil || ciphertext != "v1.original-ciphertext" {
				t.Fatalf("legacy credentials changed: %v", err)
			}
			if err := db.QueryRowContext(ctx, `SELECT content FROM "Notifications" WHERE id='upgrade-notification'`).Scan(&content); err != nil || content != "Preserve uncertain read status" {
				t.Fatalf("legacy inbox removed: %v", err)
			}
			if err := db.QueryRowContext(ctx, `SELECT "sendSuccessEmails" FROM "User" WHERE id='upgrade-legacy-person'`).Scan(&successEmail); err != nil || successEmail {
				t.Fatalf("legacy preference changed: %v", err)
			}
			if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM platform_notification_inbox),(SELECT count(*) FROM platform_notification_delivery)`).Scan(&inboxes, &deliveries); err != nil || inboxes != 0 || deliveries != 0 {
				t.Fatalf("historical fan-out: %d %d %v", inboxes, deliveries, err)
			}
		},
	})
}
