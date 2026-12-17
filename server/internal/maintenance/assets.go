package maintenance

import (
	"context"
	"database/sql"

	"github.com/lucsky/cuid"
)

// assetCleanupCandidates are assets nothing can still use. An upload reserved
// a day ago never completed (its signed URL lasted two minutes; a resumable
// upload a day); a refused upload is kept an hour for its error. Provider
// derivatives are kept: creative variants, Story Sets and templates reuse
// them, and platform_asset_in_use_v1 does not see those references.
// The same predicate is rechecked under the row lock before anything changes.
const assetCleanupCandidates = `
 (a.status = 'PENDING' AND a."updatedAt" < now() - interval '24 hours')
 OR (a.status = 'FAILED' AND a."updatedAt" < now() - interval '1 hour')`

// AssetCleanup retires abandoned uploads and unused derivatives. Each becomes
// DELETED with an asset.deleted outbox event in one transaction; the outbox
// job then deletes the object and retries until storage confirms, so a crash
// between the database and R2 leaves a retry, never a live row without bytes.
func (s *Store) AssetCleanup(ctx context.Context) (int, error) {
	cleaned := 0
	err := transaction(ctx, s.DB, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `WITH candidates AS (
			SELECT a.id, a."organizationId" AS org_id, a.status::text AS prev_status
			FROM asset a
			WHERE `+assetCleanupCandidates+`
			ORDER BY a."updatedAt"
			LIMIT 200
			FOR UPDATE SKIP LOCKED
		),
		updated AS (
			UPDATE asset a
			SET status = 'DELETED', "updatedAt" = now()
			FROM candidates c
			WHERE a.id = c.id
			RETURNING a.id, c.org_id, c.prev_status
		)
		SELECT id, org_id, prev_status FROM updated`)
		if err != nil {
			return err
		}
		type item struct{ id, org, prevStatus string }
		var items []item
		for rows.Next() {
			var it item
			if err := rows.Scan(&it.id, &it.org, &it.prevStatus); err != nil {
				rows.Close()
				return err
			}
			items = append(items, it)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(items) == 0 {
			return nil
		}
		outboxIDs := make([]string, len(items))
		orgs := make([]string, len(items))
		assetIDs := make([]string, len(items))
		audits := make([]auditEntry, len(items))
		for i, it := range items {
			outboxIDs[i] = cuid.New()
			orgs[i] = it.org
			assetIDs[i] = it.id
			audits[i] = auditEntry{
				org:        it.org,
				action:     "product.asset_cleaned_up",
				entityType: "asset",
				entityID:   it.id,
				outcome:    "SUCCEEDED",
				metadata:   map[string]any{"previousStatus": it.prevStatus},
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO outbox_event (id, "organizationId", type, "aggregateType", "aggregateId", payload, "idempotencyKey")
			SELECT u.outbox_id, u.org_id, 'asset.deleted', 'asset', u.asset_id, jsonb_build_object('assetId', u.asset_id), 'asset.deleted:' || u.asset_id
			FROM unnest($1::text[], $2::text[], $3::text[]) AS u(outbox_id, org_id, asset_id)
			ON CONFLICT ("organizationId", "idempotencyKey") DO NOTHING`,
			pgTextArray(outboxIDs), pgTextArray(orgs), pgTextArray(assetIDs)); err != nil {
			return err
		}
		if err := auditBatch(ctx, tx, audits); err != nil {
			return err
		}
		cleaned = len(items)
		return nil
	})
	return cleaned, err
}
