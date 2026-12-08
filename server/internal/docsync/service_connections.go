package docsync

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lucsky/cuid"
)

type oauthStartIntent struct {
	ReconnectConnectionID string `json:"reconnectConnectionId,omitempty"`
	RedirectURI           string `json:"redirectUri"`
}

type sqlQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// ListConnections returns ONLY the authenticated caller's personal Notion and
// Google Drive connections inside the active organization. Credentials are
// never returned.
func (s *Service) ListConnections(ctx context.Context, p Principal) ([]ConnectionView, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.provider, c.external_account_id, c.external_email_or_workspace,
		       c.display_name, c.scopes, c.health, c.last_error_code,
		       c.drive_watch_channel_id, c.drive_watch_expires_at,
		       c.created_at, c.updated_at
		FROM doc_source_connection c
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE c.organization_id = $1 AND c.owner_user_id = $2
		ORDER BY c.created_at ASC, c.id ASC`, p.OrganizationID, p.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	now := s.now()
	result := []ConnectionView{}
	for rows.Next() {
		var v ConnectionView
		var rawScopes []byte
		var lastErr, watchChannel sql.NullString
		var watchExp sql.NullTime
		if err := rows.Scan(
			&v.ID, &v.Provider, &v.ExternalAccountID, &v.ExternalEmailOrWorkspace,
			&v.DisplayName, &rawScopes, &v.Health, &lastErr,
			&watchChannel, &watchExp, &v.CreatedAt, &v.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if len(rawScopes) > 0 {
			_ = json.Unmarshal(rawScopes, &v.Scopes)
		}
		if v.Scopes == nil {
			v.Scopes = []string{}
		}
		if lastErr.Valid {
			e := lastErr.String
			v.LastErrorCode = &e
		}
		if watchExp.Valid {
			t := watchExp.Time.UTC()
			v.WatchExpiresAt = &t
			v.WatchActive = watchChannel.Valid && watchChannel.String != "" && t.After(now)
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

// StartOAuth generates a single-use CSRF state persisted in social_oauth_start
// bound to (organizationId, userId, sessionId) and returns the provider's
// authorization URL.
func (s *Service) StartOAuth(ctx context.Context, p Principal, provider Provider, reconnectConnectionID string) (string, error) {
	client, err := s.providerClient(provider)
	if err != nil {
		return "", err
	}
	if s.cipher == nil {
		return "", userErr(ErrUnavailable, "ENCRYPTION_UNAVAILABLE", "DocSync credential encryption is not configured.")
	}
	redirectURI := s.callbackURL(provider)
	if redirectURI == "" {
		return "", userErr(ErrUnavailable, "DOCSYNC_URL_UNCONFIGURED", "PLATFORM_DOCSYNC_URL is not configured.")
	}

	if reconnectConnectionID != "" {
		var exists bool
		err := s.db.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM doc_source_connection c
				JOIN "member" m
				  ON m.id = c.member_id
				 AND m."organizationId" = c.organization_id
				 AND m."userId" = c.owner_user_id
				WHERE c.id = $1 AND c.organization_id = $2 AND c.owner_user_id = $3 AND c.provider = $4
			)`, reconnectConnectionID, p.OrganizationID, p.UserID, string(provider)).Scan(&exists)
		if err != nil {
			return "", err
		}
		if !exists {
			return "", userErr(ErrNotFound, "CONNECTION_NOT_FOUND", "Connection was not found.")
		}
	}

	state, err := randomToken(32)
	if err != nil {
		return "", err
	}
	intentBytes, err := json.Marshal(oauthStartIntent{
		ReconnectConnectionID: reconnectConnectionID,
		RedirectURI:           redirectURI,
	})
	if err != nil {
		return "", err
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO social_oauth_start (state, "organizationId", "userId", "sessionId", provider, "secretReference", "expiresAt", "createdAt")
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		state, p.OrganizationID, p.UserID, p.SessionID, provider.OAuthStartProvider(), string(intentBytes),
		s.now().Add(oauthStartTTL), s.now())
	if err != nil {
		return "", err
	}

	return client.AuthURL(state, redirectURI)
}

