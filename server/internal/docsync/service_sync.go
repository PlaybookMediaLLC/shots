package docsync

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lucsky/cuid"
)

const (
	defaultChangesLimit   = 100
	maxChangesLimit       = 200
	maxChangesInlineBytes = 4 * 1024 * 1024
	maxOpenConflictsPage  = 50
	maxDriveChangePages   = 20
	notionSkipGraceWindow = 2 * time.Minute
)

type existingBindingItem struct {
	id              string
	externalItemID  string
	remoteVersion   string
	title           string
	danteFolderID   string
	subfolderName   string
	writable        bool
	readOnlyReason  string
	syncState       SyncState
	remoteUpdatedAt *time.Time
	updatedAt       time.Time
}

// SyncBinding runs a full discovery + content sync for one user-owned binding.
// Safe for Temporal activity retries and fallback reconciliation:
//   - Re-checks live membership, active org/account, healthy connection, and
//     non-paused binding before making external provider calls.
//   - Preloads existing binding items in one SQL query to avoid N+1 skip checks.
//   - Preserves Notion 1-minute last_edited_time edit accuracy.
//   - Suppresses webhook/poll echoes matching (last_pushed_remote_version,
//     last_pushed_sha256) without bumping revision or opening conflicts.
//   - Performs all R2 I/O and Diff3Merge OUTSIDE PostgreSQL transactions.
//   - Skips missing-item deletion when discovery was truncated by safety caps.
func (s *Service) SyncBinding(ctx context.Context, orgID, ownerUserID, bindingID string) (int, error) {
	var spec BindingSpec
	var connectionID string
	var provider Provider
	var status BindingStatus
	err := s.db.QueryRowContext(ctx, `
		SELECT b.id, b.connection_id, b.provider, b.external_container_id,
		       b.container_kind, b.display_name, b.dante_folder_id,
		       b.include_subfolders, b.subfolder_strategy, b.status
		FROM doc_sync_binding b
		JOIN doc_source_connection c ON c.id = b.connection_id
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE b.id = $1 AND b.organization_id = $2 AND b.owner_user_id = $3
		  AND NOT EXISTS (
		      SELECT 1 FROM workspace_deletion w
		      WHERE w."organizationId" = b.organization_id AND w.status <> 'CANCELLED'
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM account_deletion_request a
		      WHERE a."userId" = b.owner_user_id AND a.status IN ('PROCESSING', 'COMPLETED')
		  )`,
		bindingID, orgID, ownerUserID).Scan(
		&spec.BindingID, &connectionID, &provider, &spec.ExternalContainerID,
		&spec.ContainerKind, &spec.DisplayName, &spec.DanteFolderID,
		&spec.IncludeSubfolders, &spec.SubfolderStrategy, &status,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if status == BindingPaused {
		return 0, nil
	}

	// Preload existing items BEFORE external discovery so (1) skip checks require
	// zero per-item SQL queries and (2) items concurrently created during
	// discovery are never falsely marked REMOTE_DELETED.
	existingItems, err := s.preloadBindingItems(ctx, orgID, ownerUserID, bindingID)
	if err != nil {
		return 0, err
	}

	accessToken, _, gen, hasRefresh, err := s.accessTokenForUserConnection(ctx, orgID, ownerUserID, connectionID)
	if err != nil {
		if errors.Is(err, ErrProviderRevoked) {
			s.markBindingError(ctx, bindingID, "NEEDS_RECONNECT")
		}
		return 0, err
	}
	client, err := s.providerClient(provider)
	if err != nil {
		return 0, err
	}

	discovery, err := client.DiscoverBinding(ctx, accessToken, spec)
	if err != nil && errors.Is(err, ErrProviderRevoked) && hasRefresh {
		if refreshedTok, refreshedGen, refErr := s.forceRefreshConnectionToken(ctx, orgID, ownerUserID, connectionID, provider, gen); refErr == nil {
			accessToken = refreshedTok
			gen = refreshedGen
			discovery, err = client.DiscoverBinding(ctx, accessToken, spec)
		} else {
			err = refErr
		}
	}
	if err != nil {
		if errors.Is(err, ErrProviderRevoked) {
			s.markConnectionNeedsReconnect(ctx, orgID, ownerUserID, connectionID, "PROVIDER_TOKEN_REVOKED", gen)
			s.markBindingError(ctx, bindingID, "NEEDS_RECONNECT")
		} else if isTransientSyncError(err) {
			s.markBindingTransientError(ctx, bindingID, "DISCOVERY_RETRYING")
		} else {
			s.markBindingError(ctx, bindingID, "DISCOVERY_FAILED")
		}
		return 0, err
	}
	if discovery == nil {
		discovery = &DiscoveryResult{}
	}

	seenExternalIDs := make(map[string]struct{}, len(discovery.Items))
	changedCount := 0
	now := s.now()

	for _, meta := range discovery.Items {
		if ctx.Err() != nil {
			return changedCount, ctx.Err()
		}
		seenExternalIDs[meta.ExternalItemID] = struct{}{}

		danteFolderID, subfolderName, wantTitle := resolveFolderAndTitle(spec, meta, meta.Title)
		if existing, found := existingItems[meta.ExternalItemID]; found {
			if canSkipUnchangedItem(existing, meta, provider, danteFolderID, subfolderName, wantTitle, now) {
				continue
			}
		}

		doc, readErr := client.ReadItem(ctx, accessToken, meta.ExternalItemID, meta.MimeType)
		if readErr != nil && errors.Is(readErr, ErrProviderRevoked) && hasRefresh {
			if refreshedTok, refreshedGen, refErr := s.forceRefreshConnectionToken(ctx, orgID, ownerUserID, connectionID, provider, gen); refErr == nil {
				accessToken = refreshedTok
				gen = refreshedGen
				doc, readErr = client.ReadItem(ctx, accessToken, meta.ExternalItemID, meta.MimeType)
			} else {
				readErr = refErr
			}
		}
		if readErr != nil {
			if errors.Is(readErr, ErrProviderRevoked) {
				s.markConnectionNeedsReconnect(ctx, orgID, ownerUserID, connectionID, "PROVIDER_TOKEN_REVOKED", gen)
				return changedCount, readErr
			}
			if ctx.Err() != nil || isTransientSyncError(readErr) {
				return changedCount, readErr
			}
			// Skip individual permanently unreadable files (e.g. >4 MiB, binary,
			// or single-file permission error) without failing the whole folder.
			continue
		}
		if doc.Deleted {
			delete(seenExternalIDs, meta.ExternalItemID)
			continue
		}

		danteFolderID, subfolderName, effectiveTitle := resolveFolderAndTitle(spec, meta, doc.Title)
		doc.Title = effectiveTitle
		if doc.ExternalParentID == "" {
			doc.ExternalParentID = meta.ExternalParentID
		}
		if doc.ExternalURL == "" {
			doc.ExternalURL = meta.ExternalURL
		}

		changed, upsertErr := s.applyRemoteDocument(ctx, orgID, ownerUserID, bindingID, connectionID, provider, danteFolderID, subfolderName, doc)
		if upsertErr != nil {
			return changedCount, upsertErr
		}
		if changed {
			changedCount++
		}
	}

	// Only mark missing items REMOTE_DELETED when discovery completed without
	// hitting safety truncation caps (page/folder/item bounds).
	if !discovery.Truncated {
		var missingIDs []string
		for extID, existing := range existingItems {
			if existing.syncState == SyncStateRemoteDeleted {
				continue
			}
			if _, ok := seenExternalIDs[extID]; !ok {
				missingIDs = append(missingIDs, existing.id)
			}
		}
		if len(missingIDs) > 0 {
			deletedCount, err := s.markItemsRemoteDeleted(ctx, orgID, ownerUserID, missingIDs)
			if err != nil {
				return changedCount, err
			}
			changedCount += deletedCount
		}
	}

	_, err = s.db.ExecContext(ctx, `
		UPDATE doc_sync_binding
		SET status = 'ACTIVE', last_synced_at = $1, last_error_code = NULL, updated_at = $1
		WHERE id = $2 AND status <> 'PAUSED'`, s.now(), bindingID)
	return changedCount, err
}

func isTransientSyncError(err error) bool {
	return errors.Is(err, ErrRateLimited) ||
		errors.Is(err, ErrUnavailable) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, context.Canceled)
}

