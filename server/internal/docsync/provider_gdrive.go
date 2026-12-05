package docsync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	GoogleDriveScope            = "https://www.googleapis.com/auth/drive"
	googleDefaultAuthURL        = "https://accounts.google.com/o/oauth2/v2/auth"
	googleDefaultTokenURL       = "https://oauth2.googleapis.com/token"
	googleDefaultRevokeURL      = "https://oauth2.googleapis.com/revoke"
	googleDefaultAPIBaseURL     = "https://www.googleapis.com"
	googleDriveWatchDuration    = 6 * 24 * time.Hour // 6-day renewal window (Google caps at 7d)
	googleMaxJSONResponseBytes  = 8 << 20
	googleDriveBrowseSharedRoot = "__shared_drives__"
)

// GoogleDriveClient implements ProviderClient and DriveWatchClient for Google
// Drive v3 using https://www.googleapis.com/auth/drive.
type GoogleDriveClient struct {
	ClientID     string
	ClientSecret string
	AuthBaseURL  string
	TokenURL     string
	RevokeURL    string
	APIBaseURL   string
	HTTP         *http.Client
	Now          func() time.Time
}

// NewGoogleDriveClientFromEnvironment constructs a GoogleDriveClient from env.
func NewGoogleDriveClientFromEnvironment() *GoogleDriveClient {
	return &GoogleDriveClient{
		ClientID:     strings.TrimSpace(os.Getenv("GOOGLE_DRIVE_CLIENT_ID")),
		ClientSecret: strings.TrimSpace(os.Getenv("GOOGLE_DRIVE_CLIENT_SECRET")),
		AuthBaseURL:  googleDefaultAuthURL,
		TokenURL:     googleDefaultTokenURL,
		RevokeURL:    googleDefaultRevokeURL,
		APIBaseURL:   googleDefaultAPIBaseURL,
		HTTP:         defaultProviderHTTPClient(),
		Now:          time.Now,
	}
}

func (c *GoogleDriveClient) Provider() Provider { return ProviderGoogleDrive }

func (c *GoogleDriveClient) Configured() bool {
	return c != nil && c.ClientID != "" && c.ClientSecret != ""
}

func (c *GoogleDriveClient) apiBase() string {
	if c.APIBaseURL != "" {
		return strings.TrimRight(c.APIBaseURL, "/")
	}
	return googleDefaultAPIBaseURL
}

func (c *GoogleDriveClient) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return defaultProviderHTTPClient()
}

func (c *GoogleDriveClient) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

func (c *GoogleDriveClient) AuthURL(state, redirectURI string) (string, error) {
	if !c.Configured() {
		return "", userErr(ErrUnavailable, "GDRIVE_NOT_CONFIGURED", "Google Drive integration is not configured.")
	}
	authURL := c.AuthBaseURL
	if authURL == "" {
		authURL = googleDefaultAuthURL
	}
	q := url.Values{
		"client_id":              {c.ClientID},
		"redirect_uri":           {redirectURI},
		"response_type":          {"code"},
		"scope":                  {GoogleDriveScope},
		"access_type":            {"offline"},
		"prompt":                 {"consent"},
		"include_granted_scopes": {"false"},
		"state":                  {state},
	}
	return authURL + "?" + q.Encode(), nil
}

