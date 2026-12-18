package maintenance

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const maxEphemeralBatchesPerTable = 50

func (s *Store) AuditRetention(ctx context.Context) (int, error) {
	if s.RetentionDB == nil {
		return 0, fmt.Errorf("AUDIT_RETENTION_DATABASE_URL is required")
	}
	organizations, err := ids(ctx, s.RetentionDB, `SELECT o.id
		FROM organization o
		LEFT JOIN audit_retention_policy p ON p."organizationId" = o.id
		WHERE NOT COALESCE(p."legalHold", false)
		  AND EXISTS (
		      SELECT 1 FROM audit_log a
		      WHERE a."organizationId" = o.id
		        AND a."createdAt" < now() - make_interval(days => COALESCE(p."retentionDays", 90))
		  )
		ORDER BY o.id`)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, org := range organizations {
		for {
			if ctx.Err() != nil {
				return total, ctx.Err()
			}
			var batchDeleted int64
			err = transaction(ctx, s.RetentionDB, func(tx *sql.Tx) error {
				// The append-only trigger on audit_log admits deletes only here.
				if _, e := tx.ExecContext(ctx, `SET LOCAL shots.audit_retention = 'on'`); e != nil {
					return e
				}
				// Re-evaluate legal hold per batch; bound lock duration to retentionBatch rows.
				result, e := tx.ExecContext(ctx, `DELETE FROM audit_log WHERE id IN (
					SELECT a.id FROM audit_log a
					WHERE a."organizationId"=$1
					  AND NOT EXISTS (SELECT 1 FROM audit_retention_policy p WHERE p."organizationId"=$1 AND p."legalHold")
					  AND a."createdAt" < now() - make_interval(days => COALESCE((SELECT "retentionDays" FROM audit_retention_policy WHERE "organizationId"=$1),90))
					ORDER BY a."createdAt", a.id
					LIMIT $2
				)`, org, retentionBatch)
				if e != nil {
					return e
				}
				n, e := result.RowsAffected()
				if e != nil {
					return e
				}
				if n > 0 {
					if e = audit(ctx, tx, org, "product.audit_retention_purged", "audit_log", org, "SUCCEEDED", map[string]any{"deletedCount": n}); e != nil {
						return e
					}
				}
				batchDeleted = n
				return nil
			})
			if err != nil {
				return total, err
			}
			total += int(batchDeleted)
			if batchDeleted < retentionBatch {
				break
			}
		}
	}
	return total, nil
}

// heldNotification is true while the notification's workspace is on legal hold.
const heldNotification = `EXISTS (SELECT 1 FROM audit_retention_policy p WHERE p."organizationId"=n."organizationId" AND p."legalHold")`

// NotificationRetention deletes notifications and their delivery records 90
// days after they were created, read or not, a batch at a time. A workspace
// legal hold pauses it, as it pauses the audit purge. Rows another transaction
// holds, such as a delivery a sender is claiming, wait for the next run, and
// a claimed delivery is never deleted. Deliveries go first: a delivery without
// its inbox row is normal, an inbox row without its delivery cannot be opened.
func (s *Store) NotificationRetention(ctx context.Context) (int, error) {
	deliveries, err := s.deleteBatches(ctx, `DELETE FROM platform_notification_delivery WHERE status <> 'CLAIMED' AND id IN (SELECT n.id FROM platform_notification_delivery n WHERE n.created_at < now() - interval '90 days' AND n.status <> 'CLAIMED' AND NOT `+heldNotification+` LIMIT $1 FOR UPDATE SKIP LOCKED)`)
	if err != nil {
		return deliveries, err
	}
	inbox, err := s.deleteBatches(ctx, `DELETE FROM platform_notification_inbox WHERE id IN (SELECT n.id FROM platform_notification_inbox n WHERE n.created_at < now() - interval '90 days' AND NOT `+heldNotification+` LIMIT $1 FOR UPDATE SKIP LOCKED)`)
	return deliveries + inbox, err
}