func (s *Service) preloadBindingItems(ctx context.Context, orgID, ownerUserID, bindingID string) (map[string]existingBindingItem, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, external_item_id, remote_version, title,
		       dante_folder_id, subfolder_name, writable, COALESCE(read_only_reason, ''),
		       sync_state, remote_updated_at, updated_at
		FROM doc_sync_item
		WHERE organization_id = $1 AND owner_user_id = $2 AND binding_id = $3`,
		orgID, ownerUserID, bindingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make(map[string]existingBindingItem)
	for rows.Next() {
		var it existingBindingItem
		var remoteUpdated sql.NullTime
		if err := rows.Scan(
			&it.id, &it.externalItemID, &it.remoteVersion, &it.title,
			&it.danteFolderID, &it.subfolderName, &it.writable, &it.readOnlyReason,
			&it.syncState, &remoteUpdated, &it.updatedAt,
		); err != nil {
			return nil, err
		}
		if remoteUpdated.Valid {
			t := remoteUpdated.Time.UTC()
			it.remoteUpdatedAt = &t
		}
		items[it.externalItemID] = it
	}
	return items, rows.Err()
}

func resolveFolderAndTitle(spec BindingSpec, meta RemoteItemMeta, rawTitle string) (danteFolderID, subfolderName, title string) {
	title = SanitizeTitle(rawTitle, "Untitled")
	danteFolderID = spec.DanteFolderID
	subfolderName = ""
	if meta.SubfolderID == "" || meta.SubfolderPath == "" {
		return danteFolderID, subfolderName, title
	}
	switch spec.SubfolderStrategy {
	case SubfolderFlattenWithPrefix:
		title = SanitizeTitle(meta.SubfolderPath+" / "+title, title)
		return spec.DanteFolderID, "", title
	default:
		// SEPARATE_FOLDERS: deterministic UUID per (bindingID, subfolderID) with
		// breadcrumb display name because DanteFolder is 1-level flat.
		danteFolderID = SubfolderDanteID(spec.BindingID, meta.SubfolderID)
		subfolderName = SanitizeTitle(spec.DisplayName+" / "+meta.SubfolderPath, meta.SubfolderPath)
		return danteFolderID, subfolderName, title
	}
}

func canSkipUnchangedItem(
	existing existingBindingItem,
	meta RemoteItemMeta,
	provider Provider,
	wantFolderID, wantSubfolder, wantTitle string,
	now time.Time,
) bool {
	if meta.RemoteVersion == "" {
		return false
	}
	if existing.syncState == SyncStateRemoteDeleted || existing.syncState == SyncStateError {
		return false
	}
	if existing.danteFolderID != wantFolderID ||
		existing.subfolderName != wantSubfolder ||
		existing.title != wantTitle ||
		existing.writable != meta.Writable ||
		existing.readOnlyReason != meta.ReadOnlyReason {
		return false
	}
	if provider == ProviderNotion {
		// Notion last_edited_time has 1-minute granularity: never skip until
		// both now and our last read timestamp are >= 2 minutes past
		// last_edited_time, ensuring same-minute subsequent edits are never lost.
		if meta.RemoteUpdatedAt == nil ||
			now.Sub(*meta.RemoteUpdatedAt) < notionSkipGraceWindow ||
			existing.updatedAt.Sub(*meta.RemoteUpdatedAt) < notionSkipGraceWindow {
			return false
		}
		prefix := "notion:" + meta.RemoteVersion + ":"
		return strings.HasPrefix(existing.remoteVersion, prefix)
	}
	return existing.remoteVersion == meta.RemoteVersion
}

type preloadedSyncItem struct {
	exists          bool
	id              string
	title           string
	baseSHA         string
	remoteSHA       string
	remoteVersion   string
	lastPushedSHA   sql.NullString
	lastPushedVer   sql.NullString
	syncState       SyncState
	writable        bool
	readOnlyReason  sql.NullString
	folderID        string
	subfolderName   string
	baseObjKey      sql.NullString
	remoteObjKey    sql.NullString
	remoteUpdatedAt sql.NullTime
	updatedAt       time.Time
}

type preparedConflictRefresh struct {
	conflictID    string
	autoMergeOK   bool
	mergedInline  *string
	mergedObjKey  *string
	oldRemoteObj  sql.NullString
	oldMergedObj  sql.NullString
	uploadedMerge string
}

// applyRemoteDocument merges one fetched remote document into doc_sync_item,
// enforcing echo suppression, preserving 3-way conflict state and ancestor
// continuity, and executing ALL R2 I/O and Diff3Merge outside DB transactions.
func (s *Service) applyRemoteDocument(
	ctx context.Context,
	orgID, ownerUserID, bindingID, connectionID string,
	provider Provider,
	danteFolderID, subfolderName string,
	doc *RemoteDocument,
) (bool, error) {
	// Retry once if item existence or conflict state changed between the
	// lock-free pre-read (R2/Diff3) and the short FOR UPDATE write transaction.
	for attempt := 0; attempt < 2; attempt++ {
		changed, retry, err := s.applyRemoteDocumentOnce(ctx, orgID, ownerUserID, bindingID, connectionID, provider, danteFolderID, subfolderName, doc)
		if err != nil {
			return false, err
		}
		if !retry {
			return changed, nil
		}
	}
	return false, userErr(ErrUnavailable, "CONCURRENT_SYNC_CONTENTION", "Concurrent document update; retry sync.")
}

func (s *Service) applyRemoteDocumentOnce(
	ctx context.Context,
	orgID, ownerUserID, bindingID, connectionID string,
	provider Provider,
	danteFolderID, subfolderName string,
	doc *RemoteDocument,
) (bool, bool, error) {
	now := s.now()

	// Phase 1: Lock-free pre-read to determine R2 uploads and Diff3Merge OUTSIDE
	// any PostgreSQL transaction.
	pre, err := s.loadSyncItemSnapshot(ctx, s.db, orgID, ownerUserID, bindingID, doc.ExternalItemID, false)
	if err != nil {
		return false, false, err
	}

	var uploadedKeys []string
	existingItemID := ""
	if pre.exists {
		existingItemID = pre.id
	}

	var (
		newItemID    string
		newScriptID  string
		inlineBody   string
		objKey       *string
		conflictPrep *preparedConflictRefresh
		needUpload   bool
	)

	if !pre.exists {
		newItemID = cuid.New()
		newScriptID = uuid.NewString()
		inlineBody, objKey, err = s.storeMarkdown(ctx, orgID, ownerUserID, newItemID, "base", doc.Markdown, doc.SHA256)
		if err != nil {
			return false, false, err
		}
		if objKey != nil {
			uploadedKeys = append(uploadedKeys, *objKey)
		}
		needUpload = true
	} else {
		isEcho := isRemoteEcho(pre, doc, danteFolderID, subfolderName)
		isUnchanged := isRemoteUnchanged(pre, doc, danteFolderID, subfolderName)
		if !isEcho && !isUnchanged {
			inlineBody, objKey, err = s.storeMarkdown(ctx, orgID, ownerUserID, pre.id, "remote", doc.Markdown, doc.SHA256)
			if err != nil {
				return false, false, err
			}
			if objKey != nil {
				uploadedKeys = append(uploadedKeys, *objKey)
			}
			needUpload = true

			if pre.syncState == SyncStateConflict {
				prep, prepErr := s.prepareOpenConflictRefresh(ctx, orgID, ownerUserID, pre.id, doc.Markdown)
				if prepErr != nil {
					s.cleanupRolledBackItemKeysBestEffort(ctx, existingItemID, uploadedKeys)
					return false, false, prepErr
				}
				conflictPrep = prep
				if prep != nil && prep.uploadedMerge != "" {
					uploadedKeys = append(uploadedKeys, prep.uploadedMerge)
				}
			}
		}
	}

	// Phase 2: Short SQL-only transaction with revision serialization.
	committed := false
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.cleanupRolledBackItemKeysBestEffort(ctx, existingItemID, uploadedKeys)
		return false, false, err
	}
	defer func() {
		if !committed {
			_ = tx.Rollback()
			s.cleanupRolledBackItemKeysBestEffort(ctx, existingItemID, uploadedKeys)
		}
	}()

	if err := lockUserRevisionTx(ctx, tx, orgID, ownerUserID); err != nil {
		return false, false, err
	}

	cur, err := s.loadSyncItemSnapshot(ctx, tx, orgID, ownerUserID, bindingID, doc.ExternalItemID, true)
	if err != nil {
		return false, false, err
	}

	// Case 1: Brand new remote document discovered for the first time.
	if !cur.exists {
		if pre.exists || !needUpload {
			return false, true, nil
		}
		state := SyncStateSynced
		var readOnlyPtr *string
		if !doc.Writable {
			state = SyncStateReadOnly
			if doc.ReadOnlyReason != "" {
				r := doc.ReadOnlyReason
				readOnlyPtr = &r
			}
		}
		var parentPtr, urlPtr *string
		if doc.ExternalParentID != "" {
			v := doc.ExternalParentID
			parentPtr = &v
		}
		if doc.ExternalURL != "" {
			v := doc.ExternalURL
			urlPtr = &v
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO doc_sync_item (
				id, organization_id, owner_user_id, binding_id, connection_id, provider,
				external_item_id, external_parent_id, external_url, mime_type,
				writable, read_only_reason, dante_script_id, dante_folder_id, subfolder_name, title,
				base_markdown, base_object_key, base_sha256, base_remote_version,
				remote_markdown, remote_object_key, remote_sha256, remote_version, remote_updated_at,
				sync_state, revision, created_at, updated_at
			) VALUES (
				$1, $2, $3, $4, $5, $6,
				$7, $8, $9, $10,
				$11, $12, $13, $14, $15, $16,
				$17, $18, $19, $20,
				$17, $18, $19, $20, $21,
				$22, nextval('doc_sync_revision_seq'), $23, $23
			)`,
			newItemID, orgID, ownerUserID, bindingID, connectionID, string(provider),
			doc.ExternalItemID, parentPtr, urlPtr, doc.MimeType,
			doc.Writable, readOnlyPtr, newScriptID, danteFolderID, subfolderName, doc.Title,
			inlineBody, objKey, doc.SHA256, doc.RemoteVersion, doc.RemoteUpdatedAt,
			string(state), now)
		if err != nil {
			return false, false, err
		}
		if err := tx.Commit(); err != nil {
			return false, false, err
		}
		committed = true
		return true, false, nil
	}

	// If item was inserted concurrently while our pre-read saw !exists, retry cleanly.
	if !pre.exists {
		return false, true, nil
	}

	// Case 2: Echo suppression — if this webhook/poll reflects our own most
	// recent write-back, ack silently without bumping revision or opening conflicts.
	if isRemoteEcho(cur, doc, danteFolderID, subfolderName) {
		if doc.RemoteVersion != cur.remoteVersion {
			if _, err := tx.ExecContext(ctx, `
				UPDATE doc_sync_item
				SET remote_version = $1,
				    base_remote_version = CASE WHEN base_sha256 = $2 THEN $1 ELSE base_remote_version END,
				    last_pushed_remote_version = $1,
				    updated_at = $3
				WHERE id = $4`, doc.RemoteVersion, doc.SHA256, now, cur.id); err != nil {
				return false, false, err
			}
		} else if provider == ProviderNotion && doc.RemoteUpdatedAt != nil && now.Sub(*doc.RemoteUpdatedAt) >= notionSkipGraceWindow && cur.updatedAt.Sub(*doc.RemoteUpdatedAt) < notionSkipGraceWindow {
			if _, err := tx.ExecContext(ctx, `UPDATE doc_sync_item SET updated_at = $1 WHERE id = $2`, now, cur.id); err != nil {
				return false, false, err
			}
		}
		if err := tx.Commit(); err != nil {
			return false, false, err
		}
		committed = true
		return false, false, nil
	}

	// Case 3: No content, title, folder, or writability change since last sync.
	if isRemoteUnchanged(cur, doc, danteFolderID, subfolderName) {
		if provider == ProviderNotion && doc.RemoteUpdatedAt != nil && now.Sub(*doc.RemoteUpdatedAt) >= notionSkipGraceWindow && cur.updatedAt.Sub(*doc.RemoteUpdatedAt) < notionSkipGraceWindow {
			if _, err := tx.ExecContext(ctx, `UPDATE doc_sync_item SET updated_at = $1 WHERE id = $2`, now, cur.id); err != nil {
				return false, false, err
			}
		}
		if err := tx.Commit(); err != nil {
			return false, false, err
		}
		committed = true
		return false, false, nil
	}

	// If pre-read skipped upload or conflict state changed concurrently, retry cleanly.
	if !needUpload || cur.syncState != pre.syncState {
		return false, true, nil
	}

	// Case 4: Remote changed — persist updated remote snapshot and bump revision.
	nextState := cur.syncState
	if cur.syncState != SyncStateConflict {
		if !doc.Writable {
			nextState = SyncStateReadOnly
		} else {
			nextState = SyncStateSynced
		}
	}
	var readOnlyPtr *string
	if !doc.Writable && doc.ReadOnlyReason != "" {
		r := doc.ReadOnlyReason
		readOnlyPtr = &r
	}
	var parentPtr, urlPtr *string
	if doc.ExternalParentID != "" {
		v := doc.ExternalParentID
		parentPtr = &v
	}
	if doc.ExternalURL != "" {
		v := doc.ExternalURL
		urlPtr = &v
	}

	// When not in CONFLICT and remote content changed (v1 -> v2 -> v3), advance
	// base_* to the previous remote_* snapshot so any client that pulled v2 and
	// pushes edits after remote moved to v3 still finds exact common ancestor v2
	// for clean 3-way Diff3Merge.
	shiftBase := cur.syncState != SyncStateConflict && cur.remoteSHA != doc.SHA256
	if shiftBase {
		_, err = tx.ExecContext(ctx, `
			UPDATE doc_sync_item
			SET external_parent_id = COALESCE($1, external_parent_id),
			    external_url = COALESCE($2, external_url),
			    mime_type = $3,
			    writable = $4,
			    read_only_reason = $5,
			    dante_folder_id = $6,
			    subfolder_name = $7,
			    title = $8,
			    base_markdown = remote_markdown,
			    base_object_key = remote_object_key,
			    base_sha256 = remote_sha256,
			    base_remote_version = remote_version,
			    remote_markdown = $9,
			    remote_object_key = $10,
			    remote_sha256 = $11,
			    remote_version = $12,
			    remote_updated_at = $13,
			    sync_state = $14,
			    deleted_at = NULL,
			    revision = nextval('doc_sync_revision_seq'),
			    updated_at = $15
			WHERE id = $16`,
			parentPtr, urlPtr, doc.MimeType, doc.Writable, readOnlyPtr,
			danteFolderID, subfolderName, doc.Title,
			inlineBody, objKey, doc.SHA256, doc.RemoteVersion, doc.RemoteUpdatedAt,
			string(nextState), now, cur.id)
	} else {
		_, err = tx.ExecContext(ctx, `
			UPDATE doc_sync_item
			SET external_parent_id = COALESCE($1, external_parent_id),
			    external_url = COALESCE($2, external_url),
			    mime_type = $3,
			    writable = $4,
			    read_only_reason = $5,
			    dante_folder_id = $6,
			    subfolder_name = $7,
			    title = $8,
			    remote_markdown = $9,
			    remote_object_key = $10,
			    remote_sha256 = $11,
			    remote_version = $12,
			    remote_updated_at = $13,
			    sync_state = $14,
			    deleted_at = NULL,
			    revision = nextval('doc_sync_revision_seq'),
			    updated_at = $15
			WHERE id = $16`,
			parentPtr, urlPtr, doc.MimeType, doc.Writable, readOnlyPtr,
			danteFolderID, subfolderName, doc.Title,
			inlineBody, objKey, doc.SHA256, doc.RemoteVersion, doc.RemoteUpdatedAt,
			string(nextState), now, cur.id)
	}
	if err != nil {
		return false, false, err
	}

	var supersededCandidates []sql.NullString
	var activeKeys []string
	if objKey != nil && *objKey != "" {
		activeKeys = append(activeKeys, *objKey)
	}
	if shiftBase {
		if cur.remoteObjKey.Valid && cur.remoteObjKey.String != "" {
			activeKeys = append(activeKeys, cur.remoteObjKey.String)
		}
		supersededCandidates = append(supersededCandidates, cur.baseObjKey)
	} else {
		if cur.baseObjKey.Valid && cur.baseObjKey.String != "" {
			activeKeys = append(activeKeys, cur.baseObjKey.String)
		}
		supersededCandidates = append(supersededCandidates, cur.remoteObjKey)
	}

	if cur.syncState == SyncStateConflict {
		var openConflictID string
		cErr := tx.QueryRowContext(ctx, `
			SELECT id FROM doc_sync_conflict
			WHERE item_id = $1 AND resolved_at IS NULL
			FOR UPDATE`, cur.id).Scan(&openConflictID)
		if cErr == nil {
			if conflictPrep == nil || conflictPrep.conflictID != openConflictID {
				return false, true, nil
			}
			_, err = tx.ExecContext(ctx, `
				UPDATE doc_sync_conflict
				SET remote_markdown = $1,
				    remote_object_key = $2,
				    remote_sha256 = $3,
				    remote_version = $4,
				    remote_updated_at = $5,
				    auto_merge_available = $6,
				    auto_merged_markdown = $7,
				    auto_merged_object_key = $8
				WHERE id = $9`,
				inlineBody, objKey, doc.SHA256, doc.RemoteVersion, doc.RemoteUpdatedAt,
				conflictPrep.autoMergeOK, conflictPrep.mergedInline, conflictPrep.mergedObjKey, openConflictID)
			if err != nil {
				return false, false, err
			}
			if conflictPrep.mergedObjKey != nil && *conflictPrep.mergedObjKey != "" {
				activeKeys = append(activeKeys, *conflictPrep.mergedObjKey)
			}
			supersededCandidates = append(supersededCandidates, conflictPrep.oldRemoteObj, conflictPrep.oldMergedObj)
		} else if !errors.Is(cErr, sql.ErrNoRows) {
			return false, false, cErr
		}
	}

	if err := tx.Commit(); err != nil {
		return false, false, err
	}
	committed = true

	// Clean up superseded R2 blobs post-commit if no longer referenced.
	s.deleteUnreferencedItemKeysBestEffort(ctx, cur.id, activeKeys, supersededCandidates...)
	return true, false, nil
}

