package docsync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const (
	watchRenewalLeadTime     = 24 * time.Hour
	notionReconcileInterval  = 15 * time.Minute
	cleanupBatchSize         = 100
	reconcileBindingBatchMax = 100
	pruneBatchMax            = 1000
)

// ReconcileDocSync is run periodically by maintenance.Scheduler (every 15m):
//  1. Renews Google Drive changes.watch channels expiring within 24 hours
//     (6-day renewal cadence before Google's 7-day channel expiry).
//  2. Runs 15-minute fallback reconciliation for active Notion bindings and
//     Google Drive connections (catching any missed webhooks).
//  3. Prunes expired doc_sync_idempotency receipts and expired docsync OAuth
//     state rows in bounded batches.
func (s *Service) ReconcileDocSync(ctx context.Context) (int, error) {
	now := s.now()
	processed := 0
	var errs []error

	// 1. Renew expiring Google Drive watch channels when webhook ingress is configured.
	if s.driveWebhookURL() != "" {
		if client, err := s.providerClient(ProviderGoogleDrive); err == nil && client.Configured() {
			watchRows, err := s.db.QueryContext(ctx, `
				SELECT c.id, c.organization_id, c.owner_user_id
				FROM doc_source_connection c
				JOIN "member" m
				  ON m.id = c.member_id
				 AND m."organizationId" = c.organization_id
				 AND m."userId" = c.owner_user_id
				WHERE c.provider = 'GOOGLE_DRIVE' AND c.health = 'CONNECTED'
				  AND (c.drive_watch_expires_at IS NULL OR c.drive_watch_expires_at <= $1)
				  AND NOT EXISTS (
				      SELECT 1 FROM workspace_deletion w
				      WHERE w."organizationId" = c.organization_id AND w.status <> 'CANCELLED'
				  )
				  AND NOT EXISTS (
				      SELECT 1 FROM account_deletion_request a
				      WHERE a."userId" = c.owner_user_id AND a.status IN ('PROCESSING', 'COMPLETED')
				  )
				ORDER BY c.drive_watch_expires_at ASC NULLS FIRST
				LIMIT $2`, now.Add(watchRenewalLeadTime), reconcileBindingBatchMax)
			if err != nil {
				return processed, err
			}
			type connRef struct{ id, orgID, userID string }
			var renewTargets []connRef
			for watchRows.Next() {
				var r connRef
				if err := watchRows.Scan(&r.id, &r.orgID, &r.userID); err != nil {
					watchRows.Close()
					return processed, err
				}
				renewTargets = append(renewTargets, r)
			}
			watchErr := watchRows.Err()
			watchRows.Close()
			if watchErr != nil {
				return processed, watchErr
			}

			for _, target := range renewTargets {
				token, _, gen, _, tErr := s.accessTokenForUserConnection(ctx, target.orgID, target.userID, target.id)
				if tErr != nil {
					errs = append(errs, fmt.Errorf("renew watch token %s: %w", target.id, tErr))
					continue
				}
				watch, wErr := s.ensureDriveWatch(ctx, target.orgID, target.userID, target.id, token)
				if wErr != nil {
					if errors.Is(wErr, ErrProviderRevoked) {
						s.markConnectionNeedsReconnect(ctx, target.orgID, target.userID, target.id, "PROVIDER_TOKEN_REVOKED", gen)
					}
					errs = append(errs, fmt.Errorf("renew watch %s: %w", target.id, wErr))
					continue
				}
				if watch != nil {
					processed++
				}
			}
		}
	}

	// 2. 15-minute fallback reconciliation for active bindings of configured providers.
	configuredProviders := s.configuredProviderNames()
	if len(configuredProviders) > 0 {
		dueBefore := now.Add(-notionReconcileInterval)
		bindRows, err := s.db.QueryContext(ctx, `
			SELECT b.id, b.organization_id, b.owner_user_id
			FROM doc_sync_binding b
			JOIN doc_source_connection c ON c.id = b.connection_id
			JOIN "member" m
			  ON m.id = c.member_id
			 AND m."organizationId" = c.organization_id
			 AND m."userId" = c.owner_user_id
			WHERE b.status = 'ACTIVE' AND c.health = 'CONNECTED'
			  AND b.provider IN (SELECT jsonb_array_elements_text($1::jsonb))
			  AND (b.last_synced_at IS NULL OR b.last_synced_at <= $2)
			  AND NOT EXISTS (
			      SELECT 1 FROM workspace_deletion w
			      WHERE w."organizationId" = b.organization_id AND w.status <> 'CANCELLED'
			  )
			  AND NOT EXISTS (
			      SELECT 1 FROM account_deletion_request a
			      WHERE a."userId" = b.owner_user_id AND a.status IN ('PROCESSING', 'COMPLETED')
			  )
			ORDER BY b.last_synced_at ASC NULLS FIRST
			LIMIT $3`, marshalStringArray(configuredProviders), dueBefore, reconcileBindingBatchMax)
		if err != nil {
			return processed, errors.Join(append(errs, err)...)
		}
		type bindRef struct {
			id     string
			orgID  string
			userID string
		}
		var dueBindings []bindRef
		for bindRows.Next() {
			var r bindRef
			if err := bindRows.Scan(&r.id, &r.orgID, &r.userID); err != nil {
				bindRows.Close()
				return processed, errors.Join(append(errs, err)...)
			}
			dueBindings = append(dueBindings, r)
		}
		bindErr := bindRows.Err()
		bindRows.Close()
		if bindErr != nil {
			return processed, errors.Join(append(errs, bindErr)...)
		}

		for _, b := range dueBindings {
			if s.dispatcher != nil {
				if err := s.dispatcher.EnqueueBindingSync(ctx, b.orgID, b.userID, b.id); err != nil {
					errs = append(errs, fmt.Errorf("enqueue binding %s: %w", b.id, err))
				} else {
					processed++
				}
			} else {
				if _, err := s.SyncBinding(ctx, b.orgID, b.userID, b.id); err != nil {
					errs = append(errs, fmt.Errorf("sync binding %s: %w", b.id, err))
				} else {
					processed++
				}
			}
		}
	}

	// 3. Prune expired idempotency records and docsync OAuth starts in bounded batches.
	if res, err := s.db.ExecContext(ctx, `
		DELETE FROM doc_sync_idempotency
		WHERE id IN (
			SELECT id FROM doc_sync_idempotency WHERE expires_at <= $1 LIMIT $2
		)`, now, pruneBatchMax); err != nil {
		errs = append(errs, fmt.Errorf("prune doc_sync_idempotency: %w", err))
	} else if n, _ := res.RowsAffected(); n > 0 {
		processed += int(n)
	}
	if res, err := s.db.ExecContext(ctx, `
		DELETE FROM social_oauth_start
		WHERE state IN (
			SELECT state FROM social_oauth_start
			WHERE provider IN ('docsync-notion', 'docsync-gdrive') AND "expiresAt" <= $1
			LIMIT $2
		)`, now, pruneBatchMax); err != nil {
		errs = append(errs, fmt.Errorf("prune social_oauth_start: %w", err))
	} else if n, _ := res.RowsAffected(); n > 0 {
		processed += int(n)
	}

	return processed, errors.Join(errs...)
}

