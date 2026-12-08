// Package docsync owns two-way Notion and Google Drive/Docs synchronization
// for Dante for Creators. Every connection, binding, synced item, conflict,
// OAuth token, and overflow blob is strictly isolated to (organization_id,
// owner_user_id) joined to a live organization membership.
package docsync

import (
	"errors"
	"fmt"
	"time"
)

// Provider identifies an external document source supported by docsync.
type Provider string

const (
	ProviderNotion      Provider = "NOTION"
	ProviderGoogleDrive Provider = "GOOGLE_DRIVE"
)

// ParseProvider normalizes a URL path or JSON provider identifier.
func ParseProvider(raw string) (Provider, error) {
	switch raw {
	case "notion", "NOTION":
		return ProviderNotion, nil
	case "google_drive", "google-drive", "gdrive", "GOOGLE_DRIVE":
		return ProviderGoogleDrive, nil
	default:
		return "", fmt.Errorf("%w: unsupported provider", ErrInvalid)
	}
}

// URLSlug returns the canonical lowercase route segment for a provider.
func (p Provider) URLSlug() string {
	switch p {
	case ProviderNotion:
		return "notion"
	case ProviderGoogleDrive:
		return "google_drive"
	default:
		return ""
	}
}

// OAuthStartProvider returns the social_oauth_start.provider discriminator.
func (p Provider) OAuthStartProvider() string {
	switch p {
	case ProviderNotion:
		return "docsync-notion"
	case ProviderGoogleDrive:
		return "docsync-gdrive"
	default:
		return ""
	}
}

type ConnectionHealth string

const (
	HealthConnected      ConnectionHealth = "CONNECTED"
	HealthNeedsReconnect ConnectionHealth = "NEEDS_RECONNECT"
	HealthError          ConnectionHealth = "ERROR"
)

type ContainerKind string

const (
	ContainerGDriveFolder      ContainerKind = "GDRIVE_FOLDER"
	ContainerGDriveSharedDrive ContainerKind = "GDRIVE_SHARED_DRIVE"
	ContainerGDriveFile        ContainerKind = "GDRIVE_FILE"
	ContainerNotionDatabase    ContainerKind = "NOTION_DATABASE"
	ContainerNotionPage        ContainerKind = "NOTION_PAGE"
)

func (k ContainerKind) ValidFor(provider Provider) bool {
	switch provider {
	case ProviderGoogleDrive:
		return k == ContainerGDriveFolder || k == ContainerGDriveSharedDrive || k == ContainerGDriveFile
	case ProviderNotion:
		return k == ContainerNotionDatabase || k == ContainerNotionPage
	default:
		return false
	}
}

type SubfolderStrategy string

const (
	SubfolderSeparateFolders   SubfolderStrategy = "SEPARATE_FOLDERS"
	SubfolderFlattenWithPrefix SubfolderStrategy = "FLATTEN_WITH_PREFIX"
)

type DriveNewDocFormat string

const (
	DriveFormatMarkdown  DriveNewDocFormat = "MARKDOWN"
	DriveFormatGoogleDoc DriveNewDocFormat = "GOOGLE_DOC"
)

type BindingStatus string

const (
	BindingActive BindingStatus = "ACTIVE"
	BindingPaused BindingStatus = "PAUSED"
	BindingError  BindingStatus = "ERROR"
)

type SyncState string

const (
	SyncStateSynced        SyncState = "SYNCED"
	SyncStateConflict      SyncState = "CONFLICT"
	SyncStateReadOnly      SyncState = "READ_ONLY"
	SyncStateRemoteDeleted SyncState = "REMOTE_DELETED"
	SyncStateError         SyncState = "ERROR"
)

type ResolutionStrategy string

const (
	ResolveKeepLocal     ResolutionStrategy = "keep_local"
	ResolveKeepRemote    ResolutionStrategy = "keep_remote"
	ResolveApplyMerged   ResolutionStrategy = "apply_merged"
	ResolveRemoteDeleted ResolutionStrategy = "remote_deleted"
)

// Domain error sentinels mapped to HTTP status codes by the HTTP handler.
var (
	ErrUnauthorized       = errors.New("unauthorized")
	ErrForbidden          = errors.New("forbidden")
	ErrNotFound           = errors.New("not found")
	ErrInvalid            = errors.New("invalid input")
	ErrConflict           = errors.New("conflict")
	ErrReadOnly           = errors.New("document is read-only")
	ErrUnavailable        = errors.New("docsync service unavailable")
	ErrRateLimited        = errors.New("rate limit exceeded")
	ErrProviderRevoked    = errors.New("provider credentials revoked or expired")
	ErrIdempotencyDiff    = errors.New("idempotency key reused with a different request payload")
	ErrChangeTokenExpired = errors.New("google drive change page token expired")
	ErrPayloadTooLarge    = errors.New("request payload too large")
)