func isRemoteEcho(cur preloadedSyncItem, doc *RemoteDocument, danteFolderID, subfolderName string) bool {
	if cur.syncState == SyncStateRemoteDeleted {
		return false
	}
	if cur.folderID != danteFolderID || cur.subfolderName != subfolderName || cur.title != doc.Title || cur.writable != doc.Writable {
		return false
	}
	if cur.lastPushedSHA.Valid && cur.lastPushedSHA.String == doc.SHA256 && cur.baseSHA == doc.SHA256 {
		return true
	}
	if cur.lastPushedVer.Valid && cur.lastPushedVer.String == doc.RemoteVersion {
		if cur.remoteSHA == doc.SHA256 || doc.MimeType == ClassicGoogleDocMimeType {
			return true
		}
	}
	return false
}

func isRemoteUnchanged(cur preloadedSyncItem, doc *RemoteDocument, danteFolderID, subfolderName string) bool {
	return cur.remoteSHA == doc.SHA256 &&
		cur.title == doc.Title &&
		cur.writable == doc.Writable &&
		cur.readOnlyReason.String == doc.ReadOnlyReason &&
		cur.folderID == danteFolderID &&
		cur.subfolderName == subfolderName &&
		cur.syncState != SyncStateRemoteDeleted
}

type rowQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Service) loadSyncItemSnapshot(
	ctx context.Context,
	q rowQueryer,
	orgID, ownerUserID, bindingID, externalItemID string,
	forUpdate bool,
) (preloadedSyncItem, error) {
	query := `
		SELECT id, title, base_sha256, remote_sha256, remote_version,
		       last_pushed_sha256, last_pushed_remote_version, sync_state,
		       writable, read_only_reason, dante_folder_id, subfolder_name,
		       base_object_key, remote_object_key, remote_updated_at, updated_at
		FROM doc_sync_item
		WHERE organization_id = $1 AND owner_user_id = $2
		  AND binding_id = $3 AND external_item_id = $4`
	if forUpdate {
		query += ` FOR UPDATE`
	}
	var snap preloadedSyncItem
	err := q.QueryRowContext(ctx, query, orgID, ownerUserID, bindingID, externalItemID).Scan(
		&snap.id, &snap.title, &snap.baseSHA, &snap.remoteSHA, &snap.remoteVersion,
		&snap.lastPushedSHA, &snap.lastPushedVer, &snap.syncState,
		&snap.writable, &snap.readOnlyReason, &snap.folderID, &snap.subfolderName,
		&snap.baseObjKey, &snap.remoteObjKey, &snap.remoteUpdatedAt, &snap.updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return preloadedSyncItem{exists: false}, nil
	}
	if err != nil {
		return preloadedSyncItem{}, err
	}
	snap.exists = true
	return snap, nil
}