// CompleteOAuth completes the authenticated OAuth code exchange for the caller's
// own session & organization, preventing cross-account OAuth CSRF. It atomically
// consumes social_oauth_start bound to (state, organizationId, userId, sessionId),
// exchanges the code in Go, seals tokens via user-bound KMS envelope encryption,
// upserts doc_source_connection under a per-user advisory lock, reactivates any
// errored bindings on reconnect, and registers Google Drive changes.watch.
func (s *Service) CompleteOAuth(ctx context.Context, p Principal, provider Provider, state, code string) (*ConnectionView, error) {
	if len(state) < 32 || len(state) > 128 || code == "" || len(code) > 4096 {
		return nil, userErr(ErrInvalid, "INVALID_OAUTH_CALLBACK", "OAuth completion parameters are invalid.")
	}
	client, err := s.providerClient(provider)
	if err != nil {
		return nil, err
	}
	if s.cipher == nil {
		return nil, userErr(ErrUnavailable, "ENCRYPTION_UNAVAILABLE", "DocSync credential encryption is not configured.")
	}

	// Atomically consume the single-use CSRF state ONLY for the initiating
	// principal's (organizationId, userId, sessionId).
	var encodedIntent string
	err = s.db.QueryRowContext(ctx, `
		DELETE FROM social_oauth_start
		WHERE state = $1
		  AND "organizationId" = $2
		  AND "userId" = $3
		  AND "sessionId" = $4
		  AND provider = $5
		  AND "expiresAt" > $6
		RETURNING "secretReference"`,
		state, p.OrganizationID, p.UserID, p.SessionID, provider.OAuthStartProvider(), s.now()).Scan(&encodedIntent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, userErr(ErrInvalid, "OAUTH_STATE_EXPIRED", "Authorization state expired, was already used, or does not belong to this session.")
	}
	if err != nil {
		return nil, err
	}

	var intent oauthStartIntent
	if err := json.Unmarshal([]byte(encodedIntent), &intent); err != nil || intent.RedirectURI == "" {
		return nil, userErr(ErrInvalid, "OAUTH_STATE_INVALID", "Authorization state payload is malformed.")
	}

	// Re-verify live Better Auth session, active grant, and live membership
	// before exchanging the external authorization code.
	auth := s.auth
	if auth == nil {
		auth = &Authenticator{db: s.db, now: s.now}
	}
	if _, err := auth.verifyLiveGrantAndMember(ctx, p.UserID, p.SessionID, p.ClientID, p.OrganizationID); err != nil {
		return nil, err
	}

	tokenSet, err := client.ExchangeCode(ctx, code, intent.RedirectURI)
	if err != nil {
		return nil, err
	}

	// Pre-read existing connection outside the DB transaction so KMS Decrypt/Encrypt
	// calls do not hold PostgreSQL row locks when there is no concurrent rotation.
	preConnID := intent.ReconnectConnectionID
	preGen := 1
	preRefresh := tokenSet.RefreshToken
	if preConnID != "" {
		var extAcc, existingSealed string
		var existingGen int
		qErr := s.db.QueryRowContext(ctx, `
			SELECT external_account_id, encrypted_credentials, credential_generation
			FROM doc_source_connection
			WHERE id = $1 AND organization_id = $2 AND owner_user_id = $3 AND provider = $4`,
			preConnID, p.OrganizationID, p.UserID, string(provider)).Scan(&extAcc, &existingSealed, &existingGen)
		if errors.Is(qErr, sql.ErrNoRows) {
			return nil, userErr(ErrNotFound, "CONNECTION_NOT_FOUND", "Connection to reconnect was not found.")
		}
		if qErr != nil {
			return nil, qErr
		}
		if extAcc != tokenSet.ExternalAccountID {
			return nil, userErr(ErrInvalid, "ACCOUNT_MISMATCH", "Reconnect with the same external account, or disconnect first to link another account.")
		}
		preGen = existingGen + 1
		if preRefresh == "" && existingSealed != "" {
			if prev, _, openErr := openCredentials(ctx, s.cipher, p.OrganizationID, p.UserID, preConnID, existingGen, existingSealed); openErr == nil {
				preRefresh = prev.RefreshToken
			}
		}
	} else {
		var existingID, existingSealed string
		var existingGen int
		qErr := s.db.QueryRowContext(ctx, `
			SELECT id, encrypted_credentials, credential_generation
			FROM doc_source_connection
			WHERE organization_id = $1 AND owner_user_id = $2 AND provider = $3 AND external_account_id = $4`,
			p.OrganizationID, p.UserID, string(provider), tokenSet.ExternalAccountID).Scan(&existingID, &existingSealed, &existingGen)
		if qErr == nil {
			preConnID = existingID
			preGen = existingGen + 1
			if preRefresh == "" && existingSealed != "" {
				if prev, _, openErr := openCredentials(ctx, s.cipher, p.OrganizationID, p.UserID, preConnID, existingGen, existingSealed); openErr == nil {
					preRefresh = prev.RefreshToken
				}
			}
		} else if errors.Is(qErr, sql.ErrNoRows) {
			preConnID = cuid.New()
			preGen = 1
		} else {
			return nil, qErr
		}
	}

	preCreds := OAuthCredentials{
		AccessToken:  tokenSet.AccessToken,
		RefreshToken: preRefresh,
		TokenType:    tokenSet.TokenType,
		ExpiresAt:    tokenSet.ExpiresAt,
	}
	sealed, err := sealCredentials(ctx, s.cipher, p.OrganizationID, p.UserID, preConnID, preGen, preCreds)
	if err != nil {
		return nil, err
	}

	// Persist under per-user advisory lock so concurrent connects/disconnects serialize.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if err := lockUserProviderTx(ctx, tx, p.OrganizationID, p.UserID, provider); err != nil {
		return nil, err
	}
	memberID, err := verifyLiveMemberTx(ctx, tx, p.OrganizationID, p.UserID)
	if err != nil {
		return nil, err
	}

	connID := preConnID
	generation := preGen
	var existingSealed string
	var existingGen int
	needReseal := false

	if intent.ReconnectConnectionID != "" {
		var extAcc string
		err := tx.QueryRowContext(ctx, `
			SELECT external_account_id, encrypted_credentials, credential_generation
			FROM doc_source_connection
			WHERE id = $1 AND organization_id = $2 AND owner_user_id = $3 AND provider = $4
			FOR UPDATE`, intent.ReconnectConnectionID, p.OrganizationID, p.UserID, string(provider)).Scan(&extAcc, &existingSealed, &existingGen)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, userErr(ErrNotFound, "CONNECTION_NOT_FOUND", "Connection to reconnect was not found.")
		}
		if err != nil {
			return nil, err
		}
		if extAcc != tokenSet.ExternalAccountID {
			return nil, userErr(ErrInvalid, "ACCOUNT_MISMATCH", "Reconnect with the same external account, or disconnect first to link another account.")
		}
		if existingGen+1 != generation {
			generation = existingGen + 1
			needReseal = true
		}
	} else {
		var currentID string
		err := tx.QueryRowContext(ctx, `
			SELECT id, encrypted_credentials, credential_generation
			FROM doc_source_connection
			WHERE organization_id = $1 AND owner_user_id = $2 AND provider = $3 AND external_account_id = $4
			FOR UPDATE`, p.OrganizationID, p.UserID, string(provider), tokenSet.ExternalAccountID).Scan(&currentID, &existingSealed, &existingGen)
		if err == nil {
			if currentID != connID || existingGen+1 != generation {
				connID = currentID
				generation = existingGen + 1
				needReseal = true
			}
		} else if errors.Is(err, sql.ErrNoRows) {
			if generation > 1 {
				connID = cuid.New()
				generation = 1
				existingSealed = ""
				needReseal = true
			}
		} else {
			return nil, err
		}
	}

	if needReseal {
		refresh := tokenSet.RefreshToken
		if refresh == "" && existingSealed != "" {
			if prev, _, openErr := openCredentials(ctx, s.cipher, p.OrganizationID, p.UserID, connID, existingGen, existingSealed); openErr == nil {
				refresh = prev.RefreshToken
			}
		}
		creds := OAuthCredentials{
			AccessToken:  tokenSet.AccessToken,
			RefreshToken: refresh,
			TokenType:    tokenSet.TokenType,
			ExpiresAt:    tokenSet.ExpiresAt,
		}
		sealed, err = sealCredentials(ctx, s.cipher, p.OrganizationID, p.UserID, connID, generation, creds)
		if err != nil {
			return nil, err
		}
	}

	scopes := tokenSet.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	scopesJSON, err := json.Marshal(scopes)
	if err != nil {
		return nil, err
	}

	now := s.now()
	_, err = tx.ExecContext(ctx, `
		INSERT INTO doc_source_connection (
			id, organization_id, owner_user_id, member_id, provider,
			external_account_id, external_email_or_workspace, display_name,
			encrypted_credentials, credential_generation, scopes, token_expires_at,
			health, last_error_code, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb, $12, 'CONNECTED', NULL, $13, $13)
		ON CONFLICT (organization_id, owner_user_id, provider, external_account_id)
		DO UPDATE SET
			member_id = EXCLUDED.member_id,
			external_email_or_workspace = EXCLUDED.external_email_or_workspace,
			display_name = EXCLUDED.display_name,
			encrypted_credentials = EXCLUDED.encrypted_credentials,
			credential_generation = EXCLUDED.credential_generation,
			scopes = EXCLUDED.scopes,
			token_expires_at = EXCLUDED.token_expires_at,
			health = 'CONNECTED',
			last_error_code = NULL,
			updated_at = EXCLUDED.updated_at`,
		connID, p.OrganizationID, p.UserID, memberID, string(provider),
		tokenSet.ExternalAccountID, tokenSet.ExternalEmailOrWorkspace, tokenSet.DisplayName,
		sealed, generation, string(scopesJSON), tokenSet.ExpiresAt, now)
	if err != nil {
		return nil, err
	}

	// Reactivate any bindings that transitioned to ERROR while the connection
	// needed re-authentication so automatic sync and webhooks resume cleanly.
	if _, err := tx.ExecContext(ctx, `
		UPDATE doc_sync_binding
		SET status = 'ACTIVE', last_error_code = NULL, updated_at = $1
		WHERE connection_id = $2
		  AND organization_id = $3
		  AND owner_user_id = $4
		  AND status = 'ERROR'`,
		now, connID, p.OrganizationID, p.UserID); err != nil {
		return nil, err
	}

	actorDisplay := p.Display
	if actorDisplay == "" {
		actorDisplay = tokenSet.ExternalEmailOrWorkspace
	}
	if err := writeAuditTx(ctx, tx, p.OrganizationID, "USER", p.UserID, actorDisplay, p.RequestID, "docsync.connection_connected", "doc_source_connection", connID, map[string]any{
		"provider":   provider,
		"generation": generation,
	}); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	// Best-effort Google Drive watch registration right after commit so push
	// change notifications start immediately (reconciler retries if transient).
	var watchActive bool
	var watchExpires *time.Time
	if provider == ProviderGoogleDrive {
		if watch, wErr := s.ensureDriveWatch(ctx, p.OrganizationID, p.UserID, connID, tokenSet.AccessToken); wErr == nil && watch != nil {
			watchActive = true
			exp := watch.ExpiresAt
			watchExpires = &exp
		}
	}

	return &ConnectionView{
		ID:                       connID,
		Provider:                 provider,
		ExternalAccountID:        tokenSet.ExternalAccountID,
		ExternalEmailOrWorkspace: tokenSet.ExternalEmailOrWorkspace,
		DisplayName:              tokenSet.DisplayName,
		Scopes:                   scopes,
		Health:                   HealthConnected,
		WatchActive:              watchActive,
		WatchExpiresAt:           watchExpires,
		CreatedAt:                now,
		UpdatedAt:                now,
	}, nil
}

