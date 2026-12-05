package docsync

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	notionAPIVersion       = "2026-03-11"
	notionDefaultBaseURL   = "https://api.notion.com"
	notionMaxJSONBodyBytes = 8 << 20
)

// NotionClient implements ProviderClient for the Notion API (Markdown v2).
type NotionClient struct {
	ClientID     string
	ClientSecret string
	BaseURL      string
	HTTP         *http.Client
}

// NewNotionClientFromEnvironment builds a NotionClient from env vars.
func NewNotionClientFromEnvironment() *NotionClient {
	return &NotionClient{
		ClientID:     strings.TrimSpace(os.Getenv("NOTION_CLIENT_ID")),
		ClientSecret: strings.TrimSpace(os.Getenv("NOTION_CLIENT_SECRET")),
		BaseURL:      notionDefaultBaseURL,
		HTTP:         defaultProviderHTTPClient(),
	}
}

func (c *NotionClient) Provider() Provider { return ProviderNotion }

func (c *NotionClient) Configured() bool {
	return c != nil && c.ClientID != "" && c.ClientSecret != ""
}

func (c *NotionClient) baseURL() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return notionDefaultBaseURL
}

func (c *NotionClient) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return defaultProviderHTTPClient()
}

func (c *NotionClient) AuthURL(state, redirectURI string) (string, error) {
	if !c.Configured() {
		return "", userErr(ErrUnavailable, "NOTION_NOT_CONFIGURED", "Notion integration is not configured.")
	}
	q := url.Values{
		"client_id":     {c.ClientID},
		"response_type": {"code"},
		"owner":         {"user"},
		"redirect_uri":  {redirectURI},
		"state":         {state},
	}
	return c.baseURL() + "/v1/oauth/authorize?" + q.Encode(), nil
}

func (c *NotionClient) ExchangeCode(ctx context.Context, code, redirectURI string) (*OAuthTokenSet, error) {
	if !c.Configured() {
		return nil, userErr(ErrUnavailable, "NOTION_NOT_CONFIGURED", "Notion integration is not configured.")
	}
	body := map[string]any{
		"grant_type":   "authorization_code",
		"code":         code,
		"redirect_uri": redirectURI,
	}
	var resp notionOAuthTokenResponse
	if err := c.doBasicJSON(ctx, http.MethodPost, "/v1/oauth/token", body, &resp); err != nil {
		return nil, err
	}
	if resp.AccessToken == "" || resp.WorkspaceID == "" {
		return nil, userErr(ErrInvalid, "NOTION_OAUTH_INVALID", "Notion did not return workspace credentials.")
	}
	accountID := resp.WorkspaceID
	if resp.BotID != "" {
		accountID = resp.WorkspaceID + ":" + resp.BotID
	}
	displayName := SanitizeTitle(resp.WorkspaceName, "Notion Workspace")
	return &OAuthTokenSet{
		AccessToken:              resp.AccessToken,
		RefreshToken:             resp.RefreshToken,
		TokenType:                "bearer",
		Scopes:                   []string{"read_content", "update_content", "insert_content"},
		ExternalAccountID:        accountID,
		ExternalEmailOrWorkspace: displayName,
		DisplayName:              displayName,
	}, nil
}

func (c *NotionClient) RefreshToken(ctx context.Context, refreshToken string) (*OAuthTokenSet, error) {
	if !c.Configured() || refreshToken == "" {
		return nil, ErrProviderRevoked
	}
	body := map[string]any{
		"grant_type":    "refresh_token",
		"refresh_token": refreshToken,
	}
	var resp notionOAuthTokenResponse
	if err := c.doBasicJSON(ctx, http.MethodPost, "/v1/oauth/token", body, &resp); err != nil {
		return nil, err
	}
	if resp.AccessToken == "" {
		return nil, ErrProviderRevoked
	}
	return &OAuthTokenSet{
		AccessToken:  resp.AccessToken,
		RefreshToken: resp.RefreshToken,
		TokenType:    "bearer",
		Scopes:       []string{"read_content", "update_content", "insert_content"},
	}, nil
}

func (c *NotionClient) RevokeToken(ctx context.Context, token string) error {
	if !c.Configured() || token == "" {
		return nil
	}
	return c.doBasicJSON(ctx, http.MethodPost, "/v1/oauth/revoke", map[string]any{"token": token}, nil)
}