// UserError carries a safe client-facing message wrapped around one of the
// sentinel errors above.
type UserError struct {
	Kind    error
	Code    string
	Message string
}

func (e *UserError) Error() string { return e.Message }
func (e *UserError) Unwrap() error { return e.Kind }

func userErr(kind error, code, message string) error {
	return &UserError{Kind: kind, Code: code, Message: message}
}

// ConflictPayload is the structured 409 Conflict body returned on write-back
// or resolution divergence so Dante's 3-way conflict sheet has BASE, LOCAL,
// REMOTE, and an optional diff3 clean-merge preview.
type ConflictPayload struct {
	ConflictID         string     `json:"conflictId"`
	ItemID             string     `json:"itemId"`
	DanteScriptID      string     `json:"danteScriptId"`
	Title              string     `json:"title"`
	BaseMarkdown       string     `json:"baseMarkdown,omitempty"`
	BaseMarkdownURL    string     `json:"baseMarkdownUrl,omitempty"`
	BaseSHA256         string     `json:"baseSha256"`
	LocalMarkdown      string     `json:"localMarkdown,omitempty"`
	LocalMarkdownURL   string     `json:"localMarkdownUrl,omitempty"`
	LocalSHA256        string     `json:"localSha256"`
	RemoteMarkdown     string     `json:"remoteMarkdown,omitempty"`
	RemoteMarkdownURL  string     `json:"remoteMarkdownUrl,omitempty"`
	RemoteSHA256       string     `json:"remoteSha256"`
	RemoteVersion      string     `json:"remoteVersion"`
	RemoteUpdatedAt    *time.Time `json:"remoteUpdatedAt,omitempty"`
	AutoMergeAvailable bool       `json:"autoMergeAvailable"`
	AutoMergedMarkdown string     `json:"autoMergedMarkdown,omitempty"`
	AutoMergedURL      string     `json:"autoMergedUrl,omitempty"`
	DetectedAt         time.Time  `json:"detectedAt"`
}

// ConflictError wraps ErrConflict with the full ConflictPayload so HTTP
// handlers emit an actionable HTTP 409 JSON response.
type ConflictError struct {
	Message  string
	Conflict ConflictPayload
}

func (e *ConflictError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "remote document changed since last sync"
}

func (e *ConflictError) Unwrap() error { return ErrConflict }

// Principal is the authenticated human user and active organization resolved
// directly from a live dante-creator-studio Better Auth JWT + session + member.
type Principal struct {
	OrganizationID string
	UserID         string
	MemberID       string
	SessionID      string
	ClientID       string
	Display        string
	RequestID      string
}

// ConnectionView is the safe public representation of a user's connection.
// Credentials are never exposed.
type ConnectionView struct {
	ID                       string           `json:"id"`
	Provider                 Provider         `json:"provider"`
	ExternalAccountID        string           `json:"externalAccountId"`
	ExternalEmailOrWorkspace string           `json:"externalEmailOrWorkspace"`
	DisplayName              string           `json:"displayName"`
	Scopes                   []string         `json:"scopes"`
	Health                   ConnectionHealth `json:"health"`
	LastErrorCode            *string          `json:"lastErrorCode,omitempty"`
	WatchActive              bool             `json:"watchActive"`
	WatchExpiresAt           *time.Time       `json:"watchExpiresAt,omitempty"`
	CreatedAt                time.Time        `json:"createdAt"`
	UpdatedAt                time.Time        `json:"updatedAt"`
}

// BrowseEntry represents one folder, Shared Drive, Notion database, or page
// returned by GET /v1/docsync/connections/{id}/browse.
type BrowseEntry struct {
	ExternalID    string        `json:"externalId"`
	ParentID      string        `json:"parentId,omitempty"`
	ContainerKind ContainerKind `json:"containerKind"`
	Name          string        `json:"name"`
	MimeType      string        `json:"mimeType,omitempty"`
	ExternalURL   string        `json:"externalUrl,omitempty"`
	HasChildren   bool          `json:"hasChildren"`
	Writable      bool          `json:"writable"`
	ModifiedAt    *time.Time    `json:"modifiedAt,omitempty"`
}

// BrowseResult is one page of provider container/document browse results.
type BrowseResult struct {
	Entries    []BrowseEntry `json:"entries"`
	NextCursor string        `json:"nextCursor,omitempty"`
}

