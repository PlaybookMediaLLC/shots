package docsync

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lucsky/cuid"
)

// CreateItemInBinding creates a new Notion page or Google Drive file (.md by
// default, or classic Google Doc when configured on the binding) from a newly
// created Dante script inside a synced folder, recording echo-suppression
// metadata and honoring idempotencyKey.
func (s *Service) CreateItemInBinding(ctx context.Context, p Principal, bindingID string, input CreateItemInput) (*ItemDelta, error) {
	canonical, localSHA, err := NormalizeMarkdown(input.MarkdownBody)
	if err != nil {
		return nil, err
	}
	title := SanitizeTitle(input.Title, "Untitled Script")
	idemKey := strings.TrimSpace(input.IdempotencyKey)
	if len(idemKey) > 128 {
		return nil, userErr(ErrInvalid, "INVALID_IDEMPOTENCY_KEY", "idempotencyKey must be at most 128 characters.")
	}

	// Validate DanteScriptID BEFORE creating any remote document so malformed
	// input never creates orphaned Notion pages or Google Drive files.
	scriptID := strings.TrimSpace(input.DanteScriptID)
	if scriptID == "" {
		scriptID = uuid.NewString()
	} else if parsed, pErr := uuid.Parse(scriptID); pErr == nil {
		scriptID = parsed.String()
	} else {
		return nil, userErr(ErrInvalid, "INVALID_SCRIPT_ID", "danteScriptId must be a valid UUID.")
	}
	requestedFolderID := strings.TrimSpace(input.DanteFolderID)
	if requestedFolderID != "" {
		parsed, pErr := uuid.Parse(requestedFolderID)
		if pErr != nil {
			return nil, userErr(ErrInvalid, "INVALID_FOLDER_ID", "danteFolderId must be a valid UUID.")
		}
		requestedFolderID = parsed.String()
	}

	unlock, err := s.lockItem(ctx, "create:"+p.OrganizationID+":"+p.UserID+":"+bindingID)
	if err != nil {
		return nil, err
	}
	defer unlock()

	reqHash := SHA256Hex("create:" + bindingID + ":" + title + ":" + localSHA)
	if idemKey != "" {
		var cached ItemDelta
		hit, err := s.lookupIdempotency(ctx, p.OrganizationID, p.UserID, idemKey, "create_item", bindingID, reqHash, &cached)
		if err != nil {
			return nil, err
		}
		if hit {
			if err := s.refreshItemSignedURL(ctx, p.OrganizationID, p.UserID, cached.ID, cached.MarkdownBody, &cached.MarkdownURL); err != nil {
				return nil, err
			}
			return &cached, nil
		}
	}

	// Verify ownership, live member, active binding, and write-back enabled.
	var (
		connectionID        string
		provider            Provider
		externalContainerID string
		containerKind       ContainerKind
		danteFolderID       string
		writeBackEnabled    bool
		driveFormat         DriveNewDocFormat
		status              BindingStatus
	)
	err = s.db.QueryRowContext(ctx, `
		SELECT b.connection_id, b.provider, b.external_container_id, b.container_kind,
		       b.dante_folder_id, b.write_back_enabled, b.default_drive_new_doc_format, b.status
		FROM doc_sync_binding b
		JOIN doc_source_connection c ON c.id = b.connection_id
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE b.id = $1 AND b.organization_id = $2 AND b.owner_user_id = $3`,
		bindingID, p.OrganizationID, p.UserID).Scan(
		&connectionID, &provider, &externalContainerID, &containerKind,
		&danteFolderID, &writeBackEnabled, &driveFormat, &status,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, userErr(ErrNotFound, "BINDING_NOT_FOUND", "Sync binding was not found.")
	}
	if err != nil {
		return nil, err
	}
	if !writeBackEnabled {
		return nil, userErr(ErrReadOnly, "WRITE_BACK_DISABLED", "Two-way write-back is disabled for this synced folder.")
	}
	if status == BindingPaused {
		return nil, userErr(ErrInvalid, "BINDING_PAUSED", "Resume this synced folder before creating new synced scripts.")
	}
	if containerKind == ContainerGDriveFile {
		return nil, userErr(ErrInvalid, "SINGLE_FILE_BINDING", "Cannot create new documents inside a single-file binding.")
	}
	if requestedFolderID != "" && requestedFolderID != danteFolderID {
		return nil, userErr(ErrInvalid, "INVALID_FOLDER_ID", "New documents created on a binding must target the binding's canonical folder.")
	}

	accessToken, _, gen, _, err := s.accessTokenForUserConnection(ctx, p.OrganizationID, p.UserID, connectionID)
	if err != nil {
		return nil, err
	}
	client, err := s.providerClient(provider)
	if err != nil {
		return nil, err
	}

	writeRes, err := client.CreateItem(ctx, accessToken, CreateRemoteItemRequest{
		ExternalContainerID: externalContainerID,
		ContainerKind:       containerKind,
		Title:               title,
		Markdown:            canonical,
		DriveFormat:         driveFormat,
	})
	if err != nil {
		if errors.Is(err, ErrProviderRevoked) {
			s.markConnectionNeedsReconnect(ctx, p.OrganizationID, p.UserID, connectionID, "PROVIDER_TOKEN_REVOKED", gen)
		}
		return nil, err
	}

	storedMD, storedSHA, storedVer, storedUpdatedAt := canonicalizeAfterWrite(
		ctx, client, accessToken, provider, writeRes.ExternalItemID, writeRes.MimeType,
		canonical, localSHA, writeRes.RemoteVersion, writeRes.RemoteUpdatedAt,
	)

	itemID := cuid.New()
	inlineBody, objKey, err := s.storeMarkdown(ctx, p.OrganizationID, p.UserID, itemID, "base", storedMD, storedSHA)
	if err != nil {
		return nil, err
	}
	var uploadedKeys []string
	if objKey != nil {
		uploadedKeys = append(uploadedKeys, *objKey)
	}

	bodyPtr, signedURL, err := s.formatMarkdownDelivery(ctx, inlineBody, objKey)
	if err != nil {
		s.cleanupRolledBackItemKeysBestEffort(ctx, "", uploadedKeys)
		return nil, err
	}

	committed := false
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.cleanupRolledBackItemKeysBestEffort(ctx, "", uploadedKeys)
		return nil, err
	}
	defer func() {
		if !committed {
			_ = tx.Rollback()
			s.cleanupRolledBackItemKeysBestEffort(ctx, "", uploadedKeys)
		}
	}()

	if _, err := verifyLiveMemberTx(ctx, tx, p.OrganizationID, p.UserID); err != nil {
		return nil, err
	}
	if err := lockUserRevisionTx(ctx, tx, p.OrganizationID, p.UserID); err != nil {
		return nil, err
	}

	now := s.now()
	var parentPtr, urlPtr *string
	if writeRes.ExternalParentID != "" {
		v := writeRes.ExternalParentID
		parentPtr = &v
	}
	if writeRes.ExternalURL != "" {
		v := writeRes.ExternalURL
		urlPtr = &v
	}
	var revision int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO doc_sync_item (
			id, organization_id, owner_user_id, binding_id, connection_id, provider,
			external_item_id, external_parent_id, external_url, mime_type,
			writable, dante_script_id, dante_folder_id, title,
			base_markdown, base_object_key, base_sha256, base_remote_version,
			remote_markdown, remote_object_key, remote_sha256, remote_version, remote_updated_at,
			last_pushed_sha256, last_pushed_remote_version,
			sync_state, revision, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10,
			true, $11, $12, $13,
			$14, $15, $16, $17,
			$14, $15, $16, $17, $18,
			$16, $17,
			'SYNCED', nextval('doc_sync_revision_seq'), $19, $19
		) RETURNING revision`,
		itemID, p.OrganizationID, p.UserID, bindingID, connectionID, string(provider),
		writeRes.ExternalItemID, parentPtr, urlPtr, writeRes.MimeType,
		scriptID, danteFolderID, writeRes.Title,
		inlineBody, objKey, storedSHA, storedVer, storedUpdatedAt,
		now).Scan(&revision)
	if err != nil {
		return nil, err
	}

	delta := &ItemDelta{
		ID:                       itemID,
		BindingID:                bindingID,
		ConnectionID:             connectionID,
		Provider:                 provider,
		ExternalItemID:           writeRes.ExternalItemID,
		ExternalParentID:         parentPtr,
		ExternalURL:              urlPtr,
		MimeType:                 writeRes.MimeType,
		Writable:                 true,
		ClassicDocFidelityNotice: writeRes.ClassicDocFidelityNotice,
		DanteScriptID:            scriptID,
		DanteFolderID:            danteFolderID,
		Title:                    writeRes.Title,
		BaseSHA256:               storedSHA,
		BaseRemoteVersion:        storedVer,
		RemoteSHA256:             storedSHA,
		RemoteVersion:            storedVer,
		RemoteUpdatedAt:          storedUpdatedAt,
		MarkdownBody:             bodyPtr,
		MarkdownURL:              signedURL,
		SyncState:                SyncStateSynced,
		Revision:                 revision,
		UpdatedAt:                now,
	}

	if idemKey != "" {
		if err := s.saveIdempotencyTx(ctx, tx, p.OrganizationID, p.UserID, idemKey, "create_item", bindingID, reqHash, 201, delta); err != nil {
			return nil, err
		}
	}
	if err := writeAuditTx(ctx, tx, p.OrganizationID, "USER", p.UserID, p.Display, p.RequestID, "docsync.item_created", "doc_sync_item", itemID, map[string]any{
		"provider":       provider,
		"externalItemId": writeRes.ExternalItemID,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	return delta, nil
}

// PushItem performs two-way write-back for PUT /v1/docsync/items/{id}:
//  1. Verifies strict per-user ownership, live membership, write-back enabled,
//     and item writability.
//  2. Honors idempotencyKey so network retries return the original 200 receipt.
//  3. Fetches the LIVE remote document from Notion / Google Drive immediately
//     before writing (eliminating stale-cache clobbers).
//  4. Handles convergent no-ops cleanly (live remote already equals local).
//  5. On divergence, persists a doc_sync_conflict with BASE/LOCAL/REMOTE and a
//     server-computed diff3 clean-merge preview (only when exact common ancestor
//     BASE is known and hunks do not overlap), returning *ConflictError (409).
//  6. On clean pre-flight check, writes back with echo-suppression tracking
//     (last_pushed_sha256, last_pushed_remote_version) and advances BASE.
func (s *Service) PushItem(ctx context.Context, p Principal, itemID string, input PushItemInput) (*PushItemResult, error) {
	canonical, localSHA, err := NormalizeMarkdown(input.MarkdownBody)
	if err != nil {
		return nil, err
	}
	expectedBase := strings.TrimSpace(input.ExpectedBaseSHA256)
	expectedRemoteVer := strings.TrimSpace(input.ExpectedRemoteVersion)
	if expectedBase == "" {
		return nil, userErr(ErrInvalid, "EXPECTED_BASE_REQUIRED", "expectedBaseSha256 is required for two-way write-back.")
	}
	idemKey := strings.TrimSpace(input.IdempotencyKey)
	if len(idemKey) > 128 {
		return nil, userErr(ErrInvalid, "INVALID_IDEMPOTENCY_KEY", "idempotencyKey must be at most 128 characters.")
	}

	unlock, err := s.lockItem(ctx, "item:"+p.OrganizationID+":"+p.UserID+":"+itemID)
	if err != nil {
		return nil, err
	}
	defer unlock()

	reqHash := SHA256Hex("push:" + itemID + ":" + expectedBase + ":" + expectedRemoteVer + ":" + SanitizeTitle(input.Title, "") + ":" + localSHA)
	if idemKey != "" {
		var cached PushItemResult
		hit, err := s.lookupIdempotency(ctx, p.OrganizationID, p.UserID, idemKey, "push_item", itemID, reqHash, &cached)
		if err != nil {
			return nil, err
		}
		if hit {
			return &cached, nil
		}
	}

	// Step 1: Load item & binding ownership snapshot (lightweight metadata only).
	item, err := s.loadOwnedItemForWrite(ctx, p.OrganizationID, p.UserID, itemID)
	if err != nil {
		return nil, err
	}
	if !item.writeBackEnabled {
		return nil, userErr(ErrReadOnly, "WRITE_BACK_DISABLED", "Two-way write-back is disabled for this synced folder.")
	}
	if item.bindingStatus == BindingPaused {
		return nil, userErr(ErrInvalid, "BINDING_PAUSED", "Resume this synced folder before pushing edits.")
	}
	if !item.writable || item.syncState == SyncStateReadOnly {
		return nil, userErr(ErrReadOnly, "ITEM_READ_ONLY", "This synced document is read-only and cannot be written back.")
	}
	if item.syncState == SyncStateRemoteDeleted {
		return nil, userErr(ErrConflict, "REMOTE_DELETED", "This document was deleted in the remote workspace.")
	}

	// If an unresolved conflict already exists, return it immediately (propagating
	// any transient DB/R2 errors instead of falling through).
	if item.syncState == SyncStateConflict {
		existingConflict, err := s.loadOpenConflictPayload(ctx, p.OrganizationID, p.UserID, itemID)
		if err != nil {
			return nil, err
		}
		if existingConflict != nil {
			return nil, &ConflictError{
				Message:  "Resolve the open conflict before pushing new edits.",
				Conflict: *existingConflict,
			}
		}
	}

	// Step 2: Live pre-flight check against Notion / Google Drive (with reactive 401 refresh).
	accessToken, _, gen, hasRefresh, err := s.accessTokenForUserConnection(ctx, p.OrganizationID, p.UserID, item.connectionID)
	if err != nil {
		return nil, err
	}
	client, err := s.providerClient(item.provider)
	if err != nil {
		return nil, err
	}

	live, err := client.ReadItem(ctx, accessToken, item.externalItemID, item.mimeType)
	if err != nil && errors.Is(err, ErrProviderRevoked) && hasRefresh {
		if refreshedTok, refreshedGen, refErr := s.forceRefreshConnectionToken(ctx, p.OrganizationID, p.UserID, item.connectionID, item.provider, gen); refErr == nil {
			accessToken = refreshedTok
			gen = refreshedGen
			live, err = client.ReadItem(ctx, accessToken, item.externalItemID, item.mimeType)
		} else {
			err = refErr
		}
	}
	if err != nil {
		if errors.Is(err, ErrProviderRevoked) {
			s.markConnectionNeedsReconnect(ctx, p.OrganizationID, p.UserID, item.connectionID, "PROVIDER_TOKEN_REVOKED", gen)
		}
		return nil, err
	}
	if live.Deleted {
		_, _ = s.markItemsRemoteDeleted(ctx, p.OrganizationID, p.UserID, []string{item.id})
		return nil, userErr(ErrConflict, "REMOTE_DELETED", "The remote document was deleted before your edit could be pushed.")
	}
	if !live.Writable {
		s.markItemReadOnly(ctx, p.OrganizationID, p.UserID, item.id, live.ReadOnlyReason)
		return nil, userErr(ErrReadOnly, "ITEM_READ_ONLY", "The remote document is now read-only.")
	}

	// Preserve FLATTEN_WITH_PREFIX display prefix locally while sending only the
	// raw file/page title to Notion / Google Drive.
	titlePrefix := item.flattenTitlePrefix(live.Title)
	rawStoredTitle := strings.TrimPrefix(item.title, titlePrefix)
	requestedRawTitle := rawStoredTitle
	titleChanged := false
	if strings.TrimSpace(input.Title) != "" {
		sanitized := SanitizeTitle(input.Title, item.title)
		if titlePrefix != "" {
			sanitized = strings.TrimPrefix(sanitized, titlePrefix)
		}
		sanitized = SanitizeTitle(sanitized, rawStoredTitle)
		if sanitized != rawStoredTitle {
			requestedRawTitle = sanitized
			titleChanged = true
		}
	}
	effectiveRawTitle := live.Title
	if titleChanged {
		effectiveRawTitle = requestedRawTitle
	}

	// Step 3: Convergent no-op — live remote already matches our local edit!
	if live.SHA256 == localSHA && live.Title == effectiveRawTitle {
		displayTitle := SanitizeTitle(titlePrefix+live.Title, live.Title)
		return s.commitPushSuccess(ctx, p, item, displayTitle, canonical, localSHA, live.RemoteVersion, live.RemoteUpdatedAt, true, item.provider == ProviderGoogleDrive && item.mimeType == ClassicGoogleDocMimeType, idemKey, reqHash)
	}

	// Step 4: Check whether live remote still matches the caller's expected base.
	// Both expectedBaseSha256 and (if supplied) expectedRemoteVersion must hold,
	// and a remote rename conflicts with a concurrent local rename.
	liveMatchesBase := live.SHA256 == expectedBase &&
		(expectedRemoteVer == "" || live.RemoteVersion == expectedRemoteVer) &&
		(!titleChanged || live.Title == rawStoredTitle)
	if !liveMatchesBase {
		return nil, s.recordConflictAndBuildError(ctx, p, item, expectedBase, canonical, localSHA, live, nil)
	}

	// Step 5: Safe to write back to Notion / Google Drive!
	writeRes, err := client.UpdateItem(ctx, accessToken, UpdateRemoteItemRequest{
		ExternalItemID:   item.externalItemID,
		MimeType:         item.mimeType,
		TitlePropertyKey: live.TitlePropertyKey,
		PreviousTitle:    live.Title,
		Title:            effectiveRawTitle,
		Markdown:         canonical,
	})
	if err != nil {
		if errors.Is(err, ErrProviderRevoked) {
			s.markConnectionNeedsReconnect(ctx, p.OrganizationID, p.UserID, item.connectionID, "PROVIDER_TOKEN_REVOKED", gen)
		} else if errors.Is(err, ErrReadOnly) {
			s.markItemReadOnly(ctx, p.OrganizationID, p.UserID, item.id, "provider_write_protected")
		}
		return nil, err
	}

	storedMD, storedSHA, storedVer, storedUpdatedAt := canonicalizeAfterWrite(
		ctx, client, accessToken, item.provider, item.externalItemID, item.mimeType,
		canonical, localSHA, writeRes.RemoteVersion, writeRes.RemoteUpdatedAt,
	)

	displayTitle := SanitizeTitle(titlePrefix+writeRes.Title, writeRes.Title)
	return s.commitPushSuccess(ctx, p, item, displayTitle, storedMD, storedSHA, storedVer, storedUpdatedAt, false, writeRes.ClassicDocFidelityNotice, idemKey, reqHash)
}

// ResolveConflict resolves an open 3-way conflict with keep_local, keep_remote,
// or apply_merged, guarded by expectedRemoteVersion so a second concurrent
// remote edit during user review is caught cleanly with a fresh 409 Conflict.
func (s *Service) ResolveConflict(ctx context.Context, p Principal, itemID string, input ResolveConflictInput) (*ResolveConflictResult, error) {
	if input.Strategy != ResolveKeepLocal && input.Strategy != ResolveKeepRemote && input.Strategy != ResolveApplyMerged {
		return nil, userErr(ErrInvalid, "INVALID_STRATEGY", "strategy must be keep_local, keep_remote, or apply_merged.")
	}
	expectedVer := strings.TrimSpace(input.ExpectedRemoteVersion)
	if expectedVer == "" {
		return nil, userErr(ErrInvalid, "EXPECTED_REMOTE_VERSION_REQUIRED", "expectedRemoteVersion is required to resolve a conflict safely.")
	}
	idemKey := strings.TrimSpace(input.IdempotencyKey)
	if len(idemKey) > 128 {
		return nil, userErr(ErrInvalid, "INVALID_IDEMPOTENCY_KEY", "idempotencyKey must be at most 128 characters.")
	}

	var normBody, bodySHA string
	if input.MarkdownBody != "" {
		var normErr error
		normBody, bodySHA, normErr = NormalizeMarkdown(input.MarkdownBody)
		if normErr != nil {
			return nil, normErr
		}
	}
	var normMerged, mergedSHA string
	if input.MergedMarkdown != "" {
		var normErr error
		normMerged, mergedSHA, normErr = NormalizeMarkdown(input.MergedMarkdown)
		if normErr != nil {
			return nil, normErr
		}
	}
	sanitizedTitle := SanitizeTitle(input.Title, "")

	unlock, err := s.lockItem(ctx, "item:"+p.OrganizationID+":"+p.UserID+":"+itemID)
	if err != nil {
		return nil, err
	}
	defer unlock()

	reqHash := SHA256Hex("resolve:" + itemID + ":" + string(input.Strategy) + ":" + expectedVer + ":" + sanitizedTitle + ":" + bodySHA + ":" + mergedSHA)
	if idemKey != "" {
		var cached ResolveConflictResult
		hit, err := s.lookupIdempotency(ctx, p.OrganizationID, p.UserID, idemKey, "resolve_conflict", itemID, reqHash, &cached)
		if err != nil {
			return nil, err
		}
		if hit {
			if err := s.refreshItemSignedURL(ctx, p.OrganizationID, p.UserID, cached.ItemID, cached.MarkdownBody, &cached.MarkdownURL); err != nil {
				return nil, err
			}
			return &cached, nil
		}
	}

	item, err := s.loadOwnedItemForWrite(ctx, p.OrganizationID, p.UserID, itemID)
	if err != nil {
		return nil, err
	}
	if item.bindingStatus == BindingPaused && (input.Strategy == ResolveKeepLocal || input.Strategy == ResolveApplyMerged) {
		return nil, userErr(ErrInvalid, "BINDING_PAUSED", "Resume this synced folder before pushing conflict resolutions.")
	}

	// Load open conflict record (or synthesize from item if client detected pull conflict first).
	var (
		conflictID          string
		conflictBaseInline  string
		conflictBaseObj     sql.NullString
		conflictBaseSHA     string
		conflictLocalInline string
		conflictLocalObj    sql.NullString
		conflictRemoteObj   sql.NullString
		conflictMergedObj   sql.NullString
		hasOpenConflict     bool
	)
	err = s.db.QueryRowContext(ctx, `
		SELECT id, base_markdown, base_object_key, base_sha256,
		       local_markdown, local_object_key,
		       remote_object_key, auto_merged_object_key
		FROM doc_sync_conflict
		WHERE item_id = $1 AND organization_id = $2 AND owner_user_id = $3 AND resolved_at IS NULL`,
		item.id, p.OrganizationID, p.UserID).Scan(
		&conflictID, &conflictBaseInline, &conflictBaseObj, &conflictBaseSHA,
		&conflictLocalInline, &conflictLocalObj,
		&conflictRemoteObj, &conflictMergedObj,
	)
	if err == nil {
		hasOpenConflict = true
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	// Live remote version guard: ensure nobody else edited Notion/Docs while
	// the creator was reviewing the 3-way conflict sheet.
	accessToken, _, gen, hasRefresh, err := s.accessTokenForUserConnection(ctx, p.OrganizationID, p.UserID, item.connectionID)
	if err != nil {
		return nil, err
	}
	client, err := s.providerClient(item.provider)
	if err != nil {
		return nil, err
	}
	live, err := client.ReadItem(ctx, accessToken, item.externalItemID, item.mimeType)
	if err != nil && errors.Is(err, ErrProviderRevoked) && hasRefresh {
		if refreshedTok, refreshedGen, refErr := s.forceRefreshConnectionToken(ctx, p.OrganizationID, p.UserID, item.connectionID, item.provider, gen); refErr == nil {
			accessToken = refreshedTok
			gen = refreshedGen
			live, err = client.ReadItem(ctx, accessToken, item.externalItemID, item.mimeType)
		} else {
			err = refErr
		}
	}
	if err != nil {
		if errors.Is(err, ErrProviderRevoked) {
			s.markConnectionNeedsReconnect(ctx, p.OrganizationID, p.UserID, item.connectionID, "PROVIDER_TOKEN_REVOKED", gen)
		}
		return nil, err
	}
	if live.Deleted {
		_, _ = s.markItemsRemoteDeleted(ctx, p.OrganizationID, p.UserID, []string{item.id})
		return nil, userErr(ErrConflict, "REMOTE_DELETED", "The remote document was deleted during conflict resolution.")
	}

	// Resolve local text for conflict refresh or keep_local.
	var localText string
	if input.MarkdownBody != "" {
		localText = normBody
	} else if hasOpenConflict {
		localText, err = s.loadMarkdown(ctx, conflictLocalInline, nullStringPtr(conflictLocalObj))
		if err != nil {
			return nil, err
		}
	}

	// If remote changed again since expectedRemoteVersion, update conflict while
	// preserving the open conflict's original common ancestor & local draft.
	if live.RemoteVersion != expectedVer {
		var baseOverride *conflictAncestor
		expectedBase := item.baseSHA256
		if hasOpenConflict {
			baseMD, bErr := s.loadMarkdown(ctx, conflictBaseInline, nullStringPtr(conflictBaseObj))
			if bErr != nil {
				return nil, bErr
			}
			expectedBase = conflictBaseSHA
			baseOverride = &conflictAncestor{markdown: baseMD, sha256: conflictBaseSHA, known: conflictBaseSHA != ""}
		}
		if localText == "" && normMerged != "" {
			localText = normMerged
		}
		// Without an open conflict or any caller-supplied local draft (e.g., stale
		// keep_remote), never run diff3 against an empty synthetic local draft.
		if !hasOpenConflict && input.MarkdownBody == "" && normMerged == "" {
			expectedBase = ""
		}
		return nil, s.recordConflictAndBuildError(ctx, p, item, expectedBase, localText, SHA256Hex(localText), live, baseOverride)
	}

	titlePrefix := item.flattenTitlePrefix(live.Title)
	resolveRawTitle := func() string {
		if sanitizedTitle == "" {
			return live.Title
		}
		raw := sanitizedTitle
		if titlePrefix != "" {
			raw = strings.TrimPrefix(raw, titlePrefix)
		}
		return SanitizeTitle(raw, live.Title)
	}

	var finalTitle, finalMarkdown, finalSHA, finalVersion string
	var finalUpdatedAt *time.Time
	var classicFidelity bool
	var recordEcho bool

	switch input.Strategy {
	case ResolveKeepRemote:
		finalTitle = SanitizeTitle(titlePrefix+live.Title, live.Title)
		finalMarkdown = live.Markdown
		finalSHA = live.SHA256
		finalVersion = live.RemoteVersion
		finalUpdatedAt = live.RemoteUpdatedAt
		classicFidelity = item.provider == ProviderGoogleDrive && live.MimeType == ClassicGoogleDocMimeType

	case ResolveKeepLocal:
		if !item.writeBackEnabled || !live.Writable {
			return nil, userErr(ErrReadOnly, "ITEM_READ_ONLY", "Cannot keep local version because two-way write-back is disabled or the document is read-only.")
		}
		if localText == "" && input.MarkdownBody == "" && !hasOpenConflict {
			return nil, userErr(ErrInvalid, "LOCAL_MARKDOWN_REQUIRED", "markdownBody is required for keep_local resolution.")
		}
		targetRawTitle := resolveRawTitle()
		writeRes, wErr := client.UpdateItem(ctx, accessToken, UpdateRemoteItemRequest{
			ExternalItemID:   item.externalItemID,
			MimeType:         item.mimeType,
			TitlePropertyKey: live.TitlePropertyKey,
			PreviousTitle:    live.Title,
			Title:            targetRawTitle,
			Markdown:         localText,
		})
		if wErr != nil {
			if errors.Is(wErr, ErrProviderRevoked) {
				s.markConnectionNeedsReconnect(ctx, p.OrganizationID, p.UserID, item.connectionID, "PROVIDER_TOKEN_REVOKED", gen)
			}
			return nil, wErr
		}
		finalTitle = SanitizeTitle(titlePrefix+writeRes.Title, writeRes.Title)
		finalMarkdown, finalSHA, finalVersion, finalUpdatedAt = canonicalizeAfterWrite(
			ctx, client, accessToken, item.provider, item.externalItemID, item.mimeType,
			localText, SHA256Hex(localText), writeRes.RemoteVersion, writeRes.RemoteUpdatedAt,
		)
		classicFidelity = writeRes.ClassicDocFidelityNotice
		recordEcho = true

	case ResolveApplyMerged:
		if !item.writeBackEnabled || !live.Writable {
			return nil, userErr(ErrReadOnly, "ITEM_READ_ONLY", "Cannot apply merged draft because two-way write-back is disabled or the document is read-only.")
		}
		if strings.TrimSpace(input.MergedMarkdown) == "" {
			return nil, userErr(ErrInvalid, "MERGED_MARKDOWN_REQUIRED", "mergedMarkdown is required for apply_merged resolution.")
		}
		targetRawTitle := resolveRawTitle()
		writeRes, wErr := client.UpdateItem(ctx, accessToken, UpdateRemoteItemRequest{
			ExternalItemID:   item.externalItemID,
			MimeType:         item.mimeType,
			TitlePropertyKey: live.TitlePropertyKey,
			PreviousTitle:    live.Title,
			Title:            targetRawTitle,
			Markdown:         normMerged,
		})
		if wErr != nil {
			if errors.Is(wErr, ErrProviderRevoked) {
				s.markConnectionNeedsReconnect(ctx, p.OrganizationID, p.UserID, item.connectionID, "PROVIDER_TOKEN_REVOKED", gen)
			}
			return nil, wErr
		}
		finalTitle = SanitizeTitle(titlePrefix+writeRes.Title, writeRes.Title)
		finalMarkdown, finalSHA, finalVersion, finalUpdatedAt = canonicalizeAfterWrite(
			ctx, client, accessToken, item.provider, item.externalItemID, item.mimeType,
			normMerged, mergedSHA, writeRes.RemoteVersion, writeRes.RemoteUpdatedAt,
		)
		classicFidelity = writeRes.ClassicDocFidelityNotice
		recordEcho = true
	}

	inlineFinal, objKey, err := s.storeMarkdown(ctx, p.OrganizationID, p.UserID, item.id, "base", finalMarkdown, finalSHA)
	if err != nil {
		return nil, err
	}
	var uploadedKeys []string
	if objKey != nil {
		uploadedKeys = append(uploadedKeys, *objKey)
	}

	bodyPtr, signedURL, err := s.formatMarkdownDelivery(ctx, inlineFinal, objKey)
	if err != nil {
		s.cleanupRolledBackItemKeysBestEffort(ctx, item.id, uploadedKeys)
		return nil, err
	}

	committed := false
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.cleanupRolledBackItemKeysBestEffort(ctx, item.id, uploadedKeys)
		return nil, err
	}
	defer func() {
		if !committed {
			_ = tx.Rollback()
			s.cleanupRolledBackItemKeysBestEffort(ctx, item.id, uploadedKeys)
		}
	}()

	if _, err := verifyLiveMemberTx(ctx, tx, p.OrganizationID, p.UserID); err != nil {
		return nil, err
	}
	if err := lockUserRevisionTx(ctx, tx, p.OrganizationID, p.UserID); err != nil {
		return nil, err
	}

	now := s.now()
	var echoSHA, echoVer *string
	if recordEcho {
		echoSHA = &finalSHA
		echoVer = &finalVersion
	}

	var revision int64
	err = tx.QueryRowContext(ctx, `
		UPDATE doc_sync_item
		SET title = $1,
		    base_markdown = $2,
		    base_object_key = $3,
		    base_sha256 = $4,
		    base_remote_version = $5,
		    remote_markdown = $2,
		    remote_object_key = $3,
		    remote_sha256 = $4,
		    remote_version = $5,
		    remote_updated_at = $6,
		    last_pushed_sha256 = COALESCE($7, last_pushed_sha256),
		    last_pushed_remote_version = COALESCE($8, last_pushed_remote_version),
		    sync_state = 'SYNCED',
		    revision = nextval('doc_sync_revision_seq'),
		    updated_at = $9
		WHERE id = $10 AND organization_id = $11 AND owner_user_id = $12
		RETURNING revision`,
		finalTitle, inlineFinal, objKey, finalSHA, finalVersion, finalUpdatedAt,
		echoSHA, echoVer, now, item.id, p.OrganizationID, p.UserID).Scan(&revision)
	if err != nil {
		return nil, err
	}

	if hasOpenConflict {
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
			WHERE id = $3 AND resolved_at IS NULL`, now, string(input.Strategy), conflictID); err != nil {
			return nil, err
		}
	}

	res := &ResolveConflictResult{
		ItemID:                   item.id,
		DanteScriptID:            item.danteScriptID,
		Strategy:                 input.Strategy,
		Title:                    finalTitle,
		MarkdownBody:             bodyPtr,
		MarkdownURL:              signedURL,
		BaseSHA256:               finalSHA,
		RemoteSHA256:             finalSHA,
		RemoteVersion:            finalVersion,
		RemoteUpdatedAt:          finalUpdatedAt,
		Revision:                 revision,
		ClassicDocFidelityNotice: classicFidelity,
	}

	if idemKey != "" {
		if err := s.saveIdempotencyTx(ctx, tx, p.OrganizationID, p.UserID, idemKey, "resolve_conflict", item.id, reqHash, 200, res); err != nil {
			return nil, err
		}
	}
	if err := writeAuditTx(ctx, tx, p.OrganizationID, "USER", p.UserID, p.Display, p.RequestID, "docsync.conflict_resolved", "doc_sync_item", item.id, map[string]any{
		"strategy": input.Strategy,
		"provider": item.provider,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true

	var activeKeys []string
	if objKey != nil && *objKey != "" {
		activeKeys = append(activeKeys, *objKey)
	}
	s.deleteUnreferencedItemKeysBestEffort(ctx, item.id, activeKeys,
		item.baseObjectKey, item.remoteObjectKey,
		conflictBaseObj, conflictLocalObj, conflictRemoteObj, conflictMergedObj,
	)
	return res, nil
}

type ownedWriteItem struct {
	id                         string
	bindingID                  string
	connectionID               string
	provider                   Provider
	externalItemID             string
	externalParentID           string
	bindingExternalContainerID string
	subfolderStrategy          SubfolderStrategy
	mimeType                   string
	danteScriptID              string
	title                      string
	writable                   bool
	syncState                  SyncState
	writeBackEnabled           bool
	bindingStatus              BindingStatus
	baseObjectKey              sql.NullString
	baseSHA256                 string
	remoteObjectKey            sql.NullString
	remoteSHA256               string
}

func (it *ownedWriteItem) flattenTitlePrefix(liveTitle string) string {
	if it.subfolderStrategy != SubfolderFlattenWithPrefix {
		return ""
	}
	if it.externalParentID == "" || it.externalParentID == it.bindingExternalContainerID {
		return ""
	}
	if liveTitle != "" && strings.HasSuffix(it.title, " / "+liveTitle) {
		return it.title[:len(it.title)-len(liveTitle)]
	}
	if idx := strings.LastIndex(it.title, " / "); idx >= 0 {
		return it.title[:idx+3]
	}
	return ""
}

func (s *Service) loadOwnedItemForWrite(ctx context.Context, orgID, ownerUserID, itemID string) (*ownedWriteItem, error) {
	var it ownedWriteItem
	err := s.db.QueryRowContext(ctx, `
		SELECT i.id, i.binding_id, i.connection_id, i.provider,
		       i.external_item_id, COALESCE(i.external_parent_id, ''),
		       b.external_container_id, b.subfolder_strategy,
		       i.mime_type, i.dante_script_id, i.title,
		       i.writable, i.sync_state, b.write_back_enabled, b.status,
		       i.base_object_key, i.base_sha256,
		       i.remote_object_key, i.remote_sha256
		FROM doc_sync_item i
		JOIN doc_sync_binding b ON b.id = i.binding_id
		JOIN doc_source_connection c ON c.id = i.connection_id
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE i.id = $1 AND i.organization_id = $2 AND i.owner_user_id = $3`,
		itemID, orgID, ownerUserID).Scan(
		&it.id, &it.bindingID, &it.connectionID, &it.provider,
		&it.externalItemID, &it.externalParentID,
		&it.bindingExternalContainerID, &it.subfolderStrategy,
		&it.mimeType, &it.danteScriptID, &it.title,
		&it.writable, &it.syncState, &it.writeBackEnabled, &it.bindingStatus,
		&it.baseObjectKey, &it.baseSHA256,
		&it.remoteObjectKey, &it.remoteSHA256,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, userErr(ErrNotFound, "ITEM_NOT_FOUND", "Synced document was not found.")
	}
	if err != nil {
		return nil, err
	}
	return &it, nil
}

func (s *Service) commitPushSuccess(
	ctx context.Context,
	p Principal,
	item *ownedWriteItem,
	title, canonical, localSHA, remoteVersion string,
	remoteUpdatedAt *time.Time,
	converged, classicFidelity bool,
	idemKey, reqHash string,
) (*PushItemResult, error) {
	inlineBody, objKey, err := s.storeMarkdown(ctx, p.OrganizationID, p.UserID, item.id, "base", canonical, localSHA)
	if err != nil {
		return nil, err
	}
	var uploadedKeys []string
	if objKey != nil {
		uploadedKeys = append(uploadedKeys, *objKey)
	}

	committed := false
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.cleanupRolledBackItemKeysBestEffort(ctx, item.id, uploadedKeys)
		return nil, err
	}
	defer func() {
		if !committed {
			_ = tx.Rollback()
			s.cleanupRolledBackItemKeysBestEffort(ctx, item.id, uploadedKeys)
		}
	}()

	if _, err := verifyLiveMemberTx(ctx, tx, p.OrganizationID, p.UserID); err != nil {
		return nil, err
	}
	if err := lockUserRevisionTx(ctx, tx, p.OrganizationID, p.UserID); err != nil {
		return nil, err
	}

	now := s.now()
	var revision int64
	err = tx.QueryRowContext(ctx, `
		UPDATE doc_sync_item
		SET title = $1,
		    base_markdown = $2,
		    base_object_key = $3,
		    base_sha256 = $4,
		    base_remote_version = $5,
		    remote_markdown = $2,
		    remote_object_key = $3,
		    remote_sha256 = $4,
		    remote_version = $5,
		    remote_updated_at = $6,
		    last_pushed_sha256 = $4,
		    last_pushed_remote_version = $5,
		    sync_state = 'SYNCED',
		    revision = nextval('doc_sync_revision_seq'),
		    updated_at = $7
		WHERE id = $8 AND organization_id = $9 AND owner_user_id = $10
		RETURNING revision`,
		title, inlineBody, objKey, localSHA, remoteVersion, remoteUpdatedAt,
		now, item.id, p.OrganizationID, p.UserID).Scan(&revision)
	if err != nil {
		return nil, err
	}

	res := &PushItemResult{
		ItemID:                   item.id,
		DanteScriptID:            item.danteScriptID,
		BaseSHA256:               localSHA,
		RemoteSHA256:             localSHA,
		RemoteVersion:            remoteVersion,
		RemoteUpdatedAt:          remoteUpdatedAt,
		Revision:                 revision,
		Converged:                converged,
		ClassicDocFidelityNotice: classicFidelity,
	}

	if idemKey != "" {
		if err := s.saveIdempotencyTx(ctx, tx, p.OrganizationID, p.UserID, idemKey, "push_item", item.id, reqHash, 200, res); err != nil {
			return nil, err
		}
	}
	if err := writeAuditTx(ctx, tx, p.OrganizationID, "USER", p.UserID, p.Display, p.RequestID, "docsync.item_pushed", "doc_sync_item", item.id, map[string]any{
		"provider":  item.provider,
		"converged": converged,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true

	var activeKeys []string
	if objKey != nil && *objKey != "" {
		activeKeys = append(activeKeys, *objKey)
	}
	s.deleteUnreferencedItemKeysBestEffort(ctx, item.id, activeKeys, item.baseObjectKey, item.remoteObjectKey)
	return res, nil
}

type conflictAncestor struct {
	markdown string
	sha256   string
	known    bool
}

func (s *Service) recordConflictAndBuildError(
	ctx context.Context,
	p Principal,
	item *ownedWriteItem,
	expectedBaseSHA, localMarkdown, localSHA string,
	live *RemoteDocument,
	baseOverride *conflictAncestor,
) error {
	// Resolve the exact common ancestor BASE so diff3 NEVER runs against a
	// guessed ancestor. Load inline markdown columns lazily only on conflict.
	var ancestorMD, ancestorSHA string
	ancestorKnown := false

	if baseOverride != nil {
		ancestorMD = baseOverride.markdown
		ancestorSHA = baseOverride.sha256
		ancestorKnown = baseOverride.known
	} else {
		var baseInline, remoteInline string
		if err := s.db.QueryRowContext(ctx, `
			SELECT base_markdown, remote_markdown
			FROM doc_sync_item
			WHERE id = $1 AND organization_id = $2 AND owner_user_id = $3`,
			item.id, p.OrganizationID, p.UserID).Scan(&baseInline, &remoteInline); err != nil {
			return err
		}
		switch {
		case expectedBaseSHA != "" && expectedBaseSHA == item.remoteSHA256:
			loaded, err := s.loadMarkdown(ctx, remoteInline, nullStringPtr(item.remoteObjectKey))
			if err != nil {
				return err
			}
			ancestorMD = loaded
			ancestorSHA = item.remoteSHA256
			ancestorKnown = true
		case expectedBaseSHA != "" && expectedBaseSHA == item.baseSHA256:
			loaded, err := s.loadMarkdown(ctx, baseInline, nullStringPtr(item.baseObjectKey))
			if err != nil {
				return err
			}
			ancestorMD = loaded
			ancestorSHA = item.baseSHA256
			ancestorKnown = true
		default:
			// Fall back to stored base snapshot for display, but leave ancestorSHA
			// empty so diff3 auto-merge stays disabled across follow-up refreshes.
			loaded, err := s.loadMarkdown(ctx, baseInline, nullStringPtr(item.baseObjectKey))
			if err != nil {
				return err
			}
			ancestorMD = loaded
			ancestorSHA = ""
		}
	}

	autoMergeOK := false
	mergedMD := ""
	if ancestorKnown {
		mergedMD, autoMergeOK = Diff3Merge(ancestorMD, localMarkdown, live.Markdown)
	}

	var uploadedKeys []string
	baseBlobSHA := ancestorSHA
	if baseBlobSHA == "" {
		baseBlobSHA = SHA256Hex(ancestorMD)
	}
	baseInline, baseObjKey, err := s.storeMarkdown(ctx, p.OrganizationID, p.UserID, item.id, "conflict-base", ancestorMD, baseBlobSHA)
	if err != nil {
		return err
	}
	if baseObjKey != nil {
		uploadedKeys = append(uploadedKeys, *baseObjKey)
	}
	localInline, localObjKey, err := s.storeMarkdown(ctx, p.OrganizationID, p.UserID, item.id, "conflict-local", localMarkdown, localSHA)
	if err != nil {
		s.cleanupRolledBackItemKeysBestEffort(ctx, item.id, uploadedKeys)
		return err
	}
	if localObjKey != nil {
		uploadedKeys = append(uploadedKeys, *localObjKey)
	}
	remoteInline, remoteObjKey, err := s.storeMarkdown(ctx, p.OrganizationID, p.UserID, item.id, "remote", live.Markdown, live.SHA256)
	if err != nil {
		s.cleanupRolledBackItemKeysBestEffort(ctx, item.id, uploadedKeys)
		return err
	}
	if remoteObjKey != nil {
		uploadedKeys = append(uploadedKeys, *remoteObjKey)
	}
	var mergedInline *string
	var mergedObjKey *string
	if autoMergeOK {
		in, obj, mErr := s.storeMarkdown(ctx, p.OrganizationID, p.UserID, item.id, "conflict-merged", mergedMD, SHA256Hex(mergedMD))
		if mErr != nil {
			s.cleanupRolledBackItemKeysBestEffort(ctx, item.id, uploadedKeys)
			return mErr
		}
		if obj == nil {
			mergedInline = &in
		} else {
			mergedObjKey = obj
			uploadedKeys = append(uploadedKeys, *obj)
		}
	}

	committed := false
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.cleanupRolledBackItemKeysBestEffort(ctx, item.id, uploadedKeys)
		return err
	}
	defer func() {
		if !committed {
			_ = tx.Rollback()
			s.cleanupRolledBackItemKeysBestEffort(ctx, item.id, uploadedKeys)
		}
	}()

	if err := lockUserRevisionTx(ctx, tx, p.OrganizationID, p.UserID); err != nil {
		return err
	}

	now := s.now()
	displayTitle := SanitizeTitle(item.flattenTitlePrefix(live.Title)+live.Title, live.Title)
	if _, err := tx.ExecContext(ctx, `
		UPDATE doc_sync_item
		SET title = $1,
		    remote_markdown = $2,
		    remote_object_key = $3,
		    remote_sha256 = $4,
		    remote_version = $5,
		    remote_updated_at = $6,
		    sync_state = 'CONFLICT',
		    revision = nextval('doc_sync_revision_seq'),
		    updated_at = $7
		WHERE id = $8 AND organization_id = $9 AND owner_user_id = $10`,
		displayTitle, remoteInline, remoteObjKey, live.SHA256, live.RemoteVersion, live.RemoteUpdatedAt, now, item.id, p.OrganizationID, p.UserID); err != nil {
		return err
	}

	var (
		conflictID   string
		oldBaseObj   sql.NullString
		oldLocalObj  sql.NullString
		oldRemoteObj sql.NullString
		oldMergedObj sql.NullString
	)
	err = tx.QueryRowContext(ctx, `
		SELECT id, base_object_key, local_object_key, remote_object_key, auto_merged_object_key
		FROM doc_sync_conflict
		WHERE item_id = $1 AND organization_id = $2 AND owner_user_id = $3 AND resolved_at IS NULL
		FOR UPDATE`, item.id, p.OrganizationID, p.UserID).Scan(&conflictID, &oldBaseObj, &oldLocalObj, &oldRemoteObj, &oldMergedObj)
	if errors.Is(err, sql.ErrNoRows) {
		conflictID = cuid.New()
		_, err = tx.ExecContext(ctx, `
			INSERT INTO doc_sync_conflict (
				id, organization_id, owner_user_id, item_id,
				base_markdown, base_object_key, base_sha256,
				local_markdown, local_object_key, local_sha256,
				remote_markdown, remote_object_key, remote_sha256,
				remote_version, remote_updated_at,
				auto_merge_available, auto_merged_markdown, auto_merged_object_key,
				detected_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)`,
			conflictID, p.OrganizationID, p.UserID, item.id,
			baseInline, baseObjKey, ancestorSHA,
			localInline, localObjKey, localSHA,
			remoteInline, remoteObjKey, live.SHA256,
			live.RemoteVersion, live.RemoteUpdatedAt,
			autoMergeOK, mergedInline, mergedObjKey, now)
	} else if err == nil {
		_, err = tx.ExecContext(ctx, `
			UPDATE doc_sync_conflict
			SET base_markdown = $1, base_object_key = $2, base_sha256 = $3,
			    local_markdown = $4, local_object_key = $5, local_sha256 = $6,
			    remote_markdown = $7, remote_object_key = $8, remote_sha256 = $9,
			    remote_version = $10, remote_updated_at = $11,
			    auto_merge_available = $12, auto_merged_markdown = $13, auto_merged_object_key = $14
			WHERE id = $15 AND organization_id = $16 AND owner_user_id = $17`,
			baseInline, baseObjKey, ancestorSHA,
			localInline, localObjKey, localSHA,
			remoteInline, remoteObjKey, live.SHA256,
			live.RemoteVersion, live.RemoteUpdatedAt,
			autoMergeOK, mergedInline, mergedObjKey, conflictID, p.OrganizationID, p.UserID)
	}
	if err != nil {
		return err
	}

	if err := writeAuditTx(ctx, tx, p.OrganizationID, "USER", p.UserID, p.Display, p.RequestID, "docsync.conflict_detected", "doc_sync_item", item.id, map[string]any{
		"conflictId":         conflictID,
		"autoMergeAvailable": autoMergeOK,
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true

	var activeKeys []string
	for _, k := range []*string{baseObjKey, localObjKey, remoteObjKey, mergedObjKey} {
		if k != nil && *k != "" {
			activeKeys = append(activeKeys, *k)
		}
	}
	s.deleteUnreferencedItemKeysBestEffort(ctx, item.id, activeKeys,
		item.remoteObjectKey, oldBaseObj, oldLocalObj, oldRemoteObj, oldMergedObj,
	)

	payload := ConflictPayload{
		ConflictID:         conflictID,
		ItemID:             item.id,
		DanteScriptID:      item.danteScriptID,
		Title:              displayTitle,
		BaseSHA256:         ancestorSHA,
		LocalSHA256:        localSHA,
		RemoteSHA256:       live.SHA256,
		RemoteVersion:      live.RemoteVersion,
		RemoteUpdatedAt:    live.RemoteUpdatedAt,
		AutoMergeAvailable: autoMergeOK,
		DetectedAt:         now,
	}
	mergedText := ""
	if mergedInline != nil {
		mergedText = *mergedInline
	}
	if err := s.populateConflictDelivery(
		ctx, &payload,
		baseInline, baseObjKey,
		localInline, localObjKey,
		remoteInline, remoteObjKey,
		mergedText, mergedObjKey,
	); err != nil {
		return err
	}

	return &ConflictError{
		Message:  "The remote document changed since your last sync. Choose how to resolve the 3-way conflict.",
		Conflict: payload,
	}
}

func (s *Service) loadOpenConflictPayload(ctx context.Context, orgID, ownerUserID, itemID string) (*ConflictPayload, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT cf.id, cf.item_id, i.dante_script_id, i.title,
		       cf.base_markdown, cf.base_object_key, cf.base_sha256,
		       cf.local_markdown, cf.local_object_key, cf.local_sha256,
		       cf.remote_markdown, cf.remote_object_key, cf.remote_sha256,
		       cf.remote_version, cf.remote_updated_at,
		       cf.auto_merge_available, cf.auto_merged_markdown, cf.auto_merged_object_key,
		       cf.detected_at
		FROM doc_sync_conflict cf
		JOIN doc_sync_item i ON i.id = cf.item_id
		WHERE cf.item_id = $1 AND cf.organization_id = $2 AND cf.owner_user_id = $3 AND cf.resolved_at IS NULL`,
		itemID, orgID, ownerUserID)
	payload, err := s.scanConflictPayload(ctx, row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &payload, nil
}

func (s *Service) markItemReadOnly(ctx context.Context, orgID, ownerUserID, itemID, reason string) {
	var rPtr *string
	if reason != "" {
		rPtr = &reason
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		slog.WarnContext(ctx, "docsync markItemReadOnly begin tx failed", "itemId", itemID, "error", err)
		return
	}
	defer tx.Rollback()
	if err := lockUserRevisionTx(ctx, tx, orgID, ownerUserID); err != nil {
		slog.WarnContext(ctx, "docsync markItemReadOnly lock failed", "itemId", itemID, "error", err)
		return
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE doc_sync_item
		SET writable = false, read_only_reason = $1, sync_state = 'READ_ONLY',
		    revision = nextval('doc_sync_revision_seq'), updated_at = $2
		WHERE id = $3 AND organization_id = $4 AND owner_user_id = $5`,
		rPtr, s.now(), itemID, orgID, ownerUserID); err != nil {
		slog.WarnContext(ctx, "docsync markItemReadOnly update failed", "itemId", itemID, "error", err)
		return
	}
	if err := tx.Commit(); err != nil {
		slog.WarnContext(ctx, "docsync markItemReadOnly commit failed", "itemId", itemID, "error", err)
	}
}

func (s *Service) refreshItemSignedURL(ctx context.Context, orgID, ownerUserID, itemID string, body *string, signedURL *string) error {
	if signedURL == nil || body != nil || *signedURL == "" {
		return nil
	}
	var objKey sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT remote_object_key FROM doc_sync_item
		WHERE id = $1 AND organization_id = $2 AND owner_user_id = $3`,
		itemID, orgID, ownerUserID).Scan(&objKey)
	if err != nil || !objKey.Valid || objKey.String == "" {
		return nil
	}
	_, signed, err := s.formatMarkdownDelivery(ctx, "", &objKey.String)
	if err != nil {
		return err
	}
	*signedURL = signed
	return nil
}

// canonicalizeAfterWrite reads back the provider's canonical Markdown export
// immediately after a lossy write (Notion Markdown v2 or Classic Google Docs)
// so base_sha256, remote_sha256, and echo-suppression metadata match what the
// provider emits on subsequent reads and webhooks. If the readback fails
// transiently or observes a concurrent newer remote edit, it falls back to the
// write result so an already-committed remote write never fails and a newer
// concurrent edit is never swallowed as an echo.
func canonicalizeAfterWrite(
	ctx context.Context,
	client ProviderClient,
	accessToken string,
	provider Provider,
	externalItemID, mimeType string,
	fallbackMD, fallbackSHA, fallbackVer string,
	fallbackUpdatedAt *time.Time,
) (string, string, string, *time.Time) {
	if provider != ProviderNotion && mimeType != ClassicGoogleDocMimeType {
		return fallbackMD, fallbackSHA, fallbackVer, fallbackUpdatedAt
	}
	readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	doc, err := client.ReadItem(readCtx, accessToken, externalItemID, mimeType)
	if err != nil || doc == nil || doc.Deleted {
		return fallbackMD, fallbackSHA, fallbackVer, fallbackUpdatedAt
	}
	if provider == ProviderGoogleDrive && fallbackVer != "" && doc.RemoteVersion != "" && doc.RemoteVersion != fallbackVer {
		return fallbackMD, fallbackSHA, fallbackVer, fallbackUpdatedAt
	}
	if provider == ProviderNotion && fallbackUpdatedAt != nil && doc.RemoteUpdatedAt != nil && doc.RemoteUpdatedAt.After(*fallbackUpdatedAt) {
		return fallbackMD, fallbackSHA, fallbackVer, fallbackUpdatedAt
	}
	ver := doc.RemoteVersion
	if ver == "" {
		ver = fallbackVer
	}
	updatedAt := doc.RemoteUpdatedAt
	if updatedAt == nil {
		updatedAt = fallbackUpdatedAt
	}
	return doc.Markdown, doc.SHA256, ver, updatedAt
}

func (s *Service) lookupIdempotency(ctx context.Context, orgID, ownerUserID, key, operation, targetID, reqHash string, out any) (bool, error) {
	var storedOp, storedTarget, storedHash, responseJSON string
	err := s.db.QueryRowContext(ctx, `
		SELECT operation, target_id, request_sha256, response_json
		FROM doc_sync_idempotency
		WHERE organization_id = $1 AND owner_user_id = $2
		  AND idempotency_key = $3 AND expires_at > $4`,
		orgID, ownerUserID, key, s.now()).Scan(&storedOp, &storedTarget, &storedHash, &responseJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if storedOp != operation || storedTarget != targetID || storedHash != reqHash {
		return false, userErr(ErrIdempotencyDiff, "IDEMPOTENCY_KEY_REUSED", "This idempotencyKey was already used with a different request.")
	}
	if err := json.Unmarshal([]byte(responseJSON), out); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) saveIdempotencyTx(ctx context.Context, tx *sql.Tx, orgID, ownerUserID, key, operation, targetID, reqHash string, statusCode int, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	now := s.now()
	_, err = tx.ExecContext(ctx, `
		INSERT INTO doc_sync_idempotency (
			id, organization_id, owner_user_id, idempotency_key,
			operation, target_id, request_sha256, status_code, response_json,
			expires_at, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (organization_id, owner_user_id, idempotency_key)
		DO UPDATE SET
			id = EXCLUDED.id,
			operation = EXCLUDED.operation,
			target_id = EXCLUDED.target_id,
			request_sha256 = EXCLUDED.request_sha256,
			status_code = EXCLUDED.status_code,
			response_json = EXCLUDED.response_json,
			expires_at = EXCLUDED.expires_at,
			created_at = EXCLUDED.created_at
		WHERE doc_sync_idempotency.expires_at <= EXCLUDED.created_at`,
		cuid.New(), orgID, ownerUserID, key, operation, targetID, reqHash, statusCode, string(raw),
		now.Add(idempotencyTTL), now)
	return err
}