func (c *GoogleDriveClient) ExchangeCode(ctx context.Context, code, redirectURI string) (*OAuthTokenSet, error) {
	if !c.Configured() {
		return nil, userErr(ErrUnavailable, "GDRIVE_NOT_CONFIGURED", "Google Drive integration is not configured.")
	}
	form := url.Values{
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
		"code":          {code},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {redirectURI},
	}
	var tokenResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	tokenURL := c.TokenURL
	if tokenURL == "" {
		tokenURL = googleDefaultTokenURL
	}
	if err := c.doFormJSON(ctx, tokenURL, form, &tokenResp); err != nil {
		return nil, err
	}
	if tokenResp.AccessToken == "" {
		return nil, userErr(ErrInvalid, "GDRIVE_OAUTH_INVALID", "Google did not return an access token.")
	}
	scopes := strings.Fields(tokenResp.Scope)
	if !slices.Contains(scopes, GoogleDriveScope) {
		return nil, userErr(ErrForbidden, "MISSING_DRIVE_SCOPE", "Full Google Drive access is required to sync folders and write back changes.")
	}

	// Fetch Drive user identity so multiple personal/work accounts never collide.
	var aboutResp struct {
		User struct {
			PermissionID string `json:"permissionId"`
			EmailAddress string `json:"emailAddress"`
			DisplayName  string `json:"displayName"`
		} `json:"user"`
	}
	if err := c.doBearerJSON(ctx, tokenResp.AccessToken, http.MethodGet, "/drive/v3/about?fields=user(permissionId,emailAddress,displayName)", nil, &aboutResp); err != nil {
		return nil, err
	}
	accountID := strings.TrimSpace(aboutResp.User.PermissionID)
	if accountID == "" {
		accountID = strings.ToLower(strings.TrimSpace(aboutResp.User.EmailAddress))
	}
	if accountID == "" {
		return nil, userErr(ErrInvalid, "GDRIVE_IDENTITY_MISSING", "Google Drive did not identify the authorizing account.")
	}

	var expiresAt *time.Time
	if tokenResp.ExpiresIn > 0 {
		t := c.now().Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
		expiresAt = &t
	}
	email := strings.TrimSpace(aboutResp.User.EmailAddress)
	display := SanitizeTitle(aboutResp.User.DisplayName, email)
	if display == "" {
		display = "Google Drive"
	}
	return &OAuthTokenSet{
		AccessToken:              tokenResp.AccessToken,
		RefreshToken:             tokenResp.RefreshToken,
		TokenType:                tokenResp.TokenType,
		ExpiresAt:                expiresAt,
		Scopes:                   scopes,
		ExternalAccountID:        accountID,
		ExternalEmailOrWorkspace: email,
		DisplayName:              display,
	}, nil
}

func (c *GoogleDriveClient) RefreshToken(ctx context.Context, refreshToken string) (*OAuthTokenSet, error) {
	if !c.Configured() || refreshToken == "" {
		return nil, ErrProviderRevoked
	}
	form := url.Values{
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
		"refresh_token": {refreshToken},
		"grant_type":    {"refresh_token"},
	}
	var tokenResp struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
		Scope       string `json:"scope"`
	}
	tokenURL := c.TokenURL
	if tokenURL == "" {
		tokenURL = googleDefaultTokenURL
	}
	if err := c.doFormJSON(ctx, tokenURL, form, &tokenResp); err != nil {
		return nil, err
	}
	if tokenResp.AccessToken == "" {
		return nil, ErrProviderRevoked
	}
	var expiresAt *time.Time
	if tokenResp.ExpiresIn > 0 {
		t := c.now().Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
		expiresAt = &t
	}
	return &OAuthTokenSet{
		AccessToken:  tokenResp.AccessToken,
		RefreshToken: refreshToken,
		TokenType:    tokenResp.TokenType,
		ExpiresAt:    expiresAt,
		Scopes:       strings.Fields(tokenResp.Scope),
	}, nil
}

func (c *GoogleDriveClient) RevokeToken(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	revokeURL := c.RevokeURL
	if revokeURL == "" {
		revokeURL = googleDefaultRevokeURL
	}
	form := url.Values{"token": {token}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, revokeURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return nil
}

// escapeDriveQueryLiteral escapes backslashes and single quotes for Drive API
// `q` string literals to prevent query injection.
func escapeDriveQueryLiteral(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `'`, `\'`)
	return v
}

func isSupportedDriveDoc(mimeType, name string) bool {
	if mimeType == GoogleShortcutMimeType || mimeType == GoogleFolderMimeType {
		return false
	}
	if mimeType == ClassicGoogleDocMimeType {
		return true
	}
	lowerMime := strings.ToLower(strings.TrimSpace(mimeType))
	if lowerMime == "text/markdown" || lowerMime == "text/x-markdown" {
		return true
	}
	ext := strings.ToLower(path.Ext(strings.TrimSpace(name)))
	if ext == ".md" || ext == ".markdown" {
		return true
	}
	if lowerMime == "text/plain" && (ext == ".txt" || ext == ".md" || ext == ".markdown" || ext == "") {
		return true
	}
	return false
}