func (c *NotionClient) Browse(ctx context.Context, accessToken, parentID, query, cursor string) (*BrowseResult, error) {
	if parentID != "" {
		return c.browseChildren(ctx, accessToken, parentID, cursor)
	}
	reqBody := map[string]any{"page_size": 50}
	if strings.TrimSpace(query) != "" {
		reqBody["query"] = strings.TrimSpace(query)
	}
	if cursor != "" {
		reqBody["start_cursor"] = cursor
	}
	var resp struct {
		Results    []notionObject `json:"results"`
		NextCursor string         `json:"next_cursor"`
		HasMore    bool           `json:"has_more"`
	}
	if err := c.doBearerJSON(ctx, accessToken, http.MethodPost, "/v1/search", reqBody, &resp); err != nil {
		return nil, err
	}
	entries := make([]BrowseEntry, 0, len(resp.Results))
	for _, obj := range resp.Results {
		if obj.Archived || obj.InTrash {
			continue
		}
		var kind ContainerKind
		switch obj.Object {
		case "data_source", "database":
			kind = ContainerNotionDatabase
		case "page":
			kind = ContainerNotionPage
		default:
			continue
		}
		entries = append(entries, BrowseEntry{
			ExternalID:    obj.ID,
			ParentID:      obj.Parent.ID(),
			ContainerKind: kind,
			Name:          SanitizeTitle(obj.ExtractTitle(), "Untitled"),
			MimeType:      "text/markdown",
			ExternalURL:   obj.URL,
			HasChildren:   kind == ContainerNotionDatabase || obj.Object == "page",
			Writable:      !obj.Archived && !obj.InTrash,
			ModifiedAt:    parseRFC3339Ptr(obj.LastEditedTime),
		})
	}
	next := ""
	if resp.HasMore {
		next = resp.NextCursor
	}
	return &BrowseResult{Entries: entries, NextCursor: next}, nil
}

