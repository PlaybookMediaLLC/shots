package platformmigrations

import (
	"context"
	"database/sql"
	"testing"
)

func TestTypefullyUpgradePreservesContentAndNotificationOptOut(t *testing.T) {
	RunDataMigrationTest(t, DataMigrationTestSpec{
		SpecificEnvVar: "PLATFORM_TYPEFULLY_UPGRADE_TEST_DATABASE_URL",
		StopBeforeFile: "20261102090000",
		Seed: func(t *testing.T, ctx context.Context, db *sql.DB) {
			exec := func(q string) {
				t.Helper()
				if _, err := db.ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			exec(`INSERT INTO organization(id,name,slug,"createdAt") VALUES('tf-upgrade','Upgrade','tf-upgrade',now())`)
			exec(`INSERT INTO content_draft(id,"organizationId",title,body,"plainText","assetIds","channelConnectionIds",version,"reviewStatus","approvedVersion") VALUES('tf-draft','tf-upgrade','Reviewed','[{"type":"p","children":[{"text":"Keep me"}]}]','Keep me','[]','[]',7,'approved',7)`)
			exec(`INSERT INTO platform_notification_policy("organizationId",events,generation) VALUES('tf-upgrade','{"post.published":{"inApp":true,"email":false,"slack":false}}',9)`)
			exec(`INSERT INTO "user"(id,name,email,"updatedAt") VALUES('tf-user','Upgrade','tf-user@example.test',now())`)
			exec(`INSERT INTO user_preference("userId",theme,version) VALUES('tf-user','light',3)`)
		},
		Verify: func(t *testing.T, ctx context.Context, db *sql.DB) {
			var kept bool
			if err := db.QueryRowContext(ctx, `SELECT version=7 AND "approvedVersion"=7 AND "reviewStatus"='approved' AND "plainText"='Keep me' AND "suppressSlackOnPublish"=false FROM content_draft WHERE id='tf-draft'`).Scan(&kept); err != nil || !kept {
				t.Fatal("migration changed reviewed content", err)
			}
			if err := db.QueryRowContext(ctx, `SELECT generation=9 AND events->'post.published'->>'slack'='false' AND social_set_slack_channels='{}'::jsonb FROM platform_notification_policy WHERE "organizationId"='tf-upgrade'`).Scan(&kept); err != nil || !kept {
				t.Fatal("migration changed explicit notification opt-out", err)
			}
			if err := db.QueryRowContext(ctx, `SELECT theme='light' AND version=3 AND "accentColor"='' FROM user_preference WHERE "userId"='tf-user'`).Scan(&kept); err != nil || !kept {
				t.Fatal("migration changed personal preferences", err)
			}
			for _, table := range []string{"platform_social_observation", "platform_draft_import"} {
				var count int
				if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&count); err != nil || count != 0 {
					t.Fatal("migration fabricated observations or receipts", table, count, err)
				}
			}
		},
	})
}