func (c *GoogleDriveClient) Browse(ctx context.Context, accessToken, parentID, query, cursor string) (*BrowseResult, error) {
	entries := make([]BrowseEntry, 0, 32)
	// Support explicit Shared Drives listing (including pagination with cursor)
	// and surfacing Shared Drives on root browse with no cursor/query.
	if parentID == googleDriveBrowseSharedRoot || (parentID == "" && cursor == "" && strings.TrimSpace(query) == "") {
		drivesPath := "/drive/v3/drives?pageSize=50&fields=nextPageToken,drives(id,name)"
		if parentID == googleDriveBrowseSharedRoot && cursor != "" {
			drivesPath += "&pageToken=" + url.QueryEscape(cursor)
		}
		var drivesResp struct {
			Drives        []struct{ ID, Name string } `json:"drives"`
			NextPageToken string                      `json:"nextPageToken"`
		}
		if err := c.doBearerJSON(ctx, accessToken, http.MethodGet, drivesPath, nil, &drivesResp); err != nil {
			if parentID == googleDriveBrowseSharedRoot || errors.Is(err, ErrProviderRevoked) {
				return nil, err
			}
		} else {
			for _, d := range drivesResp.Drives {
				entries = append(entries, BrowseEntry{
					ExternalID:    d.ID,
					ContainerKind: ContainerGDriveSharedDrive,
					Name:          SanitizeTitle(d.Name, "Shared Drive"),
					MimeType:      GoogleFolderMimeType,
					HasChildren:   true,
					Writable:      true,
				})
			}
			if parentID == googleDriveBrowseSharedRoot {
				return &BrowseResult{Entries: entries, NextCursor: drivesResp.NextPageToken}, nil
			}
		}
	}

	var clauses []string
	clauses = append(clauses, "trashed = false")
	clauses = append(clauses, fmt.Sprintf("mimeType != '%s'", GoogleShortcutMimeType))
	if parentID != "" && parentID != googleDriveBrowseSharedRoot {
		clauses = append(clauses, fmt.Sprintf("'%s' in parents", escapeDriveQueryLiteral(parentID)))
	} else if strings.TrimSpace(query) == "" {
		clauses = append(clauses, "'root' in parents")
	}
	if q := strings.TrimSpace(query); q != "" {
		clauses = append(clauses, fmt.Sprintf("name contains '%s'", escapeDriveQueryLiteral(q)))
	}

	params := url.Values{
		"q":                         {strings.Join(clauses, " and ")},
		"pageSize":                  {"100"},
		"corpora":                   {"allDrives"},
		"supportsAllDrives":         {"true"},
		"includeItemsFromAllDrives": {"true"},
		"fields":                    {"nextPageToken,files(id,name,mimeType,parents,webViewLink,modifiedTime,capabilities(canEdit))"},
		"orderBy":                   {"folder,name_natural"},
	}
	if cursor != "" {
		params.Set("pageToken", cursor)
	}
	var resp struct {
		Files         []gdriveFile `json:"files"`
		NextPageToken string       `json:"nextPageToken"`
	}
	if err := c.doBearerJSON(ctx, accessToken, http.MethodGet, "/drive/v3/files?"+params.Encode(), nil, &resp); err != nil {
		return nil, err
	}
	for _, f := range resp.Files {
		if f.MimeType == GoogleFolderMimeType {
			entries = append(entries, BrowseEntry{
				ExternalID:    f.ID,
				ParentID:      firstString(f.Parents),
				ContainerKind: ContainerGDriveFolder,
				Name:          SanitizeTitle(f.Name, "Untitled Folder"),
				MimeType:      f.MimeType,
				ExternalURL:   f.WebViewLink,
				HasChildren:   true,
				Writable:      f.Capabilities.CanEdit,
				ModifiedAt:    parseRFC3339Ptr(f.ModifiedTime),
			})
			continue
		}
		if !isSupportedDriveDoc(f.MimeType, f.Name) {
			continue
		}
		entries = append(entries, BrowseEntry{
			ExternalID:    f.ID,
			ParentID:      firstString(f.Parents),
			ContainerKind: ContainerGDriveFile,
			Name:          SanitizeTitle(f.Name, "Untitled Document"),
			MimeType:      f.MimeType,
			ExternalURL:   f.WebViewLink,
			HasChildren:   false,
			Writable:      f.Capabilities.CanEdit,
			ModifiedAt:    parseRFC3339Ptr(f.ModifiedTime),
		})
	}
	return &BrowseResult{Entries: entries, NextCursor: resp.NextPageToken}, nil
}

func driveDiscoveryQuery(folderID string, includeSubfolders bool) string {
	mimeParts := []string{
		fmt.Sprintf("mimeType = '%s'", ClassicGoogleDocMimeType),
		"mimeType = 'text/markdown'",
		"mimeType = 'text/x-markdown'",
		"mimeType = 'text/x-web-markdown'",
		"mimeType = 'text/plain'",
		"mimeType = 'application/octet-stream'",
	}
	if includeSubfolders {
		mimeParts = append(mimeParts, fmt.Sprintf("mimeType = '%s'", GoogleFolderMimeType))
	}
	return fmt.Sprintf("'%s' in parents and trashed = false and (%s)", escapeDriveQueryLiteral(folderID), strings.Join(mimeParts, " or "))
}

