package platformmigrations

import (
	"context"
	"database/sql"
	"testing"
)

func TestNotificationSetChannelsUpgradePreservesOptOuts(t *testing.T) {
	RunDataMigrationTest(t, DataMigrationTestSpec{
		SpecificEnvVar: "PLATFORM_NOTIFICATION_SET_CHANNELS_UPGRADE_TEST_DATABASE_URL",
		StopBeforeFile: "20261101120000_notification_set_channels.sql",
		Seed: func(t *testing.T, ctx context.Context, db *sql.DB) {
			exec := func(query string) {
				t.Helper()
				if _, err := db.ExecContext(ctx, query); err != nil {
					t.Fatal(err)
				}
			}
			exec(`INSERT INTO organization(id,name,slug,"createdAt") VALUES('preference-org','Upgrade','preference-org',now())`)
			exec(`INSERT INTO "user"(id,name,email,"emailVerified","createdAt","updatedAt") VALUES('preference-user','Member','preference@example.test',true,now(),now())`)
			exec(`INSERT INTO platform_notification_preference(id,"organizationId","userId",events,generation,social_sets) VALUES('old-preference','preference-org','preference-user','{"post.published":{"inApp":false,"email":true,"slack":false}}',9,'{"setone":{"post.published":false}}')`)
		},
		Verify: func(t *testing.T, ctx context.Context, db *sql.DB) {
			var retained int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM platform_notification_preference WHERE id='old-preference' AND generation=9 AND social_sets='{"setone":{"post.published":false}}'::jsonb AND events='{"post.published":{"inApp":false,"email":true,"slack":false}}'::jsonb AND social_set_channels='{}'::jsonb`).Scan(&retained); err != nil || retained != 1 {
				t.Fatal("upgrade or replay changed existing choices", err)
			}
		},
	})
}
