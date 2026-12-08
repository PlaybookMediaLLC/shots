package maintenance

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (s *Store) Outbox(ctx context.Context) (int, error) {
	// A crashed eighth attempt must become dead-lettered, not stranded forever.
	_, err := s.DB.ExecContext(ctx, `UPDATE outbox_event SET "processingAt"=NULL WHERE "deliveredAt" IS NULL AND "deadLetteredAt" IS NULL AND "processingAt" < now()-interval '10 minutes'`)
	if err != nil {
		return 0, err
	}
	// Legacy review intents stay pending until their recipient migration commits.
	// Outbound webhook events (webhook.*) belong to the webhooks job.
	// GitHub enrichment retries at exponentially spaced offsets from acceptance
	// (1, 2, 4, ... 64 minutes), independent of worker restarts. Other event
	// families retain their existing retry behavior.
	candidates, err := ids(ctx, s.DB, `SELECT e.id FROM outbox_event e WHERE e."deliveredAt" IS NULL AND e.type NOT LIKE 'webhook.%' AND NOT (e.notification_version=0 AND e.type IN ('campaign_posts.submitted','campaign_posts.decided')) AND e."deadLetteredAt" IS NULL AND e."processingAt" IS NULL AND (e.type <> 'github.observation' OR e.attempts=0 OR e."createdAt" <= now() - power(2,LEAST(e.attempts,8))*interval '30 seconds') AND ((e."aggregateType"='asset' AND e.type='asset.deleted') OR NOT EXISTS(SELECT 1 FROM workspace_deletion w WHERE w."organizationId"=e."organizationId" AND w.status <> 'CANCELLED')) ORDER BY e."createdAt" LIMIT 100`)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, id := range candidates {
		if ctx.Err() != nil {
			return count, ctx.Err()
		}
		var org, kind, aggregate, resource string
		var attempts int
		var created time.Time
		err = s.DB.QueryRowContext(ctx, `UPDATE outbox_event e SET "processingAt"=now(),attempts=attempts+1 WHERE id=$1 AND "deliveredAt" IS NULL AND type NOT LIKE 'webhook.%' AND NOT (notification_version=0 AND type IN ('campaign_posts.submitted','campaign_posts.decided')) AND "deadLetteredAt" IS NULL AND "processingAt" IS NULL AND (type <> 'github.observation' OR attempts=0 OR "createdAt" <= now() - power(2,LEAST(attempts,8))*interval '30 seconds') AND (("aggregateType"='asset' AND type='asset.deleted') OR NOT EXISTS(SELECT 1 FROM workspace_deletion w WHERE w."organizationId"=e."organizationId" AND w.status <> 'CANCELLED')) RETURNING "organizationId",type,"aggregateType","aggregateId",attempts,"createdAt"`, id).Scan(&org, &kind, &aggregate, &resource, &attempts, &created)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return count, err
		}
		var failure error
		switch {
		case attempts > 8:
			failure = fmt.Errorf("outbox retry budget exhausted after worker interruption")
		case strings.HasPrefix(kind, "activity."):
		// Notification delivery has independent processing state.
		case aggregate == "asset" && kind == "asset.deleted":
			if s.Objects == nil {
				failure = errors.New("object storage is unavailable")
				break
			}
			var key string
			var uploadID sql.NullString
			failure = s.DB.QueryRowContext(ctx, `SELECT "objectKey","uploadId" FROM asset WHERE id=$1 AND "organizationId"=$2 AND status='DELETED'`, resource, org).Scan(&key, &uploadID)
			// The ledger entry comes first, so no bytes are gone that the ledger does not name.
			if failure == nil {
				failure = s.recordDeletion(ctx, DeletionRecord{Kind: "asset", OrganizationID: org, ID: resource, EventID: id, RequestedAt: created.UTC()})
			}
			// An unfinished multipart upload's parts are not the object; discard them too.
			if aborter, ok := s.Objects.(uploadAborter); failure == nil && uploadID.Valid && ok {
				failure = aborter.AbortUpload(ctx, org, key, uploadID.String)
			}
			if failure == nil {
				failure = s.Objects.Delete(ctx, org, key)
			}
		case s.Events != nil && productEvent(kind):
			_, failure = s.Events.HandleOutboxEvent(ctx, id, org, kind, resource)
		default:
			var eligible bool
			if aggregate == "asset" && (kind == "asset.uploaded" || kind == "asset.generated") {
				failure = s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM asset WHERE id=$1 AND "organizationId"=$2 AND status='UPLOADED')`, resource, org).Scan(&eligible)
			} else if aggregate == "release" {
				failure = s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM release WHERE id=$1 AND "organizationId"=$2 AND status <> 'CANCELLED')`, resource, org).Scan(&eligible)
			}
			if failure == nil && !eligible {
				failure = fmt.Errorf("tenant resource is no longer eligible for dispatch")
			}
		}
		if ctx.Err() != nil && failure != nil {
			return count, ctx.Err()
		}
		// Persist a completed side effect even if ctx was cancelled right after it succeeded.
		recordCtx, recordCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		err = transaction(recordCtx, s.DB, func(tx *sql.Tx) error {
			if failure == nil {
				if _, e := tx.ExecContext(recordCtx, `UPDATE outbox_event SET "deliveredAt"=now(),"lastError"=NULL,"processingAt"=NULL WHERE id=$1`, id); e != nil {
					return e
				}
				return audit(recordCtx, tx, org, "product.outbox_dispatched", "outbox_event", id, "SUCCEEDED", nil)
			}
			// Persist a stable error code; network errors may include credentialed URLs.
			if _, e := tx.ExecContext(recordCtx, `UPDATE outbox_event SET "processingAt"=NULL,"lastError"='DISPATCH_FAILED',"deadLetteredAt"=CASE WHEN attempts>=8 THEN now() ELSE NULL END WHERE id=$1`, id); e != nil {
				return e
			}
			if attempts >= 8 {
				return audit(recordCtx, tx, org, "product.outbox_dead_lettered", "outbox_event", id, "FAILED", map[string]any{"attempts": attempts, "failureCode": "DISPATCH_FAILED"})
			}
			return nil
		})
		recordCancel()
		if err != nil {
			return count, err
		}
		if failure == nil {
			count++
		}
		if ctx.Err() != nil {
			return count, ctx.Err()
		}
	}
	return count, nil
}