func (c *NotionClient) browseChildren(ctx context.Context, accessToken, parentID, cursor string) (*BrowseResult, error) {
	path := "/v1/blocks/" + url.PathEscape(parentID) + "/children?page_size=50"
	if cursor != "" {
		path += "&start_cursor=" + url.QueryEscape(cursor)
	}
	var resp struct {
		Results    []notionBlock `json:"results"`
		NextCursor string        `json:"next_cursor"`
		HasMore    bool          `json:"has_more"`
	}
	if err := c.doBearerJSON(ctx, accessToken, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	entries := make([]BrowseEntry, 0, len(resp.Results))
	for _, blk := range resp.Results {
		if blk.Archived || blk.InTrash {
			continue
		}
		switch blk.Type {
		case "child_page":
			entries = append(entries, BrowseEntry{
				ExternalID:    blk.ID,
				ParentID:      parentID,
				ContainerKind: ContainerNotionPage,
				Name:          SanitizeTitle(blk.ChildPage.Title, "Untitled Page"),
				MimeType:      "text/markdown",
				HasChildren:   blk.HasChildren,
				Writable:      true,
				ModifiedAt:    parseRFC3339Ptr(blk.LastEditedTime),
			})
		case "child_database":
			entries = append(entries, BrowseEntry{
				ExternalID:    blk.ID,
				ParentID:      parentID,
				ContainerKind: ContainerNotionDatabase,
				Name:          SanitizeTitle(blk.ChildDatabase.Title, "Untitled Database"),
				MimeType:      "text/markdown",
				HasChildren:   true,
				Writable:      true,
				ModifiedAt:    parseRFC3339Ptr(blk.LastEditedTime),
			})
		}
	}
	next := ""
	if resp.HasMore {
		next = resp.NextCursor
	}
	return &BrowseResult{Entries: entries, NextCursor: next}, nil
}

type notionDiscoveryState struct {
	visited   map[string]struct{}
	items     []RemoteItemMeta
	pages     int
	folders   int
	truncated bool
}

func (c *NotionClient) DiscoverBinding(ctx context.Context, accessToken string, spec BindingSpec) (*DiscoveryResult, error) {
	st := &notionDiscoveryState{
		visited: map[string]struct{}{},
	}

	switch spec.ContainerKind {
	case ContainerNotionDatabase:
		if err := c.discoverDatabase(ctx, accessToken, spec.ExternalContainerID, "", "", st); err != nil {
			return nil, err
		}
		return &DiscoveryResult{Items: st.items, Truncated: st.truncated}, nil

	case ContainerNotionPage:
		// Include the bound page itself.
		page, err := c.getPageMeta(ctx, accessToken, spec.ExternalContainerID)
		if err != nil {
			return nil, err
		}
		if !page.Archived && !page.InTrash {
			st.visited[page.ID] = struct{}{}
			st.items = append(st.items, RemoteItemMeta{
				ExternalItemID:   page.ID,
				ExternalParentID: page.Parent.ID(),
				ExternalURL:      page.URL,
				MimeType:         "text/markdown",
				Title:            SanitizeTitle(page.ExtractTitle(), SanitizeTitle(spec.DisplayName, "Untitled Page")),
				Writable:         !page.IsLocked,
				RemoteVersion:    page.LastEditedTime,
				RemoteUpdatedAt:  parseRFC3339Ptr(page.LastEditedTime),
			})
		}
		if spec.IncludeSubfolders {
			if err := c.discoverChildPages(ctx, accessToken, spec.ExternalContainerID, "", 0, st); err != nil {
				return nil, err
			}
		}
		return &DiscoveryResult{Items: st.items, Truncated: st.truncated}, nil

	default:
		return nil, userErr(ErrInvalid, "INVALID_CONTAINER_KIND", "Unsupported Notion container kind.")
	}
}

func (c *NotionClient) discoverDatabase(ctx context.Context, accessToken, databaseID, subfolderID, subfolderPath string, st *notionDiscoveryState) error {
	cursor := ""
	for {
		if len(st.items) >= maxDiscoveryItems || st.pages >= maxDiscoveryPages {
			st.truncated = true
			return nil
		}
		reqBody := map[string]any{"page_size": 100}
		if cursor != "" {
			reqBody["start_cursor"] = cursor
		}
		var resp struct {
			Results    []notionObject `json:"results"`
			NextCursor string         `json:"next_cursor"`
			HasMore    bool           `json:"has_more"`
		}
		// Notion 2026-03-11 queries data sources via /v1/data_sources/{id}/query;
		// fall back to /v1/databases/{id}/query only on 404 for legacy database IDs.
		err := c.doBearerJSON(ctx, accessToken, http.MethodPost, "/v1/data_sources/"+url.PathEscape(databaseID)+"/query", reqBody, &resp)
		if err != nil && errors.Is(err, ErrNotFound) {
			err = c.doBearerJSON(ctx, accessToken, http.MethodPost, "/v1/databases/"+url.PathEscape(databaseID)+"/query", reqBody, &resp)
		}
		if err != nil {
			return err
		}
		st.pages++
		for _, obj := range resp.Results {
			if obj.Archived || obj.InTrash || obj.Object != "page" {
				continue
			}
			if _, seen := st.visited[obj.ID]; seen {
				continue
			}
			st.visited[obj.ID] = struct{}{}
			st.items = append(st.items, RemoteItemMeta{
				ExternalItemID:   obj.ID,
				ExternalParentID: databaseID,
				ExternalURL:      obj.URL,
				MimeType:         "text/markdown",
				Title:            SanitizeTitle(obj.ExtractTitle(), "Untitled"),
				Writable:         !obj.IsLocked,
				SubfolderID:      subfolderID,
				SubfolderPath:    subfolderPath,
				RemoteVersion:    obj.LastEditedTime,
				RemoteUpdatedAt:  parseRFC3339Ptr(obj.LastEditedTime),
			})
			if len(st.items) >= maxDiscoveryItems {
				st.truncated = true
				return nil
			}
		}
		if !resp.HasMore || resp.NextCursor == "" {
			break
		}
		cursor = resp.NextCursor
	}
	return nil
}

func (c *NotionClient) discoverChildPages(ctx context.Context, accessToken, parentID, parentPath string, depth int, st *notionDiscoveryState) error {
	if depth >= maxDiscoveryDepth || len(st.items) >= maxDiscoveryItems || st.pages >= maxDiscoveryPages {
		if len(st.items) >= maxDiscoveryItems || st.pages >= maxDiscoveryPages {
			st.truncated = true
		}
		return nil
	}
	st.folders++
	if st.folders > maxDiscoveryFolders {
		st.truncated = true
		return nil
	}

	cursor := ""
	for {
		if len(st.items) >= maxDiscoveryItems || st.pages >= maxDiscoveryPages {
			st.truncated = true
			return nil
		}
		path := "/v1/blocks/" + url.PathEscape(parentID) + "/children?page_size=100"
		if cursor != "" {
			path += "&start_cursor=" + url.QueryEscape(cursor)
		}
		var resp struct {
			Results    []notionBlock `json:"results"`
			NextCursor string        `json:"next_cursor"`
			HasMore    bool          `json:"has_more"`
		}
		if err := c.doBearerJSON(ctx, accessToken, http.MethodGet, path, nil, &resp); err != nil {
			return err
		}
		st.pages++
		for _, blk := range resp.Results {
			if blk.Archived || blk.InTrash {
				continue
			}
			switch blk.Type {
			case "child_page":
				if _, seen := st.visited[blk.ID]; seen {
					continue
				}
				st.visited[blk.ID] = struct{}{}
				title := SanitizeTitle(blk.ChildPage.Title, "Untitled Page")
				st.items = append(st.items, RemoteItemMeta{
					ExternalItemID:   blk.ID,
					ExternalParentID: parentID,
					MimeType:         "text/markdown",
					Title:            title,
					Writable:         true,
					SubfolderID:      parentID,
					SubfolderPath:    parentPath,
					RemoteVersion:    blk.LastEditedTime,
					RemoteUpdatedAt:  parseRFC3339Ptr(blk.LastEditedTime),
				})
				if len(st.items) >= maxDiscoveryItems {
					st.truncated = true
					return nil
				}
				if blk.HasChildren {
					nextPath := title
					if parentPath != "" {
						nextPath = parentPath + " / " + title
					}
					if err := c.discoverChildPages(ctx, accessToken, blk.ID, nextPath, depth+1, st); err != nil {
						return err
					}
				}
			case "child_database":
				if _, seen := st.visited["db:"+blk.ID]; seen {
					continue
				}
				st.visited["db:"+blk.ID] = struct{}{}
				dbTitle := SanitizeTitle(blk.ChildDatabase.Title, "Database")
				nextPath := dbTitle
				if parentPath != "" {
					nextPath = parentPath + " / " + dbTitle
				}
				if err := c.discoverDatabase(ctx, accessToken, blk.ID, blk.ID, nextPath, st); err != nil {
					return err
				}
			}
		}
		if !resp.HasMore || resp.NextCursor == "" {
			break
		}
		cursor = resp.NextCursor
	}
	return nil
}

func (c *NotionClient) getPageMeta(ctx context.Context, accessToken, pageID string) (*notionObject, error) {
	var page notionObject
	if err := c.doBearerJSON(ctx, accessToken, http.MethodGet, "/v1/pages/"+url.PathEscape(pageID), nil, &page); err != nil {
		return nil, err
	}
	return &page, nil
}

func (c *NotionClient) resolveDatabaseTitleProperty(ctx context.Context, accessToken, databaseID string) string {
	var ds struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
	}
	err := c.doBearerJSON(ctx, accessToken, http.MethodGet, "/v1/data_sources/"+url.PathEscape(databaseID), nil, &ds)
	if err != nil && errors.Is(err, ErrNotFound) {
		err = c.doBearerJSON(ctx, accessToken, http.MethodGet, "/v1/databases/"+url.PathEscape(databaseID), nil, &ds)
	}
	if err == nil {
		for k, prop := range ds.Properties {
			if prop.Type == "title" {
				return k
			}
		}
	}
	return "title"
}

