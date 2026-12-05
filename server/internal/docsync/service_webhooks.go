package docsync

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// NotionWebhookResult describes the outcome of processing POST /webhooks/notion.
type NotionWebhookResult struct {
	VerificationToken string `json:"verification_token,omitempty"`
	Accepted          bool   `json:"accepted"`
	Dispatched        int    `json:"dispatched"`
}

// HandleNotionWebhook verifies Notion's X-Notion-Signature HMAC-SHA256 header,
// handles verification challenges, and dispatches binding syncs for matching
// page.created, page.properties_updated, page.content_updated, and page.deleted
// events.
func (s *Service) HandleNotionWebhook(ctx context.Context, rawBody []byte, signatureHeader string) (*NotionWebhookResult, error) {
	if s.notionWebhookSecret == "" {
		return nil, userErr(ErrUnavailable, "NOTION_WEBHOOK_UNCONFIGURED", "Notion webhook secret is not configured.")
	}
	if !verifyNotionSignature(s.notionWebhookSecret, rawBody, signatureHeader) {
		return nil, userErr(ErrUnauthorized, "INVALID_WEBHOOK_SIGNATURE", "Invalid Notion webhook signature.")
	}

	var event struct {
		VerificationToken string `json:"verification_token"`
		Type              string `json:"type"`
		WorkspaceID       string `json:"workspace_id"`
		Entity            struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		} `json:"entity"`
		Data struct {
			Parent struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"parent"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawBody, &event); err != nil {
		return nil, userErr(ErrInvalid, "INVALID_WEBHOOK_PAYLOAD", "Malformed Notion webhook JSON.")
	}
	if event.VerificationToken != "" && event.Type == "" {
		return &NotionWebhookResult{VerificationToken: event.VerificationToken, Accepted: true}, nil
	}

	switch event.Type {
	case "page.created", "page.properties_updated", "page.content_updated", "page.deleted":
	default:
		return &NotionWebhookResult{Accepted: true, Dispatched: 0}, nil
	}

	entityID := strings.TrimSpace(event.Entity.ID)
	parentID := strings.TrimSpace(event.Data.Parent.ID)
	workspaceID := strings.TrimSpace(event.WorkspaceID)

	type target struct {
		orgID     string
		ownerID   string
		bindingID string
	}
	targets := map[string]target{}

	// 1. Direct index-backed match on bound container IDs or tracked item IDs.
	if entityID != "" || parentID != "" {
		containerIDs := make([]string, 0, 2)
		if entityID != "" {
			containerIDs = append(containerIDs, entityID)
		}
		if parentID != "" && parentID != entityID {
			containerIDs = append(containerIDs, parentID)
		}
		rows, err := s.db.QueryContext(ctx, `
			SELECT b.organization_id, b.owner_user_id, b.id
			FROM doc_sync_binding b
			JOIN doc_source_connection c ON c.id = b.connection_id
			JOIN "member" m
			  ON m.id = c.member_id
			 AND m."organizationId" = c.organization_id
			 AND m."userId" = c.owner_user_id
			WHERE b.provider = 'NOTION' AND b.status = 'ACTIVE' AND c.health = 'CONNECTED'
			  AND b.external_container_id IN (SELECT jsonb_array_elements_text($1::jsonb))
			  AND NOT EXISTS (
			      SELECT 1 FROM workspace_deletion w
			      WHERE w."organizationId" = b.organization_id AND w.status <> 'CANCELLED'
			  )
			  AND NOT EXISTS (
			      SELECT 1 FROM account_deletion_request a
			      WHERE a."userId" = b.owner_user_id AND a.status IN ('PROCESSING', 'COMPLETED')
			  )
			UNION
			SELECT b.organization_id, b.owner_user_id, b.id
			FROM doc_sync_item i
			JOIN doc_sync_binding b ON b.id = i.binding_id
			JOIN doc_source_connection c ON c.id = b.connection_id
			JOIN "member" m
			  ON m.id = c.member_id
			 AND m."organizationId" = c.organization_id
			 AND m."userId" = c.owner_user_id
			WHERE i.provider = 'NOTION' AND $2 <> '' AND i.external_item_id = $2
			  AND b.status = 'ACTIVE' AND c.health = 'CONNECTED'
			  AND NOT EXISTS (
			      SELECT 1 FROM workspace_deletion w
			      WHERE w."organizationId" = b.organization_id AND w.status <> 'CANCELLED'
			  )
			  AND NOT EXISTS (
			      SELECT 1 FROM account_deletion_request a
			      WHERE a."userId" = b.owner_user_id AND a.status IN ('PROCESSING', 'COMPLETED')
			  )`, marshalStringArray(containerIDs), entityID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var t target
			if err := rows.Scan(&t.orgID, &t.ownerID, &t.bindingID); err != nil {
				rows.Close()
				return nil, err
			}
			targets[t.bindingID] = t
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	// 2. Fallback: if a deeply nested child page changed under a recursive parent
	// page binding in the same Notion workspace, match only active recursive
	// NOTION_PAGE bindings on that workspace connection.
	if len(targets) == 0 && workspaceID != "" {
		rows, err := s.db.QueryContext(ctx, `
			SELECT b.organization_id, b.owner_user_id, b.id
			FROM doc_sync_binding b
			JOIN doc_source_connection c ON c.id = b.connection_id
			JOIN "member" m
			  ON m.id = c.member_id
			 AND m."organizationId" = c.organization_id
			 AND m."userId" = c.owner_user_id
			WHERE b.provider = 'NOTION'
			  AND c.provider = 'NOTION'
			  AND b.container_kind = 'NOTION_PAGE'
			  AND b.include_subfolders = true
			  AND b.status = 'ACTIVE'
			  AND c.health = 'CONNECTED'
			  AND (c.external_account_id = $1 OR c.external_account_id LIKE $1 || ':%')
			  AND NOT EXISTS (
			      SELECT 1 FROM workspace_deletion w
			      WHERE w."organizationId" = b.organization_id AND w.status <> 'CANCELLED'
			  )
			  AND NOT EXISTS (
			      SELECT 1 FROM account_deletion_request a
			      WHERE a."userId" = b.owner_user_id AND a.status IN ('PROCESSING', 'COMPLETED')
			  )`, workspaceID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var t target
			if err := rows.Scan(&t.orgID, &t.ownerID, &t.bindingID); err != nil {
				rows.Close()
				return nil, err
			}
			targets[t.bindingID] = t
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	dispatched := 0
	var lastErr error
	for _, t := range targets {
		if s.dispatcher != nil {
			if err := s.dispatcher.EnqueueBindingSync(ctx, t.orgID, t.ownerID, t.bindingID); err == nil {
				dispatched++
			} else {
				lastErr = err
			}
		} else {
			if _, err := s.SyncBinding(ctx, t.orgID, t.ownerID, t.bindingID); err == nil {
				dispatched++
			} else {
				lastErr = err
			}
		}
	}
	if lastErr != nil {
		return nil, userErr(ErrUnavailable, "WEBHOOK_DISPATCH_FAILED", "Failed to dispatch Notion webhook sync.")
	}
	return &NotionWebhookResult{Accepted: true, Dispatched: dispatched}, nil
}

// HandleGoogleDriveWebhook authenticates Google Drive push notification headers
// (X-Goog-Channel-ID, X-Goog-Resource-ID, X-Goog-Channel-Token SHA-256) against
// doc_source_connection and triggers incremental changes.list sync.
func (s *Service) HandleGoogleDriveWebhook(ctx context.Context, channelID, resourceID, resourceState, channelToken string) (bool, error) {
	channelID = strings.TrimSpace(channelID)
	resourceID = strings.TrimSpace(resourceID)
	resourceState = strings.ToLower(strings.TrimSpace(resourceState))
	channelToken = strings.TrimSpace(channelToken)

	if channelID == "" || resourceID == "" || channelToken == "" {
		return false, userErr(ErrUnauthorized, "INVALID_DRIVE_WEBHOOK", "Missing Google Drive webhook verification headers.")
	}

	var orgID, ownerUserID, connID, storedResourceID, storedTokenHash string
	err := s.db.QueryRowContext(ctx, `
		SELECT c.organization_id, c.owner_user_id, c.id,
		       COALESCE(c.drive_watch_resource_id, ''),
		       COALESCE(c.drive_watch_token_hmac, '')
		FROM doc_source_connection c
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE c.provider = 'GOOGLE_DRIVE'
		  AND c.health = 'CONNECTED'
		  AND c.drive_watch_channel_id = $1
		  AND NOT EXISTS (
		      SELECT 1 FROM workspace_deletion w
		      WHERE w."organizationId" = c.organization_id AND w.status <> 'CANCELLED'
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM account_deletion_request a
		      WHERE a."userId" = c.owner_user_id AND a.status IN ('PROCESSING', 'COMPLETED')
		  )`, channelID).Scan(
		&orgID, &ownerUserID, &connID, &storedResourceID, &storedTokenHash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, userErr(ErrUnauthorized, "UNKNOWN_DRIVE_CHANNEL", "Unknown Google Drive watch channel.")
	}
	if err != nil {
		return false, err
	}

	if !verifyConstantTimeHex(storedTokenHash, SHA256Hex(channelToken)) {
		return false, userErr(ErrUnauthorized, "INVALID_DRIVE_WEBHOOK", "Google Drive webhook token verification failed.")
	}

	// Google sends an initial synchronous "sync" handshake immediately while
	// StartWatch is still returning resourceId; accept pending empty resourceId
	// ONLY for the authenticated "sync" handshake.
	if resourceState == "sync" {
		if storedResourceID != "" && storedResourceID != resourceID {
			return false, userErr(ErrUnauthorized, "INVALID_DRIVE_WEBHOOK", "Google Drive webhook resource mismatch.")
		}
		return false, nil
	}
	if storedResourceID == "" || storedResourceID != resourceID {
		return false, userErr(ErrUnauthorized, "INVALID_DRIVE_WEBHOOK", "Google Drive webhook resource verification failed.")
	}

	if s.dispatcher != nil {
		if err := s.dispatcher.EnqueueDriveChanges(ctx, orgID, ownerUserID, connID); err != nil {
			return false, err
		}
		return true, nil
	}
	if _, err := s.ProcessDriveChanges(ctx, orgID, ownerUserID, connID); err != nil {
		return false, err
	}
	return true, nil
}
