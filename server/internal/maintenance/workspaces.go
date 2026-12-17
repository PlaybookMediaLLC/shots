package maintenance

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

func (s *Store) WorkspaceCleanup(ctx context.Context) (int, error) {
	// Purges are idempotent: a crash before the transaction commits can resume.
	// Marking lastError='PURGE_TIMEOUT' prevents CancelDeletion from reviving a
	// workspace whose R2 assets may already have been partially removed.
	if _, err := s.DB.ExecContext(ctx, `UPDATE workspace_deletion SET status='PENDING',"processingAt"=NULL,"lastError"=COALESCE("lastError",'PURGE_TIMEOUT'),"updatedAt"=now() WHERE status='PROCESSING' AND "processingAt"<now()-interval '15 minutes'`); err != nil {
		return 0, err
	}
	candidates, err := ids(ctx, s.DB, `SELECT id FROM workspace_deletion WHERE status='PENDING' AND "scheduledFor"<=now() ORDER BY ("lastError" IS NOT NULL), "scheduledFor" LIMIT 10`)
	if err != nil {
		return 0, err
	}
	count := 0
	var errs []error
	for _, id := range candidates {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		var org string
		err = s.DB.QueryRowContext(ctx, `UPDATE workspace_deletion SET status='PROCESSING',"processingAt"=now(),"updatedAt"=now(),"lastError"=NULL WHERE id=$1 AND status='PENDING' AND "scheduledFor"<=now() RETURNING "organizationId"`, id).Scan(&org)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		err = s.purgeWorkspace(ctx, id, org)
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		if err != nil {
			if _, e := s.DB.ExecContext(ctx, `UPDATE workspace_deletion SET status='PENDING',"processingAt"=NULL,"updatedAt"=now(),"lastError"='PURGE_FAILED' WHERE id=$1 AND status='PROCESSING'`, id); e != nil {
				errs = append(errs, e)
				continue
			}
			errs = append(errs, fmt.Errorf("workspace purge failed"))
			continue
		}
		count++
	}
	return count, errors.Join(errs...)
}
func existingTables(ctx context.Context, db *sql.DB, names []string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM unnest($1::text[]) AS name WHERE to_regclass(name) IS NOT NULL`, pgTextArray(names))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	present := make(map[string]bool, len(names))
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		present[name] = true
	}
	return present, rows.Err()
}

func (s *Store) purgeWorkspace(ctx context.Context, id, org string) error {
	// A run still going would write pages back after the purge deleted them.
	if s.Onboarding != nil {
		if err := s.Onboarding.Cancel(ctx, org); err != nil {
			return err
		}
	}
	kitObjectTables := []struct{ name, column string }{{"platform_kit_artifact_revision", "outputKey"}, {"platform_kit_export", "objectKey"}}
	docSyncTables := []string{"doc_sync_conflict", "doc_sync_item", "doc_sync_binding", "doc_source_connection", "doc_sync_idempotency"}
	optionalTenantTables := []string{
		"assistant_thread",
		"capture_inbound_receipt", "capture_auth_attempt", "capture_auth_recipe_version", "capture_email_auth_config",
		"capture_action_cache", "capture_quality_report", "platform_capture_secret", "platform_app_connection",
		"platform_environment_profile", "private_runner_node", "feature_flag_source", "integration_connection",
		"engagement_opportunity", "engagement_topic", "social_inbox_reply", "swipe_item", "short_link", "attribution_event",
		"cross_account_quote", "growth_brief", "content_pillar", "weekly_digest_run", "weekly_digest_config",
		"post_automation_run", "post_deletion", "content_batch_run", "content_batch_item", "content_batch",
		"content_draft_finisher", "content_draft_tag",
		"platform_auto_dm_delivery", "platform_auto_dm_recipient", "platform_auto_dm_campaign", "platform_draft_import",
		"platform_social_mention", "platform_social_observation", "platform_slack_personal_connection",
		"platform_creative_set_version", "platform_creative_set", "share_link", "project_version", "project",
		"agent_authorization", "x_link_post_usage", "workspace_addon", "workspace_credit_grant", "billing_entitlement_event", "workspace_entitlement", "video_transcode_job", "user_automation_email_log", "platform_kit_export", "platform_kit_review_decision", "platform_kit_source_pin", "platform_kit_member", "platform_kit_artifact_claim", "platform_kit_artifact_revision", "platform_release_kit_revision", "platform_release_kit", "platform_claim_path_binding", "platform_claim_verification", "platform_claim_support", "platform_claim_support_set", "platform_release_claim_version", "platform_release_claim", "platform_evidence_clearance", "platform_release_evidence", "platform_evidence_version", "platform_evidence_source", "platform_release_lineage_binding", "platform_release_lineage", "platform_release_qualification_source", "platform_release_source_observation", "platform_release_source_binding", "platform_release_readiness", "platform_readiness_command_receipt", "platform_release_qualification_decision", "platform_release_qualification_asset", "platform_release_qualification", "frontend_observation", "frontend_activation", "frontend_source", "calendar_mutation", "calendar_note", "analytics_snapshot", "analytics_post", "analytics_account", "platform_notification_inbox", "platform_notification_preference", "platform_notification_seen_action", "platform_notification_delivery", "platform_notification_policy", "platform_slack_connection", "github_observation", "github_production_policy", "github_recovery_scan", "release_automation_node", "release_automation_run", "release_source_event", "release_automation_version", "release_automation", "social_oauth_start", "social_tenant_binding", "github_install_start", "workspace_github_installation", "source_change", "deployment_event", "surface_capture", "product_profile", "conversation_message", "conversation", "launch_run_step", "page_knowledge", "enrichment_record", "ideal_customer_profile", "onboarding_run",
	}
	allOptional := make([]string, 0, len(docSyncTables)+len(optionalTenantTables))
	allOptional = append(allOptional, docSyncTables...)
	allOptional = append(allOptional, optionalTenantTables...)
	tablePresent, err := existingTables(ctx, s.DB, allOptional)
	if err != nil {
		return err
	}
	keys, err := ids(ctx, s.DB, `SELECT "objectKey" FROM asset WHERE "organizationId"=$1`, org)
	if err != nil {
		return err
	}
	for _, table := range kitObjectTables {
		if tablePresent[table.name] {
			kitKeys, err := ids(ctx, s.DB, `SELECT "`+table.column+`" FROM "`+table.name+`" WHERE "organizationId"=$1 AND "`+table.column+`" IS NOT NULL`, org)
			if err != nil {
				return err
			}
			keys = append(keys, kitKeys...)
		}
	}
	if len(keys) > 0 && s.Objects == nil {
		return errors.New("object storage is unavailable")
	}
	for _, key := range keys {
		if err = s.Objects.Delete(ctx, org, key); err != nil {
			return err
		}
	}
	return transaction(ctx, s.DB, func(tx *sql.Tx) error {
		// Enforce canonical lock order (organization -> workspace_deletion -> child tables)
		// matching RequestDeletion and ExchangeAgentCode to prevent AB-BA deadlocks (40P01).
		if _, err := tx.ExecContext(ctx, `SELECT id FROM organization WHERE id=$1 FOR NO KEY UPDATE`, org); err != nil {
			return err
		}
		var status string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM workspace_deletion WHERE id=$1 AND "organizationId"=$2 FOR UPDATE`, id, org).Scan(&status); err != nil {
			return err
		}
		if status != "PROCESSING" {
			return fmt.Errorf("workspace deletion state changed")
		}
		// Keep the organization tombstone and audit evidence. Delete platform data
		// children before parents; tenant predicates apply even to cascading tables.
		// These tables were added by a newer web release. Delete them when
		// present while retaining compatibility during a rolling web upgrade.
		// Mutation receipts embed drafts and cannot rely on the retained organization tombstone.
		if tablePresent["platform_release_source_binding"] {
			if _, err := tx.ExecContext(ctx, `UPDATE platform_release_source_binding SET "currentObservationId"=NULL,"selectedObservationId"=NULL WHERE "organizationId"=$1`, org); err != nil {
				return err
			}
		}
		if tablePresent["platform_release_kit"] {
			if _, err := tx.ExecContext(ctx, `UPDATE platform_release_kit SET "currentRevisionId"=NULL,"approvedRevisionId"=NULL WHERE "organizationId"=$1`, org); err != nil {
				return err
			}
		}
		if tablePresent["platform_evidence_source"] {
			for _, query := range []string{
				`UPDATE platform_release_claim SET "currentVersionId"=NULL,"currentSupportSetId"=NULL,"currentDecisionId"=NULL WHERE "organizationId"=$1`,
				`UPDATE platform_evidence_source SET "currentVersionId"=NULL,"changeSequence"="changeSequence"+1 WHERE "organizationId"=$1`,
			} {
				if _, err := tx.ExecContext(ctx, query, org); err != nil {
					return err
				}
			}
		}
		// DocSync tables use snake_case organization_id (see 20261205100000_docsync.sql).
		for _, table := range docSyncTables {
			if tablePresent[table] {
				if _, err := tx.ExecContext(ctx, `DELETE FROM "`+table+`" WHERE "organization_id"=$1`, org); err != nil {
					return err
				}
			}
		}
		for _, table := range optionalTenantTables {
			if tablePresent[table] {
				if _, err := tx.ExecContext(ctx, `DELETE FROM "`+table+`" WHERE "organizationId"=$1`, org); err != nil {
					return err
				}
			}
		}
		var personalSlackExists bool
		if err := tx.QueryRowContext(ctx, `SELECT to_regclass('platform_slack_personal_connection') IS NOT NULL`).Scan(&personalSlackExists); err != nil {
			return err
		}
		if personalSlackExists {
			if _, err := tx.ExecContext(ctx, `DELETE FROM platform_slack_installation i WHERE NOT EXISTS(SELECT 1 FROM platform_slack_connection c WHERE c.installation_id=i.id) AND NOT EXISTS(SELECT 1 FROM platform_slack_personal_connection p WHERE p.installation_id=i.id)`); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `DELETE FROM platform_slack_installation i WHERE NOT EXISTS(SELECT 1 FROM platform_slack_connection c WHERE c.installation_id=i.id)`); err != nil {
				return err
			}
		}
		tables := []string{"store_review_comment", "store_review", "store_publishing_credential", "permission_group", "audit_drain", "audit_retention_policy", "communication_recipient", "communication_attempt", "customer_communication", "launch_run", "campaign_revision", "campaign_plan", "release_spec", "campaign_post", "content_angle", "campaign_asset", "campaign", "publication_attempt", "scheduled_post", "content_draft_revision", "content_draft", "channel_connection", "social_set_writing_sample", "social_set", "content_draft_settings", "webhook_delivery_attempt", "webhook_delivery", "webhook_subscription", "approval", "creative_variant", "design", "release_document", "capture_job", "capture", "asset", "creative_template", "capture_recipe", "source_app", "brand_kit", "brand_profile", "product_surface", "release", "audience_subscriber", "support_access_grant", "outbox_event", "organization_enterprise_settings", "workspace_settings", "invitation", "member"}
		for _, table := range tables {
			if _, err := tx.ExecContext(ctx, `DELETE FROM "`+table+`" WHERE "organizationId"=$1`, org); err != nil {
				return err
			}
		}
		// Org-scoped Better Auth OAuth tokens/consents/clients (global clients have referenceId IS NULL).
		oauthDeletes := []struct {
			regclass string
			query    string
		}{
			{`"oauthAccessToken"`, `DELETE FROM "oauthAccessToken" WHERE "referenceId"=$1`},
			{`"oauthRefreshToken"`, `DELETE FROM "oauthRefreshToken" WHERE "referenceId"=$1`},
			{`"oauthConsent"`, `DELETE FROM "oauthConsent" WHERE "referenceId"=$1`},
			{`"oauthClient"`, `DELETE FROM "oauthClient" WHERE "referenceId"=$1`},
		}
		for _, target := range oauthDeletes {
			var exists bool
			if err := tx.QueryRowContext(ctx, `SELECT to_regclass($1) IS NOT NULL`, target.regclass).Scan(&exists); err != nil {
				return err
			}
			if exists {
				if _, err := tx.ExecContext(ctx, target.query, org); err != nil {
					return err
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM apikey WHERE "referenceId"=$1`, org); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM "ssoProvider" WHERE "organizationId"=$1`, org); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM "scimProvider" WHERE "organizationId"=$1`, org); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM session WHERE "activeOrganizationId"=$1`, org); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE organization SET name=$2,slug=$3,logo=NULL,metadata=NULL WHERE id=$1`, org, "Deleted workspace "+org[:min(8, len(org))], "deleted-"+strings.ToLower(org)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE workspace_deletion SET status='PURGED',"processingAt"=NULL,"purgedAt"=now(),"updatedAt"=now() WHERE id=$1`, id); err != nil {
			return err
		}
		return audit(ctx, tx, org, "product.workspace_purged", "workspace_deletion", id, "SUCCEEDED", nil)
	})
}