func (s *Service) prepareOpenConflictRefresh(
	ctx context.Context,
	orgID, ownerUserID, itemID, remoteMarkdown string,
) (*preparedConflictRefresh, error) {
	var (
		conflictID   string
		baseInline   string
		baseObjKey   sql.NullString
		baseSHA      string
		localInline  string
		localObjKey  sql.NullString
		oldRemoteObj sql.NullString
		oldMergedObj sql.NullString
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT id, base_markdown, base_object_key, base_sha256,
		       local_markdown, local_object_key,
		       remote_object_key, auto_merged_object_key
		FROM doc_sync_conflict
		WHERE item_id = $1 AND organization_id = $2 AND owner_user_id = $3 AND resolved_at IS NULL`,
		itemID, orgID, ownerUserID).Scan(
		&conflictID, &baseInline, &baseObjKey, &baseSHA,
		&localInline, &localObjKey,
		&oldRemoteObj, &oldMergedObj,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	// Never run Diff3Merge against an unknown/guessed display-only ancestor
	// (base_sha256 == "" marks an unknown common ancestor).
	autoOK := false
	var mergedInline *string
	var mergedObjKey *string
	uploadedMerge := ""
	if baseSHA != "" {
		baseMD, err := s.loadMarkdown(ctx, baseInline, nullStringPtr(baseObjKey))
		if err != nil {
			return nil, err
		}
		localMD, err := s.loadMarkdown(ctx, localInline, nullStringPtr(localObjKey))
		if err != nil {
			return nil, err
		}

		merged, ok := Diff3Merge(baseMD, localMD, remoteMarkdown)
		autoOK = ok
		if autoOK {
			in, obj, storeErr := s.storeMarkdown(ctx, orgID, ownerUserID, itemID, "conflict-merged", merged, SHA256Hex(merged))
			if storeErr != nil {
				return nil, storeErr
			}
			if obj == nil {
				mergedInline = &in
			} else {
				mergedObjKey = obj
				uploadedMerge = *obj
			}
		}
	}
	return &preparedConflictRefresh{
		conflictID:    conflictID,
		autoMergeOK:   autoOK,
		mergedInline:  mergedInline,
		mergedObjKey:  mergedObjKey,
		oldRemoteObj:  oldRemoteObj,
		oldMergedObj:  oldMergedObj,
		uploadedMerge: uploadedMerge,
	}, nil
}

// cleanupRolledBackItemKeysBestEffort removes R2 overflow blobs uploaded before
// a rolled-back transaction. For existing items (itemID != ""), every key is
// verified unreferenced in both doc_sync_item and open doc_sync_conflict rows
// before deletion so content-addressed re-uploads can never destroy live blobs.
func (s *Service) cleanupRolledBackItemKeysBestEffort(ctx context.Context, itemID string, uploaded []string) {
	if s.objects == nil || len(uploaded) == 0 {
		return
	}
	if itemID != "" {
		candidates := make([]sql.NullString, 0, len(uploaded))
		for _, k := range uploaded {
			if k != "" {
				candidates = append(candidates, sql.NullString{String: k, Valid: true})
			}
		}
		s.deleteUnreferencedItemKeysBestEffort(ctx, itemID, nil, candidates...)
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.deleteObjectKeys(cleanupCtx, uploaded)
}

func (s *Service) deleteUnreferencedItemKeysBestEffort(ctx context.Context, itemID string, activeKeys []string, candidates ...sql.NullString) {
	if s.objects == nil {
		return
	}
	var check []string
	for _, c := range candidates {
		if !c.Valid || c.String == "" || slices.Contains(activeKeys, c.String) {
			continue
		}
		if !slices.Contains(check, c.String) {
			check = append(check, c.String)
		}
	}
	if len(check) == 0 {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var deletable []string
	for _, key := range check {
		var stillReferenced bool
		err := s.db.QueryRowContext(cleanupCtx, `
			SELECT EXISTS(
				SELECT 1 FROM doc_sync_item WHERE id = $1 AND (base_object_key = $2 OR remote_object_key = $2)
				UNION ALL
				SELECT 1 FROM doc_sync_conflict WHERE item_id = $1 AND resolved_at IS NULL AND (base_object_key = $2 OR local_object_key = $2 OR remote_object_key = $2 OR auto_merged_object_key = $2)
			)`, itemID, key).Scan(&stillReferenced)
		if err == nil && !stillReferenced {
			deletable = append(deletable, key)
		}
	}
	if len(deletable) > 0 {
		_ = s.deleteObjectKeys(cleanupCtx, deletable)
	}
}

// markItemsRemoteDeleted atomically marks a batch of items REMOTE_DELETED under
// lockUserRevisionTx and closes any open doc_sync_conflict rows on those items
// (cleaning up unreferenced conflict R2 blobs post-commit).
func (s *Service) markItemsRemoteDeleted(ctx context.Context, orgID, ownerUserID string, itemIDs []string) (int, error) {
	unique := dedupeObjectKeys(itemIDs)
	if len(unique) == 0 {
		return 0, nil
	}
	idsJSON := marshalStringArray(unique)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if err := lockUserRevisionTx(ctx, tx, orgID, ownerUserID); err != nil {
		return 0, err
	}

	// Collect any open conflict overflow keys that will no longer be referenced
	// once the conflict is closed as remote_deleted.
	var conflictKeys []string
	keyRows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT v.key
		FROM doc_sync_conflict c
		JOIN doc_sync_item i ON i.id = c.item_id
		CROSS JOIN LATERAL (
			VALUES (c.base_object_key),
			       (c.local_object_key),
			       (c.remote_object_key),
			       (c.auto_merged_object_key)
		) AS v(key)
		WHERE c.organization_id = $1
		  AND c.owner_user_id = $2
		  AND c.resolved_at IS NULL
		  AND c.item_id IN (SELECT jsonb_array_elements_text($3::jsonb))
		  AND v.key IS NOT NULL AND v.key <> ''
		  AND v.key IS DISTINCT FROM i.base_object_key
		  AND v.key IS DISTINCT FROM i.remote_object_key`,
		orgID, ownerUserID, idsJSON)
	if err != nil {
		return 0, err
	}
	for keyRows.Next() {
		var k string
		if err := keyRows.Scan(&k); err != nil {
			keyRows.Close()
			return 0, err
		}
		conflictKeys = append(conflictKeys, k)
	}
	if err := keyRows.Close(); err != nil {
		return 0, err
	}
	if err := keyRows.Err(); err != nil {
		return 0, err
	}

	now := s.now()
	if _, err := tx.ExecContext(ctx, `
		UPDATE doc_sync_conflict
		SET resolved_at = $1,
		    resolution_strategy = $2,
		    base_markdown = '',
		    local_markdown = '',
		    remote_markdown = '',
		    auto_merged_markdown = NULL,
		    base_object_key = NULL,
		    local_object_key = NULL,
		    remote_object_key = NULL,
		    auto_merged_object_key = NULL
		WHERE organization_id = $3
		  AND owner_user_id = $4
		  AND resolved_at IS NULL
		  AND item_id IN (SELECT jsonb_array_elements_text($5::jsonb))`,
		now, string(ResolveRemoteDeleted), orgID, ownerUserID, idsJSON); err != nil {
		return 0, err
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE doc_sync_item
		SET sync_state = 'REMOTE_DELETED',
		    deleted_at = $1,
		    revision = nextval('doc_sync_revision_seq'),
		    updated_at = $1
		WHERE organization_id = $2
		  AND owner_user_id = $3
		  AND sync_state <> 'REMOTE_DELETED'
		  AND id IN (SELECT jsonb_array_elements_text($4::jsonb))`,
		now, orgID, ownerUserID, idsJSON)
	if err != nil {
		return 0, err
	}
	marked, _ := res.RowsAffected()

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if len(conflictKeys) > 0 && s.objects != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = s.deleteObjectKeys(cleanupCtx, conflictKeys)
	}
	return int(marked), nil
}

type driveBindingMeta struct {
	id                  string
	externalContainerID string
	containerKind       ContainerKind
	includeSubfolders   bool
	subfolderStrategy   SubfolderStrategy
	status              BindingStatus
}

type trackedDriveItem struct {
	id               string
	bindingID        string
	danteFolderID    string
	subfolderName    string
	title            string
	externalParentID string
	mimeType         string
	lastPushedVer    string
}

// ProcessDriveChanges drains Google Drive changes.list from the connection's
// saved drive_start_page_token, refreshing any affected synced items/bindings,
// handling 410 expired tokens, checkpointing multi-page bursts, and advancing
// the saved page token ONLY after affected bindings sync cleanly.
func (s *Service) ProcessDriveChanges(ctx context.Context, orgID, ownerUserID, connectionID string) (int, error) {
	accessToken, provider, gen, hasRefresh, err := s.accessTokenForUserConnection(ctx, orgID, ownerUserID, connectionID)
	if err != nil {
		return 0, err
	}
	if provider != ProviderGoogleDrive {
		return 0, nil
	}
	client, err := s.providerClient(ProviderGoogleDrive)
	if err != nil {
		return 0, err
	}
	watchClient, ok := client.(DriveWatchClient)
	if !ok {
		return 0, nil
	}

	var pageToken sql.NullString
	err = s.db.QueryRowContext(ctx, `
		SELECT drive_start_page_token
		FROM doc_source_connection
		WHERE id = $1 AND organization_id = $2 AND owner_user_id = $3`,
		connectionID, orgID, ownerUserID).Scan(&pageToken)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}

	// Preload bindings and known subfolder parent IDs once for this connection.
	bindingsByID, activeBindings, parentToBindings, err := s.preloadDriveConnectionBindings(ctx, orgID, ownerUserID, connectionID)
	if err != nil {
		return 0, err
	}

	token := pageToken.String
	if token == "" {
		token, err = watchClient.GetStartPageToken(ctx, accessToken)
		if err != nil && errors.Is(err, ErrProviderRevoked) && hasRefresh {
			if refreshedTok, refreshedGen, refErr := s.forceRefreshConnectionToken(ctx, orgID, ownerUserID, connectionID, provider, gen); refErr == nil {
				accessToken = refreshedTok
				gen = refreshedGen
				token, err = watchClient.GetStartPageToken(ctx, accessToken)
			} else {
				err = refErr
			}
		}
		if err != nil {
			if errors.Is(err, ErrProviderRevoked) {
				s.markConnectionNeedsReconnect(ctx, orgID, ownerUserID, connectionID, "PROVIDER_TOKEN_REVOKED", gen)
			}
			return 0, err
		}
		_, err = s.db.ExecContext(ctx, `
			UPDATE doc_source_connection
			SET drive_start_page_token = $1, updated_at = $2
			WHERE id = $3 AND organization_id = $4 AND owner_user_id = $5`,
			token, s.now(), connectionID, orgID, ownerUserID)
		return 0, err
	}

	affectedBindings := map[string]struct{}{}
	totalProcessed := 0
	var finalNewStartToken string
	var checkpointNextToken string

	for pages := 0; pages < maxDriveChangePages && token != ""; pages++ {
		if ctx.Err() != nil {
			return totalProcessed, ctx.Err()
		}
		page, listErr := watchClient.ListChanges(ctx, accessToken, token)
		if listErr != nil && errors.Is(listErr, ErrProviderRevoked) && hasRefresh {
			if refreshedTok, refreshedGen, refErr := s.forceRefreshConnectionToken(ctx, orgID, ownerUserID, connectionID, provider, gen); refErr == nil {
				accessToken = refreshedTok
				gen = refreshedGen
				page, listErr = watchClient.ListChanges(ctx, accessToken, token)
			} else {
				listErr = refErr
			}
		}
		if listErr != nil {
			if errors.Is(listErr, ErrChangeTokenExpired) {
				// Drive's saved startPageToken expired (410 Gone): reset token
				// and trigger full sync of all active bindings to recover.
				freshToken, tokErr := watchClient.GetStartPageToken(ctx, accessToken)
				if tokErr != nil {
					return totalProcessed, tokErr
				}
				for _, b := range activeBindings {
					n, syncErr := s.SyncBinding(ctx, orgID, ownerUserID, b.id)
					if syncErr != nil {
						if isPermanentBindingError(syncErr) {
							continue
						}
						return totalProcessed, syncErr
					}
					totalProcessed += n
				}
				_, err = s.db.ExecContext(ctx, `
					UPDATE doc_source_connection
					SET drive_start_page_token = $1, updated_at = $2
					WHERE id = $3 AND organization_id = $4 AND owner_user_id = $5`,
					freshToken, s.now(), connectionID, orgID, ownerUserID)
				return totalProcessed, err
			}
			if errors.Is(listErr, ErrProviderRevoked) {
				s.markConnectionNeedsReconnect(ctx, orgID, ownerUserID, connectionID, "PROVIDER_TOKEN_REVOKED", gen)
			}
			return totalProcessed, listErr
		}

		// Batch-load tracked items for all changed file IDs on this page.
		fileIDs := make([]string, 0, len(page.Changes))
		for _, ch := range page.Changes {
			if ch.FileID != "" {
				fileIDs = append(fileIDs, ch.FileID)
			}
		}
		trackedByFileID, err := s.loadTrackedDriveItems(ctx, orgID, ownerUserID, connectionID, fileIDs)
		if err != nil {
			return totalProcessed, err
		}

		var toDeleteIDs []string
		for _, ch := range page.Changes {
			trackedList := trackedByFileID[ch.FileID]
			if len(trackedList) > 0 {
				var activeTracked []trackedDriveItem
				for _, it := range trackedList {
					b, ok := bindingsByID[it.bindingID]
					if !ok || b.status != BindingActive {
						continue
					}
					activeTracked = append(activeTracked, it)
				}
				if len(activeTracked) == 0 {
					continue
				}
				if ch.Removed || ch.Trashed {
					for _, it := range activeTracked {
						toDeleteIDs = append(toDeleteIDs, it.id)
					}
					continue
				}

				// Determine which tracked copies moved folders vs can be updated directly.
				var directUpdate []trackedDriveItem
				for _, it := range activeTracked {
					parentChanged := len(ch.Parents) > 0 && it.externalParentID != "" && !slices.Contains(ch.Parents, it.externalParentID)
					if parentChanged {
						affectedBindings[it.bindingID] = struct{}{}
						continue
					}
					if ch.Version != "" && it.lastPushedVer == ch.Version {
						continue
					}
					directUpdate = append(directUpdate, it)
				}
				if len(directUpdate) == 0 {
					continue
				}

				doc, readErr := client.ReadItem(ctx, accessToken, ch.FileID, directUpdate[0].mimeType)
				if readErr != nil && errors.Is(readErr, ErrProviderRevoked) && hasRefresh {
					if refreshedTok, refreshedGen, refErr := s.forceRefreshConnectionToken(ctx, orgID, ownerUserID, connectionID, provider, gen); refErr == nil {
						accessToken = refreshedTok
						gen = refreshedGen
						doc, readErr = client.ReadItem(ctx, accessToken, ch.FileID, directUpdate[0].mimeType)
					} else {
						readErr = refErr
					}
				}
				if readErr != nil {
					if errors.Is(readErr, ErrProviderRevoked) {
						s.markConnectionNeedsReconnect(ctx, orgID, ownerUserID, connectionID, "PROVIDER_TOKEN_REVOKED", gen)
						return totalProcessed, readErr
					}
					if ctx.Err() != nil || isTransientSyncError(readErr) {
						return totalProcessed, readErr
					}
					// Skip individual permanently unreadable files (e.g. >4 MiB).
					continue
				}
				if doc.Deleted {
					for _, it := range directUpdate {
						toDeleteIDs = append(toDeleteIDs, it.id)
					}
					continue
				}

				for _, it := range directUpdate {
					docCopy := *doc
					if b, ok := bindingsByID[it.bindingID]; ok && b.subfolderStrategy == SubfolderFlattenWithPrefix && it.externalParentID != "" && it.externalParentID != b.externalContainerID {
						if idx := strings.LastIndex(it.title, " / "); idx >= 0 {
							docCopy.Title = SanitizeTitle(it.title[:idx+3]+doc.Title, doc.Title)
						}
					}
					changed, applyErr := s.applyRemoteDocument(ctx, orgID, ownerUserID, it.bindingID, connectionID, ProviderGoogleDrive, it.danteFolderID, it.subfolderName, &docCopy)
					if applyErr != nil {
						return totalProcessed, applyErr
					}
					if changed {
						totalProcessed++
					}
				}
				continue
			}

			// Untracked change: only fan out when it is a folder or supported doc
			// under a bound container or known subfolder (preventing fanout storms
			// from unrelated Drive files outside bound folders).
			if ch.Removed || ch.Trashed || len(activeBindings) == 0 {
				continue
			}
			isFolder := ch.MimeType == GoogleFolderMimeType
			if !isFolder && !isSupportedDriveDoc(ch.MimeType, ch.Name) {
				continue
			}
			matchedParent := false
			for _, parentID := range ch.Parents {
				for _, bID := range parentToBindings[parentID] {
					affectedBindings[bID] = struct{}{}
					matchedParent = true
				}
			}
			// If a folder event omitted parents or arrived under a newly created
			// deep subfolder, resync active recursive bindings.
			if !matchedParent && (isFolder || len(ch.Parents) == 0) {
				for _, b := range activeBindings {
					if b.includeSubfolders && b.containerKind != ContainerGDriveFile {
						affectedBindings[b.id] = struct{}{}
					}
				}
			}
		}

		if len(toDeleteIDs) > 0 {
			n, delErr := s.markItemsRemoteDeleted(ctx, orgID, ownerUserID, toDeleteIDs)
			if delErr != nil {
				return totalProcessed, delErr
			}
			totalProcessed += n
		}

		if page.NewStartPageToken != "" {
			finalNewStartToken = page.NewStartPageToken
			checkpointNextToken = ""
			break
		}
		token = page.NextPageToken
		checkpointNextToken = page.NextPageToken
	}

	// Sync all affected bindings BEFORE advancing drive_start_page_token so a
	// crash mid-sync never loses un-synced changes. Isolate permanent errors on
	// a single deleted/unshared folder so healthy sibling bindings still sync.
	for bID := range affectedBindings {
		n, err := s.SyncBinding(ctx, orgID, ownerUserID, bID)
		if err != nil {
			if isPermanentBindingError(err) {
				continue
			}
			return totalProcessed, err
		}
		totalProcessed += n
	}

	nextToken := finalNewStartToken
	hasMorePages := false
	if nextToken == "" && checkpointNextToken != "" {
		nextToken = checkpointNextToken
		hasMorePages = true
	}
	if nextToken != "" {
		if _, err := s.db.ExecContext(ctx, `
			UPDATE doc_source_connection
			SET drive_start_page_token = $1, updated_at = $2
			WHERE id = $3 AND organization_id = $4 AND owner_user_id = $5`,
			nextToken, s.now(), connectionID, orgID, ownerUserID); err != nil {
			return totalProcessed, err
		}
	}
	if hasMorePages && s.dispatcher != nil {
		_ = s.dispatcher.EnqueueDriveChanges(ctx, orgID, ownerUserID, connectionID)
	}
	return totalProcessed, nil
}

func isPermanentBindingError(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) || errors.Is(err, ErrInvalid)
}

func (s *Service) preloadDriveConnectionBindings(
	ctx context.Context,
	orgID, ownerUserID, connectionID string,
) (map[string]driveBindingMeta, []driveBindingMeta, map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, external_container_id, container_kind,
		       include_subfolders, subfolder_strategy, status
		FROM doc_sync_binding
		WHERE organization_id = $1 AND owner_user_id = $2 AND connection_id = $3`,
		orgID, ownerUserID, connectionID)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()

	byID := make(map[string]driveBindingMeta)
	var active []driveBindingMeta
	parentMap := make(map[string][]string)

	for rows.Next() {
		var b driveBindingMeta
		if err := rows.Scan(&b.id, &b.externalContainerID, &b.containerKind, &b.includeSubfolders, &b.subfolderStrategy, &b.status); err != nil {
			return nil, nil, nil, err
		}
		byID[b.id] = b
		if b.status == BindingActive {
			active = append(active, b)
			parentMap[b.externalContainerID] = append(parentMap[b.externalContainerID], b.id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}

	// Add known subfolder parent IDs of active recursive bindings.
	pRows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT i.binding_id, i.external_parent_id
		FROM doc_sync_item i
		JOIN doc_sync_binding b ON b.id = i.binding_id
		WHERE i.organization_id = $1 AND i.owner_user_id = $2
		  AND i.connection_id = $3
		  AND b.status = 'ACTIVE' AND b.include_subfolders = true
		  AND i.external_parent_id IS NOT NULL AND i.external_parent_id <> ''`,
		orgID, ownerUserID, connectionID)
	if err != nil {
		return nil, nil, nil, err
	}
	defer pRows.Close()
	for pRows.Next() {
		var bID, parentID string
		if err := pRows.Scan(&bID, &parentID); err != nil {
			return nil, nil, nil, err
		}
		if !slices.Contains(parentMap[parentID], bID) {
			parentMap[parentID] = append(parentMap[parentID], bID)
		}
	}
	return byID, active, parentMap, pRows.Err()
}

func (s *Service) loadTrackedDriveItems(
	ctx context.Context,
	orgID, ownerUserID, connectionID string,
	fileIDs []string,
) (map[string][]trackedDriveItem, error) {
	result := make(map[string][]trackedDriveItem)
	unique := dedupeObjectKeys(fileIDs)
	if len(unique) == 0 {
		return result, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, binding_id, external_item_id, dante_folder_id, subfolder_name,
		       title, COALESCE(external_parent_id, ''), mime_type, COALESCE(last_pushed_remote_version, '')
		FROM doc_sync_item
		WHERE organization_id = $1 AND owner_user_id = $2 AND connection_id = $3
		  AND external_item_id IN (SELECT jsonb_array_elements_text($4::jsonb))`,
		orgID, ownerUserID, connectionID, marshalStringArray(unique))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var it trackedDriveItem
		var extID string
		if err := rows.Scan(&it.id, &it.bindingID, &extID, &it.danteFolderID, &it.subfolderName, &it.title, &it.externalParentID, &it.mimeType, &it.lastPushedVer); err != nil {
			return nil, err
		}
		result[extID] = append(result[extID], it)
	}
	return result, rows.Err()
}

