package docsync

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/crypto/envelope"
	"github.com/lucsky/cuid"
)

const (
	manualSyncBindingCooldown = 15 * time.Second
	manualSyncUserWindow      = time.Minute
	manualSyncUserMaxPerWin   = 10
	idempotencyTTL            = 24 * time.Hour
	oauthStartTTL             = 10 * time.Minute
	defaultCallbackRedirect   = "dante://docsync/callback"
	rateLimitSweepInterval    = time.Minute
	rateLimitSweepThreshold   = 1024
)

// SyncDispatcher triggers asynchronous Temporal workflows for folder backfills
// and webhook-driven Drive change processing. When nil (e.g., unit tests),
// callers fall back to synchronous execution or skip async dispatch cleanly.
type SyncDispatcher interface {
	EnqueueBindingSync(ctx context.Context, orgID, ownerUserID, bindingID string) error
	EnqueueDriveChanges(ctx context.Context, orgID, ownerUserID, connectionID string) error
}

// Config configures the DocSync domain service.
type Config struct {
	DB                  *sql.DB
	Cipher              *envelope.Cipher
	Objects             ObjectStore
	Dispatcher          SyncDispatcher
	Auth                *Authenticator
	Notion              ProviderClient
	GoogleDrive         ProviderClient
	PublicBaseURL       string // e.g. https://dante-sync.playbookmedia.io
	DanteRedirectURL    string // defaults to dante://docsync/callback
	NotionWebhookSecret string
	Now                 func() time.Time
}

// Service owns all two-way Notion & Google Drive/Docs synchronization state,
// OAuth lifecycle, 3-way conflict resolution, webhooks, and cleanup.
type Service struct {
	db                  *sql.DB
	cipher              *envelope.Cipher
	objects             ObjectStore
	dispatcher          SyncDispatcher
	auth                *Authenticator
	providers           map[Provider]ProviderClient
	publicBaseURL       string
	danteRedirectURL    string
	notionWebhookSecret string
	nowFn               func() time.Time

	itemLocksMu sync.Mutex
	itemLocks   map[string]*refCountedSem

	refreshMu       sync.Mutex
	refreshInFlight map[string]*refreshCall

	rateMu         sync.Mutex
	bindingLastRun map[string]time.Time
	userSyncTimes  map[string][]time.Time
	lastRateSweep  time.Time
}

type refCountedSem struct {
	sem  chan struct{}
	refs int
}

type refreshCall struct {
	done  chan struct{}
	token string
	gen   int
	err   error
}

// NewService constructs a DocSync service with explicit dependencies.
func NewService(cfg Config) *Service {
	providers := map[Provider]ProviderClient{}
	if cfg.Notion != nil {
		providers[ProviderNotion] = cfg.Notion
	}
	if cfg.GoogleDrive != nil {
		providers[ProviderGoogleDrive] = cfg.GoogleDrive
	}
	redirect := strings.TrimSpace(cfg.DanteRedirectURL)
	if redirect == "" {
		redirect = defaultCallbackRedirect
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Service{
		db:                  cfg.DB,
		cipher:              cfg.Cipher,
		objects:             cfg.Objects,
		dispatcher:          cfg.Dispatcher,
		auth:                cfg.Auth,
		providers:           providers,
		publicBaseURL:       strings.TrimRight(strings.TrimSpace(cfg.PublicBaseURL), "/"),
		danteRedirectURL:    redirect,
		notionWebhookSecret: strings.TrimSpace(cfg.NotionWebhookSecret),
		nowFn:               nowFn,
		itemLocks:           map[string]*refCountedSem{},
		refreshInFlight:     map[string]*refreshCall{},
		bindingLastRun:      map[string]time.Time{},
		userSyncTimes:       map[string][]time.Time{},
	}
}

// NewServiceFromEnvironment wires DocSync from standard backend environment
// variables. Returns (nil, nil) if neither encryption nor providers are enabled
// and PLATFORM_DOCSYNC_URL is unset, or returns an error on malformed keys/URL.
func NewServiceFromEnvironment(db *sql.DB, objects ObjectStore, dispatcher SyncDispatcher) (*Service, error) {
	publicURL := strings.TrimRight(strings.TrimSpace(os.Getenv("PLATFORM_DOCSYNC_URL")), "/")
	authBaseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("BETTER_AUTH_URL")), "/")
	if publicURL != "" {
		u, err := url.Parse(publicURL)
		local := u != nil && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")
		if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && local)) {
			return nil, fmt.Errorf("PLATFORM_DOCSYNC_URL must be an HTTPS host root origin (or loopback HTTP for development)")
		}
	}
	notion := NewNotionClientFromEnvironment()
	gdrive := NewGoogleDriveClientFromEnvironment()
	hasDocSyncKey := strings.TrimSpace(os.Getenv("PLATFORM_DOCSYNC_ENCRYPTION_KEY")) != "" ||
		strings.TrimSpace(os.Getenv("PLATFORM_DOCSYNC_ENCRYPTION_PREVIOUS_KEY")) != "" ||
		strings.TrimSpace(os.Getenv("PLATFORM_DOCSYNC_AWS_KMS_KEY_ID")) != ""
	// Do not activate DocSync merely because PLATFORM_CAPTURE_AWS_KMS_KEY_ID is set.
	if publicURL == "" && !hasDocSyncKey && !notion.Configured() && !gdrive.Configured() {
		return nil, nil
	}
	cipher, err := CipherFromEnvironment()
	if err != nil {
		return nil, err
	}
	return NewService(Config{
		DB:                  db,
		Cipher:              cipher,
		Objects:             objects,
		Dispatcher:          dispatcher,
		Auth:                NewAuthenticator(db, authBaseURL, publicURL),
		Notion:              notion,
		GoogleDrive:         gdrive,
		PublicBaseURL:       publicURL,
		NotionWebhookSecret: strings.TrimSpace(os.Getenv("NOTION_WEBHOOK_SECRET")),
	}), nil
}

