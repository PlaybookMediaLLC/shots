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

func TestLinkedQuoteUpgradeKeepsPendingConfirmation(t *testing.T) {
	RunDataMigrationTest(t, DataMigrationTestSpec{
		SpecificEnvVar: "PLATFORM_LINKED_QUOTE_UPGRADE_TEST_DATABASE_URL",
		StopBeforeFile: "20261217162000",
		Seed: func(t *testing.T, ctx context.Context, db *sql.DB) {
			_, err := db.ExecContext(ctx, `INSERT INTO organization(id,name,slug,"createdAt") VALUES('link-org','Upgrade','link-org',now());
   INSERT INTO "user"(id,name,email,"updatedAt") VALUES('link-user','Upgrade','link@example.test',now());
   INSERT INTO social_set (id,"organizationId",name,"publicSlug") VALUES ('link-set','link-org','Team','link-set');
   INSERT INTO channel_connection(id,"organizationId",provider,"externalAccountId",platform,"secretReference","createdByUserId","socialSetId","updatedAt")
     VALUES ('link-channel','link-org','social','link-account','linkedin','SOCIAL_API_KEY','link-user','link-set',now());
   INSERT INTO content_draft(id,"organizationId","socialSetId",title,body,"plainText","assetIds","channelConnectionIds")
     VALUES('link-draft','link-org','link-set','Plan','[]','Release','[]','["link-channel"]');
   INSERT INTO scheduled_post(id,"organizationId","channelConnectionId","contentDraftId","socialSetId",status,caption,"scheduledFor","idempotencyKey","updatedAt")
     VALUES('link-post','link-org','link-channel','link-draft','link-set','SCHEDULED','Release',now(),'link-post',now());
   INSERT INTO cross_account_quote(id,"organizationId","rootScheduledPostId","quoteSocialSetId","quoteChannelConnectionId",platform,caption,"delayMinutes")
     VALUES('link-quote','link-org','link-post','link-set','link-channel','linkedin','Release note',30);
   INSERT INTO release(id,"organizationId",title,"benefitStatement","updatedAt") VALUES ('link-release','link-org','Launch','Available',now());
   INSERT INTO asset(id,"organizationId","objectKey","mediaType",bytes,"updatedAt") VALUES ('link-asset','link-org','link-org/art.png','image/png',1,now());
   INSERT INTO design(id,"organizationId",name,document,"updatedAt") VALUES ('link-design','link-org','Campaign','{}',now());
   INSERT INTO creative_variant(id,"designId","organizationId","createdByUserId","releaseId","sourceAssetId","aspectRatio",revision,"updatedAt")
     VALUES ('link-variant','link-design','link-org','link-user','link-release','link-asset','1:1',1,now());
   INSERT INTO scheduled_post(id,"organizationId","channelConnectionId","variantId","socialSetId",status,caption,"scheduledFor","idempotencyKey","updatedAt")
     VALUES('variant-post','link-org','link-channel','link-variant','link-set','SCHEDULED','Launch',now(),'variant-post',now());
   INSERT INTO cross_account_quote(id,"organizationId","rootScheduledPostId","quoteSocialSetId","quoteChannelConnectionId",platform,caption,"delayMinutes")
     VALUES('variant-quote','link-org','variant-post','link-set','link-channel','linkedin','Launch note',45)`)
			if err != nil {
				t.Fatal(err)
			}
		},
		Verify: func(t *testing.T, ctx context.Context, db *sql.DB) {
			var rows int
			err := db.QueryRowContext(ctx, `SELECT count(*) FROM cross_account_quote WHERE id='link-quote' AND "organizationId"='link-org'
    AND "rootDraftId"='link-draft' AND "rootChannelConnectionId"='link-channel' AND "rootScheduledPostId"='link-post'
    AND "confirmedByUserId" IS NULL AND "childScheduledPostId" IS NULL AND status='WAITING' AND caption='Release note' AND "delayMinutes"=30`).Scan(&rows)
			if err != nil || rows != 1 {
				t.Fatalf("pending quote lost or authorized without its author: count=%d err=%v", rows, err)
			}
			err = db.QueryRowContext(ctx, `SELECT count(*) FROM cross_account_quote WHERE id='variant-quote' AND "organizationId"='link-org'
    AND "rootDraftId" IS NULL AND "rootChannelConnectionId"='link-channel' AND "rootScheduledPostId"='variant-post'
    AND "confirmedByUserId" IS NULL AND "childScheduledPostId" IS NULL AND status='WAITING' AND caption='Launch note' AND "delayMinutes"=45`).Scan(&rows)
			if err != nil || rows != 1 {
				t.Fatalf("variant quote lost its source or became authorized: count=%d err=%v", rows, err)
			}
			if _, err = db.ExecContext(ctx, `INSERT INTO cross_account_quote (id,"organizationId","rootScheduledPostId","quoteSocialSetId","quoteChannelConnectionId",platform,caption,"delayMinutes",status)
 VALUES ('old-writer','link-org','link-post','link-set','link-channel','linkedin','Late confirmation',45,'PENDING')`); err != nil {
				t.Fatal(err)
			}
			// Replay the previous worker's lookup after upgrade, including during a rolling deployment.
			err = db.QueryRowContext(ctx, `SELECT count(*) FROM cross_account_quote WHERE "organizationId"='link-org'
   AND "rootScheduledPostId" IN ('link-post','variant-post') AND status='PENDING'`).Scan(&rows)
			if err != nil || rows != 0 {
				t.Errorf("old worker can release %d links without confirmation: %v", rows, err)
			}
			err = db.QueryRowContext(ctx, `SELECT count(*) FROM cross_account_quote WHERE id='old-writer' AND status='WAITING' AND "rootDraftId"='link-draft'
 AND "rootChannelConnectionId"='link-channel' AND "confirmedByUserId" IS NULL AND "childScheduledPostId" IS NULL`).Scan(&rows)
			if err != nil || rows != 1 {
				t.Errorf("old writer left an unrecoverable link: %d, %v", rows, err)
			}
			if _, err = db.ExecContext(ctx, `UPDATE cross_account_quote SET "rootScheduledPostId"=NULL WHERE id='link-quote'`); err != nil {
				t.Fatalf("cannot unschedule an unconfirmed source: %v", err)
			}
		},
	})
}