// GetChanges implements GET /v1/docsync/changes?cursor=<rev>&limit=100,
// returning the caller's incremental folders, normalized item deltas (inline
// <= 256 KiB or signed R2 URL > 256 KiB, capped at 4 MiB total inline response
// budget per page), and bounded open 3-way conflicts.
func (s *Service) GetChanges(ctx context.Context, p Principal, cursor int64, limit int) (*ChangesResponse, error) {
	if cursor < 0 {
		cursor = 0
	}
	if limit <= 0 {
		limit = defaultChangesLimit
	}
	if limit > maxChangesLimit {
		limit = maxChangesLimit
	}

	// 1. Caller's bindings as root FolderDeltas.
	folderRows, err := s.db.QueryContext(ctx, `
		SELECT b.id, b.connection_id, b.provider, b.dante_folder_id,
		       b.display_name, b.write_back_enabled, b.status
		FROM doc_sync_binding b
		JOIN doc_source_connection c ON c.id = b.connection_id
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE b.organization_id = $1 AND b.owner_user_id = $2
		ORDER BY b.created_at ASC, b.id ASC`, p.OrganizationID, p.UserID)
	if err != nil {
		return nil, err
	}
	folders := []FolderDelta{}
	seenFolders := map[string]struct{}{}
	bindingMeta := map[string]FolderDelta{}
	for folderRows.Next() {
		var f FolderDelta
		if err := folderRows.Scan(&f.BindingID, &f.ConnectionID, &f.Provider, &f.DanteFolderID, &f.DisplayName, &f.WriteBackEnabled, &f.Status); err != nil {
			folderRows.Close()
			return nil, err
		}
		folders = append(folders, f)
		seenFolders[f.DanteFolderID] = struct{}{}
		bindingMeta[f.BindingID] = f
	}
	if err := folderRows.Close(); err != nil {
		return nil, err
	}
	if err := folderRows.Err(); err != nil {
		return nil, err
	}

	// 2. Incremental item deltas strictly scoped to (org, ownerUser, live member).
	itemRows, err := s.db.QueryContext(ctx, `
		SELECT i.id, i.binding_id, i.connection_id, i.provider,
		       i.external_item_id, i.external_parent_id, i.external_url, i.mime_type,
		       i.writable, i.read_only_reason, i.dante_script_id, i.dante_folder_id,
		       i.subfolder_name, i.title, i.base_sha256, i.base_remote_version,
		       CASE WHEN i.sync_state = 'REMOTE_DELETED' THEN '' ELSE i.remote_markdown END,
		       i.remote_object_key, i.remote_sha256, i.remote_version,
		       i.remote_updated_at, i.sync_state, i.revision, i.deleted_at, i.updated_at
		FROM doc_sync_item i
		JOIN doc_source_connection c ON c.id = i.connection_id
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE i.organization_id = $1 AND i.owner_user_id = $2 AND i.revision > $3
		ORDER BY i.revision ASC
		LIMIT $4`, p.OrganizationID, p.UserID, cursor, limit+1)
	if err != nil {
		return nil, err
	}
	defer itemRows.Close()

	items := []ItemDelta{}
	hasMore := false
	nextCursor := cursor
	inlineBytes := 0
	for itemRows.Next() {
		if len(items) == limit {
			hasMore = true
			break
		}
		var (
			d             ItemDelta
			extParent     sql.NullString
			extURL        sql.NullString
			readOnly      sql.NullString
			remoteInline  string
			remoteObjKey  sql.NullString
			remoteUpdated sql.NullTime
			deletedAt     sql.NullTime
		)
		if err := itemRows.Scan(
			&d.ID, &d.BindingID, &d.ConnectionID, &d.Provider,
			&d.ExternalItemID, &extParent, &extURL, &d.MimeType,
			&d.Writable, &readOnly, &d.DanteScriptID, &d.DanteFolderID,
			&d.SubfolderName, &d.Title, &d.BaseSHA256, &d.BaseRemoteVersion,
			&remoteInline, &remoteObjKey, &d.RemoteSHA256, &d.RemoteVersion,
			&remoteUpdated, &d.SyncState, &d.Revision, &deletedAt, &d.UpdatedAt,
		); err != nil {
			return nil, err
		}

		// Bound total inline payload size per response to keep combined-backend
		// memory flat while always delivering at least one item per page.
		if len(items) > 0 && d.SyncState != SyncStateRemoteDeleted && inlineBytes+len(remoteInline) > maxChangesInlineBytes {
			hasMore = true
			break
		}

		if extParent.Valid {
			v := extParent.String
			d.ExternalParentID = &v
		}
		if extURL.Valid {
			v := extURL.String
			d.ExternalURL = &v
		}
		if readOnly.Valid {
			v := readOnly.String
			d.ReadOnlyReason = &v
		}
		if remoteUpdated.Valid {
			t := remoteUpdated.Time.UTC()
			d.RemoteUpdatedAt = &t
		}
		if deletedAt.Valid {
			t := deletedAt.Time.UTC()
			d.DeletedAt = &t
		}
		d.ClassicDocFidelityNotice = d.Provider == ProviderGoogleDrive && d.MimeType == ClassicGoogleDocMimeType

		if d.SyncState != SyncStateRemoteDeleted {
			var objPtr *string
			if remoteObjKey.Valid {
				k := remoteObjKey.String
				objPtr = &k
			}
			bodyPtr, signedURL, deliveryErr := s.formatMarkdownDelivery(ctx, remoteInline, objPtr)
			if deliveryErr != nil {
				return nil, deliveryErr
			}
			d.MarkdownBody = bodyPtr
			d.MarkdownURL = signedURL
			if bodyPtr != nil {
				inlineBytes += len(*bodyPtr)
			}
		}

		// Surface distinct subfolder FolderDeltas alongside root bindings.
		if d.SubfolderName != "" {
			if _, ok := seenFolders[d.DanteFolderID]; !ok {
				if parent, exists := bindingMeta[d.BindingID]; exists {
					seenFolders[d.DanteFolderID] = struct{}{}
					folders = append(folders, FolderDelta{
						BindingID:        d.BindingID,
						ConnectionID:     d.ConnectionID,
						Provider:         d.Provider,
						DanteFolderID:    d.DanteFolderID,
						DisplayName:      d.SubfolderName,
						WriteBackEnabled: parent.WriteBackEnabled,
						Status:           parent.Status,
					})
				}
			}
		}

		if d.Revision > nextCursor {
			nextCursor = d.Revision
		}
		items = append(items, d)
	}
	if err := itemRows.Err(); err != nil {
		return nil, err
	}

	// 3. Open conflicts belonging to the caller (bounded; incremental when cursor > 0).
	maxConflictRev := int64(0)
	if hasMore {
		maxConflictRev = nextCursor
	}
	conflicts, err := s.listOpenConflicts(ctx, p.OrganizationID, p.UserID, cursor, maxConflictRev)
	if err != nil {
		return nil, err
	}

	return &ChangesResponse{
		Folders:    folders,
		Items:      items,
		Conflicts:  conflicts,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}

func (s *Service) listOpenConflicts(ctx context.Context, orgID, ownerUserID string, cursor, maxRev int64) ([]ConflictPayload, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT cf.id, cf.item_id, i.dante_script_id, i.title,
		       cf.base_markdown, cf.base_object_key, cf.base_sha256,
		       cf.local_markdown, cf.local_object_key, cf.local_sha256,
		       cf.remote_markdown, cf.remote_object_key, cf.remote_sha256,
		       cf.remote_version, cf.remote_updated_at,
		       cf.auto_merge_available, cf.auto_merged_markdown, cf.auto_merged_object_key,
		       cf.detected_at
		FROM doc_sync_conflict cf
		JOIN doc_sync_item i ON i.id = cf.item_id
		JOIN doc_source_connection c ON c.id = i.connection_id
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE cf.organization_id = $1
		  AND cf.owner_user_id = $2
		  AND cf.resolved_at IS NULL
		  AND i.sync_state <> 'REMOTE_DELETED'
		  AND ($3 = 0 OR (i.revision > $3 AND ($5 = 0 OR i.revision <= $5)))
		ORDER BY cf.detected_at ASC
		LIMIT $4`, orgID, ownerUserID, cursor, maxOpenConflictsPage, maxRev)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := []ConflictPayload{}
	conflictBytes := 0
	for rows.Next() {
		payload, err := s.scanConflictPayload(ctx, rows)
		if err != nil {
			return nil, err
		}
		payloadBytes := len(payload.BaseMarkdown) + len(payload.LocalMarkdown) + len(payload.RemoteMarkdown) + len(payload.AutoMergedMarkdown)
		if len(result) > 0 && conflictBytes+payloadBytes > maxChangesInlineBytes {
			break
		}
		conflictBytes += payloadBytes
		result = append(result, payload)
	}
	return result, rows.Err()
}

func (s *Service) scanConflictPayload(ctx context.Context, r rowScanner) (ConflictPayload, error) {
	var (
		p             ConflictPayload
		baseInline    string
		baseObj       sql.NullString
		localInline   string
		localObj      sql.NullString
		remoteInline  string
		remoteObj     sql.NullString
		remoteUpdated sql.NullTime
		mergedInline  sql.NullString
		mergedObj     sql.NullString
	)
	if err := r.Scan(
		&p.ConflictID, &p.ItemID, &p.DanteScriptID, &p.Title,
		&baseInline, &baseObj, &p.BaseSHA256,
		&localInline, &localObj, &p.LocalSHA256,
		&remoteInline, &remoteObj, &p.RemoteSHA256,
		&p.RemoteVersion, &remoteUpdated,
		&p.AutoMergeAvailable, &mergedInline, &mergedObj,
		&p.DetectedAt,
	); err != nil {
		return ConflictPayload{}, err
	}
	if remoteUpdated.Valid {
		t := remoteUpdated.Time.UTC()
		p.RemoteUpdatedAt = &t
	}
	if err := s.populateConflictDelivery(
		ctx, &p,
		baseInline, nullStringPtr(baseObj),
		localInline, nullStringPtr(localObj),
		remoteInline, nullStringPtr(remoteObj),
		mergedInline.String, nullStringPtr(mergedObj),
	); err != nil {
		return ConflictPayload{}, err
	}
	return p, nil
}

func (s *Service) populateConflictDelivery(
	ctx context.Context,
	p *ConflictPayload,
	baseInline string, baseObj *string,
	localInline string, localObj *string,
	remoteInline string, remoteObj *string,
	mergedInline string, mergedObj *string,
) error {
	assign := func(inline string, keyPtr *string, outText, outURL *string) error {
		txt, signed, err := s.formatMarkdownDelivery(ctx, inline, keyPtr)
		if err != nil {
			return err
		}
		if txt != nil {
			*outText = *txt
		}
		*outURL = signed
		return nil
	}
	if err := assign(baseInline, baseObj, &p.BaseMarkdown, &p.BaseMarkdownURL); err != nil {
		return err
	}
	if err := assign(localInline, localObj, &p.LocalMarkdown, &p.LocalMarkdownURL); err != nil {
		return err
	}
	if err := assign(remoteInline, remoteObj, &p.RemoteMarkdown, &p.RemoteMarkdownURL); err != nil {
		return err
	}
	if p.AutoMergeAvailable {
		if err := assign(mergedInline, mergedObj, &p.AutoMergedMarkdown, &p.AutoMergedURL); err != nil {
			return err
		}
	}
	return nil
}

func nullStringPtr(v sql.NullString) *string {
	if !v.Valid || v.String == "" {
		return nil
	}
	s := v.String
	return &s
}

func marshalStringArray(items []string) string {
	b, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func (s *Service) markBindingError(ctx context.Context, bindingID, code string) {
	_, _ = s.db.ExecContext(ctx, `
		UPDATE doc_sync_binding
		SET status = CASE WHEN status = 'PAUSED' THEN 'PAUSED' ELSE 'ERROR' END,
		    last_error_code = $1,
		    updated_at = $2
		WHERE id = $3`, code, s.now(), bindingID)
}

func (s *Service) markBindingTransientError(ctx context.Context, bindingID, code string) {
	_, _ = s.db.ExecContext(ctx, `
		UPDATE doc_sync_binding
		SET last_error_code = $1,
		    updated_at = $2
		WHERE id = $3`, code, s.now(), bindingID)
}