func (s *Service) now() time.Time {
	return s.nowFn().UTC()
}

func (s *Service) providerClient(p Provider) (ProviderClient, error) {
	client, ok := s.providers[p]
	if !ok || client == nil || !client.Configured() {
		return nil, userErr(ErrUnavailable, "PROVIDER_NOT_CONFIGURED", fmt.Sprintf("%s integration is not configured.", p))
	}
	return client, nil
}

// lockItem serializes concurrent push/resolve/create operations on the same
// key while respecting ctx cancellation so disconnected callers do not pin
// multi-MiB decoded bodies waiting on external provider HTTP calls.
func (s *Service) lockItem(ctx context.Context, key string) (func(), error) {
	s.itemLocksMu.Lock()
	entry, ok := s.itemLocks[key]
	if !ok {
		entry = &refCountedSem{sem: make(chan struct{}, 1)}
		s.itemLocks[key] = entry
	}
	entry.refs++
	s.itemLocksMu.Unlock()

	releaseRef := func() {
		s.itemLocksMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(s.itemLocks, key)
		}
		s.itemLocksMu.Unlock()
	}

	select {
	case entry.sem <- struct{}{}:
		return func() {
			<-entry.sem
			releaseRef()
		}, nil
	case <-ctx.Done():
		releaseRef()
		return nil, ctx.Err()
	}
}

