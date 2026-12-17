package maintenance

import (
	"context"
	"database/sql"
	"errors"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/hubclient"
)

// AccountDeletions carries out account deletion requests whose grace period
// has ended (RFC 024). Founder Hub deletion coordination runs strictly over
// `s.HubClient` (`/internal/accounts/{id}/deletion*`) instead of direct SQL
// into `founder_hub.*` schemas (Separate-DB Phase 4).
func (s *Store) AccountDeletions(ctx context.Context) (int, error) {
	// Keep separate batch budgets for REQUESTED and PROCESSING rows so a
	// backlog of in-flight Hub cleanups cannot starve newly due requests.
	due, err := ids(ctx, s.DB, `SELECT id FROM (
		(SELECT id, "executeAfter", 0 AS prio FROM account_deletion_request request WHERE
			status='REQUESTED'
			AND NOT EXISTS (SELECT 1 FROM member m WHERE m."userId"=request."userId" AND m.role LIKE '%owner%'
				AND NOT EXISTS (SELECT 1 FROM workspace_deletion w WHERE w."organizationId"=m."organizationId" AND w.status IN ('PURGED','PROCESSING')))
			AND "executeAfter" <= now()
			ORDER BY "executeAfter", id LIMIT 20)
		UNION ALL
		(SELECT id, "executeAfter", 1 AS prio FROM account_deletion_request request WHERE
			status='PROCESSING' AND "executeAfter" <= now()
			ORDER BY "executeAfter", id LIMIT 20)
	) due ORDER BY prio, "executeAfter", id`)
	if err != nil {
		return 0, err
	}
	count := 0
	var batchErrs []error
	for _, id := range due {
		completed := false
		err := transaction(ctx, s.DB, func(tx *sql.Tx) error {
			var userID, status string
			err := tx.QueryRowContext(ctx, `SELECT "userId", status FROM account_deletion_request WHERE id=$1 AND status IN ('REQUESTED','PROCESSING') AND "executeAfter" <= now() FOR UPDATE`, id).Scan(&userID, &status)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			// Match workspace mutations' lock order without blocking audit foreign-key checks.
			if _, err := tx.ExecContext(ctx, `SELECT org.id FROM organization org WHERE org.id IN (SELECT "organizationId" FROM member WHERE "userId"=$1) ORDER BY org.id FOR NO KEY UPDATE`, userID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `SELECT 1 FROM "user" WHERE id=$1 FOR UPDATE`, userID); err != nil {
				return err
			}
			var owns bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM member m WHERE m."userId"=$1 AND m.role LIKE '%owner%'
				AND NOT EXISTS(SELECT 1 FROM workspace_deletion w WHERE w."organizationId"=m."organizationId" AND w.status IN ('PURGED','PROCESSING')))`, userID).Scan(&owns); err != nil {
				return err
			}
			if owns && status == "REQUESTED" {
				return nil
			}
			hubAccountID, hasHubAccount, err := lookupHubAccountID(ctx, tx, userID)
			if err != nil {
				return err
			}
			if status == "REQUESTED" {
				if blocked, err := s.accountHubBlocked(ctx, hubAccountID, hasHubAccount); err != nil || blocked {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE account_deletion_request SET status='PROCESSING' WHERE id=$1`, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM session WHERE "userId"=$1`, userID); err != nil {
				return err
			}
			ready, err := s.accountHubCleanupReady(ctx, hubAccountID, hasHubAccount, status == "REQUESTED")
			if err != nil || !ready {
				return err
			}
			rows, err := tx.QueryContext(ctx, `SELECT "organizationId" FROM member WHERE "userId"=$1`, userID)
			if err != nil {
				return err
			}
			var workspaces []string
			for rows.Next() {
				var org string
				if err := rows.Scan(&org); err != nil {
					rows.Close()
					return err
				}
				workspaces = append(workspaces, org)
			}
			if err := rows.Close(); err != nil {
				return err
			}
			if err := rows.Err(); err != nil {
				return err
			}
			for _, query := range []string{
				`DELETE FROM account WHERE "userId"=$1`,
				`DELETE FROM "twoFactor" WHERE "userId"=$1`,
				`DELETE FROM social_oauth_start WHERE "userId"=$1`,
				`DELETE FROM user_preference WHERE "userId"=$1`,
				`DELETE FROM user_automation_email_log WHERE "userId"=$1`,
				`DELETE FROM platform_founder_hub_settings WHERE "userId"=$1`,
				`DELETE FROM platform_founder_hub_device WHERE "userId"=$1`,
				`DELETE FROM platform_founder_hub_device_command WHERE "userId"=$1`,
				`DELETE FROM platform_founder_hub_template WHERE "userId"=$1`,
				`DELETE FROM "oauthConsent" WHERE "userId"=$1`,
				`DELETE FROM apikey WHERE "referenceId"=$1`,
				`DELETE FROM member WHERE "userId"=$1`,
				`UPDATE "user" SET name='Deleted user', email='deleted-' || id || '@deleted.invalid', "emailVerified"=false,
					image=NULL, "twoFactorEnabled"=false, "updatedAt"=now() WHERE id=$1`,
				`UPDATE account_deletion_request SET status='COMPLETED', "completedAt"=now() WHERE "userId"=$1 AND status='PROCESSING'`,
			} {
				if _, err := tx.ExecContext(ctx, query, userID); err != nil {
					return err
				}
			}
			if len(workspaces) > 0 {
				audits := make([]auditEntry, len(workspaces))
				for i, org := range workspaces {
					audits[i] = auditEntry{
						org:        org,
						action:     "product.account_deleted",
						entityType: "user",
						entityID:   userID,
						outcome:    "SUCCEEDED",
					}
				}
				if err := auditBatch(ctx, tx, audits); err != nil {
					return err
				}
			}
			completed = true
			return nil
		})
		if err != nil {
			batchErrs = append(batchErrs, err)
			continue
		}
		if completed {
			count++
		}
	}
	return count, errors.Join(batchErrs...)
}

func lookupHubAccountID(ctx context.Context, tx *sql.Tx, userID string) (string, bool, error) {
	var accountID string
	err := tx.QueryRowContext(ctx, `SELECT "accountUserId"::text FROM platform_founder_hub_user WHERE "userId"=$1`, userID).Scan(&accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return accountID, true, nil
}

func (s *Store) accountHubBlocked(ctx context.Context, accountID string, hasHubAccount bool) (bool, error) {
	if !hasHubAccount {
		return false, nil
	}
	if s.HubClient == nil {
		return false, hubclient.ErrUnavailable
	}
	blockers, err := s.HubClient.DeletionBlockers(ctx, accountID)
	if err != nil {
		return false, err
	}
	return len(blockers) > 0, nil
}

func (s *Store) accountHubCleanupReady(ctx context.Context, accountID string, hasHubAccount bool, begin bool) (bool, error) {
	if !hasHubAccount {
		return true, nil
	}
	if s.HubClient == nil {
		return false, hubclient.ErrUnavailable
	}
	if begin {
		res, err := s.HubClient.BeginAccountDeletion(ctx, accountID)
		if err != nil {
			return false, err
		}
		return res.State == "complete", nil
	}
	res, err := s.HubClient.AccountDeletionStatus(ctx, accountID)
	if err != nil {
		return false, err
	}
	return res.State == "complete", nil
}