func (s *Service) configuredProviderNames() []string {
	var names []string
	for p, client := range s.providers {
		if client != nil && client.Configured() {
			names = append(names, string(p))
		}
	}
	return names
}

// CleanupDocSync is the hourly Temporal maintenance schedule (`docsync-cleanup`)
// mirroring `voice-cleanup`: when a user leaves/is removed from an organization,
// deletes their account, or an organization is purged:
//  1. Locks the connection and records an R2 deletion-ledger entry BEFORE commit,
//  2. Hard-deletes doc_source_connection (cascading bindings, items, conflicts)
//     and lingering owner idempotency keys, writing an AuditLog entry,
//  3. Post-commit deletes R2 overflow blobs in batch, stops Google Drive
//     changes.watch channels, and revokes external OAuth tokens.
//
// Individual failures are accumulated with errors.Join so one failing row never
// blocks purging the rest of the batch.
func (s *Service) CleanupDocSync(ctx context.Context) (int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.organization_id, c.owner_user_id, c.provider
		FROM doc_source_connection c
		WHERE c.member_id IS NULL
		   OR NOT EXISTS (
		       SELECT 1 FROM "member" m
		       WHERE m.id = c.member_id
		         AND m."organizationId" = c.organization_id
		         AND m."userId" = c.owner_user_id
		   )
		   OR EXISTS (
		       SELECT 1 FROM account_deletion_request a
		       WHERE a."userId" = c.owner_user_id
		         AND a.status IN ('PROCESSING', 'COMPLETED')
		   )
		   OR EXISTS (
		       SELECT 1 FROM workspace_deletion w
		       WHERE w."organizationId" = c.organization_id
		         AND w.status IN ('PROCESSING', 'PURGED')
		   )
		ORDER BY c.created_at ASC
		LIMIT $1`, cleanupBatchSize)
	if err != nil {
		return 0, err
	}

	type purgeTarget struct {
		id          string
		orgID       string
		ownerUserID string
		provider    Provider
	}
	var targets []purgeTarget
	for rows.Next() {
		var t purgeTarget
		if err := rows.Scan(&t.id, &t.orgID, &t.ownerUserID, &t.provider); err != nil {
			rows.Close()
			return 0, err
		}
		targets = append(targets, t)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	purged := 0
	var errs []error
	for _, t := range targets {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		didPurge, pErr := s.cleanupSingleConnection(ctx, t.orgID, t.ownerUserID, t.id, t.provider)
		if pErr != nil {
			errs = append(errs, fmt.Errorf("cleanup docsync connection %s: %w", t.id, pErr))
			continue
		}
		if didPurge {
			purged++
		}
	}
	return purged, errors.Join(errs...)
}

func (s *Service) cleanupSingleConnection(ctx context.Context, orgID, ownerUserID, connectionID string, provider Provider) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	if err := lockUserProviderTx(ctx, tx, orgID, ownerUserID, provider); err != nil {
		return false, err
	}

	var sealed string
	var generation int
	var watchChannel, watchResource sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT c.encrypted_credentials, c.credential_generation,
		       c.drive_watch_channel_id, c.drive_watch_resource_id
		FROM doc_source_connection c
		WHERE c.id = $1 AND c.organization_id = $2 AND c.owner_user_id = $3
		  AND (
		      c.member_id IS NULL
		      OR NOT EXISTS (
		          SELECT 1 FROM "member" m
		          WHERE m.id = c.member_id
		            AND m."organizationId" = c.organization_id
		            AND m."userId" = c.owner_user_id
		      )
		      OR EXISTS (
		          SELECT 1 FROM account_deletion_request a
		          WHERE a."userId" = c.owner_user_id
		            AND a.status IN ('PROCESSING', 'COMPLETED')
		      )
		      OR EXISTS (
		          SELECT 1 FROM workspace_deletion w
		          WHERE w."organizationId" = c.organization_id
		            AND w.status IN ('PROCESSING', 'PURGED')
		      )
		  )
		FOR UPDATE`, connectionID, orgID, ownerUserID).Scan(&sealed, &generation, &watchChannel, &watchResource)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	keys, err := collectObjectKeys(ctx, tx, orgID, "connection_id", connectionID)
	if err != nil {
		return false, err
	}
	if err := s.recordDeletionLedger(ctx, orgID, "docsync_connection", connectionID, keys); err != nil {
		return false, err
	}

	var deletedID string
	err = tx.QueryRowContext(ctx, `
		DELETE FROM doc_source_connection
		WHERE id = $1 AND organization_id = $2
		RETURNING id`, connectionID, orgID).Scan(&deletedID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM doc_sync_idempotency
		WHERE organization_id = $1 AND owner_user_id = $2`,
		orgID, ownerUserID); err != nil {
		return false, err
	}

	if err := writeAuditTx(ctx, tx, orgID, "SERVICE", "", "docsync-cleanup", "", "docsync.connection_purged", "doc_source_connection", connectionID, map[string]any{
		"provider":    provider,
		"ownerUserId": ownerUserID,
		"r2Objects":   len(keys),
	}); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}

	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	_ = s.deleteObjectKeys(cleanupCtx, keys)
	s.revokeExternalConnectionBestEffort(cleanupCtx, orgID, ownerUserID, connectionID, provider, sealed, generation, watchChannel.String, watchResource.String)
	return true, nil
}

// ReplayDocSyncDeletion replays a docsync_connection or docsync_binding entry
// from the R2 deletion ledger after a database backup restore, ensuring
// previously deleted OAuth credentials and synced documents never resurrect.
func (s *Service) ReplayDocSyncDeletion(ctx context.Context, kind, organizationID, id string) (bool, error) {
	var tableName, scopeColumn, auditAction string
	switch kind {
	case "docsync_connection":
		tableName = "doc_source_connection"
		scopeColumn = "connection_id"
		auditAction = "docsync.connection_deletion_replayed"
	case "docsync_binding":
		tableName = "doc_sync_binding"
		scopeColumn = "binding_id"
		auditAction = "docsync.binding_deletion_replayed"
	default:
		return false, fmt.Errorf("unknown docsync deletion kind %q", kind)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	// Verify ownership by organization_id BEFORE collecting or deleting any R2
	// objects so a mismatched ledger entry can never delete another tenant's data.
	var lockedID string
	err = tx.QueryRowContext(ctx, `
		SELECT id FROM `+tableName+`
		WHERE id = $1 AND organization_id = $2
		FOR UPDATE`, id, organizationID).Scan(&lockedID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, tx.Commit()
	}
	if err != nil {
		return false, err
	}

	keys, err := collectObjectKeys(ctx, tx, organizationID, scopeColumn, id)
	if err != nil {
		return false, err
	}
	// Fail closed if overflow objects exist while object storage is unavailable,
	// and delete overflow objects before committing so transient R2 errors retry.
	if err := s.deleteObjectKeys(ctx, keys); err != nil {
		return false, err
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM `+tableName+`
		WHERE id = $1 AND organization_id = $2`, id, organizationID); err != nil {
		return false, err
	}
	if err := writeAuditTx(ctx, tx, organizationID, "SERVICE", "", "deletion-ledger-replay", "", auditAction, tableName, id, map[string]any{
		"r2Objects": len(keys),
	}); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