func (c *NotionClient) ReadItem(ctx context.Context, accessToken, externalItemID, _ string) (*RemoteDocument, error) {
	page, err := c.getPageMeta(ctx, accessToken, externalItemID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return &RemoteDocument{ExternalItemID: externalItemID, Deleted: true}, nil
		}
		return nil, err
	}
	if page.Archived || page.InTrash {
		return &RemoteDocument{
			ExternalItemID:  page.ID,
			Title:           SanitizeTitle(page.ExtractTitle(), "Untitled"),
			ExternalURL:     page.URL,
			MimeType:        "text/markdown",
			Deleted:         true,
			RemoteUpdatedAt: parseRFC3339Ptr(page.LastEditedTime),
		}, nil
	}

	var mdResp struct {
		Markdown        string   `json:"markdown"`
		Truncated       bool     `json:"truncated"`
		UnknownBlockIDs []string `json:"unknown_block_ids"`
		IsLocked        bool     `json:"is_locked"`
	}
	path := "/v1/pages/" + url.PathEscape(externalItemID) + "/markdown?markdown_version=v2"
	if err := c.doBearerJSON(ctx, accessToken, http.MethodGet, path, nil, &mdResp); err != nil {
		return nil, err
	}

	canonical, sha, err := NormalizeMarkdown(mdResp.Markdown)
	if err != nil {
		return nil, err
	}

	writable := true
	readOnlyReason := ""
	if mdResp.Truncated || len(mdResp.UnknownBlockIDs) > 0 || strings.Contains(canonical, "<unknown") {
		writable = false
		readOnlyReason = "notion_truncated_or_unknown_blocks"
	} else if mdResp.IsLocked || page.IsLocked {
		writable = false
		readOnlyReason = "notion_page_locked"
	}

	version := notionRemoteVersion(page.LastEditedTime, sha)
	return &RemoteDocument{
		ExternalItemID:   page.ID,
		ExternalParentID: page.Parent.ID(),
		ExternalURL:      page.URL,
		MimeType:         "text/markdown",
		Title:            SanitizeTitle(page.ExtractTitle(), "Untitled"),
		TitlePropertyKey: page.TitlePropertyKey(),
		Markdown:         canonical,
		SHA256:           sha,
		RemoteVersion:    version,
		RemoteUpdatedAt:  parseRFC3339Ptr(page.LastEditedTime),
		Writable:         writable,
		ReadOnlyReason:   readOnlyReason,
	}, nil
}