func (c *GoogleDriveClient) DiscoverBinding(ctx context.Context, accessToken string, spec BindingSpec) (*DiscoveryResult, error) {
	switch spec.ContainerKind {
	case ContainerGDriveFile:
		f, err := c.getFileMeta(ctx, accessToken, spec.ExternalContainerID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return &DiscoveryResult{}, nil
			}
			return nil, err
		}
		if f.Trashed || !isSupportedDriveDoc(f.MimeType, f.Name) {
			return &DiscoveryResult{}, nil
		}
		if f.SizeInt64() > MaxDocumentBytes {
			return nil, userErr(ErrInvalid, "DOCUMENT_TOO_LARGE", "Google Drive file exceeds the 4 MiB maximum size.")
		}
		return &DiscoveryResult{Items: []RemoteItemMeta{fileToRemoteMeta(f, "", "")}}, nil

	case ContainerGDriveFolder, ContainerGDriveSharedDrive:
		type queueItem struct {
			folderID      string
			subfolderID   string
			subfolderPath string
			depth         int
		}
		visitedFolders := map[string]struct{}{spec.ExternalContainerID: {}}
		visitedFiles := map[string]struct{}{}
		queue := []queueItem{{folderID: spec.ExternalContainerID, depth: 0}}
		var items []RemoteItemMeta
		truncated := false
		pagesFetched := 0

		for len(queue) > 0 {
			if len(items) >= maxDiscoveryItems || pagesFetched >= maxDiscoveryPages {
				truncated = true
				break
			}
			cur := queue[0]
			queue = queue[1:]

			pageToken := ""
			for {
				if len(items) >= maxDiscoveryItems || pagesFetched >= maxDiscoveryPages {
					truncated = true
					break
				}
				params := url.Values{
					"q":                         {driveDiscoveryQuery(cur.folderID, spec.IncludeSubfolders)},
					"pageSize":                  {"100"},
					"corpora":                   {"allDrives"},
					"supportsAllDrives":         {"true"},
					"includeItemsFromAllDrives": {"true"},
					"fields":                    {"nextPageToken,files(id,name,mimeType,parents,webViewLink,modifiedTime,headRevisionId,version,size,trashed,capabilities(canEdit))"},
				}
				if pageToken != "" {
					params.Set("pageToken", pageToken)
				}
				var resp struct {
					Files         []gdriveFile `json:"files"`
					NextPageToken string       `json:"nextPageToken"`
				}
				if err := c.doBearerJSON(ctx, accessToken, http.MethodGet, "/drive/v3/files?"+params.Encode(), nil, &resp); err != nil {
					return nil, err
				}
				pagesFetched++

				for _, f := range resp.Files {
					if f.Trashed || f.MimeType == GoogleShortcutMimeType {
						continue
					}
					if f.MimeType == GoogleFolderMimeType {
						if !spec.IncludeSubfolders || cur.depth+1 >= maxDiscoveryDepth {
							continue
						}
						if _, seen := visitedFolders[f.ID]; seen {
							continue
						}
						if len(visitedFolders) >= maxDiscoveryFolders {
							truncated = true
							continue
						}
						visitedFolders[f.ID] = struct{}{}
						subName := SanitizeTitle(f.Name, "Folder")
						nextPath := subName
						if cur.subfolderPath != "" {
							nextPath = cur.subfolderPath + " / " + subName
						}
						queue = append(queue, queueItem{
							folderID:      f.ID,
							subfolderID:   f.ID,
							subfolderPath: nextPath,
							depth:         cur.depth + 1,
						})
						continue
					}
					if !isSupportedDriveDoc(f.MimeType, f.Name) {
						continue
					}
					if f.SizeInt64() > MaxDocumentBytes {
						continue
					}
					if _, seen := visitedFiles[f.ID]; seen {
						continue
					}
					visitedFiles[f.ID] = struct{}{}
					items = append(items, fileToRemoteMeta(f, cur.subfolderID, cur.subfolderPath))
					if len(items) >= maxDiscoveryItems {
						truncated = true
						break
					}
				}
				if resp.NextPageToken == "" || truncated {
					if resp.NextPageToken != "" {
						truncated = true
					}
					break
				}
				pageToken = resp.NextPageToken
			}
		}
		return &DiscoveryResult{Items: items, Truncated: truncated}, nil

	default:
		return nil, userErr(ErrInvalid, "INVALID_CONTAINER_KIND", "Unsupported Google Drive container kind.")
	}
}