// DisconnectConnection records a durable R2 deletion-ledger entry, hard-deletes
// the caller's connection/bindings/items/conflicts with an AuditLog entry inside
// an advisory-locked transaction, then purges R2 overflow blobs, stops Drive
// watches, and revokes external OAuth tokens after commit. Non-owners always
// receive ErrNotFound (404).
func (s *Service) DisconnectConnection(ctx context.Context, p Principal, connectionID string) error {
	var provider Provider
	err := s.db.QueryRowContext(ctx, `
		SELECT c.provider
		FROM doc_source_connection c
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE c.id = $1 AND c.organization_id = $2 AND c.owner_user_id = $3`,
		connectionID, p.OrganizationID, p.UserID).Scan(&provider)
	if errors.Is(err, sql.ErrNoRows) {
		return userErr(ErrNotFound, "CONNECTION_NOT_FOUND", "Connection was not found.")
	}
	if err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := lockUserProviderTx(ctx, tx, p.OrganizationID, p.UserID, provider); err != nil {
		return err
	}
	if _, err := verifyLiveMemberTx(ctx, tx, p.OrganizationID, p.UserID); err != nil {
		return err
	}

	var sealed string
	var generation int
	var watchChannel, watchResource sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT encrypted_credentials, credential_generation,
		       drive_watch_channel_id, drive_watch_resource_id
		FROM doc_source_connection
		WHERE id = $1 AND organization_id = $2 AND owner_user_id = $3
		FOR UPDATE`, connectionID, p.OrganizationID, p.UserID).Scan(&sealed, &generation, &watchChannel, &watchResource)
	if errors.Is(err, sql.ErrNoRows) {
		return userErr(ErrNotFound, "CONNECTION_NOT_FOUND", "Connection was not found.")
	}
	if err != nil {
		return err
	}

	keys, err := collectObjectKeys(ctx, tx, p.OrganizationID, "connection_id", connectionID)
	if err != nil {
		return err
	}
	// Record durable deletion-ledger entry BEFORE DB delete commits so backup
	// restores always replay the purge, without destroying live blobs if the DB
	// transaction rolls back.
	if err := s.recordDeletionLedger(ctx, p.OrganizationID, "docsync_connection", connectionID, keys); err != nil {
		return err
	}

	var deletedID string
	err = tx.QueryRowContext(ctx, `
		DELETE FROM doc_source_connection
		WHERE id = $1 AND organization_id = $2 AND owner_user_id = $3
		RETURNING id`, connectionID, p.OrganizationID, p.UserID).Scan(&deletedID)
	if errors.Is(err, sql.ErrNoRows) {
		return userErr(ErrNotFound, "CONNECTION_NOT_FOUND", "Connection was not found.")
	}
	if err != nil {
		return err
	}

	if err := writeAuditTx(ctx, tx, p.OrganizationID, "USER", p.UserID, p.Display, p.RequestID, "docsync.connection_disconnected", "doc_source_connection", connectionID, map[string]any{
		"provider":  provider,
		"r2Objects": len(keys),
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	// Post-commit cleanup: purge R2 overflow objects and revoke external tokens.
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	_ = s.deleteObjectKeys(cleanupCtx, keys)
	s.revokeExternalConnectionBestEffort(cleanupCtx, p.OrganizationID, p.UserID, connectionID, provider, sealed, generation, watchChannel.String, watchResource.String)
	return nil
}

// BrowseConnection browses the caller's connected Notion databases/pages or
// Google Drive folders/Shared Drives/docs.
func (s *Service) BrowseConnection(ctx context.Context, p Principal, connectionID, parentID, query, cursor string) (*BrowseResult, error) {
	var result *BrowseResult
	err := s.withConnectionToken(ctx, p.OrganizationID, p.UserID, connectionID, true, func(client ProviderClient, accessToken string, _ Provider, _ int) error {
		res, callErr := client.Browse(ctx, accessToken, parentID, query, cursor)
		if callErr != nil {
			return callErr
		}
		result = res
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ExportArtifactToConnection provides the Phase 3 reuse hook (Issue #65):
// uploads a Markdown artifact (e.g., Editor Handoff Pack) to a user's private
// Notion or Google Drive connection without creating a two-way sync binding.
func (s *Service) ExportArtifactToConnection(ctx context.Context, p Principal, input ExportArtifactInput) (*ExportArtifactResult, error) {
	canonical, canonicalSHA, err := NormalizeMarkdown(input.MarkdownBody)
	if err != nil {
		return nil, err
	}
	input.ConnectionID = strings.TrimSpace(input.ConnectionID)
	input.ExternalContainerID = strings.TrimSpace(input.ExternalContainerID)
	if input.ConnectionID == "" || input.ExternalContainerID == "" || len(input.ExternalContainerID) > 512 {
		return nil, userErr(ErrInvalid, "INVALID_EXPORT_TARGET", "connectionId and externalContainerId are required.")
	}
	if input.ContainerKind == ContainerGDriveFile {
		return nil, userErr(ErrInvalid, "INVALID_CONTAINER_KIND", "Cannot export a new artifact into a single-file target; select a folder or Shared Drive.")
	}
	title := SanitizeTitle(input.Title, "Editor Handoff Pack")
	format := input.DriveFormat
	if format == "" {
		format = DriveFormatMarkdown
	}
	if format != DriveFormatMarkdown && format != DriveFormatGoogleDoc {
		return nil, userErr(ErrInvalid, "INVALID_DRIVE_FORMAT", "Unsupported driveFormat.")
	}
	idemKey := strings.TrimSpace(input.IdempotencyKey)
	if len(idemKey) > 128 {
		return nil, userErr(ErrInvalid, "INVALID_IDEMPOTENCY_KEY", "idempotencyKey must be at most 128 characters.")
	}

	reqHash := SHA256Hex("export:" + input.ConnectionID + ":" + string(input.ContainerKind) + ":" + input.ExternalContainerID + ":" + title + ":" + string(format) + ":" + canonicalSHA)
	if idemKey != "" {
		unlock, lockErr := s.lockItem(ctx, "export:"+p.OrganizationID+":"+p.UserID+":"+input.ConnectionID+":"+idemKey)
		if lockErr != nil {
			return nil, lockErr
		}
		defer unlock()

		var cached ExportArtifactResult
		hit, err := s.lookupIdempotency(ctx, p.OrganizationID, p.UserID, idemKey, "export_artifact", input.ConnectionID, reqHash, &cached)
		if err != nil {
			return nil, err
		}
		if hit {
			return &cached, nil
		}
	}

	accessToken, provider, gen, _, err := s.accessTokenForUserConnection(ctx, p.OrganizationID, p.UserID, input.ConnectionID)
	if err != nil {
		return nil, err
	}
	if !input.ContainerKind.ValidFor(provider) {
		return nil, userErr(ErrInvalid, "INVALID_CONTAINER_KIND", "Target container kind does not match the connection provider.")
	}
	client, err := s.providerClient(provider)
	if err != nil {
		return nil, err
	}

	res, err := client.CreateItem(ctx, accessToken, CreateRemoteItemRequest{
		ExternalContainerID: input.ExternalContainerID,
		ContainerKind:       input.ContainerKind,
		Title:               title,
		Markdown:            canonical,
		DriveFormat:         format,
	})
	if err != nil {
		if errors.Is(err, ErrProviderRevoked) {
			s.markConnectionNeedsReconnect(ctx, p.OrganizationID, p.UserID, input.ConnectionID, "PROVIDER_TOKEN_REVOKED", gen)
		}
		return nil, err
	}

	out := &ExportArtifactResult{
		Provider:       provider,
		ExternalItemID: res.ExternalItemID,
		ExternalURL:    res.ExternalURL,
		MimeType:       res.MimeType,
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if _, err := verifyLiveMemberTx(ctx, tx, p.OrganizationID, p.UserID); err != nil {
		return nil, err
	}
	if idemKey != "" {
		if err := s.saveIdempotencyTx(ctx, tx, p.OrganizationID, p.UserID, idemKey, "export_artifact", input.ConnectionID, reqHash, 201, out); err != nil {
			return nil, err
		}
	}
	if err := writeAuditTx(ctx, tx, p.OrganizationID, "USER", p.UserID, p.Display, p.RequestID, "docsync.artifact_exported", "doc_source_connection", input.ConnectionID, map[string]any{
		"provider":       provider,
		"externalItemId": res.ExternalItemID,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// withConnectionToken executes fn with a valid provider client and access token,
// optionally performing one reactive OAuth token refresh if the provider rejects
// a token unexpectedly with ErrProviderRevoked (401) and a refresh token exists.
func (s *Service) withConnectionToken(
	ctx context.Context,
	orgID, ownerUserID, connectionID string,
	retryOn401 bool,
	fn func(client ProviderClient, accessToken string, provider Provider, gen int) error,
) error {
	accessToken, provider, gen, hasRefresh, err := s.accessTokenForUserConnection(ctx, orgID, ownerUserID, connectionID)
	if err != nil {
		return err
	}
	client, err := s.providerClient(provider)
	if err != nil {
		return err
	}
	err = fn(client, accessToken, provider, gen)
	if err == nil || !errors.Is(err, ErrProviderRevoked) {
		return err
	}
	if retryOn401 && hasRefresh {
		newToken, newGen, refErr := s.forceRefreshConnectionToken(ctx, orgID, ownerUserID, connectionID, provider, gen)
		if refErr != nil {
			return refErr
		}
		retryErr := fn(client, newToken, provider, newGen)
		if retryErr != nil && errors.Is(retryErr, ErrProviderRevoked) {
			s.markConnectionNeedsReconnect(ctx, orgID, ownerUserID, connectionID, "PROVIDER_TOKEN_REVOKED", newGen)
		}
		return retryErr
	}
	s.markConnectionNeedsReconnect(ctx, orgID, ownerUserID, connectionID, "PROVIDER_TOKEN_REVOKED", gen)
	return err
}

// accessTokenForUserConnection loads a connection strictly owned by (orgID,
// ownerUserID) with an active member row and non-deleting org/account, opens
// its user-bound KMS envelope, re-seals if the KEK rotated, and transparently
// refreshes expiring OAuth tokens with per-connection in-flight coalescing.
func (s *Service) accessTokenForUserConnection(ctx context.Context, orgID, ownerUserID, connectionID string) (string, Provider, int, bool, error) {
	var provider Provider
	var sealed string
	var generation int
	var health ConnectionHealth
	var expiresAt sql.NullTime
	err := s.db.QueryRowContext(ctx, `
		SELECT c.provider, c.encrypted_credentials, c.credential_generation, c.health, c.token_expires_at
		FROM doc_source_connection c
		JOIN "member" m
		  ON m.id = c.member_id
		 AND m."organizationId" = c.organization_id
		 AND m."userId" = c.owner_user_id
		WHERE c.id = $1 AND c.organization_id = $2 AND c.owner_user_id = $3
		  AND NOT EXISTS (
		      SELECT 1 FROM workspace_deletion w
		      WHERE w."organizationId" = c.organization_id AND w.status <> 'CANCELLED'
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM account_deletion_request a
		      WHERE a."userId" = c.owner_user_id AND a.status IN ('PROCESSING', 'COMPLETED')
		  )`,
		connectionID, orgID, ownerUserID).Scan(&provider, &sealed, &generation, &health, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", 0, false, userErr(ErrNotFound, "CONNECTION_NOT_FOUND", "Connection was not found.")
	}
	if err != nil {
		return "", "", 0, false, err
	}
	if health == HealthNeedsReconnect {
		return "", provider, generation, false, userErr(ErrProviderRevoked, "NEEDS_RECONNECT", "Connection needs to be reconnected.")
	}

	creds, stale, err := openCredentials(ctx, s.cipher, orgID, ownerUserID, connectionID, generation, sealed)
	if err != nil {
		return "", provider, generation, false, err
	}
	hasRefresh := creds.RefreshToken != ""

	needsRefresh := false
	if expiresAt.Valid && !expiresAt.Time.After(s.now().Add(2*time.Minute)) {
		needsRefresh = true
	} else if creds.ExpiresAt != nil && !creds.ExpiresAt.After(s.now().Add(2*time.Minute)) {
		needsRefresh = true
	}

	if !needsRefresh && !stale {
		return creds.AccessToken, provider, generation, hasRefresh, nil
	}

	// Re-seal stale KEK envelopes without an external refresh call when token is still valid.
	if !needsRefresh && stale {
		if reSealed, sealErr := sealCredentials(ctx, s.cipher, orgID, ownerUserID, connectionID, generation, creds); sealErr == nil {
			_, _ = s.db.ExecContext(ctx, `
				UPDATE doc_source_connection
				SET encrypted_credentials = $1, updated_at = $2
				WHERE id = $3 AND organization_id = $4 AND owner_user_id = $5 AND credential_generation = $6`,
				reSealed, s.now(), connectionID, orgID, ownerUserID, generation)
		}
		return creds.AccessToken, provider, generation, hasRefresh, nil
	}

	tok, newGen, err := s.refreshConnectionTokenCoalesced(ctx, orgID, ownerUserID, connectionID, provider, generation, &creds, false)
	return tok, provider, newGen, hasRefresh, err
}

func (s *Service) forceRefreshConnectionToken(ctx context.Context, orgID, ownerUserID, connectionID string, provider Provider, failedGen int) (string, int, error) {
	return s.refreshConnectionTokenCoalesced(ctx, orgID, ownerUserID, connectionID, provider, failedGen, nil, true)
}

func (s *Service) refreshConnectionTokenCoalesced(
	ctx context.Context,
	orgID, ownerUserID, connectionID string,
	provider Provider,
	generation int,
	knownCreds *OAuthCredentials,
	force bool,
) (string, int, error) {
	s.refreshMu.Lock()
	if existing, ok := s.refreshInFlight[connectionID]; ok {
		s.refreshMu.Unlock()
		select {
		case <-existing.done:
			return existing.token, existing.gen, existing.err
		case <-ctx.Done():
			return "", 0, ctx.Err()
		}
	}
	call := &refreshCall{done: make(chan struct{})}
	s.refreshInFlight[connectionID] = call
	s.refreshMu.Unlock()

	defer func() {
		s.refreshMu.Lock()
		delete(s.refreshInFlight, connectionID)
		s.refreshMu.Unlock()
		close(call.done)
	}()

	// Detach from a single caller's cancellation so coalesced waiters are not
	// aborted if the first requester disconnects mid-refresh.
	refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()

	call.token, call.gen, call.err = s.doRefreshConnectionToken(refreshCtx, orgID, ownerUserID, connectionID, provider, generation, knownCreds, force)
	return call.token, call.gen, call.err
}

func (s *Service) doRefreshConnectionToken(
	ctx context.Context,
	orgID, ownerUserID, connectionID string,
	provider Provider,
	generation int,
	knownCreds *OAuthCredentials,
	force bool,
) (string, int, error) {
	client, err := s.providerClient(provider)
	if err != nil {
		return "", generation, err
	}

	var creds OAuthCredentials
	if knownCreds != nil {
		creds = *knownCreds
	} else {
		var sealed string
		var dbGen int
		var health ConnectionHealth
		err := s.db.QueryRowContext(ctx, `
			SELECT c.encrypted_credentials, c.credential_generation, c.health
			FROM doc_source_connection c
			JOIN "member" m
			  ON m.id = c.member_id
			 AND m."organizationId" = c.organization_id
			 AND m."userId" = c.owner_user_id
			WHERE c.id = $1 AND c.organization_id = $2 AND c.owner_user_id = $3`,
			connectionID, orgID, ownerUserID).Scan(&sealed, &dbGen, &health)
		if errors.Is(err, sql.ErrNoRows) {
			return "", generation, userErr(ErrNotFound, "CONNECTION_NOT_FOUND", "Connection was not found.")
		}
		if err != nil {
			return "", generation, err
		}
		opened, _, openErr := openCredentials(ctx, s.cipher, orgID, ownerUserID, connectionID, dbGen, sealed)
		if openErr != nil {
			return "", dbGen, openErr
		}
		// Another process already rotated past the failing generation: reuse its fresh token.
		if force && dbGen > generation && health == HealthConnected {
			return opened.AccessToken, dbGen, nil
		}
		generation = dbGen
		creds = opened
	}

	if creds.RefreshToken == "" {
		s.markConnectionNeedsReconnect(ctx, orgID, ownerUserID, connectionID, "REFRESH_TOKEN_MISSING", generation)
		return "", generation, userErr(ErrProviderRevoked, "NEEDS_RECONNECT", "Connection expired and must be reconnected.")
	}

	// External token refresh call (outside DB tx).
	refreshed, err := client.RefreshToken(ctx, creds.RefreshToken)
	if err != nil {
		if errors.Is(err, ErrProviderRevoked) {
			// Cross-process rotation recovery: if another process (e.g. product-api
			// vs product-worker) already consumed a single-use refresh token and
			// advanced credential_generation while we called RefreshToken, return
			// that healthy token instead of marking the binding ERROR.
			var latestGen int
			var latestSealed string
			var latestHealth ConnectionHealth
			if qErr := s.db.QueryRowContext(ctx, `
				SELECT credential_generation, encrypted_credentials, health
				FROM doc_source_connection
				WHERE id = $1 AND organization_id = $2 AND owner_user_id = $3`,
				connectionID, orgID, ownerUserID).Scan(&latestGen, &latestSealed, &latestHealth); qErr == nil && latestGen > generation && latestHealth == HealthConnected {
				if latest, _, openErr := openCredentials(ctx, s.cipher, orgID, ownerUserID, connectionID, latestGen, latestSealed); openErr == nil {
					return latest.AccessToken, latestGen, nil
				}
			}
			s.markConnectionNeedsReconnect(ctx, orgID, ownerUserID, connectionID, "REFRESH_FAILED", generation)
		}
		return "", generation, err
	}

	// Pre-seal rotated credentials for generation+1 OUTSIDE the DB transaction
	// so AWS KMS RPC latency never holds a Postgres connection or row lock.
	newRefresh := refreshed.RefreshToken
	if newRefresh == "" {
		newRefresh = creds.RefreshToken
	}
	newCreds := OAuthCredentials{
		AccessToken:  refreshed.AccessToken,
		RefreshToken: newRefresh,
		TokenType:    refreshed.TokenType,
		ExpiresAt:    refreshed.ExpiresAt,
	}
	preGen := generation + 1
	newSealed, err := sealCredentials(ctx, s.cipher, orgID, ownerUserID, connectionID, preGen, newCreds)
	if err != nil {
		return "", generation, err
	}

	// Commit rotated credentials under per-user advisory lock.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", generation, err
	}
	defer tx.Rollback()

	if err := lockUserProviderTx(ctx, tx, orgID, ownerUserID, provider); err != nil {
		return "", generation, err
	}
	var currentGen int
	var currentSealed string
	var currentExpires sql.NullTime
	err = tx.QueryRowContext(ctx, `
		SELECT credential_generation, encrypted_credentials, token_expires_at
		FROM doc_source_connection
		WHERE id = $1 AND organization_id = $2 AND owner_user_id = $3
		FOR UPDATE`, connectionID, orgID, ownerUserID).Scan(&currentGen, &currentSealed, &currentExpires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", generation, userErr(ErrNotFound, "CONNECTION_NOT_FOUND", "Connection was not found.")
	}
	if err != nil {
		return "", generation, err
	}

	// Another worker or OAuth reconnect already rotated credentials while we were refreshing.
	if currentGen != generation && (!force || currentGen > generation) && (!currentExpires.Valid || currentExpires.Time.After(s.now().Add(2*time.Minute))) {
		if latest, _, openErr := openCredentials(ctx, s.cipher, orgID, ownerUserID, connectionID, currentGen, currentSealed); openErr == nil {
			if cErr := tx.Commit(); cErr != nil {
				return "", currentGen, cErr
			}
			return latest.AccessToken, currentGen, nil
		}
	}

	newGen := currentGen + 1
	if newGen != preGen {
		newSealed, err = sealCredentials(ctx, s.cipher, orgID, ownerUserID, connectionID, newGen, newCreds)
		if err != nil {
			return "", currentGen, err
		}
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE doc_source_connection
		SET encrypted_credentials = $1,
		    credential_generation = $2,
		    token_expires_at = $3,
		    health = 'CONNECTED',
		    last_error_code = NULL,
		    updated_at = $4
		WHERE id = $5 AND organization_id = $6 AND owner_user_id = $7 AND credential_generation = $8`,
		newSealed, newGen, refreshed.ExpiresAt, s.now(), connectionID, orgID, ownerUserID, currentGen)
	if err != nil {
		return "", currentGen, err
	}
	if err := tx.Commit(); err != nil {
		return "", currentGen, err
	}
	return newCreds.AccessToken, newGen, nil
}

