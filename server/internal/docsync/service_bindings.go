package docsync

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lucsky/cuid"
)

// ListBindings returns ONLY the authenticated caller's synced folder/database
// bindings inside the active organization.
func (s *Service) ListBindings(ctx context.Context, p Principal) ([]BindingView, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT b.id, b.connection_id, b.provider, b.external_container_id,
		       b.container_kind, b.display_name, b.dante_folder_id,
		       b.include_subfolders, b.subfolder_strategy, b.write_back_enabled,
		       b.default_drive_new_doc_format, b.status, b.last_synced_at,
		       b.last_error_code, b.created_at, b.updated_at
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
	defer rows.Close()

	result := []BindingView{}
	for rows.Next() {
		v, err := scanBindingView(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

// CreateBinding binds a Notion database/page or Google Drive folder/Shared
// Drive/file for the caller, assigns a canonical danteFolderId once, and
// enqueues an asynchronous Temporal backfill workflow.
func (s *Service) CreateBinding(ctx context.Context, p Principal, input CreateBindingInput) (*BindingView, error) {
	input.ConnectionID = strings.TrimSpace(input.ConnectionID)
	input.ExternalContainerID = strings.TrimSpace(input.ExternalContainerID)
	if input.ConnectionID == "" || input.ExternalContainerID == "" || len(input.ExternalContainerID) > 512 {
		return nil, userErr(ErrInvalid, "INVALID_BINDING", "connectionId and externalContainerId are required.")
	}

	includeSubfolders := true
	if input.IncludeSubfolders != nil {
		includeSubfolders = *input.IncludeSubfolders
	}
	strategy := input.SubfolderStrategy
	if strategy == "" {
		strategy = SubfolderSeparateFolders
	}
	if strategy != SubfolderSeparateFolders && strategy != SubfolderFlattenWithPrefix {
		return nil, userErr(ErrInvalid, "INVALID_SUBFOLDER_STRATEGY", "Unsupported subfolderStrategy.")
	}
	writeBack := true
	if input.WriteBackEnabled != nil {
		writeBack = *input.WriteBackEnabled
	}
	newDocFormat := input.DefaultDriveNewDocFormat
	if newDocFormat == "" {
		newDocFormat = DriveFormatMarkdown
	}
	if newDocFormat != DriveFormatMarkdown && newDocFormat != DriveFormatGoogleDoc {
		return nil, userErr(ErrInvalid, "INVALID_DRIVE_FORMAT", "Unsupported defaultDriveNewDocFormat.")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if _, err := verifyLiveMemberTx(ctx, tx, p.OrganizationID, p.UserID); err != nil {
		return nil, err
	}

	var provider Provider
	err = tx.QueryRowContext(ctx, `
		SELECT c.provider
		FROM doc_source_connection c
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE c.id = $1 AND c.organization_id = $2 AND c.owner_user_id = $3`,
		input.ConnectionID, p.OrganizationID, p.UserID).Scan(&provider)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, userErr(ErrNotFound, "CONNECTION_NOT_FOUND", "Connection was not found.")
	}
	if err != nil {
		return nil, err
	}
	if !input.ContainerKind.ValidFor(provider) {
		return nil, userErr(ErrInvalid, "INVALID_CONTAINER_KIND", "containerKind does not match the connection provider.")
	}
	if err := lockUserProviderTx(ctx, tx, p.OrganizationID, p.UserID, provider); err != nil {
		return nil, err
	}

	// Idempotent binding: if this exact container is already bound for the user,
	// return the existing canonical binding (preserving its danteFolderId).
	existingRow := tx.QueryRowContext(ctx, `
		SELECT id, connection_id, provider, external_container_id,
		       container_kind, display_name, dante_folder_id,
		       include_subfolders, subfolder_strategy, write_back_enabled,
		       default_drive_new_doc_format, status, last_synced_at,
		       last_error_code, created_at, updated_at
		FROM doc_sync_binding
		WHERE organization_id = $1 AND owner_user_id = $2
		  AND connection_id = $3 AND external_container_id = $4`,
		p.OrganizationID, p.UserID, input.ConnectionID, input.ExternalContainerID)
	if existing, scanErr := scanBindingView(existingRow); scanErr == nil {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &existing, nil
	} else if !errors.Is(scanErr, sql.ErrNoRows) {
		return nil, scanErr
	}

	bindingID := cuid.New()
	danteFolderID := uuid.NewString()
	displayName := SanitizeTitle(input.DisplayName, "Synced Folder")
	now := s.now()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO doc_sync_binding (
			id, organization_id, owner_user_id, connection_id, provider,
			external_container_id, container_kind, display_name, dante_folder_id,
			include_subfolders, subfolder_strategy, write_back_enabled,
			default_drive_new_doc_format, status, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, 'ACTIVE', $14, $14)`,
		bindingID, p.OrganizationID, p.UserID, input.ConnectionID, string(provider),
		input.ExternalContainerID, string(input.ContainerKind), displayName, danteFolderID,
		includeSubfolders, string(strategy), writeBack, string(newDocFormat), now)
	if err != nil {
		return nil, err
	}

	if err := writeAuditTx(ctx, tx, p.OrganizationID, "USER", p.UserID, p.Display, p.RequestID, "docsync.binding_created", "doc_sync_binding", bindingID, map[string]any{
		"provider":      provider,
		"containerKind": input.ContainerKind,
		"danteFolderId": danteFolderID,
	}); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	if s.dispatcher != nil {
		_ = s.dispatcher.EnqueueBindingSync(ctx, p.OrganizationID, p.UserID, bindingID)
	}

	return &BindingView{
		ID:                       bindingID,
		ConnectionID:             input.ConnectionID,
		Provider:                 provider,
		ExternalContainerID:      input.ExternalContainerID,
		ContainerKind:            input.ContainerKind,
		DisplayName:              displayName,
		DanteFolderID:            danteFolderID,
		IncludeSubfolders:        includeSubfolders,
		SubfolderStrategy:        strategy,
		WriteBackEnabled:         writeBack,
		DefaultDriveNewDocFormat: newDocFormat,
		Status:                   BindingActive,
		CreatedAt:                now,
		UpdatedAt:                now,
	}, nil
}

// UpdateBinding modifies binding settings (writeBackEnabled, includeSubfolders,
// subfolderStrategy, paused, defaultDriveNewDocFormat) for the owner only.
func (s *Service) UpdateBinding(ctx context.Context, p Principal, bindingID string, patch UpdateBindingInput) (*BindingView, error) {
	if patch.SubfolderStrategy != nil && *patch.SubfolderStrategy != SubfolderSeparateFolders && *patch.SubfolderStrategy != SubfolderFlattenWithPrefix {
		return nil, userErr(ErrInvalid, "INVALID_SUBFOLDER_STRATEGY", "Unsupported subfolderStrategy.")
	}
	if patch.DefaultDriveNewDocFormat != nil && *patch.DefaultDriveNewDocFormat != DriveFormatMarkdown && *patch.DefaultDriveNewDocFormat != DriveFormatGoogleDoc {
		return nil, userErr(ErrInvalid, "INVALID_DRIVE_FORMAT", "Unsupported defaultDriveNewDocFormat.")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if _, err := verifyLiveMemberTx(ctx, tx, p.OrganizationID, p.UserID); err != nil {
		return nil, err
	}

	row := tx.QueryRowContext(ctx, `
		SELECT b.id, b.connection_id, b.provider, b.external_container_id,
		       b.container_kind, b.display_name, b.dante_folder_id,
		       b.include_subfolders, b.subfolder_strategy, b.write_back_enabled,
		       b.default_drive_new_doc_format, b.status, b.last_synced_at,
		       b.last_error_code, b.created_at, b.updated_at
		FROM doc_sync_binding b
		JOIN doc_source_connection c ON c.id = b.connection_id
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE b.id = $1 AND b.organization_id = $2 AND b.owner_user_id = $3
		FOR UPDATE OF b`, bindingID, p.OrganizationID, p.UserID)
	cur, err := scanBindingView(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, userErr(ErrNotFound, "BINDING_NOT_FOUND", "Sync binding was not found.")
	}
	if err != nil {
		return nil, err
	}

	prevInclude := cur.IncludeSubfolders
	prevStrategy := cur.SubfolderStrategy

	if patch.WriteBackEnabled != nil {
		cur.WriteBackEnabled = *patch.WriteBackEnabled
	}
	if patch.IncludeSubfolders != nil {
		cur.IncludeSubfolders = *patch.IncludeSubfolders
	}
	if patch.SubfolderStrategy != nil {
		cur.SubfolderStrategy = *patch.SubfolderStrategy
	}
	if patch.DefaultDriveNewDocFormat != nil {
		cur.DefaultDriveNewDocFormat = *patch.DefaultDriveNewDocFormat
	}
	if patch.Paused != nil {
		if *patch.Paused {
			cur.Status = BindingPaused
		} else {
			cur.Status = BindingActive
			cur.LastErrorCode = nil
		}
	}
	cur.UpdatedAt = s.now()

	_, err = tx.ExecContext(ctx, `
		UPDATE doc_sync_binding
		SET write_back_enabled = $1,
		    include_subfolders = $2,
		    subfolder_strategy = $3,
		    default_drive_new_doc_format = $4,
		    status = $5,
		    last_error_code = $6,
		    updated_at = $7
		WHERE id = $8`,
		cur.WriteBackEnabled, cur.IncludeSubfolders, string(cur.SubfolderStrategy),
		string(cur.DefaultDriveNewDocFormat), string(cur.Status), cur.LastErrorCode,
		cur.UpdatedAt, cur.ID)
	if err != nil {
		return nil, err
	}

	if err := writeAuditTx(ctx, tx, p.OrganizationID, "USER", p.UserID, p.Display, p.RequestID, "docsync.binding_updated", "doc_sync_binding", cur.ID, map[string]any{
		"writeBackEnabled": cur.WriteBackEnabled,
		"status":           cur.Status,
	}); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if (cur.IncludeSubfolders != prevInclude || cur.SubfolderStrategy != prevStrategy) && cur.Status == BindingActive && s.dispatcher != nil {
		_ = s.dispatcher.EnqueueBindingSync(ctx, p.OrganizationID, p.UserID, cur.ID)
	}
	return &cur, nil
}

// DeleteBinding unbinds a synced folder/database, recording a durable R2
// deletion-ledger entry before committing the hard delete and purging overflow
// blobs post-commit. Dante keeps local copies detached.
func (s *Service) DeleteBinding(ctx context.Context, p Principal, bindingID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := verifyLiveMemberTx(ctx, tx, p.OrganizationID, p.UserID); err != nil {
		return err
	}

	var lockedID string
	err = tx.QueryRowContext(ctx, `
		SELECT b.id
		FROM doc_sync_binding b
		JOIN doc_source_connection c ON c.id = b.connection_id
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE b.id = $1 AND b.organization_id = $2 AND b.owner_user_id = $3
		FOR UPDATE OF b`, bindingID, p.OrganizationID, p.UserID).Scan(&lockedID)
	if errors.Is(err, sql.ErrNoRows) {
		return userErr(ErrNotFound, "BINDING_NOT_FOUND", "Sync binding was not found.")
	}
	if err != nil {
		return err
	}

	keys, err := collectObjectKeys(ctx, tx, p.OrganizationID, "binding_id", bindingID)
	if err != nil {
		return err
	}
	if err := s.recordDeletionLedger(ctx, p.OrganizationID, "docsync_binding", bindingID, keys); err != nil {
		return err
	}

	var deleted string
	err = tx.QueryRowContext(ctx, `
		DELETE FROM doc_sync_binding
		WHERE id = $1 AND organization_id = $2 AND owner_user_id = $3
		RETURNING id`, bindingID, p.OrganizationID, p.UserID).Scan(&deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return userErr(ErrNotFound, "BINDING_NOT_FOUND", "Sync binding was not found.")
	}
	if err != nil {
		return err
	}

	if err := writeAuditTx(ctx, tx, p.OrganizationID, "USER", p.UserID, p.Display, p.RequestID, "docsync.binding_deleted", "doc_sync_binding", bindingID, map[string]any{
		"r2Objects": len(keys),
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	_ = s.deleteObjectKeys(cleanupCtx, keys)
	return nil
}

// TriggerManualSync rate-limits and triggers a binding sync. When a Temporal
// SyncDispatcher is wired, it enqueues BackfillBindingWorkflow; otherwise it
// executes synchronously (for tests / standalone operation).
func (s *Service) TriggerManualSync(ctx context.Context, p Principal, bindingID string) (bool, error) {
	var status BindingStatus
	err := s.db.QueryRowContext(ctx, `
		SELECT b.status
		FROM doc_sync_binding b
		JOIN doc_source_connection c ON c.id = b.connection_id
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE b.id = $1 AND b.organization_id = $2 AND b.owner_user_id = $3`,
		bindingID, p.OrganizationID, p.UserID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, userErr(ErrNotFound, "BINDING_NOT_FOUND", "Sync binding was not found.")
	}
	if err != nil {
		return false, err
	}
	if status == BindingPaused {
		return false, userErr(ErrInvalid, "BINDING_PAUSED", "Resume this synced folder before triggering a sync.")
	}
	if err := s.checkManualSyncRateLimit(p.OrganizationID, p.UserID, bindingID); err != nil {
		return false, err
	}

	if s.dispatcher != nil {
		if err := s.dispatcher.EnqueueBindingSync(ctx, p.OrganizationID, p.UserID, bindingID); err != nil {
			return false, err
		}
		return true, nil
	}
	if _, err := s.SyncBinding(ctx, p.OrganizationID, p.UserID, bindingID); err != nil {
		return false, err
	}
	return false, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanBindingView(r rowScanner) (BindingView, error) {
	var v BindingView
	var lastSynced sql.NullTime
	var lastErr sql.NullString
	err := r.Scan(
		&v.ID, &v.ConnectionID, &v.Provider, &v.ExternalContainerID,
		&v.ContainerKind, &v.DisplayName, &v.DanteFolderID,
		&v.IncludeSubfolders, &v.SubfolderStrategy, &v.WriteBackEnabled,
		&v.DefaultDriveNewDocFormat, &v.Status, &lastSynced,
		&lastErr, &v.CreatedAt, &v.UpdatedAt,
	)
	if err != nil {
		return BindingView{}, err
	}
	if lastSynced.Valid {
		t := lastSynced.Time.UTC()
		v.LastSyncedAt = &t
	}
	if lastErr.Valid {
		s := lastErr.String
		v.LastErrorCode = &s
	}
	return v, nil
}