func (c *NotionClient) UpdateItem(ctx context.Context, accessToken string, req UpdateRemoteItemRequest) (*RemoteWriteResult, error) {
	canonical, sha, err := NormalizeMarkdown(req.Markdown)
	if err != nil {
		return nil, err
	}

	// Blueprint guardrail: ALWAYS keep allow_deleting_content: false so nested
	// child pages or child databases can never be wiped by a write-back.
	// Execute synchronously (allow_async omitted) so follow-up reads never observe stale blocks.
	patchBody := map[string]any{
		"type": "replace_content",
		"replace_content": map[string]any{
			"new_str":                canonical,
			"allow_deleting_content": false,
		},
	}
	var patchResp struct {
		ID             string `json:"id"`
		LastEditedTime string `json:"last_edited_time"`
	}
	if err := c.doBearerJSON(ctx, accessToken, http.MethodPatch, "/v1/pages/"+url.PathEscape(req.ExternalItemID)+"/markdown", patchBody, &patchResp); err != nil {
		var apiErr *notionAPIError
		if errors.As(err, &apiErr) && (strings.Contains(strings.ToLower(apiErr.Message), "deleting") || strings.Contains(strings.ToLower(apiErr.Message), "child_page") || strings.Contains(strings.ToLower(apiErr.Message), "read_only") || apiErr.Code == "restricted_resource") {
			return nil, userErr(ErrReadOnly, "NOTION_WRITE_PROTECTED", "Notion prevented overwriting nested child pages or read-only content.")
		}
		return nil, err
	}

	lastEdited := patchResp.LastEditedTime
	title := SanitizeTitle(req.Title, "Untitled")
	prevTitle := SanitizeTitle(req.PreviousTitle, "Untitled")
	if title != "" && title != prevTitle {
		titleKey := strings.TrimSpace(req.TitlePropertyKey)
		if titleKey == "" {
			if page, pErr := c.getPageMeta(ctx, accessToken, req.ExternalItemID); pErr == nil {
				titleKey = page.TitlePropertyKey()
			}
		}
		if titleKey == "" {
			titleKey = "title"
		}
		titleBody := map[string]any{
			"properties": map[string]any{
				titleKey: map[string]any{
					"title": []map[string]any{
						{"type": "text", "text": map[string]string{"content": title}},
					},
				},
			},
		}
		var pageResp notionObject
		if err := c.doBearerJSON(ctx, accessToken, http.MethodPatch, "/v1/pages/"+url.PathEscape(req.ExternalItemID), titleBody, &pageResp); err != nil {
			return nil, err
		}
		if pageResp.LastEditedTime != "" {
			lastEdited = pageResp.LastEditedTime
		}
	}

	if lastEdited == "" {
		if page, err := c.getPageMeta(ctx, accessToken, req.ExternalItemID); err == nil {
			lastEdited = page.LastEditedTime
		}
	}
	if lastEdited == "" {
		lastEdited = time.Now().UTC().Format(time.RFC3339Nano)
	}

	return &RemoteWriteResult{
		ExternalItemID:  req.ExternalItemID,
		MimeType:        "text/markdown",
		Title:           title,
		RemoteVersion:   notionRemoteVersion(lastEdited, sha),
		RemoteUpdatedAt: parseRFC3339Ptr(lastEdited),
	}, nil
}