// BindingView is the public representation of one synced folder/database/file.
type BindingView struct {
	ID                       string            `json:"id"`
	ConnectionID             string            `json:"connectionId"`
	Provider                 Provider          `json:"provider"`
	ExternalContainerID      string            `json:"externalContainerId"`
	ContainerKind            ContainerKind     `json:"containerKind"`
	DisplayName              string            `json:"displayName"`
	DanteFolderID            string            `json:"danteFolderId"`
	IncludeSubfolders        bool              `json:"includeSubfolders"`
	SubfolderStrategy        SubfolderStrategy `json:"subfolderStrategy"`
	WriteBackEnabled         bool              `json:"writeBackEnabled"`
	DefaultDriveNewDocFormat DriveNewDocFormat `json:"defaultDriveNewDocFormat"`
	Status                   BindingStatus     `json:"status"`
	LastSyncedAt             *time.Time        `json:"lastSyncedAt,omitempty"`
	LastErrorCode            *string           `json:"lastErrorCode,omitempty"`
	CreatedAt                time.Time         `json:"createdAt"`
	UpdatedAt                time.Time         `json:"updatedAt"`
}

// CreateBindingInput describes POST /v1/docsync/bindings.
type CreateBindingInput struct {
	ConnectionID             string            `json:"connectionId"`
	ExternalContainerID      string            `json:"externalContainerId"`
	ContainerKind            ContainerKind     `json:"containerKind"`
	DisplayName              string            `json:"displayName"`
	IncludeSubfolders        *bool             `json:"includeSubfolders,omitempty"`
	SubfolderStrategy        SubfolderStrategy `json:"subfolderStrategy,omitempty"`
	WriteBackEnabled         *bool             `json:"writeBackEnabled,omitempty"`
	DefaultDriveNewDocFormat DriveNewDocFormat `json:"defaultDriveNewDocFormat,omitempty"`
}

// UpdateBindingInput describes PATCH /v1/docsync/bindings/{id}.
type UpdateBindingInput struct {
	WriteBackEnabled         *bool              `json:"writeBackEnabled,omitempty"`
	IncludeSubfolders        *bool              `json:"includeSubfolders,omitempty"`
	SubfolderStrategy        *SubfolderStrategy `json:"subfolderStrategy,omitempty"`
	Paused                   *bool              `json:"paused,omitempty"`
	DefaultDriveNewDocFormat *DriveNewDocFormat `json:"defaultDriveNewDocFormat,omitempty"`
}

// FolderDelta describes one canonical Dante folder (root binding or subfolder)
// in GET /v1/docsync/changes.
type FolderDelta struct {
	BindingID        string        `json:"bindingId"`
	ConnectionID     string        `json:"connectionId"`
	Provider         Provider      `json:"provider"`
	DanteFolderID    string        `json:"danteFolderId"`
	DisplayName      string        `json:"displayName"`
	WriteBackEnabled bool          `json:"writeBackEnabled"`
	Status           BindingStatus `json:"status"`
}

// ItemDelta describes one synced document returned by GET /v1/docsync/changes.
type ItemDelta struct {
	ID                       string     `json:"id"`
	BindingID                string     `json:"bindingId"`
	ConnectionID             string     `json:"connectionId"`
	Provider                 Provider   `json:"provider"`
	ExternalItemID           string     `json:"externalItemId"`
	ExternalParentID         *string    `json:"externalParentId,omitempty"`
	ExternalURL              *string    `json:"externalUrl,omitempty"`
	MimeType                 string     `json:"mimeType"`
	Writable                 bool       `json:"writable"`
	ReadOnlyReason           *string    `json:"readOnlyReason,omitempty"`
	ClassicDocFidelityNotice bool       `json:"classicDocFidelityNotice,omitempty"`
	DanteScriptID            string     `json:"danteScriptId"`
	DanteFolderID            string     `json:"danteFolderId"`
	SubfolderName            string     `json:"subfolderName,omitempty"`
	Title                    string     `json:"title"`
	BaseSHA256               string     `json:"baseSha256"`
	BaseRemoteVersion        string     `json:"baseRemoteVersion"`
	RemoteSHA256             string     `json:"remoteSha256"`
	RemoteVersion            string     `json:"remoteVersion"`
	RemoteUpdatedAt          *time.Time `json:"remoteUpdatedAt,omitempty"`
	MarkdownBody             *string    `json:"markdownBody,omitempty"`
	MarkdownURL              string     `json:"markdownUrl,omitempty"`
	SyncState                SyncState  `json:"syncState"`
	Revision                 int64      `json:"revision"`
	DeletedAt                *time.Time `json:"deletedAt,omitempty"`
	UpdatedAt                time.Time  `json:"updatedAt"`
}