func (s *Service) markConnectionNeedsReconnect(ctx context.Context, orgID, ownerUserID, connectionID, code string, expectedGeneration int) {
	_, _ = s.db.ExecContext(ctx, `
		UPDATE doc_source_connection
		SET health = 'NEEDS_RECONNECT', last_error_code = $1, updated_at = $2
		WHERE id = $3
		  AND organization_id = $4
		  AND owner_user_id = $5
		  AND credential_generation = $6`,
		code, s.now(), connectionID, orgID, ownerUserID, expectedGeneration)
}

func (s *Service) ensureDriveWatch(ctx context.Context, orgID, ownerUserID, connectionID, accessToken string) (*WatchChannel, error) {
	client, err := s.providerClient(ProviderGoogleDrive)
	if err != nil {
		return nil, err
	}
	watchClient, ok := client.(DriveWatchClient)
	if !ok {
		return nil, nil
	}
	webhookURL := s.driveWebhookURL()
	if webhookURL == "" {
		return nil, nil
	}

	var startPageToken, oldChannel, oldResource, oldTokenHash sql.NullString
	var oldExpires sql.NullTime
	err = s.db.QueryRowContext(ctx, `
		SELECT drive_start_page_token, drive_watch_channel_id,
		       drive_watch_resource_id, drive_watch_token_hmac, drive_watch_expires_at
		FROM doc_source_connection
		WHERE id = $1 AND organization_id = $2 AND owner_user_id = $3`,
		connectionID, orgID, ownerUserID).Scan(&startPageToken, &oldChannel, &oldResource, &oldTokenHash, &oldExpires)
	if err != nil {
		return nil, err
	}

	pageToken := startPageToken.String
	if pageToken == "" {
		pageToken, err = watchClient.GetStartPageToken(ctx, accessToken)
		if err != nil {
			return nil, err
		}
	}

	channelID := uuid.NewString()
	channelToken, err := randomToken(32)
	if err != nil {
		return nil, err
	}
	tokenHash := SHA256Hex(channelToken)

	// Persist the pending channel ID and token hash BEFORE calling StartWatch so
	// Google's immediate synchronous "sync" handshake webhook verifies cleanly
	// without racing the post-call DB write.
	_, err = s.db.ExecContext(ctx, `
		UPDATE doc_source_connection
		SET drive_start_page_token = COALESCE(drive_start_page_token, $1),
		    drive_watch_channel_id = $2,
		    drive_watch_resource_id = '',
		    drive_watch_token_hmac = $3,
		    updated_at = $4
		WHERE id = $5 AND organization_id = $6 AND owner_user_id = $7`,
		pageToken, channelID, tokenHash, s.now(), connectionID, orgID, ownerUserID)
	if err != nil {
		return nil, err
	}

	watch, err := watchClient.StartWatch(ctx, accessToken, pageToken, channelID, channelToken, webhookURL)
	if err != nil {
		// Restore previous watch channel metadata while keeping startPageToken for polling fallback.
		restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = s.db.ExecContext(restoreCtx, `
			UPDATE doc_source_connection
			SET drive_watch_channel_id = $1,
			    drive_watch_resource_id = $2,
			    drive_watch_token_hmac = $3,
			    drive_watch_expires_at = $4,
			    updated_at = $5
			WHERE id = $6 AND organization_id = $7 AND owner_user_id = $8 AND drive_watch_channel_id = $9`,
			oldChannel, oldResource, oldTokenHash, oldExpires, s.now(), connectionID, orgID, ownerUserID, channelID)
		return nil, err
	}

	stopDetached := func(chID, resID string) {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = watchClient.StopWatch(stopCtx, accessToken, chID, resID)
	}

	res, err := s.db.ExecContext(ctx, `
		UPDATE doc_source_connection
		SET drive_start_page_token = COALESCE(drive_start_page_token, $1),
		    drive_watch_channel_id = $2,
		    drive_watch_resource_id = $3,
		    drive_watch_token_hmac = $4,
		    drive_watch_expires_at = $5,
		    updated_at = $6
		WHERE id = $7 AND organization_id = $8 AND owner_user_id = $9 AND drive_watch_channel_id = $10`,
		pageToken, watch.ChannelID, watch.ResourceID, tokenHash, watch.ExpiresAt, s.now(), connectionID, orgID, ownerUserID, channelID)
	if err != nil {
		stopDetached(watch.ChannelID, watch.ResourceID)
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		stopDetached(watch.ChannelID, watch.ResourceID)
		return nil, userErr(ErrNotFound, "CONNECTION_NOT_FOUND", "Connection was disconnected during watch setup.")
	}

	if oldChannel.Valid && oldResource.Valid && oldChannel.String != "" && oldResource.String != "" && oldChannel.String != watch.ChannelID {
		stopDetached(oldChannel.String, oldResource.String)
	}
	return watch, nil
}