func (c *NotionClient) CreateItem(ctx context.Context, accessToken string, req CreateRemoteItemRequest) (*RemoteWriteResult, error) {
	canonical, sha, err := NormalizeMarkdown(req.Markdown)
	if err != nil {
		return nil, err
	}
	title := SanitizeTitle(req.Title, "Untitled Script")

	parent := map[string]any{}
	titleKey := "title"
	switch req.ContainerKind {
	case ContainerNotionDatabase:
		parent["data_source_id"] = req.ExternalContainerID
		titleKey = c.resolveDatabaseTitleProperty(ctx, accessToken, req.ExternalContainerID)
	case ContainerNotionPage:
		parent["page_id"] = req.ExternalContainerID
	default:
		return nil, userErr(ErrInvalid, "INVALID_CONTAINER_KIND", "Unsupported Notion container for page creation.")
	}

	createBody := map[string]any{
		"parent": parent,
		"properties": map[string]any{
			titleKey: map[string]any{
				"title": []map[string]any{
					{"type": "text", "text": map[string]string{"content": title}},
				},
			},
		},
		"markdown": canonical,
	}
	var created notionObject
	err = c.doBearerJSON(ctx, accessToken, http.MethodPost, "/v1/pages", createBody, &created)
	// Fallback to legacy database_id parent if workspace expects database_id.
	if err != nil && req.ContainerKind == ContainerNotionDatabase && errors.Is(err, ErrInvalid) {
		createBody["parent"] = map[string]any{"database_id": req.ExternalContainerID}
		err = c.doBearerJSON(ctx, accessToken, http.MethodPost, "/v1/pages", createBody, &created)
	}
	if err != nil {
		return nil, err
	}
	lastEdited := created.LastEditedTime
	if lastEdited == "" {
		lastEdited = time.Now().UTC().Format(time.RFC3339Nano)
	}
	return &RemoteWriteResult{
		ExternalItemID:   created.ID,
		ExternalParentID: req.ExternalContainerID,
		ExternalURL:      created.URL,
		MimeType:         "text/markdown",
		Title:            title,
		RemoteVersion:    notionRemoteVersion(lastEdited, sha),
		RemoteUpdatedAt:  parseRFC3339Ptr(lastEdited),
	}, nil
}

func notionRemoteVersion(lastEditedTime, sha string) string {
	return "notion:" + lastEditedTime + ":" + sha
}

type notionAPIError struct {
	Status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *notionAPIError) Error() string {
	return fmt.Sprintf("notion api error %d (%s)", e.Status, e.Code)
}

func (e *notionAPIError) Unwrap() error {
	switch e.Status {
	case http.StatusUnauthorized:
		return ErrProviderRevoked
	case http.StatusForbidden:
		if e.Code == "restricted_resource" {
			return ErrReadOnly
		}
		return ErrProviderRevoked
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusTooManyRequests:
		return ErrRateLimited
	case http.StatusBadRequest:
		return ErrInvalid
	default:
		return ErrUnavailable
	}
}