func (s *Service) checkManualSyncRateLimit(orgID, userID, bindingID string) error {
	now := s.now()
	s.rateMu.Lock()
	defer s.rateMu.Unlock()

	// Periodically evict expired entries so maps never grow unboundedly while
	// avoiding O(N^2) lock-hold sweeps during sustained high-cardinality bursts.
	thresholdSweepDue := (len(s.bindingLastRun) > rateLimitSweepThreshold || len(s.userSyncTimes) > rateLimitSweepThreshold) && now.Sub(s.lastRateSweep) >= 5*time.Second
	if now.Sub(s.lastRateSweep) >= rateLimitSweepInterval || thresholdSweepDue {
		bindCutoff := now.Add(-manualSyncBindingCooldown)
		for k, ts := range s.bindingLastRun {
			if !ts.After(bindCutoff) {
				delete(s.bindingLastRun, k)
			}
		}
		userCutoff := now.Add(-manualSyncUserWindow)
		for k, list := range s.userSyncTimes {
			kept := list[:0]
			for _, ts := range list {
				if ts.After(userCutoff) {
					kept = append(kept, ts)
				}
			}
			if len(kept) == 0 {
				delete(s.userSyncTimes, k)
			} else {
				s.userSyncTimes[k] = kept
			}
		}
		s.lastRateSweep = now
	}

	bindKey := orgID + ":" + userID + ":" + bindingID
	if last, ok := s.bindingLastRun[bindKey]; ok && now.Sub(last) < manualSyncBindingCooldown {
		return userErr(ErrRateLimited, "SYNC_COOLDOWN", "Sync was recently requested for this folder; wait a few seconds before trying again.")
	}

	userKey := orgID + ":" + userID
	cutoff := now.Add(-manualSyncUserWindow)
	recent := s.userSyncTimes[userKey]
	kept := recent[:0]
	for _, ts := range recent {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= manualSyncUserMaxPerWin {
		s.userSyncTimes[userKey] = kept
		return userErr(ErrRateLimited, "SYNC_RATE_LIMITED", "Too many manual sync requests; try again in a minute.")
	}
	s.bindingLastRun[bindKey] = now
	s.userSyncTimes[userKey] = append(kept, now)
	return nil
}

// verifyLiveMemberTx re-checks inside a transaction that the principal still
// holds an active membership and the workspace is not scheduled for deletion.
func verifyLiveMemberTx(ctx context.Context, tx *sql.Tx, orgID, userID string) (string, error) {
	var deleting bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM workspace_deletion
			WHERE "organizationId" = $1 AND status <> 'CANCELLED'
		)`, orgID).Scan(&deleting); err != nil {
		return "", err
	}
	if deleting {
		return "", userErr(ErrForbidden, "WORKSPACE_UNAVAILABLE", "This workspace is no longer active.")
	}
	var memberID string
	err := tx.QueryRowContext(ctx, `
		SELECT id FROM "member"
		WHERE "organizationId" = $1 AND "userId" = $2`, orgID, userID).Scan(&memberID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", userErr(ErrForbidden, "NOT_A_MEMBER", "You are not a member of this workspace.")
	}
	if err != nil {
		return "", err
	}
	return memberID, nil
}

// writeAuditTx inserts an enterprise AuditLog record and fans out to enabled
// audit drains inside the caller's transaction, matching internal/maintenance.
func writeAuditTx(ctx context.Context, tx *sql.Tx, orgID, actorType, actorUserID, actorDisplay, requestID, action, entityType, entityID string, metadata map[string]any) error {
	if orgID == "" {
		return nil
	}
	id := cuid.New()
	reqID := requestID
	if reqID == "" {
		reqID = id
	}
	if metadata == nil {
		metadata = map[string]any{}
	}
	body, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	var actorUser sql.NullString
	if actorUserID != "" {
		actorUser = sql.NullString{String: actorUserID, Valid: true}
	}
	searchText := strings.TrimSpace(action + " " + actorDisplay + " " + entityType + " " + entityID)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO audit_log (id, "organizationId", "requestId", "actorType", "actorUserId", "actorDisplay", action, outcome, "entityType", "entityId", metadata, "searchText")
		VALUES ($1, $2, $3, $4::"AuditActorType", $5, $6, $7, 'SUCCEEDED'::"AuditOutcome", $8, $9, $10::jsonb, $11)`,
		id, orgID, reqID, actorType, actorUser, actorDisplay, action, entityType, entityID, string(body), searchText)
	if err != nil {
		return err
	}

	rows, err := tx.QueryContext(ctx, `SELECT id FROM audit_drain WHERE "organizationId" = $1 AND enabled`, orgID)
	if err != nil {
		return err
	}
	var drains []string
	for rows.Next() {
		var drainID string
		if err := rows.Scan(&drainID); err != nil {
			rows.Close()
			return err
		}
		drains = append(drains, drainID)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil || len(drains) == 0 {
		return err
	}
	outboxID := cuid.New()
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit_outbox (id, "auditLogId") VALUES ($1, $2)`, outboxID, id); err != nil {
		return err
	}
	for _, drainID := range drains {
		if _, err := tx.ExecContext(ctx, `INSERT INTO audit_drain_delivery (id, "drainId", "outboxId", "updatedAt") VALUES ($1, $2, $3, now())`, cuid.New(), drainID, outboxID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) callbackURL(provider Provider) string {
	if s.publicBaseURL == "" {
		return ""
	}
	return s.publicBaseURL + "/v1/docsync/connections/" + provider.URLSlug() + "/callback"
}

func (s *Service) driveWebhookURL() string {
	if s.publicBaseURL == "" {
		return ""
	}
	return s.publicBaseURL + "/webhooks/gdrive"
}
