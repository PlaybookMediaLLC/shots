package platformmigrations

import (
	"context"
	"database/sql"
	"testing"
)

func TestNotificationSourceUpgradePreservesHistoricalState(t *testing.T) {
	insert := `INSERT INTO outbox_event(id,"organizationId",type,"aggregateType","aggregateId",payload,"idempotencyKey") VALUES($1,'source-org','activity.member.mentioned','content_draft','source-draft','{}',$1)`
	RunDataMigrationTest(t, DataMigrationTestSpec{
		SpecificEnvVar: "PLATFORM_NOTIFICATION_SOURCE_UPGRADE_TEST_DATABASE_URL",
		StopBeforeFile: "20261101100000_notification_source_context.sql",
		ReplayCount:    1,
		Seed: func(t *testing.T, ctx context.Context, db *sql.DB) {
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := db.ExecContext(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`INSERT INTO organization(id,name,slug,"createdAt") VALUES('source-org','Upgrade','source-org',now())`)
			exec(`INSERT INTO "user"(id,name,email,"emailVerified","createdAt","updatedAt") VALUES('source-user','Member','source@example.test',true,now(),now())`)
			exec(`INSERT INTO social_set(id,"organizationId",name,"publicSlug") VALUES('source-set','source-org','Original source','source-set')`)
			exec(`INSERT INTO content_draft(id,"organizationId",title,body,"plainText","assetIds","channelConnectionIds","createdByUserId","socialSetId") VALUES('source-draft','source-org','Draft','{}','','[]','[]','source-user','source-set')`)
			exec(insert, "historical-event")
			exec(`INSERT INTO platform_notification_inbox(id,"organizationId","userId",event_id,kind,resource_type,resource_id,description,href,read_at,archived_at) VALUES('historical-receipt','source-org','source-user','historical-event','member.mentioned','content_draft','source-draft','Original description','/drafts/source-draft',now(),now())`)
		},
		Verify: func(t *testing.T, ctx context.Context, db *sql.DB) {
			if _, err := db.ExecContext(ctx, insert, "new-event"); err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct{ event, source string }{{"historical-event", ""}, {"new-event", "source-set"}} {
				var source string
				if err := db.QueryRowContext(ctx, `SELECT notification_social_set_id FROM outbox_event WHERE id=$1`, tc.event).Scan(&source); err != nil || source != tc.source {
					t.Fatalf("source for %s: %q %v", tc.event, source, err)
				}
			}
			if err := Apply(ctx, db); err != nil {
				t.Fatal(err)
			}
			var retained int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM platform_notification_inbox WHERE id='historical-receipt' AND description='Original description' AND read_at IS NOT NULL AND archived_at IS NOT NULL`).Scan(&retained); err != nil || retained != 1 {
				t.Fatal("upgrade or replay changed historical recipient state", err)
			}
		},
	})
}