func (c *GoogleDriveClient) ReadItem(ctx context.Context, accessToken, externalItemID, _ string) (*RemoteDocument, error) {
	f, err := c.getFileMeta(ctx, accessToken, externalItemID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return &RemoteDocument{ExternalItemID: externalItemID, Deleted: true}, nil
		}
		return nil, err
	}
	if f.Trashed {
		return &RemoteDocument{
			ExternalItemID:  f.ID,
			Title:           SanitizeTitle(f.Name, "Untitled"),
			ExternalURL:     f.WebViewLink,
			MimeType:        f.MimeType,
			Deleted:         true,
			RemoteUpdatedAt: parseRFC3339Ptr(f.ModifiedTime),
		}, nil
	}
	if f.MimeType == GoogleShortcutMimeType || !isSupportedDriveDoc(f.MimeType, f.Name) {
		return nil, userErr(ErrInvalid, "UNSUPPORTED_FILE_TYPE", "Unsupported Google Drive file type.")
	}
	if f.SizeInt64() > MaxDocumentBytes {
		return nil, userErr(ErrInvalid, "DOCUMENT_TOO_LARGE", "Google Drive file exceeds the 4 MiB maximum size.")
	}

	var endpoint string
	if f.MimeType == ClassicGoogleDocMimeType {
		endpoint = "/drive/v3/files/" + url.PathEscape(externalItemID) + "/export?mimeType=text%2Fmarkdown"
	} else {
		endpoint = "/drive/v3/files/" + url.PathEscape(externalItemID) + "?alt=media&supportsAllDrives=true"
	}

	raw, err := c.doBearerBytes(ctx, accessToken, http.MethodGet, endpoint)
	if err != nil {
		return nil, err
	}
	canonical, sha, err := NormalizeBytes(raw)
	if err != nil {
		return nil, err
	}

	writable := f.Capabilities.CanEdit
	readOnlyReason := ""
	if !writable {
		readOnlyReason = "gdrive_no_edit_permission"
	}

	return &RemoteDocument{
		ExternalItemID:   f.ID,
		ExternalParentID: firstString(f.Parents),
		ExternalURL:      f.WebViewLink,
		MimeType:         f.MimeType,
		Title:            SanitizeTitle(f.Name, "Untitled"),
		Markdown:         canonical,
		SHA256:           sha,
		RemoteVersion:    driveRemoteVersion(f),
		RemoteUpdatedAt:  parseRFC3339Ptr(f.ModifiedTime),
		Writable:         writable,
		ReadOnlyReason:   readOnlyReason,
	}, nil
}

func (c *GoogleDriveClient) UpdateItem(ctx context.Context, accessToken string, req UpdateRemoteItemRequest) (*RemoteWriteResult, error) {
	canonical, _, err := NormalizeMarkdown(req.Markdown)
	if err != nil {
		return nil, err
	}
	title := SanitizeTitle(req.Title, "")
	prevTitle := SanitizeTitle(req.PreviousTitle, "")
	titleChanged := title != "" && title != prevTitle

	var httpReq *http.Request
	if titleChanged {
		// Atomic single-request multipart PATCH updates metadata + body together,
		// preventing partial body-only writes when a rename fails.
		body, boundary, buildErr := buildDriveMultipartBody(map[string]any{"name": title}, canonical)
		if buildErr != nil {
			return nil, buildErr
		}
		uploadPath := "/upload/drive/v3/files/" + url.PathEscape(req.ExternalItemID) + "?uploadType=multipart&supportsAllDrives=true&fields=id,name,mimeType,parents,webViewLink,modifiedTime,headRevisionId,version"
		httpReq, err = http.NewRequestWithContext(ctx, http.MethodPatch, c.apiBase()+uploadPath, body)
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "multipart/related; boundary="+boundary)
	} else {
		uploadPath := "/upload/drive/v3/files/" + url.PathEscape(req.ExternalItemID) + "?uploadType=media&supportsAllDrives=true&fields=id,name,mimeType,parents,webViewLink,modifiedTime,headRevisionId,version"
		httpReq, err = http.NewRequestWithContext(ctx, http.MethodPatch, c.apiBase()+uploadPath, strings.NewReader(canonical))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "text/markdown; charset=utf-8")
	}
	httpReq.Header.Set("Authorization", "Bearer "+accessToken)

	var updated gdriveFile
	if err := c.executeJSON(httpReq, &updated); err != nil {
		return nil, err
	}

	mime := updated.MimeType
	if mime == "" {
		mime = req.MimeType
	}
	return &RemoteWriteResult{
		ExternalItemID:           req.ExternalItemID,
		ExternalParentID:         firstString(updated.Parents),
		ExternalURL:              updated.WebViewLink,
		MimeType:                 mime,
		Title:                    SanitizeTitle(updated.Name, SanitizeTitle(title, prevTitle)),
		RemoteVersion:            driveRemoteVersion(updated),
		RemoteUpdatedAt:          parseRFC3339Ptr(updated.ModifiedTime),
		ClassicDocFidelityNotice: mime == ClassicGoogleDocMimeType,
	}, nil
}