// ChangesResponse is returned by GET /v1/docsync/changes.
type ChangesResponse struct {
	Folders    []FolderDelta     `json:"folders"`
	Items      []ItemDelta       `json:"items"`
	Conflicts  []ConflictPayload `json:"conflicts"`
	NextCursor int64             `json:"nextCursor"`
	HasMore    bool              `json:"hasMore"`
}

// CreateItemInput describes POST /v1/docsync/bindings/{bindingId}/items.
type CreateItemInput struct {
	Title          string `json:"title"`
	MarkdownBody   string `json:"markdownBody"`
	DanteScriptID  string `json:"danteScriptId,omitempty"`
	DanteFolderID  string `json:"danteFolderId,omitempty"`
	IdempotencyKey string `json:"idempotencyKey"`
}

// PushItemInput describes PUT /v1/docsync/items/{id}.
type PushItemInput struct {
	ExpectedBaseSHA256    string `json:"expectedBaseSha256"`
	ExpectedRemoteVersion string `json:"expectedRemoteVersion"`
	Title                 string `json:"title"`
	MarkdownBody          string `json:"markdownBody"`
	IdempotencyKey        string `json:"idempotencyKey"`
}

// PushItemResult is returned by PUT /v1/docsync/items/{id} on HTTP 200.
type PushItemResult struct {
	ItemID                   string     `json:"itemId"`
	DanteScriptID            string     `json:"danteScriptId"`
	BaseSHA256               string     `json:"baseSha256"`
	RemoteSHA256             string     `json:"remoteSha256"`
	RemoteVersion            string     `json:"remoteVersion"`
	RemoteUpdatedAt          *time.Time `json:"remoteUpdatedAt,omitempty"`
	Revision                 int64      `json:"revision"`
	Converged                bool       `json:"converged,omitempty"`
	ClassicDocFidelityNotice bool       `json:"classicDocFidelityNotice,omitempty"`
}

// ResolveConflictInput describes POST /v1/docsync/items/{id}/resolve.
type ResolveConflictInput struct {
	Strategy              ResolutionStrategy `json:"strategy"`
	ExpectedRemoteVersion string             `json:"expectedRemoteVersion"`
	Title                 string             `json:"title,omitempty"`
	MarkdownBody          string             `json:"markdownBody,omitempty"`
	MergedMarkdown        string             `json:"mergedMarkdown,omitempty"`
	IdempotencyKey        string             `json:"idempotencyKey,omitempty"`
}

// ResolveConflictResult is returned by POST /v1/docsync/items/{id}/resolve.
type ResolveConflictResult struct {
	ItemID                   string             `json:"itemId"`
	DanteScriptID            string             `json:"danteScriptId"`
	Strategy                 ResolutionStrategy `json:"strategy"`
	Title                    string             `json:"title"`
	MarkdownBody             *string            `json:"markdownBody,omitempty"`
	MarkdownURL              string             `json:"markdownUrl,omitempty"`
	BaseSHA256               string             `json:"baseSha256"`
	RemoteSHA256             string             `json:"remoteSha256"`
	RemoteVersion            string             `json:"remoteVersion"`
	RemoteUpdatedAt          *time.Time         `json:"remoteUpdatedAt,omitempty"`
	Revision                 int64              `json:"revision"`
	ClassicDocFidelityNotice bool               `json:"classicDocFidelityNotice,omitempty"`
}

// ExportArtifactInput is the Phase 3 reuse contract (Issue #65) allowing
// Editor Handoff Pack exports to upload directly to a user's private Notion or
// Google Drive connection.
type ExportArtifactInput struct {
	ConnectionID        string            `json:"connectionId"`
	ExternalContainerID string            `json:"externalContainerId"`
	ContainerKind       ContainerKind     `json:"containerKind"`
	Title               string            `json:"title"`
	MarkdownBody        string            `json:"markdownBody"`
	DriveFormat         DriveNewDocFormat `json:"driveFormat,omitempty"`
	IdempotencyKey      string            `json:"idempotencyKey,omitempty"`
}

// ExportArtifactResult is returned by ExportArtifactToConnection.
type ExportArtifactResult struct {
	Provider       Provider `json:"provider"`
	ExternalItemID string   `json:"externalItemId"`
	ExternalURL    string   `json:"externalUrl,omitempty"`
	MimeType       string   `json:"mimeType"`
}
