package docsync

import (
	"context"
	"net/http"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
	"github.com/google/uuid"
)

const (
	maxDiscoveryDepth   = 10
	maxDiscoveryItems   = 2000
	maxDiscoveryPages   = 200
	maxDiscoveryFolders = 500
	providerTimeout     = 30 * time.Second
)

// docSyncFolderUUIDNamespace deterministically derives per-subfolder Dante
// folder UUIDs from (bindingID, externalSubfolderID) so Mac, iPhone, and iPad
// never create duplicate DanteFolder rows across CloudKit.
var docSyncFolderUUIDNamespace = uuid.MustParse("9f4f22c8-2a73-4f88-a5a6-57f2c7e09401")

// SubfolderDanteID returns the deterministic DanteFolder UUID for a subfolder
// inside a binding.
func SubfolderDanteID(bindingID, externalSubfolderID string) string {
	return uuid.NewSHA1(docSyncFolderUUIDNamespace, []byte(bindingID+":"+externalSubfolderID)).String()
}

// OAuthTokenSet is returned by a provider's ExchangeCode or RefreshToken call.
type OAuthTokenSet struct {
	AccessToken              string
	RefreshToken             string
	TokenType                string
	ExpiresAt                *time.Time
	Scopes                   []string
	ExternalAccountID        string
	ExternalEmailOrWorkspace string
	DisplayName              string
}

// BindingSpec describes the container to discover during a binding sync.
type BindingSpec struct {
	BindingID           string
	ExternalContainerID string
	ContainerKind       ContainerKind
	DisplayName         string
	DanteFolderID       string
	IncludeSubfolders   bool
	SubfolderStrategy   SubfolderStrategy
}

// DiscoveryResult contains discovered items plus whether a safety bound
// (item/page/folder cap) truncated traversal. When Truncated is true, callers
// MUST NOT mark unseen items as REMOTE_DELETED.
type DiscoveryResult struct {
	Items     []RemoteItemMeta
	Truncated bool
}

// RemoteItemMeta describes one discovered file/page inside a bound container.
type RemoteItemMeta struct {
	ExternalItemID   string
	ExternalParentID string
	ExternalURL      string
	MimeType         string
	Title            string
	Writable         bool
	ReadOnlyReason   string
	SubfolderID      string
	SubfolderPath    string
	RemoteVersion    string
	RemoteUpdatedAt  *time.Time
}

// RemoteDocument is the full read result for one remote Notion page or Google
// Drive/Docs file.
type RemoteDocument struct {
	ExternalItemID   string
	ExternalParentID string
	ExternalURL      string
	MimeType         string
	Title            string
	TitlePropertyKey string
	Markdown         string
	SHA256           string
	RemoteVersion    string
	RemoteUpdatedAt  *time.Time
	Writable         bool
	ReadOnlyReason   string
	Deleted          bool
}

// UpdateRemoteItemRequest describes a two-way write-back mutation.
type UpdateRemoteItemRequest struct {
	ExternalItemID   string
	MimeType         string
	TitlePropertyKey string
	PreviousTitle    string
	Title            string
	Markdown         string
}

// CreateRemoteItemRequest describes creating a new page/file inside a bound
// Notion container or Google Drive folder.
type CreateRemoteItemRequest struct {
	ExternalContainerID string
	ContainerKind       ContainerKind
	Title               string
	Markdown            string
	DriveFormat         DriveNewDocFormat
}

// RemoteWriteResult is returned after a successful provider create/update.
type RemoteWriteResult struct {
	ExternalItemID           string
	ExternalParentID         string
	ExternalURL              string
	MimeType                 string
	Title                    string
	RemoteVersion            string
	RemoteUpdatedAt          *time.Time
	ClassicDocFidelityNotice bool
}

// WatchChannel describes an active Google Drive changes.watch channel.
type WatchChannel struct {
	ChannelID  string
	ResourceID string
	ExpiresAt  time.Time
}

// DriveChange describes one item returned by Google Drive changes.list.
type DriveChange struct {
	FileID   string
	Removed  bool
	Trashed  bool
	Name     string
	MimeType string
	Parents  []string
	WebLink  string
	CanEdit  bool
	Version  string
	ModTime  *time.Time
}

// DriveChangesPage is one page of Google Drive changes.list results.
type DriveChangesPage struct {
	Changes           []DriveChange
	NextPageToken     string
	NewStartPageToken string
}

// ProviderClient abstracts Notion and Google Drive external API operations.
type ProviderClient interface {
	Provider() Provider
	Configured() bool
	AuthURL(state, redirectURI string) (string, error)
	ExchangeCode(ctx context.Context, code, redirectURI string) (*OAuthTokenSet, error)
	RefreshToken(ctx context.Context, refreshToken string) (*OAuthTokenSet, error)
	RevokeToken(ctx context.Context, token string) error
	Browse(ctx context.Context, accessToken, parentID, query, cursor string) (*BrowseResult, error)
	DiscoverBinding(ctx context.Context, accessToken string, spec BindingSpec) (*DiscoveryResult, error)
	ReadItem(ctx context.Context, accessToken, externalItemID, mimeType string) (*RemoteDocument, error)
	UpdateItem(ctx context.Context, accessToken string, req UpdateRemoteItemRequest) (*RemoteWriteResult, error)
	CreateItem(ctx context.Context, accessToken string, req CreateRemoteItemRequest) (*RemoteWriteResult, error)
}

// DriveWatchClient extends ProviderClient with Google Drive push notification
// watch channel management and incremental changes.list polling.
type DriveWatchClient interface {
	GetStartPageToken(ctx context.Context, accessToken string) (string, error)
	StartWatch(ctx context.Context, accessToken, pageToken, channelID, channelToken, webhookURL string) (*WatchChannel, error)
	StopWatch(ctx context.Context, accessToken, channelID, resourceID string) error
	ListChanges(ctx context.Context, accessToken, pageToken string) (*DriveChangesPage, error)
}

func defaultProviderHTTPClient() *http.Client {
	return &http.Client{
		Timeout:   providerTimeout,
		Transport: publicnet.Transport(),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