func buildDriveMultipartBody(meta map[string]any, canonical string) (*bytes.Buffer, string, error) {
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return nil, "", err
	}
	var body bytes.Buffer
	body.Grow(len(metaBytes) + len(canonical) + 512)
	mw := multipart.NewWriter(&body)
	metaHeader := make(textproto.MIMEHeader)
	metaHeader.Set("Content-Type", "application/json; charset=UTF-8")
	part1, err := mw.CreatePart(metaHeader)
	if err != nil {
		return nil, "", err
	}
	if _, err := part1.Write(metaBytes); err != nil {
		return nil, "", err
	}

	mediaHeader := make(textproto.MIMEHeader)
	mediaHeader.Set("Content-Type", "text/markdown; charset=UTF-8")
	part2, err := mw.CreatePart(mediaHeader)
	if err != nil {
		return nil, "", err
	}
	if _, err := io.WriteString(part2, canonical); err != nil {
		return nil, "", err
	}
	if err := mw.Close(); err != nil {
		return nil, "", err
	}
	return &body, mw.Boundary(), nil
}

func (c *GoogleDriveClient) CreateItem(ctx context.Context, accessToken string, req CreateRemoteItemRequest) (*RemoteWriteResult, error) {
	canonical, _, err := NormalizeMarkdown(req.Markdown)
	if err != nil {
		return nil, err
	}
	title := SanitizeTitle(req.Title, "Untitled Script")
	targetMime := "text/markdown"
	fileName := title
	if req.DriveFormat == DriveFormatGoogleDoc {
		targetMime = ClassicGoogleDocMimeType
	} else {
		if !strings.HasSuffix(strings.ToLower(fileName), ".md") && !strings.HasSuffix(strings.ToLower(fileName), ".markdown") {
			fileName += ".md"
		}
	}

	meta := map[string]any{
		"name":     fileName,
		"mimeType": targetMime,
	}
	if req.ExternalContainerID != "" && req.ContainerKind != ContainerGDriveFile {
		meta["parents"] = []string{req.ExternalContainerID}
	}
	body, boundary, err := buildDriveMultipartBody(meta, canonical)
	if err != nil {
		return nil, err
	}

	createPath := "/upload/drive/v3/files?uploadType=multipart&supportsAllDrives=true&fields=id,name,mimeType,parents,webViewLink,modifiedTime,headRevisionId,version"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBase()+createPath, body)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+accessToken)
	httpReq.Header.Set("Content-Type", "multipart/related; boundary="+boundary)

	var created gdriveFile
	if err := c.executeJSON(httpReq, &created); err != nil {
		return nil, err
	}
	return &RemoteWriteResult{
		ExternalItemID:           created.ID,
		ExternalParentID:         firstString(created.Parents),
		ExternalURL:              created.WebViewLink,
		MimeType:                 created.MimeType,
		Title:                    SanitizeTitle(created.Name, title),
		RemoteVersion:            driveRemoteVersion(created),
		RemoteUpdatedAt:          parseRFC3339Ptr(created.ModifiedTime),
		ClassicDocFidelityNotice: created.MimeType == ClassicGoogleDocMimeType,
	}, nil
}

func (c *GoogleDriveClient) GetStartPageToken(ctx context.Context, accessToken string) (string, error) {
	var resp struct {
		StartPageToken string `json:"startPageToken"`
	}
	if err := c.doBearerJSON(ctx, accessToken, http.MethodGet, "/drive/v3/changes/startPageToken?supportsAllDrives=true", nil, &resp); err != nil {
		return "", err
	}
	return resp.StartPageToken, nil
}