// EphemeralRetention prunes expired auth/setup artifacts, stale pacing keys,
// aged idempotency receipts, and 90-day-old terminal webhook deliveries in
// bounded batches (capped per table per run so one backlog cannot starve other
// tables). Workspace-scoped webhook deliveries honor legal hold and advance a
// keyset cursor so held rows are never re-scanned across batches;
// webhook_delivery_attempt rows cascade on delete.
func (s *Store) EphemeralRetention(ctx context.Context) (int, error) {
	statements := []string{
		`DELETE FROM session WHERE id IN (SELECT id FROM session WHERE "expiresAt" < now() - interval '7 days' ORDER BY "expiresAt" LIMIT $1 FOR UPDATE SKIP LOCKED)`,
		`DELETE FROM verification WHERE id IN (SELECT id FROM verification WHERE "expiresAt" < now() - interval '7 days' ORDER BY "expiresAt" LIMIT $1 FOR UPDATE SKIP LOCKED)`,
		`DELETE FROM github_install_start WHERE state IN (SELECT state FROM github_install_start WHERE "expiresAt" < now() - interval '24 hours' ORDER BY "expiresAt" LIMIT $1 FOR UPDATE SKIP LOCKED)`,
		`DELETE FROM platform_slack_pacing WHERE id IN (SELECT id FROM platform_slack_pacing WHERE next_at < now() - interval '24 hours' ORDER BY next_at LIMIT $1 FOR UPDATE SKIP LOCKED)`,
		`DELETE FROM calendar_mutation WHERE id IN (SELECT id FROM calendar_mutation WHERE "createdAt" < now() - interval '30 days' ORDER BY "createdAt" LIMIT $1 FOR UPDATE SKIP LOCKED)`,
	}
	total := 0
	for _, stmt := range statements {
		if ctx.Err() != nil {
			return total, ctx.Err()
		}
		n, err := s.deleteBatchesBounded(ctx, stmt, maxEphemeralBatchesPerTable)
		total += n
		if err != nil {
			return total, err
		}
	}
	n, err := s.purgeTerminalWebhookDeliveries(ctx)
	total += n
	return total, err
}

func (s *Store) purgeTerminalWebhookDeliveries(ctx context.Context) (int, error) {
	total := 0
	var cursorAt time.Time
	var cursorID string
	hasCursor := false
	for batch := 0; batch < maxEphemeralBatchesPerTable; batch++ {
		if ctx.Err() != nil {
			return total, ctx.Err()
		}
		var (
			rows *sql.Rows
			err  error
		)
		if !hasCursor {
			rows, err = s.DB.QueryContext(ctx, `
				SELECT d.id, d."createdAt"
				FROM webhook_delivery d
				WHERE d.status IN ('SUCCEEDED', 'DEAD')
				  AND d."createdAt" < now() - interval '90 days'
				  AND NOT EXISTS (SELECT 1 FROM audit_retention_policy p WHERE p."organizationId"=d."organizationId" AND p."legalHold")
				ORDER BY d."createdAt", d.id
				LIMIT $1
			`, retentionBatch)
		} else {
			rows, err = s.DB.QueryContext(ctx, `
				SELECT d.id, d."createdAt"
				FROM webhook_delivery d
				WHERE d.status IN ('SUCCEEDED', 'DEAD')
				  AND d."createdAt" < now() - interval '90 days'
				  AND (d."createdAt", d.id) > ($1, $2)
				  AND NOT EXISTS (SELECT 1 FROM audit_retention_policy p WHERE p."organizationId"=d."organizationId" AND p."legalHold")
				ORDER BY d."createdAt", d.id
				LIMIT $3
			`, cursorAt, cursorID, retentionBatch)
		}
		if err != nil {
			return total, err
		}
		var eligible []string
		for rows.Next() {
			var id string
			var createdAt time.Time
			if err := rows.Scan(&id, &createdAt); err != nil {
				rows.Close()
				return total, err
			}
			cursorAt, cursorID, hasCursor = createdAt, id, true
			eligible = append(eligible, id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return total, err
		}
		rows.Close()
		if len(eligible) == 0 {
			break
		}
		// Re-verify legal hold atomically inside DELETE in case a workspace
		// enabled legal hold concurrently between the keyset scan and delete.
		res, err := s.DB.ExecContext(ctx, `
			DELETE FROM webhook_delivery d
			WHERE d.id = ANY($1::text[])
			  AND d.status IN ('SUCCEEDED', 'DEAD')
			  AND NOT EXISTS (SELECT 1 FROM audit_retention_policy p WHERE p."organizationId"=d."organizationId" AND p."legalHold")
		`, eligible)
		if err != nil {
			return total, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += int(n)
		if len(eligible) < retentionBatch {
			break
		}
	}
	return total, nil
}