// prunableOutbox selects the event families nothing reads once delivered:
// work items whose effects are recorded elsewhere. Activity and domain events
// are kept, because notification receipts read their scope from them and
// idempotent intake (releases, reviews, comments) finds earlier requests by
// their keys. The outbox_event_retention index has the same predicate.
const prunableOutbox = `"deliveredAt" IS NOT NULL AND "deadLetteredAt" IS NULL AND (type LIKE 'webhook.%' OR type IN ('github.observation','capture_job.dispatch','capture_connection.finish','capture_auth.dispatch','capture_auth.email','capture_bootstrap.dispatch','capture_vault.dispatch','release_automation.dispatch','release_automation.cancel','asset.deleted'))`

const retentionBatch = 1000

// OutboxRetention deletes prunable events delivered more than 30 days ago,
// a batch at a time; the audit log keeps each dispatch. Undelivered and
// dead-lettered events stay, as do events notification fan-out has not read.
func (s *Store) OutboxRetention(ctx context.Context) (int, error) {
	return s.deleteBatches(ctx, `DELETE FROM outbox_event WHERE id IN (SELECT id FROM outbox_event WHERE `+prunableOutbox+` AND "deliveredAt" < now() - interval '30 days' AND (notification_version=0 OR notification_fanned) LIMIT $1)`)
}

// deleteBatches runs a delete limited to retentionBatch rows by its $1 until a
// batch deletes fewer, and reports how many rows it deleted.
func (s *Store) deleteBatches(ctx context.Context, statement string) (int, error) {
	return s.deleteBatchesBounded(ctx, statement, 0)
}

func (s *Store) deleteBatchesBounded(ctx context.Context, statement string, maxBatches int) (int, error) {
	deleted := 0
	for batch := 0; maxBatches <= 0 || batch < maxBatches; batch++ {
		if ctx.Err() != nil {
			return deleted, ctx.Err()
		}
		result, err := s.DB.ExecContext(ctx, statement, retentionBatch)
		if err != nil {
			return deleted, err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return deleted, err
		}
		deleted += int(count)
		if count < retentionBatch {
			return deleted, nil
		}
	}
	return deleted, nil
}

// productEvent reports whether the product handles an event's side effect.
func productEvent(kind string) bool {
	switch kind {
	case "source_change.collected", "release.ingested", "source_app.connected", "deployment.succeeded",
		"campaign_posts.submitted", "campaign_posts.decided", "release_automation.dispatch", "release_automation.cancel", "github.observation",
		"capture_job.dispatch", "capture_connection.finish", "capture_auth.dispatch", "capture_auth.email", "capture_bootstrap.dispatch", "capture_vault.dispatch",
		"release_readiness.kit_prepare_requested", "release_readiness.export_requested":
		return true
	}
	return false
}