func (c *NotionClient) doBasicJSON(ctx context.Context, method, path string, reqBody, out any) error {
	auth := base64.StdEncoding.EncodeToString([]byte(c.ClientID + ":" + c.ClientSecret))
	return c.doJSON(ctx, "Basic "+auth, method, path, reqBody, out)
}

func (c *NotionClient) doBearerJSON(ctx context.Context, token, method, path string, reqBody, out any) error {
	return c.doJSON(ctx, "Bearer "+token, method, path, reqBody, out)
}

func (c *NotionClient) doJSON(ctx context.Context, authHeader, method, path string, reqBody, out any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		encoded, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL()+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", authHeader)
	req.Header.Set("Notion-Version", notionAPIVersion)
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("%w: notion request failed", ErrUnavailable)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errData, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
		apiErr := &notionAPIError{Status: resp.StatusCode}
		_ = json.Unmarshal(errData, apiErr)
		return apiErr
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
		return nil
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, notionMaxJSONBodyBytes)).Decode(out)
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("decode notion response: %w", err)
	}
	return nil
}

type notionOAuthTokenResponse struct {
	AccessToken   string `json:"access_token"`
	RefreshToken  string `json:"refresh_token"`
	BotID         string `json:"bot_id"`
	WorkspaceID   string `json:"workspace_id"`
	WorkspaceName string `json:"workspace_name"`
}

type notionParent struct {
	Type         string `json:"type"`
	PageID       string `json:"page_id"`
	DatabaseID   string `json:"database_id"`
	DataSourceID string `json:"data_source_id"`
	BlockID      string `json:"block_id"`
}

func (p notionParent) ID() string {
	switch p.Type {
	case "data_source_id":
		return p.DataSourceID
	case "database_id":
		return p.DatabaseID
	case "page_id":
		return p.PageID
	case "block_id":
		return p.BlockID
	default:
		if p.DataSourceID != "" {
			return p.DataSourceID
		}
		if p.DatabaseID != "" {
			return p.DatabaseID
		}
		return p.PageID
	}
}

type notionRichText struct {
	PlainText string `json:"plain_text"`
}

type notionProperty struct {
	Type  string           `json:"type"`
	Title []notionRichText `json:"title"`
}

type notionObject struct {
	Object         string                    `json:"object"`
	ID             string                    `json:"id"`
	URL            string                    `json:"url"`
	Archived       bool                      `json:"archived"`
	InTrash        bool                      `json:"in_trash"`
	IsLocked       bool                      `json:"is_locked"`
	LastEditedTime string                    `json:"last_edited_time"`
	Parent         notionParent              `json:"parent"`
	Title          []notionRichText          `json:"title"`
	Properties     map[string]notionProperty `json:"properties"`
}

func (o notionObject) TitlePropertyKey() string {
	for k, prop := range o.Properties {
		if prop.Type == "title" || len(prop.Title) > 0 {
			return k
		}
	}
	return "title"
}

func (o notionObject) ExtractTitle() string {
	if len(o.Title) > 0 {
		var b strings.Builder
		for _, rt := range o.Title {
			b.WriteString(rt.PlainText)
		}
		if s := strings.TrimSpace(b.String()); s != "" {
			return s
		}
	}
	for _, prop := range o.Properties {
		if prop.Type == "title" || len(prop.Title) > 0 {
			var b strings.Builder
			for _, rt := range prop.Title {
				b.WriteString(rt.PlainText)
			}
			if s := strings.TrimSpace(b.String()); s != "" {
				return s
			}
		}
	}
	return ""
}

type notionBlock struct {
	ID             string `json:"id"`
	Type           string `json:"type"`
	HasChildren    bool   `json:"has_children"`
	Archived       bool   `json:"archived"`
	InTrash        bool   `json:"in_trash"`
	LastEditedTime string `json:"last_edited_time"`
	ChildPage      struct {
		Title string `json:"title"`
	} `json:"child_page"`
	ChildDatabase struct {
		Title string `json:"title"`
	} `json:"child_database"`
}

func parseRFC3339Ptr(raw string) *time.Time {
	if raw == "" {
		return nil
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		u := t.UTC()
		return &u
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		u := t.UTC()
		return &u
	}
	return nil
}
