package maintenance

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

type claimedOutbox struct {
	id        string
	org       string
	kind      string
	aggregate string
	resource  string
	attempts  int
	created   time.Time
}

type tenantResourceKey struct {
	org string
	id  string
}

type deletedAssetInfo struct {
	key      string
	uploadID sql.NullString
}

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
	rows, err := s.DB.QueryContext(ctx, `WITH claimed AS (
		SELECT e.id
		FROM outbox_event e
		WHERE e."deliveredAt" IS NULL
			AND e.type NOT LIKE 'webhook.%'
			AND NOT (e.notification_version=0 AND e.type IN ('campaign_posts.submitted','campaign_posts.decided'))
			AND e."deadLetteredAt" IS NULL
			AND e."processingAt" IS NULL
			AND (e.type <> 'github.observation' OR e.attempts=0 OR e."createdAt" <= now() - power(2,LEAST(e.attempts,8))*interval '30 seconds')
			AND ((e."aggregateType"='asset' AND e.type='asset.deleted') OR NOT EXISTS(SELECT 1 FROM workspace_deletion w WHERE w."organizationId"=e."organizationId" AND w.status <> 'CANCELLED'))
		ORDER BY e."createdAt", e.id
		LIMIT 100
		FOR UPDATE SKIP LOCKED
	)
	UPDATE outbox_event e
	SET "processingAt"=now(), attempts=e.attempts+1
	FROM claimed c
	WHERE e.id = c.id
	RETURNING e.id, e."organizationId", e.type, e."aggregateType", e."aggregateId", e.attempts, e."createdAt"`)
	if err != nil {
		return 0, err
	}
	var claimed []claimedOutbox
	for rows.Next() {
		var item claimedOutbox
		if err := rows.Scan(&item.id, &item.org, &item.kind, &item.aggregate, &item.resource, &item.attempts, &item.created); err != nil {
			rows.Close()
			return 0, err
		}
		claimed = append(claimed, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if len(claimed) == 0 {
		return 0, nil
	}
	sort.Slice(claimed, func(i, j int) bool {
		if !claimed[i].created.Equal(claimed[j].created) {
			return claimed[i].created.Before(claimed[j].created)
		}
		return claimed[i].id < claimed[j].id
	})

	// Batch-load asset/release lookups needed by the claimed events.
	var delAssetIDs, delAssetOrgs []string
	var eligAssetIDs, eligAssetOrgs []string
	var eligRelIDs, eligRelOrgs []string
	for _, item := range claimed {
		if item.attempts > 8 || strings.HasPrefix(item.kind, "activity.") {
			continue
		}
		switch {
		case item.aggregate == "asset" && item.kind == "asset.deleted":
			if s.Objects != nil {
				delAssetIDs = append(delAssetIDs, item.resource)
				delAssetOrgs = append(delAssetOrgs, item.org)
			}
		case s.Events != nil && productEvent(item.kind):
		case item.aggregate == "asset" && (item.kind == "asset.uploaded" || item.kind == "asset.generated"):
			eligAssetIDs = append(eligAssetIDs, item.resource)
			eligAssetOrgs = append(eligAssetOrgs, item.org)
		case item.aggregate == "release":
			eligRelIDs = append(eligRelIDs, item.resource)
			eligRelOrgs = append(eligRelOrgs, item.org)
		}
	}

	deletedAssets := map[tenantResourceKey]deletedAssetInfo{}
	if len(delAssetIDs) > 0 {
		aRows, err := s.DB.QueryContext(ctx, `SELECT a.id, a."organizationId", a."objectKey", a."uploadId"
			FROM asset a
			JOIN unnest($1::text[], $2::text[]) AS u(id, org) ON a.id=u.id AND a."organizationId"=u.org
			WHERE a.status='DELETED'`, pgTextArray(delAssetIDs), pgTextArray(delAssetOrgs))
		if err != nil {
			return 0, err
		}
		for aRows.Next() {
			var aid, aorg, key string
			var uploadID sql.NullString
			if err := aRows.Scan(&aid, &aorg, &key, &uploadID); err != nil {
				aRows.Close()
				return 0, err
			}
			deletedAssets[tenantResourceKey{org: aorg, id: aid}] = deletedAssetInfo{key: key, uploadID: uploadID}
		}
		if err := aRows.Err(); err != nil {
			aRows.Close()
			return 0, err
		}
		if err := aRows.Close(); err != nil {
			return 0, err
		}
	}

	eligibleAssets := map[tenantResourceKey]bool{}
	if len(eligAssetIDs) > 0 {
		aRows, err := s.DB.QueryContext(ctx, `SELECT a.id, a."organizationId"
			FROM asset a
			JOIN unnest($1::text[], $2::text[]) AS u(id, org) ON a.id=u.id AND a."organizationId"=u.org
			WHERE a.status='UPLOADED'`, pgTextArray(eligAssetIDs), pgTextArray(eligAssetOrgs))
		if err != nil {
			return 0, err
		}
		for aRows.Next() {
			var aid, aorg string
			if err := aRows.Scan(&aid, &aorg); err != nil {
				aRows.Close()
				return 0, err
			}
			eligibleAssets[tenantResourceKey{org: aorg, id: aid}] = true
		}
		if err := aRows.Err(); err != nil {
			aRows.Close()
			return 0, err
		}
		if err := aRows.Close(); err != nil {
			return 0, err
		}
	}

	eligibleReleases := map[tenantResourceKey]bool{}
	if len(eligRelIDs) > 0 {
		rRows, err := s.DB.QueryContext(ctx, `SELECT r.id, r."organizationId"
			FROM release r
			JOIN unnest($1::text[], $2::text[]) AS u(id, org) ON r.id=u.id AND r."organizationId"=u.org
			WHERE r.status <> 'CANCELLED'`, pgTextArray(eligRelIDs), pgTextArray(eligRelOrgs))
		if err != nil {
			return 0, err
		}
		for rRows.Next() {
			var rid, rorg string
			if err := rRows.Scan(&rid, &rorg); err != nil {
				rRows.Close()
				return 0, err
			}
			eligibleReleases[tenantResourceKey{org: rorg, id: rid}] = true
		}
		if err := rRows.Err(); err != nil {
			rRows.Close()
			return 0, err
		}
		if err := rRows.Close(); err != nil {
			return 0, err
		}
	}

	var succeeded []claimedOutbox
	var failed []claimedOutbox
	var unprocessedIDs []string
	var ctxErr error

	for idx, item := range claimed {
		if ctx.Err() != nil {
			ctxErr = ctx.Err()
			for _, rem := range claimed[idx:] {
				unprocessedIDs = append(unprocessedIDs, rem.id)
			}
			break
		}
		var failure error
		switch {
		case item.attempts > 8:
			failure = fmt.Errorf("outbox retry budget exhausted after worker interruption")
		case strings.HasPrefix(item.kind, "activity."):
		// Notification delivery has independent processing state.
		case item.aggregate == "asset" && item.kind == "asset.deleted":
			if s.Objects == nil {
				failure = errors.New("object storage is unavailable")
				break
			}
			info, ok := deletedAssets[tenantResourceKey{org: item.org, id: item.resource}]
			if !ok {
				failure = sql.ErrNoRows
				break
			}
			// The ledger entry comes first, so no bytes are gone that the ledger does not name.
			failure = s.recordDeletion(ctx, DeletionRecord{Kind: "asset", OrganizationID: item.org, ID: item.resource, EventID: item.id, RequestedAt: item.created.UTC()})
			// An unfinished multipart upload's parts are not the object; discard them too.
			if aborter, ok := s.Objects.(uploadAborter); failure == nil && info.uploadID.Valid && ok {
				failure = aborter.AbortUpload(ctx, item.org, info.key, info.uploadID.String)
			}
			if failure == nil {
				failure = s.Objects.Delete(ctx, item.org, info.key)
			}
		case s.Events != nil && productEvent(item.kind):
			_, failure = s.Events.HandleOutboxEvent(ctx, item.id, item.org, item.kind, item.resource)
		default:
			var eligible bool
			if item.aggregate == "asset" && (item.kind == "asset.uploaded" || item.kind == "asset.generated") {
				eligible = eligibleAssets[tenantResourceKey{org: item.org, id: item.resource}]
			} else if item.aggregate == "release" {
				eligible = eligibleReleases[tenantResourceKey{org: item.org, id: item.resource}]
			}
			if !eligible {
				failure = fmt.Errorf("tenant resource is no longer eligible for dispatch")
			}
		}
		if ctx.Err() != nil && failure != nil {
			ctxErr = ctx.Err()
			for _, rem := range claimed[idx+1:] {
				unprocessedIDs = append(unprocessedIDs, rem.id)
			}
			break
		}
		if failure == nil {
			succeeded = append(succeeded, item)
		} else {
			failed = append(failed, item)
		}
		if ctx.Err() != nil {
			ctxErr = ctx.Err()
			for _, rem := range claimed[idx+1:] {
				unprocessedIDs = append(unprocessedIDs, rem.id)
			}
			break
		}
	}

	if len(succeeded) == 0 && len(failed) == 0 && len(unprocessedIDs) == 0 {
		return 0, ctxErr
	}
	// Persist completed side effects even if ctx was cancelled right after they succeeded.
	recordCtx, recordCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	err = transaction(recordCtx, s.DB, func(tx *sql.Tx) error {
		audits := make([]auditEntry, 0, len(succeeded)+len(failed))
		if len(succeeded) > 0 {
			succeededIDs := make([]string, len(succeeded))
			for i, item := range succeeded {
				succeededIDs[i] = item.id
				audits = append(audits, auditEntry{
					org:        item.org,
					action:     "product.outbox_dispatched",
					entityType: "outbox_event",
					entityID:   item.id,
					outcome:    "SUCCEEDED",
				})
			}
			if _, e := tx.ExecContext(recordCtx, `UPDATE outbox_event SET "deliveredAt"=now(),"lastError"=NULL,"processingAt"=NULL WHERE id = ANY($1::text[])`, pgTextArray(succeededIDs)); e != nil {
				return e
			}
		}
		if len(failed) > 0 {
			failedIDs := make([]string, len(failed))
			for i, item := range failed {
				failedIDs[i] = item.id
				if item.attempts >= 8 {
					audits = append(audits, auditEntry{
						org:        item.org,
						action:     "product.outbox_dead_lettered",
						entityType: "outbox_event",
						entityID:   item.id,
						outcome:    "FAILED",
						metadata:   map[string]any{"attempts": item.attempts, "failureCode": "DISPATCH_FAILED"},
					})
				}
			}
			// Persist a stable error code; network errors may include credentialed URLs.
			if _, e := tx.ExecContext(recordCtx, `UPDATE outbox_event SET "processingAt"=NULL,"lastError"='DISPATCH_FAILED',"deadLetteredAt"=CASE WHEN attempts>=8 THEN now() ELSE NULL END WHERE id = ANY($1::text[])`, pgTextArray(failedIDs)); e != nil {
				return e
			}
		}
		if len(unprocessedIDs) > 0 {
			if _, e := tx.ExecContext(recordCtx, `UPDATE outbox_event SET "processingAt"=NULL, attempts=GREATEST(attempts-1, 0) WHERE id = ANY($1::text[]) AND "deliveredAt" IS NULL`, pgTextArray(unprocessedIDs)); e != nil {
				return e
			}
		}
		return auditBatch(recordCtx, tx, audits)
	})
	recordCancel()
	if err != nil {
		return 0, err
	}
	return len(succeeded), ctxErr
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