func (c *GoogleDriveClient) StartWatch(ctx context.Context, accessToken, pageToken, channelID, channelToken, webhookURL string) (*WatchChannel, error) {
	expiration := c.now().Add(googleDriveWatchDuration)
	reqBody := map[string]any{
		"id":         channelID,
		"type":       "web_hook",
		"address":    webhookURL,
		"token":      channelToken,
		"expiration": strconv.FormatInt(expiration.UnixMilli(), 10),
	}
	var resp struct {
		ID         string `json:"id"`
		ResourceID string `json:"resourceId"`
		Expiration string `json:"expiration"`
	}
	path := "/drive/v3/changes/watch?pageToken=" + url.QueryEscape(pageToken) + "&supportsAllDrives=true&includeItemsFromAllDrives=true"
	if err := c.doBearerJSON(ctx, accessToken, http.MethodPost, path, reqBody, &resp); err != nil {
		return nil, err
	}
	exp := expiration
	if ms, err := strconv.ParseInt(resp.Expiration, 10, 64); err == nil && ms > 0 {
		exp = time.UnixMilli(ms).UTC()
	}
	return &WatchChannel{
		ChannelID:  resp.ID,
		ResourceID: resp.ResourceID,
		ExpiresAt:  exp,
	}, nil
}

func (c *GoogleDriveClient) StopWatch(ctx context.Context, accessToken, channelID, resourceID string) error {
	if channelID == "" || resourceID == "" {
		return nil
	}
	return c.doBearerJSON(ctx, accessToken, http.MethodPost, "/drive/v3/channels/stop", map[string]string{
		"id":         channelID,
		"resourceId": resourceID,
	}, nil)
}

func (c *GoogleDriveClient) ListChanges(ctx context.Context, accessToken, pageToken string) (*DriveChangesPage, error) {
	params := url.Values{
		"pageToken":                 {pageToken},
		"pageSize":                  {"100"},
		"supportsAllDrives":         {"true"},
		"includeItemsFromAllDrives": {"true"},
		"includeRemoved":            {"true"},
		"fields":                    {"nextPageToken,newStartPageToken,changes(fileId,removed,file(id,name,mimeType,parents,webViewLink,modifiedTime,headRevisionId,version,trashed,capabilities(canEdit)))"},
	}
	var resp struct {
		NextPageToken     string `json:"nextPageToken"`
		NewStartPageToken string `json:"newStartPageToken"`
		Changes           []struct {
			FileID  string      `json:"fileId"`
			Removed bool        `json:"removed"`
			File    *gdriveFile `json:"file"`
		} `json:"changes"`
	}
	if err := c.doBearerJSON(ctx, accessToken, http.MethodGet, "/drive/v3/changes?"+params.Encode(), nil, &resp); err != nil {
		return nil, err
	}
	out := &DriveChangesPage{
		NextPageToken:     resp.NextPageToken,
		NewStartPageToken: resp.NewStartPageToken,
		Changes:           make([]DriveChange, 0, len(resp.Changes)),
	}
	for _, ch := range resp.Changes {
		item := DriveChange{
			FileID:  ch.FileID,
			Removed: ch.Removed,
		}
		if ch.File != nil {
			item.Trashed = ch.File.Trashed
			item.Name = ch.File.Name
			item.MimeType = ch.File.MimeType
			item.Parents = ch.File.Parents
			item.WebLink = ch.File.WebViewLink
			item.CanEdit = ch.File.Capabilities.CanEdit
			item.Version = driveRemoteVersion(*ch.File)
			item.ModTime = parseRFC3339Ptr(ch.File.ModifiedTime)
		}
		out.Changes = append(out.Changes, item)
	}
	return out, nil
}

func (c *GoogleDriveClient) getFileMeta(ctx context.Context, accessToken, fileID string) (gdriveFile, error) {
	var f gdriveFile
	path := "/drive/v3/files/" + url.PathEscape(fileID) + "?supportsAllDrives=true&fields=id,name,mimeType,parents,webViewLink,modifiedTime,headRevisionId,version,size,trashed,capabilities(canEdit)"
	err := c.doBearerJSON(ctx, accessToken, http.MethodGet, path, nil, &f)
	return f, err
}

func (c *GoogleDriveClient) doFormJSON(ctx context.Context, endpoint string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return c.executeJSON(req, out)
}

func (c *GoogleDriveClient) doBearerJSON(ctx context.Context, token, method, path string, reqBody, out any) error {
	var reader io.Reader
	if reqBody != nil {
		encoded, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.apiBase()+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.executeJSON(req, out)
}

func (c *GoogleDriveClient) doBearerBytes(ctx context.Context, token, method, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.apiBase()+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: google drive request failed", ErrUnavailable)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
		return nil, mapGoogleHTTPError(resp.StatusCode, body)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxDocumentBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: google drive body read failed", ErrUnavailable)
	}
	if len(data) > MaxDocumentBytes {
		return nil, userErr(ErrInvalid, "DOCUMENT_TOO_LARGE", "Google Drive file exceeds the 4 MiB maximum size.")
	}
	return data, nil
}