func (s *Service) revokeExternalConnectionBestEffort(ctx context.Context, orgID, ownerUserID, connectionID string, provider Provider, sealed string, generation int, watchChannel, watchResource string) {
	if s.cipher == nil || sealed == "" {
		return
	}
	creds, _, err := openCredentials(ctx, s.cipher, orgID, ownerUserID, connectionID, generation, sealed)
	if err != nil {
		return
	}
	client, err := s.providerClient(provider)
	if err != nil {
		return
	}
	revokeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if provider == ProviderGoogleDrive && watchChannel != "" && watchResource != "" {
		if watchClient, ok := client.(DriveWatchClient); ok && creds.AccessToken != "" {
			_ = watchClient.StopWatch(revokeCtx, creds.AccessToken, watchChannel, watchResource)
		}
	}
	tokenToRevoke := creds.RefreshToken
	if tokenToRevoke == "" {
		tokenToRevoke = creds.AccessToken
	}
	if tokenToRevoke != "" {
		_ = client.RevokeToken(revokeCtx, tokenToRevoke)
	}
}

// collectObjectKeys collects every distinct R2 overflow object key owned by one
// connection or binding strictly scoped to organization_id.
func collectObjectKeys(ctx context.Context, q sqlQuerier, orgID, scopeColumn, scopeID string) ([]string, error) {
	var whereExpr string
	switch scopeColumn {
	case "connection_id":
		whereExpr = "i.organization_id = $1 AND i.connection_id = $2"
	case "binding_id":
		whereExpr = "i.organization_id = $1 AND i.binding_id = $2"
	default:
		return nil, errors.New("invalid object key scope column")
	}

	rows, err := q.QueryContext(ctx, `
		SELECT DISTINCT v.key
		FROM doc_sync_item i
		LEFT JOIN doc_sync_conflict c ON c.item_id = i.id AND c.organization_id = i.organization_id
		CROSS JOIN LATERAL (
			VALUES (i.base_object_key),
			       (i.remote_object_key),
			       (c.base_object_key),
			       (c.local_object_key),
			       (c.remote_object_key),
			       (c.auto_merged_object_key)
		) AS v(key)
		WHERE `+whereExpr+` AND v.key IS NOT NULL AND v.key <> ''`, orgID, scopeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}