func (c *GoogleDriveClient) executeJSON(req *http.Request, out any) error {
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("%w: google drive request failed", ErrUnavailable)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
		return mapGoogleHTTPError(resp.StatusCode, errBody)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		return nil
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, googleMaxJSONResponseBytes)).Decode(out)
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("decode google drive response: %w", err)
	}
	return nil
}

func mapGoogleHTTPError(status int, body []byte) error {
	lower := strings.ToLower(string(body))
	var parsed struct {
		Error struct {
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)
	reasons := make([]string, 0, len(parsed.Error.Errors))
	for _, e := range parsed.Error.Errors {
		if r := strings.ToLower(strings.TrimSpace(e.Reason)); r != "" {
			reasons = append(reasons, r)
		}
	}
	hasReason := func(targets ...string) bool {
		for _, t := range targets {
			for _, r := range reasons {
				if r == t {
					return true
				}
			}
			if strings.Contains(lower, t) {
				return true
			}
		}
		return false
	}

	switch status {
	case http.StatusUnauthorized:
		return ErrProviderRevoked
	case http.StatusForbidden:
		if hasReason("ratelimitexceeded", "userratelimitexceeded", "sharingratelimitexceeded", "dailylimitexceeded", "quotaexceeded") {
			return ErrRateLimited
		}
		if hasReason("exportsizelimitexceeded", "filenotexportable") {
			return userErr(ErrInvalid, "GDRIVE_EXPORT_UNSUPPORTED", "Google Drive cannot export this document as Markdown (file too large or unsupported).")
		}
		if hasReason("insufficientfilepermissions", "cannotmodifyrestrictedfile", "cannotmodifycontentrestriction", "cannotedit", "cannotexport", "cannotdownloadfile", "appnotauthorizedtofile", "domainpolicy", "teamdrivemembershiprequired") {
			return userErr(ErrReadOnly, "GDRIVE_READ_ONLY", "Google Drive denied access to modify or export this document.")
		}
		if hasReason("autherror", "insufficientpermissions") {
			return ErrProviderRevoked
		}
		return userErr(ErrForbidden, "GDRIVE_FORBIDDEN", "Google Drive denied access to this resource.")
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusGone:
		return ErrChangeTokenExpired
	case http.StatusTooManyRequests:
		return ErrRateLimited
	case http.StatusBadRequest:
		if strings.Contains(lower, "invalid_grant") {
			return ErrProviderRevoked
		}
		if strings.Contains(lower, "pagetoken") {
			return ErrChangeTokenExpired
		}
		return ErrInvalid
	default:
		return ErrUnavailable
	}
}

type gdriveFile struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	MimeType       string   `json:"mimeType"`
	Parents        []string `json:"parents"`
	WebViewLink    string   `json:"webViewLink"`
	ModifiedTime   string   `json:"modifiedTime"`
	HeadRevisionID string   `json:"headRevisionId"`
	Version        string   `json:"version"`
	Size           string   `json:"size"`
	Trashed        bool     `json:"trashed"`
	Capabilities   struct {
		CanEdit bool `json:"canEdit"`
	} `json:"capabilities"`
}

func (f gdriveFile) SizeInt64() int64 {
	if f.Size == "" {
		return 0
	}
	n, _ := strconv.ParseInt(f.Size, 10, 64)
	return n
}

func driveRemoteVersion(f gdriveFile) string {
	return "gdrive:rev=" + f.HeadRevisionID + ":v=" + f.Version + ":t=" + f.ModifiedTime
}

func fileToRemoteMeta(f gdriveFile, subfolderID, subfolderPath string) RemoteItemMeta {
	readOnly := ""
	if !f.Capabilities.CanEdit {
		readOnly = "gdrive_no_edit_permission"
	}
	return RemoteItemMeta{
		ExternalItemID:   f.ID,
		ExternalParentID: firstString(f.Parents),
		ExternalURL:      f.WebViewLink,
		MimeType:         f.MimeType,
		Title:            SanitizeTitle(f.Name, "Untitled"),
		Writable:         f.Capabilities.CanEdit,
		ReadOnlyReason:   readOnly,
		SubfolderID:      subfolderID,
		SubfolderPath:    subfolderPath,
		RemoteVersion:    driveRemoteVersion(f),
		RemoteUpdatedAt:  parseRFC3339Ptr(f.ModifiedTime),
	}
}

func firstString(items []string) string {
	if len(items) == 0 {
		return ""
	}
	return items[0]
}
