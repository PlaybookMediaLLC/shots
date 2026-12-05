package docsync_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/crypto/envelope"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/docsync"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/platformmigrations"
	"github.com/golang-jwt/jwt/v5"
	"github.com/lucsky/cuid"
)

// memoryObjectStore implements docsync.ObjectStore for deterministic R2
// overflow and deletion-ledger verification.
type memoryObjectStore struct {
	mu            sync.Mutex
	objects       map[string][]byte
	deleted       []string
	putCalls      int
	failPutOnCall int
}

func newMemoryObjectStore() *memoryObjectStore {
	return &memoryObjectStore{objects: map[string][]byte{}}
}

func (m *memoryObjectStore) Put(_ context.Context, key, _ string, body io.Reader) error {
	raw, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.putCalls++
	if m.failPutOnCall > 0 && m.putCalls == m.failPutOnCall {
		return fmt.Errorf("injected R2 Put failure on call %d", m.putCalls)
	}
	m.objects[key] = raw
	return nil
}

func (m *memoryObjectStore) Read(_ context.Context, key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.objects[key]
	if !ok {
		return nil, fmt.Errorf("missing object %s", key)
	}
	return append([]byte(nil), raw...), nil
}

func (m *memoryObjectStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, key)
	m.deleted = append(m.deleted, key)
	return nil
}

func (m *memoryObjectStore) SignDownloadFor(_ context.Context, key string, _ time.Duration) (string, error) {
	return "https://r2.test.local/signed/" + url.PathEscape(key), nil
}

func (m *memoryObjectStore) hasKey(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.objects[key]
	return ok
}

func (m *memoryObjectStore) hasLedgerEntry() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.objects {
		if strings.HasPrefix(k, "deletion-ledger/") {
			return true
		}
	}
	return false
}

func (m *memoryObjectStore) hasPrefix(prefix string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.objects {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

// fakeNotionServer emulates Notion's 2026-03-11 OAuth, search, data_sources,
// blocks/children, pages/markdown v2 read & PATCH, and page creation APIs.
type fakeNotionServer struct {
	mu                     sync.Mutex
	server                 *httptest.Server
	pages                  map[string]*fakeNotionPage
	databases              map[string][]string // dbID -> pageIDs
	dbTitleKey             map[string]string   // dbID -> title property name (default "title")
	children               map[string][]string // parentPageID -> childPageIDs
	revokedTokens          []string
	lastPatchAllowDeleting *bool
	lastPatchAllowAsync    *bool
	rejectAccessTokens     map[string]bool
	failRefresh            bool
	normalizeBullets       bool
	nextSeq                int
}

type fakeNotionPage struct {
	ID               string
	Title            string
	TitlePropertyKey string
	Markdown         string
	LastEditedTime   string
	URL              string
	ParentID         string
	Archived         bool
	Truncated        bool
}

func newFakeNotionServer() *fakeNotionServer {
	f := &fakeNotionServer{
		pages:              map[string]*fakeNotionPage{},
		databases:          map[string][]string{},
		dbTitleKey:         map[string]string{},
		children:           map[string][]string{},
		rejectAccessTokens: map[string]bool{},
		nextSeq:            1,
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeNotionServer) Close() { f.server.Close() }

func (f *fakeNotionServer) setPage(id, parentID, title, md string, truncated bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextSeq++
	propKey := f.dbTitleKey[parentID]
	if propKey == "" {
		propKey = "title"
	}
	f.pages[id] = &fakeNotionPage{
		ID:               id,
		ParentID:         parentID,
		Title:            title,
		TitlePropertyKey: propKey,
		Markdown:         md,
		LastEditedTime:   fmt.Sprintf("2026-12-05T10:%02d:00Z", f.nextSeq%60),
		URL:              "https://notion.so/" + id,
		Truncated:        truncated,
	}
}

func (f *fakeNotionServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.URL.Path == "/v1/oauth/token" && r.Method == http.MethodPost {
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req["grant_type"] == "refresh_token" {
			if f.failRefresh {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "ntn_refreshed_access",
				"refresh_token": "ntn_refreshed_refresh",
				"workspace_id":  "ws-notion-1",
			})
			return
		}
		wsID := "ws-notion-1"
		wsName := "Creator Scripts"
		if req["code"] == "notion-code-2" {
			wsID = "ws-notion-2"
			wsName = "Second Workspace"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":   "ntn_access_" + wsID,
			"refresh_token":  "ntn_refresh_" + wsID,
			"bot_id":         "bot_" + wsID,
			"workspace_id":   wsID,
			"workspace_name": wsName,
		})
		return
	}
	if r.URL.Path == "/v1/oauth/revoke" && r.Method == http.MethodPost {
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.revokedTokens = append(f.revokedTokens, req["token"])
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Header.Get("Notion-Version") != "2026-03-11" {
		http.Error(w, `{"code":"invalid_request","message":"missing Notion-Version"}`, http.StatusBadRequest)
		return
	}
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if f.rejectAccessTokens[tok] {
		http.Error(w, `{"code":"unauthorized","message":"token revoked"}`, http.StatusUnauthorized)
		return
	}

	pageProps := func(p *fakeNotionPage) map[string]any {
		key := p.TitlePropertyKey
		if key == "" {
			key = "title"
		}
		return map[string]any{
			key: map[string]any{"type": "title", "title": []map[string]string{{"plain_text": p.Title}}},
		}
	}

	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/search":
		results := []map[string]any{}
		for dbID := range f.databases {
			results = append(results, map[string]any{
				"object":           "data_source",
				"id":               dbID,
				"url":              "https://notion.so/" + dbID,
				"last_edited_time": "2026-12-05T09:00:00Z",
				"title":            []map[string]string{{"plain_text": "YouTube Scripts DB"}},
			})
		}
		for _, p := range f.pages {
			results = append(results, map[string]any{
				"object":           "page",
				"id":               p.ID,
				"url":              p.URL,
				"last_edited_time": p.LastEditedTime,
				"archived":         p.Archived,
				"properties":       pageProps(p),
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results, "has_more": false})

	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/data_sources/") && !strings.HasSuffix(r.URL.Path, "/query"):
		dbID := strings.TrimPrefix(r.URL.Path, "/v1/data_sources/")
		key := f.dbTitleKey[dbID]
		if key == "" {
			key = "title"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": dbID,
			"properties": map[string]any{
				key: map[string]any{"type": "title"},
			},
		})

	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/data_sources/") && strings.HasSuffix(r.URL.Path, "/query"):
		dbID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/data_sources/"), "/query")
		results := []map[string]any{}
		for _, pageID := range f.databases[dbID] {
			if p, ok := f.pages[pageID]; ok && !p.Archived {
				results = append(results, map[string]any{
					"object":           "page",
					"id":               p.ID,
					"url":              p.URL,
					"last_edited_time": p.LastEditedTime,
					"properties":       pageProps(p),
				})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results, "has_more": false})

	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/blocks/") && strings.HasSuffix(r.URL.Path, "/children"):
		parentID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/blocks/"), "/children")
		results := []map[string]any{}
		for _, childID := range f.children[parentID] {
			if p, ok := f.pages[childID]; ok && !p.Archived {
				results = append(results, map[string]any{
					"id":               p.ID,
					"type":             "child_page",
					"has_children":     len(f.children[p.ID]) > 0,
					"last_edited_time": p.LastEditedTime,
					"child_page":       map[string]string{"title": p.Title},
				})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results, "has_more": false})

	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/pages/") && strings.HasSuffix(r.URL.Path, "/markdown"):
		pageID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/pages/"), "/markdown")
		p, ok := f.pages[pageID]
		if !ok {
			http.Error(w, `{"code":"object_not_found"}`, http.StatusNotFound)
			return
		}
		md := p.Markdown
		if f.normalizeBullets {
			md = normalizeFakeBullets(md)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"markdown":  md,
			"truncated": p.Truncated,
		})

	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/v1/pages/") && strings.HasSuffix(r.URL.Path, "/markdown"):
		pageID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/pages/"), "/markdown")
		p, ok := f.pages[pageID]
		if !ok {
			http.Error(w, `{"code":"object_not_found"}`, http.StatusNotFound)
			return
		}
		var body struct {
			Type           string `json:"type"`
			ReplaceContent struct {
				NewStr               string `json:"new_str"`
				AllowDeletingContent bool   `json:"allow_deleting_content"`
				AllowAsync           bool   `json:"allow_async"`
			} `json:"replace_content"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		allowDel := body.ReplaceContent.AllowDeletingContent
		allowAsync := body.ReplaceContent.AllowAsync
		f.lastPatchAllowDeleting = &allowDel
		f.lastPatchAllowAsync = &allowAsync
		p.Markdown = body.ReplaceContent.NewStr
		f.nextSeq++
		p.LastEditedTime = fmt.Sprintf("2026-12-05T11:%02d:00Z", f.nextSeq%60)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":               p.ID,
			"last_edited_time": p.LastEditedTime,
		})

	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/pages/"):
		pageID := strings.TrimPrefix(r.URL.Path, "/v1/pages/")
		p, ok := f.pages[pageID]
		if !ok {
			http.Error(w, `{"code":"object_not_found"}`, http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object":           "page",
			"id":               p.ID,
			"url":              p.URL,
			"archived":         p.Archived,
			"last_edited_time": p.LastEditedTime,
			"parent":           map[string]string{"type": "page_id", "page_id": p.ParentID},
			"properties":       pageProps(p),
		})

	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/v1/pages/"):
		pageID := strings.TrimPrefix(r.URL.Path, "/v1/pages/")
		p, ok := f.pages[pageID]
		if !ok {
			http.Error(w, `{"code":"object_not_found"}`, http.StatusNotFound)
			return
		}
		var body struct {
			Properties map[string]struct {
				Title []struct {
					Text struct {
						Content string `json:"content"`
					} `json:"text"`
				} `json:"title"`
			} `json:"properties"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		wantKey := p.TitlePropertyKey
		if wantKey == "" {
			wantKey = "title"
		}
		if prop, ok := body.Properties[wantKey]; ok && len(prop.Title) > 0 {
			p.Title = prop.Title[0].Text.Content
		} else {
			http.Error(w, `{"code":"validation_error","message":"wrong title property key"}`, http.StatusBadRequest)
			return
		}
		f.nextSeq++
		p.LastEditedTime = fmt.Sprintf("2026-12-05T11:%02d:30Z", f.nextSeq%60)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": p.ID, "last_edited_time": p.LastEditedTime})

	case r.Method == http.MethodPost && r.URL.Path == "/v1/pages":
		var body struct {
			Parent     map[string]string `json:"parent"`
			Markdown   string            `json:"markdown"`
			Properties map[string]struct {
				Title []struct {
					Text struct {
						Content string `json:"content"`
					} `json:"text"`
				} `json:"title"`
			} `json:"properties"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		parentID := body.Parent["data_source_id"]
		if parentID == "" {
			parentID = body.Parent["page_id"]
		}
		wantKey := f.dbTitleKey[parentID]
		if wantKey == "" {
			wantKey = "title"
		}
		prop, ok := body.Properties[wantKey]
		if !ok || len(prop.Title) == 0 {
			http.Error(w, `{"code":"validation_error","message":"missing expected title property key"}`, http.StatusBadRequest)
			return
		}
		f.nextSeq++
		newID := fmt.Sprintf("notion-created-%d", f.nextSeq)
		p := &fakeNotionPage{
			ID:               newID,
			ParentID:         parentID,
			Title:            prop.Title[0].Text.Content,
			TitlePropertyKey: wantKey,
			Markdown:         body.Markdown,
			LastEditedTime:   fmt.Sprintf("2026-12-05T12:%02d:00Z", f.nextSeq%60),
			URL:              "https://notion.so/" + newID,
		}
		f.pages[newID] = p
		if _, isDB := f.databases[parentID]; isDB {
			f.databases[parentID] = append(f.databases[parentID], newID)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object":           "page",
			"id":               p.ID,
			"url":              p.URL,
			"last_edited_time": p.LastEditedTime,
		})

	default:
		http.NotFound(w, r)
	}
}

func normalizeFakeBullets(md string) string {
	lines := strings.Split(md, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "- ") {
			lines[i] = "* " + l[2:]
		}
	}
	return strings.Join(lines, "\n")
}

// fakeGDriveServer emulates Google OAuth2 + Drive v3 APIs (Shared Drives,
// recursive folders, native .md + classic Docs export/media update, multipart
// create, changes.watch, channels.stop, changes.list).
type fakeGDriveServer struct {
	mu                     sync.Mutex
	server                 *httptest.Server
	files                  map[string]*fakeDriveFile
	drives                 []struct{ ID, Name string }
	watchesStarted         []string
	watchesStopped         []string
	watchTokens            map[string]string // channelID -> raw token sent to StartWatch
	onStartWatch           func(channelID, resourceID, token string)
	revokedTokens          []string
	pendingChanges         []string
	pagedChanges           [][]string
	expireNextChanges      bool
	forbiddenFileIDs       map[string]bool
	rejectAccessTokens     map[string]bool
	failRefresh            bool
	normalizeExportBullets bool
	singleUseRefresh       bool
	activeRefreshToken     string
	refreshDelay           time.Duration
	refreshSeq             int
	lastFilesQuery         string
	pageToken              int
	nextSeq                int
}

type fakeDriveFile struct {
	ID             string
	Name           string
	MimeType       string
	Parents        []string
	Content        string
	CanEdit        bool
	Trashed        bool
	HeadRevisionID string
	Version        string
	ModifiedTime   string
	WebViewLink    string
}

func newFakeGDriveServer() *fakeGDriveServer {
	f := &fakeGDriveServer{
		files:              map[string]*fakeDriveFile{},
		watchTokens:        map[string]string{},
		forbiddenFileIDs:   map[string]bool{},
		rejectAccessTokens: map[string]bool{},
		pageToken:          100,
		nextSeq:            1,
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeGDriveServer) Close() { f.server.Close() }

func (f *fakeGDriveServer) putFile(id, parentID, name, mimeType, content string, canEdit bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextSeq++
	var parents []string
	if parentID != "" {
		parents = []string{parentID}
	}
	f.files[id] = &fakeDriveFile{
		ID:             id,
		Name:           name,
		MimeType:       mimeType,
		Parents:        parents,
		Content:        content,
		CanEdit:        canEdit,
		HeadRevisionID: fmt.Sprintf("rev-%d", f.nextSeq),
		Version:        fmt.Sprintf("%d", f.nextSeq),
		ModifiedTime:   fmt.Sprintf("2026-12-05T10:%02d:00Z", f.nextSeq%60),
		WebViewLink:    "https://drive.google.com/file/d/" + id,
	}
}

func (f *fakeGDriveServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.URL.Path != "/token" && r.URL.Path != "/revoke" {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if f.rejectAccessTokens[tok] {
			http.Error(w, `{"error":{"code":401,"errors":[{"reason":"authError"}]}}`, http.StatusUnauthorized)
			return
		}
	}

	switch {
	case r.URL.Path == "/token" && r.Method == http.MethodPost:
		_ = r.ParseForm()
		code := r.FormValue("code")
		grant := r.FormValue("grant_type")
		if grant == "refresh_token" {
			if f.refreshDelay > 0 {
				delay := f.refreshDelay
				f.mu.Unlock()
				time.Sleep(delay)
				f.mu.Lock()
			}
			if f.failRefresh {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
			if f.singleUseRefresh {
				reqRT := r.FormValue("refresh_token")
				if f.activeRefreshToken != "" && reqRT != f.activeRefreshToken {
					http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
					return
				}
				f.refreshSeq++
				newRT := fmt.Sprintf("gd_refresh_rot_%d", f.refreshSeq)
				newAT := fmt.Sprintf("gd_access_rot_%d", f.refreshSeq)
				f.activeRefreshToken = newRT
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  newAT,
					"refresh_token": newRT,
					"token_type":    "Bearer",
					"expires_in":    3600,
					"scope":         docsync.GoogleDriveScope,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "gd_refreshed_access",
				"token_type":   "Bearer",
				"expires_in":   3600,
				"scope":        docsync.GoogleDriveScope,
			})
			return
		}
		if code == "missing-scope-code" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "gd_limited",
				"refresh_token": "gd_refresh_limited",
				"expires_in":    3600,
				"scope":         "https://www.googleapis.com/auth/drive.file",
			})
			return
		}
		if f.singleUseRefresh {
			f.activeRefreshToken = "gd_refresh_" + code
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "gd_access_" + code,
			"refresh_token": "gd_refresh_" + code,
			"token_type":    "Bearer",
			"expires_in":    3600,
			"scope":         docsync.GoogleDriveScope,
		})

	case r.URL.Path == "/revoke" && r.Method == http.MethodPost:
		_ = r.ParseForm()
		f.revokedTokens = append(f.revokedTokens, r.FormValue("token"))
		w.WriteHeader(http.StatusOK)

	case r.URL.Path == "/drive/v3/about" && r.Method == http.MethodGet:
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		permID := "perm-personal"
		email := "creator@gmail.com"
		name := "Personal Drive"
		if strings.Contains(tok, "work") {
			permID = "perm-work"
			email = "creator@studio.io"
			name = "Studio Workspace"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"user": map[string]string{
				"permissionId": permID,
				"emailAddress": email,
				"displayName":  name,
			},
		})

	case r.URL.Path == "/drive/v3/drives" && r.Method == http.MethodGet:
		out := []map[string]string{}
		for _, d := range f.drives {
			out = append(out, map[string]string{"id": d.ID, "name": d.Name})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"drives": out})

	case r.URL.Path == "/drive/v3/changes/startPageToken" && r.Method == http.MethodGet:
		_ = json.NewEncoder(w).Encode(map[string]string{"startPageToken": fmt.Sprintf("%d", f.pageToken)})

	case r.URL.Path == "/drive/v3/changes/watch" && r.Method == http.MethodPost:
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		chID, _ := body["id"].(string)
		tok, _ := body["token"].(string)
		resID := "res-" + chID
		f.watchesStarted = append(f.watchesStarted, chID)
		f.watchTokens[chID] = tok
		cb := f.onStartWatch
		if cb != nil {
			f.mu.Unlock()
			cb(chID, resID, tok)
			f.mu.Lock()
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"id":         chID,
			"resourceId": resID,
			"expiration": fmt.Sprintf("%d", time.Now().Add(6*24*time.Hour).UnixMilli()),
		})

	case r.URL.Path == "/drive/v3/channels/stop" && r.Method == http.MethodPost:
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.watchesStopped = append(f.watchesStopped, body["id"])
		w.WriteHeader(http.StatusNoContent)

	case r.URL.Path == "/drive/v3/changes" && r.Method == http.MethodGet:
		if f.expireNextChanges {
			f.expireNextChanges = false
			http.Error(w, `{"error":{"code":410,"message":"Start page token expired"}}`, http.StatusGone)
			return
		}
		if len(f.pagedChanges) > 0 {
			batch := f.pagedChanges[0]
			f.pagedChanges = f.pagedChanges[1:]
			changes := make([]map[string]any, 0, len(batch))
			for _, id := range batch {
				if file, ok := f.files[id]; ok {
					changes = append(changes, map[string]any{"fileId": file.ID, "removed": false, "file": f.fileJSON(file)})
				} else {
					changes = append(changes, map[string]any{"fileId": id, "removed": true})
				}
			}
			f.pageToken++
			resp := map[string]any{"changes": changes}
			if len(f.pagedChanges) > 0 {
				resp["nextPageToken"] = fmt.Sprintf("next-%d", f.pageToken)
			} else {
				resp["newStartPageToken"] = fmt.Sprintf("%d", f.pageToken)
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		changes := []map[string]any{}
		for _, id := range f.pendingChanges {
			if file, ok := f.files[id]; ok {
				changes = append(changes, map[string]any{
					"fileId":  file.ID,
					"removed": false,
					"file":    f.fileJSON(file),
				})
			} else {
				changes = append(changes, map[string]any{"fileId": id, "removed": true})
			}
		}
		f.pendingChanges = nil
		f.pageToken++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"newStartPageToken": fmt.Sprintf("%d", f.pageToken),
			"changes":           changes,
		})

	case r.URL.Path == "/drive/v3/files" && r.Method == http.MethodGet:
		q := r.URL.Query().Get("q")
		f.lastFilesQuery = q
		list := []map[string]any{}
		for _, file := range f.files {
			if file.Trashed {
				continue
			}
			// Match '<parent>' in parents clause if present.
			if idx := strings.Index(q, "' in parents"); idx > 0 {
				start := strings.LastIndex(q[:idx], "'")
				if start >= 0 {
					wantParent := q[start+1 : idx]
					matched := false
					for _, p := range file.Parents {
						if p == wantParent {
							matched = true
							break
						}
					}
					if !matched {
						continue
					}
				}
			}
			list = append(list, f.fileJSON(file))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"files": list})

	case strings.HasPrefix(r.URL.Path, "/drive/v3/files/") && strings.HasSuffix(r.URL.Path, "/export") && r.Method == http.MethodGet:
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/drive/v3/files/"), "/export")
		if f.forbiddenFileIDs[id] {
			http.Error(w, `{"error":{"code":403,"errors":[{"reason":"insufficientFilePermissions"}]}}`, http.StatusForbidden)
			return
		}
		file, ok := f.files[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		out := file.Content
		if f.normalizeExportBullets {
			out = normalizeFakeBullets(out)
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = io.WriteString(w, out)

	case strings.HasPrefix(r.URL.Path, "/drive/v3/files/") && r.Method == http.MethodGet:
		id := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
		if f.forbiddenFileIDs[id] {
			http.Error(w, `{"error":{"code":403,"errors":[{"reason":"insufficientFilePermissions"}]}}`, http.StatusForbidden)
			return
		}
		file, ok := f.files[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("alt") == "media" {
			w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
			_, _ = io.WriteString(w, file.Content)
			return
		}
		_ = json.NewEncoder(w).Encode(f.fileJSON(file))

	case strings.HasPrefix(r.URL.Path, "/upload/drive/v3/files/") && r.Method == http.MethodPatch:
		id := strings.TrimPrefix(r.URL.Path, "/upload/drive/v3/files/")
		if f.forbiddenFileIDs[id] {
			http.Error(w, `{"error":{"code":403,"errors":[{"reason":"insufficientFilePermissions"}]}}`, http.StatusForbidden)
			return
		}
		file, ok := f.files[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("uploadType") == "multipart" {
			_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil {
				http.Error(w, "bad multipart", http.StatusBadRequest)
				return
			}
			mr := multipart.NewReader(r.Body, params["boundary"])
			p1, err := mr.NextPart()
			if err != nil {
				http.Error(w, "missing meta part", http.StatusBadRequest)
				return
			}
			var meta struct {
				Name string `json:"name"`
			}
			_ = json.NewDecoder(p1).Decode(&meta)
			if meta.Name != "" {
				file.Name = meta.Name
			}
			p2, err := mr.NextPart()
			if err != nil {
				http.Error(w, "missing body part", http.StatusBadRequest)
				return
			}
			raw, _ := io.ReadAll(p2)
			file.Content = string(raw)
		} else {
			raw, _ := io.ReadAll(r.Body)
			file.Content = string(raw)
		}
		f.nextSeq++
		file.HeadRevisionID = fmt.Sprintf("rev-%d", f.nextSeq)
		file.Version = fmt.Sprintf("%d", f.nextSeq)
		file.ModifiedTime = fmt.Sprintf("2026-12-05T13:%02d:00Z", f.nextSeq%60)
		_ = json.NewEncoder(w).Encode(f.fileJSON(file))

	case strings.HasPrefix(r.URL.Path, "/drive/v3/files/") && r.Method == http.MethodPatch:
		id := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
		file, ok := f.files[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["name"] != "" {
			file.Name = body["name"]
		}
		f.nextSeq++
		file.Version = fmt.Sprintf("%d", f.nextSeq)
		_ = json.NewEncoder(w).Encode(f.fileJSON(file))

	case r.URL.Path == "/upload/drive/v3/files" && r.Method == http.MethodPost:
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		p1, err := mr.NextPart()
		if err != nil {
			http.Error(w, "missing meta part", http.StatusBadRequest)
			return
		}
		var meta struct {
			Name     string   `json:"name"`
			MimeType string   `json:"mimeType"`
			Parents  []string `json:"parents"`
		}
		_ = json.NewDecoder(p1).Decode(&meta)
		p2, err := mr.NextPart()
		if err != nil {
			http.Error(w, "missing body part", http.StatusBadRequest)
			return
		}
		content, _ := io.ReadAll(p2)
		f.nextSeq++
		newID := fmt.Sprintf("gd-created-%d", f.nextSeq)
		file := &fakeDriveFile{
			ID:             newID,
			Name:           meta.Name,
			MimeType:       meta.MimeType,
			Parents:        meta.Parents,
			Content:        string(content),
			CanEdit:        true,
			HeadRevisionID: fmt.Sprintf("rev-%d", f.nextSeq),
			Version:        fmt.Sprintf("%d", f.nextSeq),
			ModifiedTime:   fmt.Sprintf("2026-12-05T14:%02d:00Z", f.nextSeq%60),
			WebViewLink:    "https://drive.google.com/file/d/" + newID,
		}
		f.files[newID] = file
		_ = json.NewEncoder(w).Encode(f.fileJSON(file))

	default:
		http.NotFound(w, r)
	}
}

func (f *fakeGDriveServer) fileJSON(file *fakeDriveFile) map[string]any {
	return map[string]any{
		"id":             file.ID,
		"name":           file.Name,
		"mimeType":       file.MimeType,
		"parents":        file.Parents,
		"webViewLink":    file.WebViewLink,
		"modifiedTime":   file.ModifiedTime,
		"headRevisionId": file.HeadRevisionID,
		"version":        file.Version,
		"size":           fmt.Sprintf("%d", len(file.Content)),
		"trashed":        file.Trashed,
		"capabilities":   map[string]bool{"canEdit": file.CanEdit},
	}
}

type docsyncTestFixture struct {
	t            *testing.T
	db           *database.Database
	svc          *docsync.Service
	handler      http.Handler
	notion       *fakeNotionServer
	gdrive       *fakeGDriveServer
	objects      *memoryObjectStore
	cipher       *envelope.Cipher
	privKey      *ecdsa.PrivateKey
	kid          string
	authBaseURL  string
	docSyncURL   string
	notionSecret string
	orgID        string
	userA        seededUser
	userB        seededUser
	ownerC       seededUser
}

type seededUser struct {
	userID    string
	memberID  string
	sessionID string
	email     string
	token     string
}

func setupDocSyncFixture(t *testing.T) *docsyncTestFixture {
	t.Helper()
	dbURL := os.Getenv("DOCSYNC_TEST_DATABASE_URL")
	if dbURL == "" {
		dbURL = os.Getenv("PUBLISHING_TEST_DATABASE_URL")
	}
	if dbURL == "" {
		t.Skip("DOCSYNC_TEST_DATABASE_URL / PUBLISHING_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var dbName string
	if err := db.SQL.QueryRowContext(ctx, `SELECT current_database()`).Scan(&dbName); err != nil || !strings.Contains(dbName, "test") {
		t.Fatalf("refusing non-test database %q: %v", dbName, err)
	}
	if err := platformmigrations.Apply(ctx, db.SQL); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	// Generate ES256 JWK and insert into "jwks".
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kid := "jwk_" + cuid.New()
	jwkPub, _ := json.Marshal(map[string]string{
		"kty": "EC",
		"crv": "P-256",
		"alg": "ES256",
		"x":   base64.RawURLEncoding.EncodeToString(priv.PublicKey.X.FillBytes(make([]byte, 32))),
		"y":   base64.RawURLEncoding.EncodeToString(priv.PublicKey.Y.FillBytes(make([]byte, 32))),
	})
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO "jwks" (id, "publicKey", "privateKey", "createdAt")
		VALUES ($1, $2, 'unused', now())`, kid, string(jwkPub)); err != nil {
		t.Fatal(err)
	}

	orgID := "org_" + cuid.New()
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO "organization" (id, name, slug, "createdAt")
		VALUES ($1, 'Creator Studio', $2, now())`, orgID, "slug-"+orgID); err != nil {
		t.Fatal(err)
	}

	authBase := "https://shots.example.test"
	docSyncURL := "https://dante-sync.example.test"
	notionSecret := "whsec_notion_test_secret"

	seedUser := func(role string) seededUser {
		uid := "usr_" + cuid.New()
		mid := "mem_" + cuid.New()
		sid := "ses_" + cuid.New()
		email := uid + "@example.test"
		if _, err := db.SQL.ExecContext(ctx, `
			INSERT INTO "user" (id, name, email, "emailVerified", "createdAt", "updatedAt")
			VALUES ($1, $2, $3, true, now(), now())`, uid, role, email); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.ExecContext(ctx, `
			INSERT INTO "member" (id, "organizationId", "userId", role, "createdAt")
			VALUES ($1, $2, $3, $4, now())`, mid, orgID, uid, role); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.ExecContext(ctx, `
			INSERT INTO "session" (id, "userId", token, "expiresAt", "createdAt", "updatedAt", "activeOrganizationId")
			VALUES ($1, $2, $3, now() + interval '1 hour', now(), now(), $4)`, sid, uid, "st_"+cuid.New(), orgID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.ExecContext(ctx, `
			INSERT INTO "oauthRefreshToken" (id, token, "clientId", "sessionId", "userId", "expiresAt", "createdAt", scopes)
			VALUES ($1, $2, 'dante-creator-studio', $3, $4, now() + interval '1 hour', now(), '["openid","offline_access","docsync"]')`,
			"rt_"+cuid.New(), "rtok_"+cuid.New(), sid, uid); err != nil {
			t.Fatal(err)
		}
		tok := signES256JWT(t, priv, kid, jwt.MapClaims{
			"iss":   authBase + "/api/auth",
			"sub":   uid,
			"sid":   sid,
			"azp":   docsync.DanteOAuthClientID,
			"aud":   []string{docSyncURL, authBase + "/api/auth/oauth2/userinfo"},
			"scope": "openid offline_access docsync",
			"exp":   time.Now().Add(15 * time.Minute).Unix(),
			"iat":   time.Now().Unix(),
		})
		return seededUser{userID: uid, memberID: mid, sessionID: sid, email: email, token: tok}
	}

	localKey := make([]byte, 32)
	_, _ = rand.Read(localKey)
	localProv, err := envelope.NewLocalProvider(localKey)
	if err != nil {
		t.Fatal(err)
	}
	cipher := &envelope.Cipher{Primary: localProv}
	notion := newFakeNotionServer()
	t.Cleanup(notion.Close)
	gdrive := newFakeGDriveServer()
	t.Cleanup(gdrive.Close)
	objects := newMemoryObjectStore()

	auth := docsync.NewAuthenticator(db.SQL, authBase, docSyncURL)
	svc := docsync.NewService(docsync.Config{
		DB:      db.SQL,
		Cipher:  cipher,
		Objects: objects,
		Auth:    auth,
		Notion: &docsync.NotionClient{
			ClientID:     "notion-cid",
			ClientSecret: "notion-csec",
			BaseURL:      notion.server.URL,
			HTTP:         notion.server.Client(),
		},
		GoogleDrive: &docsync.GoogleDriveClient{
			ClientID:     "gdrive-cid",
			ClientSecret: "gdrive-csec",
			AuthBaseURL:  gdrive.server.URL + "/auth",
			TokenURL:     gdrive.server.URL + "/token",
			RevokeURL:    gdrive.server.URL + "/revoke",
			APIBaseURL:   gdrive.server.URL,
			HTTP:         gdrive.server.Client(),
		},
		PublicBaseURL:       docSyncURL,
		NotionWebhookSecret: notionSecret,
	})

	userA := seedUser("member")
	userB := seedUser("member")
	ownerC := seedUser("owner")
	t.Cleanup(func() {
		cleanCtx := context.Background()
		_, _ = db.SQL.ExecContext(cleanCtx, `DELETE FROM doc_sync_idempotency WHERE organization_id = $1`, orgID)
		_, _ = db.SQL.ExecContext(cleanCtx, `DELETE FROM social_oauth_start WHERE "organizationId" = $1`, orgID)
		_, _ = db.SQL.ExecContext(cleanCtx, `DELETE FROM audit_log WHERE "organizationId" = $1`, orgID)
		_, _ = db.SQL.ExecContext(cleanCtx, `DELETE FROM doc_source_connection WHERE organization_id = $1`, orgID)
		_, _ = db.SQL.ExecContext(cleanCtx, `DELETE FROM "organization" WHERE id = $1`, orgID)
		for _, uid := range []string{userA.userID, userB.userID, ownerC.userID} {
			_, _ = db.SQL.ExecContext(cleanCtx, `DELETE FROM "user" WHERE id = $1`, uid)
		}
		_, _ = db.SQL.ExecContext(cleanCtx, `DELETE FROM "jwks" WHERE id = $1`, kid)
	})

	return &docsyncTestFixture{
		t:            t,
		db:           db,
		svc:          svc,
		handler:      svc.Handler(),
		notion:       notion,
		gdrive:       gdrive,
		objects:      objects,
		cipher:       cipher,
		privKey:      priv,
		kid:          kid,
		authBaseURL:  authBase,
		docSyncURL:   docSyncURL,
		notionSecret: notionSecret,
		orgID:        orgID,
		userA:        userA,
		userB:        userB,
		ownerC:       ownerC,
	}
}

func mustUnmarshalJSON(t *testing.T, raw []byte, dst any) {
	t.Helper()
	if err := json.Unmarshal(raw, dst); err != nil {
		t.Fatalf("unmarshal json (%s): %v", string(raw), err)
	}
}

func signES256JWT(t *testing.T, priv *ecdsa.PrivateKey, kid string, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	tok.Header["kid"] = kid
	signed, err := tok.SignedString(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func (f *docsyncTestFixture) doJSON(method, target, bearerToken string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			f.t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	req := httptest.NewRequest(method, target, reader)
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	req.Header.Set("X-Organization-ID", f.orgID)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func (f *docsyncTestFixture) connectProvider(u seededUser, providerSlug, code string) string {
	f.t.Helper()
	startRes := f.doJSON(http.MethodPost, "/v1/docsync/connections/"+providerSlug+"/start", u.token, nil)
	if startRes.Code != http.StatusOK {
		f.t.Fatalf("start oauth %s: status=%d body=%s", providerSlug, startRes.Code, startRes.Body.String())
	}
	var startPayload struct {
		AuthorizeURL string `json:"authorizeUrl"`
	}
	mustUnmarshalJSON(f.t, startRes.Body.Bytes(), &startPayload)
	parsed, err := url.Parse(startPayload.AuthorizeURL)
	if err != nil {
		f.t.Fatal(err)
	}
	state := parsed.Query().Get("state")
	if state == "" {
		f.t.Fatalf("missing state in authorizeUrl %q", startPayload.AuthorizeURL)
	}

	// Step 1: Unauthenticated GET /callback bounces to native deep link WITHOUT exchanging tokens.
	cbReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/v1/docsync/connections/%s/callback?state=%s&code=%s", providerSlug, url.QueryEscape(state), url.QueryEscape(code)), nil)
	cbRec := httptest.NewRecorder()
	f.handler.ServeHTTP(cbRec, cbReq)
	if cbRec.Code != http.StatusFound {
		f.t.Fatalf("oauth callback bounce %s: status=%d body=%s", providerSlug, cbRec.Code, cbRec.Body.String())
	}
	loc := cbRec.Header().Get("Location")
	locURL, err := url.Parse(loc)
	if err != nil || !strings.HasPrefix(loc, "dante://docsync/callback") || locURL.Query().Get("state") != state || locURL.Query().Get("code") != code {
		f.t.Fatalf("unexpected callback bounce Location %q", loc)
	}

	// Step 2: Signed-in Dante app posts {state, code} to authenticated POST .../complete.
	compRes := f.doJSON(http.MethodPost, "/v1/docsync/connections/"+providerSlug+"/complete", u.token, map[string]string{
		"state": state,
		"code":  code,
	})
	if compRes.Code != http.StatusOK {
		f.t.Fatalf("oauth complete %s: status=%d body=%s", providerSlug, compRes.Code, compRes.Body.String())
	}
	var compPayload struct {
		Connection docsync.ConnectionView `json:"connection"`
	}
	mustUnmarshalJSON(f.t, compRes.Body.Bytes(), &compPayload)

	// Step 3: Single-use CSRF state replay MUST fail.
	replayRes := f.doJSON(http.MethodPost, "/v1/docsync/connections/"+providerSlug+"/complete", u.token, map[string]string{
		"state": state,
		"code":  code,
	})
	if replayRes.Code != http.StatusBadRequest {
		f.t.Fatalf("expected state replay 400, got %d: %s", replayRes.Code, replayRes.Body.String())
	}
	return compPayload.Connection.ID
}

func TestDocSyncAuthAndStrictPerUserIsolation(t *testing.T) {
	f := setupDocSyncFixture(t)

	// 1. Organization API key is unconditionally refused with 403.
	apiKeyRes := f.doJSON(http.MethodGet, "/v1/docsync/connections", "ss_live_org_secret_key", nil)
	if apiKeyRes.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for org API key, got %d: %s", apiKeyRes.Code, apiKeyRes.Body.String())
	}

	// 2. Wrong client (shots-founder-hub) is refused with 403.
	wrongClientTok := signES256JWT(t, f.privKey, f.kid, jwt.MapClaims{
		"iss":   f.authBaseURL + "/api/auth",
		"sub":   f.userA.userID,
		"sid":   f.userA.sessionID,
		"azp":   "shots-founder-hub",
		"aud":   f.docSyncURL,
		"scope": "openid offline_access docsync",
		"exp":   time.Now().Add(5 * time.Minute).Unix(),
	})
	if res := f.doJSON(http.MethodGet, "/v1/docsync/connections", wrongClientTok, nil); res.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-dante client, got %d", res.Code)
	}

	// 3. Missing docsync scope is refused with 403.
	noScopeTok := signES256JWT(t, f.privKey, f.kid, jwt.MapClaims{
		"iss":   f.authBaseURL + "/api/auth",
		"sub":   f.userA.userID,
		"sid":   f.userA.sessionID,
		"azp":   docsync.DanteOAuthClientID,
		"aud":   f.docSyncURL,
		"scope": "openid profile",
		"exp":   time.Now().Add(5 * time.Minute).Unix(),
	})
	if res := f.doJSON(http.MethodGet, "/v1/docsync/connections", noScopeTok, nil); res.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing docsync scope, got %d", res.Code)
	}

	// 4. User A connects TWO Notion workspaces + Google Drive.
	f.notion.setPage("p-a1", "db-a1", "User A Script", "# Hook\nPrivate draft", false)
	f.notion.databases["db-a1"] = []string{"p-a1"}

	connA1 := f.connectProvider(f.userA, "notion", "notion-code-1")
	connA2 := f.connectProvider(f.userA, "notion", "notion-code-2")
	if connA1 == connA2 {
		t.Fatal("expected user to support multiple workspaces per provider")
	}

	bindRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
		ConnectionID:        connA1,
		ExternalContainerID: "db-a1",
		ContainerKind:       docsync.ContainerNotionDatabase,
		DisplayName:         "My Private DB",
	})
	if bindRes.Code != http.StatusCreated {
		t.Fatalf("create binding: %d %s", bindRes.Code, bindRes.Body.String())
	}
	var binding docsync.BindingView
	_ = json.Unmarshal(bindRes.Body.Bytes(), &binding)

	if _, err := f.svc.SyncBinding(context.Background(), f.orgID, f.userA.userID, binding.ID); err != nil {
		t.Fatalf("sync binding: %v", err)
	}
	changesRes := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
	var changes docsync.ChangesResponse
	_ = json.Unmarshal(changesRes.Body.Bytes(), &changes)
	if len(changes.Items) != 1 {
		t.Fatalf("expected 1 synced item for User A, got %d", len(changes.Items))
	}
	itemID := changes.Items[0].ID

	// 5. Neither User B (member) NOR User C (org OWNER) can see or touch User A's
	// connections, bindings, items, or conflicts (always 404 Not Found).
	for _, intruder := range []struct {
		label string
		u     seededUser
	}{{"peer member", f.userB}, {"org owner", f.ownerC}} {
		listRes := f.doJSON(http.MethodGet, "/v1/docsync/connections", intruder.u.token, nil)
		if listRes.Code != http.StatusOK {
			t.Fatalf("%s list connections: got %d want 200 (%s)", intruder.label, listRes.Code, listRes.Body.String())
		}
		var listBody struct {
			Connections []docsync.ConnectionView `json:"connections"`
		}
		mustUnmarshalJSON(t, listRes.Body.Bytes(), &listBody)
		if len(listBody.Connections) != 0 {
			t.Fatalf("%s saw %d connections belonging to User A", intruder.label, len(listBody.Connections))
		}

		for _, probe := range []struct {
			method string
			path   string
			body   any
		}{
			{http.MethodGet, "/v1/docsync/connections/" + connA1 + "/browse", nil},
			{http.MethodDelete, "/v1/docsync/connections/" + connA1, nil},
			{http.MethodPost, "/v1/docsync/bindings", docsync.CreateBindingInput{ConnectionID: connA1, ExternalContainerID: "db-a1", ContainerKind: docsync.ContainerNotionDatabase}},
			{http.MethodPatch, "/v1/docsync/bindings/" + binding.ID, map[string]any{"writeBackEnabled": false}},
			{http.MethodDelete, "/v1/docsync/bindings/" + binding.ID, nil},
			{http.MethodPost, "/v1/docsync/bindings/" + binding.ID + "/sync", nil},
			{http.MethodPut, "/v1/docsync/items/" + itemID, docsync.PushItemInput{ExpectedBaseSHA256: changes.Items[0].BaseSHA256, MarkdownBody: "tampered"}},
			{http.MethodPost, "/v1/docsync/items/" + itemID + "/resolve", docsync.ResolveConflictInput{Strategy: docsync.ResolveKeepRemote, ExpectedRemoteVersion: changes.Items[0].RemoteVersion}},
		} {
			res := f.doJSON(probe.method, probe.path, intruder.u.token, probe.body)
			if res.Code != http.StatusNotFound {
				t.Fatalf("%s %s %s: expected 404, got %d (%s)", intruder.label, probe.method, probe.path, res.Code, res.Body.String())
			}
		}
	}
}

func TestNotionTwoWaySyncEchoSuppressionAndThreeWayConflicts(t *testing.T) {
	f := setupDocSyncFixture(t)
	ctx := context.Background()

	baseMD := "# Hook\nWelcome back creators.\n\n# Body\nMain talking point.\n\n# Outro\nSubscribe today.\n"
	f.notion.setPage("n-page-1", "n-db-1", "Launch Script", baseMD, false)
	f.notion.setPage("n-page-ro", "n-db-1", "Huge Page", "Part 1\n<unknown url=\"notion://x\"/>", true)
	f.notion.databases["n-db-1"] = []string{"n-page-1", "n-page-ro"}

	// Also seed a parent page with recursive child pages.
	f.notion.setPage("n-parent", "root", "Channel Hub", "# Hub Overview\nIndex", false)
	f.notion.setPage("n-child-1", "n-parent", "Episode 1", "# Episode 1\nDraft", false)
	f.notion.children["n-parent"] = []string{"n-child-1"}

	connID := f.connectProvider(f.userA, "notion", "notion-code-1")

	// Browse Notion databases and pages.
	browseRes := f.doJSON(http.MethodGet, "/v1/docsync/connections/"+connID+"/browse", f.userA.token, nil)
	if browseRes.Code != http.StatusOK {
		t.Fatalf("browse failed: %d %s", browseRes.Code, browseRes.Body.String())
	}

	// Bind both Database and Parent Page.
	bindDB := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
		ConnectionID:        connID,
		ExternalContainerID: "n-db-1",
		ContainerKind:       docsync.ContainerNotionDatabase,
		DisplayName:         "YouTube Scripts DB",
	})
	var dbBinding docsync.BindingView
	_ = json.Unmarshal(bindDB.Body.Bytes(), &dbBinding)

	bindParent := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
		ConnectionID:        connID,
		ExternalContainerID: "n-parent",
		ContainerKind:       docsync.ContainerNotionPage,
		DisplayName:         "Channel Hub",
	})
	var parentBinding docsync.BindingView
	_ = json.Unmarshal(bindParent.Body.Bytes(), &parentBinding)

	if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, dbBinding.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, parentBinding.ID); err != nil {
		t.Fatal(err)
	}

	// Initial delta pull.
	changesRes := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
	if changesRes.Code != http.StatusOK {
		t.Fatalf("changes failed: %d %s", changesRes.Code, changesRes.Body.String())
	}
	var changes docsync.ChangesResponse
	_ = json.Unmarshal(changesRes.Body.Bytes(), &changes)
	if len(changes.Items) != 4 {
		t.Fatalf("expected 4 items (2 db + parent + child), got %d", len(changes.Items))
	}

	var scriptItem, roItem docsync.ItemDelta
	for _, it := range changes.Items {
		if it.ExternalItemID == "n-page-1" {
			scriptItem = it
		}
		if it.ExternalItemID == "n-page-ro" {
			roItem = it
		}
	}
	if roItem.Writable || roItem.SyncState != docsync.SyncStateReadOnly {
		t.Fatalf("expected truncated Notion page to be READ_ONLY, got writable=%v state=%s", roItem.Writable, roItem.SyncState)
	}

	// Refuses write-back to read-only truncated page.
	roPush := f.doJSON(http.MethodPut, "/v1/docsync/items/"+roItem.ID, f.userA.token, docsync.PushItemInput{
		ExpectedBaseSHA256: roItem.BaseSHA256,
		MarkdownBody:       "attempt overwrite",
	})
	if roPush.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on read-only page push, got %d", roPush.Code)
	}

	// Clean two-way push with idempotencyKey + allow_deleting_content=false verification.
	updatedMD := "# Hook\nWelcome back creators (v2).\n\n# Body\nMain talking point.\n\n# Outro\nSubscribe today.\n"
	pushInput := docsync.PushItemInput{
		ExpectedBaseSHA256:    scriptItem.BaseSHA256,
		ExpectedRemoteVersion: scriptItem.RemoteVersion,
		Title:                 "Launch Script",
		MarkdownBody:          updatedMD,
		IdempotencyKey:        "idem-push-1",
	}
	pushRes := f.doJSON(http.MethodPut, "/v1/docsync/items/"+scriptItem.ID, f.userA.token, pushInput)
	if pushRes.Code != http.StatusOK {
		t.Fatalf("push failed: %d %s", pushRes.Code, pushRes.Body.String())
	}
	var pushOut docsync.PushItemResult
	_ = json.Unmarshal(pushRes.Body.Bytes(), &pushOut)
	if f.notion.lastPatchAllowDeleting == nil || *f.notion.lastPatchAllowDeleting {
		t.Fatal("Notion PATCH MUST always send allow_deleting_content: false")
	}

	// Idempotent retry returns the exact same revision without failing or duplicating.
	retryRes := f.doJSON(http.MethodPut, "/v1/docsync/items/"+scriptItem.ID, f.userA.token, pushInput)
	if retryRes.Code != http.StatusOK {
		t.Fatalf("idempotent retry failed: %d %s", retryRes.Code, retryRes.Body.String())
	}
	var retryOut docsync.PushItemResult
	_ = json.Unmarshal(retryRes.Body.Bytes(), &retryOut)
	if retryOut.Revision != pushOut.Revision {
		t.Fatalf("expected idempotent revision %d, got %d", pushOut.Revision, retryOut.Revision)
	}

	// Echo suppression: Notion webhook fired immediately after our own write
	// must NOT bump revision or create a conflict.
	echoBody := []byte(`{"type":"page.content_updated","workspace_id":"ws-notion-1","entity":{"id":"n-page-1","type":"page"}}`)
	echoReq := httptest.NewRequest(http.MethodPost, "/webhooks/notion", bytes.NewReader(echoBody))
	echoReq.Header.Set("X-Notion-Signature", "sha256="+signHMAC(f.notionSecret, echoBody))
	echoRec := httptest.NewRecorder()
	f.handler.ServeHTTP(echoRec, echoReq)
	if echoRec.Code != http.StatusOK {
		t.Fatalf("notion webhook failed: %d %s", echoRec.Code, echoRec.Body.String())
	}
	afterEcho := f.doJSON(http.MethodGet, fmt.Sprintf("/v1/docsync/changes?cursor=%d", pushOut.Revision), f.userA.token, nil)
	if afterEcho.Code != http.StatusOK {
		t.Fatalf("changes after echo: got %d want 200 (%s)", afterEcho.Code, afterEcho.Body.String())
	}
	var afterEchoChanges docsync.ChangesResponse
	mustUnmarshalJSON(t, afterEcho.Body.Bytes(), &afterEchoChanges)
	if len(afterEchoChanges.Items) != 0 {
		t.Fatalf("echo suppression failed: webhook echoed our own push and bumped revision (%+v)", afterEchoChanges.Items)
	}

	// Tampered Notion webhook signature MUST be rejected with 401.
	badWhReq := httptest.NewRequest(http.MethodPost, "/webhooks/notion", bytes.NewReader(echoBody))
	badWhReq.Header.Set("X-Notion-Signature", "sha256="+strings.Repeat("a", 64))
	badWhRec := httptest.NewRecorder()
	f.handler.ServeHTTP(badWhRec, badWhReq)
	if badWhRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on invalid notion signature, got %d", badWhRec.Code)
	}

	// 3-Way Conflict Scenario A: Non-overlapping edits -> 409 Conflict with clean diff3 preview!
	remoteEdited := "# Hook\nWelcome back creators (v2).\n\n# Body\nMain talking point.\n\n# Outro\nLike, comment, and subscribe!\n"
	localEdited := "# Hook\nBrand new Dante opener!\n\n# Body\nMain talking point.\n\n# Outro\nSubscribe today.\n"
	f.notion.setPage("n-page-1", "n-db-1", "Launch Script", remoteEdited, false)

	conflictRes := f.doJSON(http.MethodPut, "/v1/docsync/items/"+scriptItem.ID, f.userA.token, docsync.PushItemInput{
		ExpectedBaseSHA256:    pushOut.BaseSHA256,
		ExpectedRemoteVersion: pushOut.RemoteVersion,
		Title:                 "Launch Script",
		MarkdownBody:          localEdited,
	})
	if conflictRes.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict, got %d: %s", conflictRes.Code, conflictRes.Body.String())
	}
	var conflictBody struct {
		Code     string                  `json:"code"`
		Conflict docsync.ConflictPayload `json:"conflict"`
	}
	_ = json.Unmarshal(conflictRes.Body.Bytes(), &conflictBody)
	if !conflictBody.Conflict.AutoMergeAvailable {
		t.Fatalf("expected clean diff3 autoMergeAvailable=true, got %+v", conflictBody.Conflict)
	}
	if !strings.Contains(conflictBody.Conflict.AutoMergedMarkdown, "Brand new Dante opener!") ||
		!strings.Contains(conflictBody.Conflict.AutoMergedMarkdown, "Like, comment, and subscribe!") {
		t.Fatalf("merged draft missing edits: %q", conflictBody.Conflict.AutoMergedMarkdown)
	}

	// Stale expectedRemoteVersion during resolution (another remote edit arrived
	// while the creator was looking at the sheet) MUST return 409 instead of clobbering!
	staleResolve := f.doJSON(http.MethodPost, "/v1/docsync/items/"+scriptItem.ID+"/resolve", f.userA.token, docsync.ResolveConflictInput{
		Strategy:              docsync.ResolveApplyMerged,
		ExpectedRemoteVersion: "notion:stale:version",
		MergedMarkdown:        conflictBody.Conflict.AutoMergedMarkdown,
	})
	if staleResolve.Code != http.StatusConflict {
		t.Fatalf("expected 409 on stale expectedRemoteVersion resolve, got %d", staleResolve.Code)
	}

	// Resolve with apply_merged using exact current remoteVersion -> converges both sides!
	resolveRes := f.doJSON(http.MethodPost, "/v1/docsync/items/"+scriptItem.ID+"/resolve", f.userA.token, docsync.ResolveConflictInput{
		Strategy:              docsync.ResolveApplyMerged,
		ExpectedRemoteVersion: conflictBody.Conflict.RemoteVersion,
		MergedMarkdown:        conflictBody.Conflict.AutoMergedMarkdown,
	})
	if resolveRes.Code != http.StatusOK {
		t.Fatalf("apply_merged failed: %d %s", resolveRes.Code, resolveRes.Body.String())
	}
	var resolved docsync.ResolveConflictResult
	_ = json.Unmarshal(resolveRes.Body.Bytes(), &resolved)
	if f.notion.pages["n-page-1"].Markdown != conflictBody.Conflict.AutoMergedMarkdown {
		t.Fatalf("Notion did not receive merged body: %q", f.notion.pages["n-page-1"].Markdown)
	}

	// 3-Way Conflict Scenario B: Overlapping edit -> autoMergeAvailable=false -> keep_remote.
	f.notion.setPage("n-page-1", "n-db-1", "Launch Script", "# Hook\nNotion wins line 1\n", false)
	overlapRes := f.doJSON(http.MethodPut, "/v1/docsync/items/"+scriptItem.ID, f.userA.token, docsync.PushItemInput{
		ExpectedBaseSHA256:    resolved.BaseSHA256,
		ExpectedRemoteVersion: resolved.RemoteVersion,
		Title:                 "Launch Script",
		MarkdownBody:          "# Hook\nDante edits line 1\n",
	})
	if overlapRes.Code != http.StatusConflict {
		t.Fatalf("expected 409 on overlapping edit, got %d", overlapRes.Code)
	}
	var overlapBody struct {
		Conflict docsync.ConflictPayload `json:"conflict"`
	}
	_ = json.Unmarshal(overlapRes.Body.Bytes(), &overlapBody)
	if overlapBody.Conflict.AutoMergeAvailable {
		t.Fatal("expected autoMergeAvailable=false on overlapping edit")
	}
	keepRemoteRes := f.doJSON(http.MethodPost, "/v1/docsync/items/"+scriptItem.ID+"/resolve", f.userA.token, docsync.ResolveConflictInput{
		Strategy:              docsync.ResolveKeepRemote,
		ExpectedRemoteVersion: overlapBody.Conflict.RemoteVersion,
	})
	if keepRemoteRes.Code != http.StatusOK {
		t.Fatalf("keep_remote failed: %d %s", keepRemoteRes.Code, keepRemoteRes.Body.String())
	}
	var keepRemoteOut docsync.ResolveConflictResult
	_ = json.Unmarshal(keepRemoteRes.Body.Bytes(), &keepRemoteOut)
	if keepRemoteOut.MarkdownBody == nil || *keepRemoteOut.MarkdownBody != "# Hook\nNotion wins line 1\n" {
		t.Fatalf("keep_remote did not return authoritative remote markdown: %+v", keepRemoteOut)
	}

	// Create new script in bound Notion database.
	createRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings/"+dbBinding.ID+"/items", f.userA.token, docsync.CreateItemInput{
		Title:          "New Dante Script",
		MarkdownBody:   "# Opening\nCreated in Dante.",
		IdempotencyKey: "create-notion-1",
	})
	if createRes.Code != http.StatusCreated {
		t.Fatalf("create notion item failed: %d %s", createRes.Code, createRes.Body.String())
	}
}

func TestGoogleDriveFullFolderSyncWatchRenewalOverflowAndCleanup(t *testing.T) {
	f := setupDocSyncFixture(t)
	ctx := context.Background()

	// 1. Google OAuth refuses insufficient scope (drive.file instead of full drive).
	startBad := f.doJSON(http.MethodPost, "/v1/docsync/connections/google_drive/start", f.userA.token, nil)
	var badPayload struct {
		AuthorizeURL string `json:"authorizeUrl"`
	}
	mustUnmarshalJSON(t, startBad.Body.Bytes(), &badPayload)
	u, _ := url.Parse(badPayload.AuthorizeURL)
	badRec := f.doJSON(http.MethodPost, "/v1/docsync/connections/google_drive/complete", f.userA.token, map[string]string{
		"state": u.Query().Get("state"),
		"code":  "missing-scope-code",
	})
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing full drive scope, got %d: %s", badRec.Code, badRec.Body.String())
	}

	// 2. Seed Shared Drive + recursive subfolder + native .md + classic Google Doc + shortcut + 300 KiB overflow doc.
	f.gdrive.drives = append(f.gdrive.drives, struct{ ID, Name string }{ID: "sd-1", Name: "Creator Shared Drive"})
	f.gdrive.putFile("gd-folder-root", "root", "Scripts", docsync.GoogleFolderMimeType, "", true)
	f.gdrive.putFile("gd-subfolder", "gd-folder-root", "Q4 Launches", docsync.GoogleFolderMimeType, "", true)
	f.gdrive.putFile("gd-shortcut", "gd-folder-root", "Shortcut", docsync.GoogleShortcutMimeType, "", true)
	f.gdrive.putFile("gd-md-1", "gd-subfolder", "ep1.md", "text/markdown", "# Episode 1\nNative Markdown\n", true)
	f.gdrive.putFile("gd-doc-1", "gd-folder-root", "Keynote Script", docsync.ClassicGoogleDocMimeType, "# Keynote\nClassic Google Doc\n", true)
	largeMD := "# Big Script\n" + strings.Repeat("Teleprompter paragraph line for R2 overflow testing.\n", 6000)
	f.gdrive.putFile("gd-large-md", "gd-folder-root", "big.md", "text/markdown", largeMD, true)

	// Connect Google Drive -> registers initial changes.watch automatically!
	connID := f.connectProvider(f.userA, "google_drive", "personal-code")
	if len(f.gdrive.watchesStarted) != 1 {
		t.Fatalf("expected 1 Drive watch started on OAuth connect, got %d", len(f.gdrive.watchesStarted))
	}

	// Browse shows Shared Drives + My Drive folder.
	browseRes := f.doJSON(http.MethodGet, "/v1/docsync/connections/"+connID+"/browse", f.userA.token, nil)
	if browseRes.Code != http.StatusOK || !strings.Contains(browseRes.Body.String(), "Creator Shared Drive") {
		t.Fatalf("expected Shared Drive in browse response: %d %s", browseRes.Code, browseRes.Body.String())
	}

	// Bind root folder with includeSubfolders=true, SEPARATE_FOLDERS.
	bindRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
		ConnectionID:        connID,
		ExternalContainerID: "gd-folder-root",
		ContainerKind:       docsync.ContainerGDriveFolder,
		DisplayName:         "Scripts",
	})
	var binding docsync.BindingView
	_ = json.Unmarshal(bindRes.Body.Bytes(), &binding)

	if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, binding.ID); err != nil {
		t.Fatal(err)
	}

	changesRes := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
	var changes docsync.ChangesResponse
	_ = json.Unmarshal(changesRes.Body.Bytes(), &changes)
	// Shortcut must be excluded -> exactly 3 docs (ep1.md, Keynote Script, big.md).
	if len(changes.Items) != 3 {
		t.Fatalf("expected 3 synced Drive items (shortcut skipped), got %d", len(changes.Items))
	}

	var mdItem, classicItem, largeItem docsync.ItemDelta
	for _, it := range changes.Items {
		switch it.ExternalItemID {
		case "gd-md-1":
			mdItem = it
		case "gd-doc-1":
			classicItem = it
		case "gd-large-md":
			largeItem = it
		}
	}
	if mdItem.DanteFolderID != docsync.SubfolderDanteID(binding.ID, "gd-subfolder") || mdItem.SubfolderName != "Scripts / Q4 Launches" {
		t.Fatalf("expected deterministic subfolder folder ID and breadcrumb, got folder=%s sub=%q", mdItem.DanteFolderID, mdItem.SubfolderName)
	}
	if !classicItem.ClassicDocFidelityNotice || mdItem.ClassicDocFidelityNotice {
		t.Fatalf("expected classicDocFidelityNotice only on classic Google Doc, got classic=%v md=%v", classicItem.ClassicDocFidelityNotice, mdItem.ClassicDocFidelityNotice)
	}
	// > 256 KiB doc must overflow to R2 and return signed markdownUrl instead of inline body!
	if largeItem.MarkdownBody != nil || !strings.HasPrefix(largeItem.MarkdownURL, "https://r2.test.local/signed/") {
		t.Fatalf("expected >256 KiB doc to deliver via signed R2 URL, got body=%v url=%q", largeItem.MarkdownBody != nil, largeItem.MarkdownURL)
	}

	// Write back to classic Google Doc in-place (preserving fileId and flagging fidelity notice).
	pushClassic := f.doJSON(http.MethodPut, "/v1/docsync/items/"+classicItem.ID, f.userA.token, docsync.PushItemInput{
		ExpectedBaseSHA256:    classicItem.BaseSHA256,
		ExpectedRemoteVersion: classicItem.RemoteVersion,
		Title:                 "Keynote Script",
		MarkdownBody:          "# Keynote\nUpdated from Dante\n",
	})
	if pushClassic.Code != http.StatusOK {
		t.Fatalf("push classic doc failed: %d %s", pushClassic.Code, pushClassic.Body.String())
	}
	var pushClassicOut docsync.PushItemResult
	_ = json.Unmarshal(pushClassic.Body.Bytes(), &pushClassicOut)
	if !pushClassicOut.ClassicDocFidelityNotice {
		t.Fatal("expected classicDocFidelityNotice=true on classic Google Doc write-back")
	}

	// Create new script in Drive folder -> defaults to lossless text/markdown (.md).
	createMD := f.doJSON(http.MethodPost, "/v1/docsync/bindings/"+binding.ID+"/items", f.userA.token, docsync.CreateItemInput{
		Title:          "Fresh Idea",
		MarkdownBody:   "# Fresh Idea\nLossless round-trip.",
		IdempotencyKey: "gd-create-md",
	})
	if createMD.Code != http.StatusCreated {
		t.Fatalf("create Drive .md failed: %d %s", createMD.Code, createMD.Body.String())
	}
	var createdMD docsync.ItemDelta
	_ = json.Unmarshal(createMD.Body.Bytes(), &createdMD)
	if createdMD.MimeType != "text/markdown" || !strings.HasSuffix(createdMD.Title, ".md") {
		t.Fatalf("expected lossless text/markdown .md default, got mime=%s title=%q", createdMD.MimeType, createdMD.Title)
	}

	// Phase 3 reuse: export an Editor Handoff Pack directly to the user's Drive connection.
	exportRes := f.doJSON(http.MethodPost, "/v1/docsync/exports", f.userA.token, docsync.ExportArtifactInput{
		ConnectionID:        connID,
		ExternalContainerID: "gd-folder-root",
		ContainerKind:       docsync.ContainerGDriveFolder,
		Title:               "Editor Handoff Pack",
		MarkdownBody:        "# B-Roll Notes\nCut at 00:42",
	})
	if exportRes.Code != http.StatusCreated {
		t.Fatalf("phase 3 export failed: %d %s", exportRes.Code, exportRes.Body.String())
	}

	// Drive webhook verification + incremental changes.list sync.
	var chID, resID, storedHash string
	if err := f.db.SQL.QueryRowContext(ctx, `
		SELECT drive_watch_channel_id, drive_watch_resource_id, drive_watch_token_hmac
		FROM doc_source_connection WHERE id = $1`, connID).Scan(&chID, &resID, &storedHash); err != nil {
		t.Fatal(err)
	}
	rawWatchToken := f.gdrive.watchTokens[chID]
	if rawWatchToken == "" || rawWatchToken == storedHash || storedHash != docsync.SHA256Hex(rawWatchToken) {
		t.Fatalf("expected DB to store SHA-256 hash of random watch token, raw=%q hash=%q", rawWatchToken, storedHash)
	}
	// Forged token (and raw DB hash replay) rejected with 401.
	for _, badTok := range []string{strings.Repeat("0", 64), storedHash} {
		forgedReq := httptest.NewRequest(http.MethodPost, "/webhooks/gdrive", nil)
		forgedReq.Header.Set("X-Goog-Channel-ID", chID)
		forgedReq.Header.Set("X-Goog-Resource-ID", resID)
		forgedReq.Header.Set("X-Goog-Resource-State", "change")
		forgedReq.Header.Set("X-Goog-Channel-Token", badTok)
		forgedRec := httptest.NewRecorder()
		f.handler.ServeHTTP(forgedRec, forgedReq)
		if forgedRec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 on forged Drive webhook token, got %d", forgedRec.Code)
		}
	}

	// Mutate native .md in fake Drive and deliver authentic webhook!
	f.gdrive.putFile("gd-md-1", "gd-subfolder", "ep1.md", "text/markdown", "# Episode 1\nEdited in Google Docs!\n", true)
	f.gdrive.pendingChanges = append(f.gdrive.pendingChanges, "gd-md-1")

	validWh := httptest.NewRequest(http.MethodPost, "/webhooks/gdrive", nil)
	validWh.Header.Set("X-Goog-Channel-ID", chID)
	validWh.Header.Set("X-Goog-Resource-ID", resID)
	validWh.Header.Set("X-Goog-Resource-State", "change")
	validWh.Header.Set("X-Goog-Channel-Token", rawWatchToken)
	validRec := httptest.NewRecorder()
	f.handler.ServeHTTP(validRec, validWh)
	if validRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on authentic Drive webhook, got %d: %s", validRec.Code, validRec.Body.String())
	}

	deltaAfterWh := f.doJSON(http.MethodGet, fmt.Sprintf("/v1/docsync/changes?cursor=%d", createdMD.Revision), f.userA.token, nil)
	var deltaAfterWhBody docsync.ChangesResponse
	_ = json.Unmarshal(deltaAfterWh.Body.Bytes(), &deltaAfterWhBody)
	if len(deltaAfterWhBody.Items) != 1 || deltaAfterWhBody.Items[0].MarkdownBody == nil || !strings.Contains(*deltaAfterWhBody.Items[0].MarkdownBody, "Edited in Google Docs!") {
		t.Fatalf("expected webhook changes.list to pull edited doc, got %+v", deltaAfterWhBody.Items)
	}

	// ReconcileDocSync renews watch channel when drive_watch_expires_at is within 24h.
	if _, err := f.db.SQL.ExecContext(ctx, `UPDATE doc_source_connection SET drive_watch_expires_at = now() + interval '2 hours' WHERE id = $1`, connID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ReconcileDocSync(ctx); err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if len(f.gdrive.watchesStarted) < 2 || len(f.gdrive.watchesStopped) < 1 {
		t.Fatalf("expected watch renewal (started=%d stopped=%d)", len(f.gdrive.watchesStarted), len(f.gdrive.watchesStopped))
	}

	// 3. Lifecycle cleanup (docsync-cleanup): removing member immediately blocks
	// access WITHOUT FK violation, then CleanupDocSync stops watch, revokes
	// token, records R2 deletion ledger, purges R2 overflow blobs, hard-deletes
	// rows, and writes AuditLog!
	if _, err := f.db.SQL.ExecContext(ctx, `DELETE FROM "member" WHERE id = $1`, f.userA.memberID); err != nil {
		t.Fatalf("DELETE FROM member must not be blocked by doc_source_connection FK: %v", err)
	}
	if lockedOut := f.doJSON(http.MethodGet, "/v1/docsync/connections", f.userA.token, nil); lockedOut.Code != http.StatusForbidden {
		t.Fatalf("expected removed member to be immediately refused with 403, got %d", lockedOut.Code)
	}

	purged, err := f.svc.CleanupDocSync(ctx)
	if err != nil || purged != 1 {
		t.Fatalf("CleanupDocSync purged=%d err=%v", purged, err)
	}
	if len(f.gdrive.revokedTokens) == 0 {
		t.Fatal("expected provider token revocation during CleanupDocSync")
	}
	if !f.objects.hasLedgerEntry() {
		t.Fatal("expected R2 deletion-ledger entry written during CleanupDocSync")
	}
	if f.objects.hasPrefix("org/" + f.orgID + "/docsync/") {
		t.Fatal("expected all R2 docsync overflow blobs purged during CleanupDocSync")
	}
	var remaining int
	if err := f.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM doc_source_connection WHERE id = $1`, connID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("expected connection hard-deleted, remaining=%d err=%v", remaining, err)
	}
	var auditCount int
	if err := f.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE "organizationId" = $1 AND action = 'docsync.connection_purged' AND "entityId" = $2`, f.orgID, connID).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("expected AuditLog docsync.connection_purged entry, count=%d err=%v", auditCount, err)
	}
}

func TestDocSyncKeepLocalConvergentAndTokenRefresh(t *testing.T) {
	f := setupDocSyncFixture(t)
	ctx := context.Background()

	f.gdrive.putFile("gd-root-2", "root", "Drafts", docsync.GoogleFolderMimeType, "", true)
	f.gdrive.putFile("gd-md-2", "gd-root-2", "script.md", "text/markdown", "# Intro\nLine 1\n", true)

	connID := f.connectProvider(f.userA, "google_drive", "work-code")
	bindRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
		ConnectionID:        connID,
		ExternalContainerID: "gd-root-2",
		ContainerKind:       docsync.ContainerGDriveFolder,
		DisplayName:         "Drafts",
	})
	if bindRes.Code != http.StatusCreated {
		t.Fatalf("create binding failed: %d %s", bindRes.Code, bindRes.Body.String())
	}
	var binding docsync.BindingView
	_ = json.Unmarshal(bindRes.Body.Bytes(), &binding)

	// Force token expiry so the next provider call transparently refreshes the
	// OAuth access token and increments credential_generation with fresh AAD.
	if _, err := f.db.SQL.ExecContext(ctx, `
		UPDATE doc_source_connection
		SET token_expires_at = now() - interval '5 minutes'
		WHERE id = $1`, connID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, binding.ID); err != nil {
		t.Fatalf("sync after expired token failed: %v", err)
	}
	var gen int
	if err := f.db.SQL.QueryRowContext(ctx, `SELECT credential_generation FROM doc_source_connection WHERE id = $1`, connID).Scan(&gen); err != nil || gen != 2 {
		t.Fatalf("expected credential_generation=2 after auto-refresh, got %d (err=%v)", gen, err)
	}

	changesRes := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
	var changes docsync.ChangesResponse
	_ = json.Unmarshal(changesRes.Body.Bytes(), &changes)
	if len(changes.Items) != 1 {
		t.Fatalf("expected 1 synced Drive item, got %d", len(changes.Items))
	}
	item := changes.Items[0]

	// Convergent no-op push: remote was independently edited to exact same markdown.
	f.gdrive.putFile("gd-md-2", "gd-root-2", "script.md", "text/markdown", "# Intro\nConverged text\n", true)
	convRes := f.doJSON(http.MethodPut, "/v1/docsync/items/"+item.ID, f.userA.token, docsync.PushItemInput{
		ExpectedBaseSHA256:    item.BaseSHA256,
		ExpectedRemoteVersion: item.RemoteVersion,
		Title:                 "script.md",
		MarkdownBody:          "# Intro\nConverged text\n",
	})
	if convRes.Code != http.StatusOK {
		t.Fatalf("expected convergent 200, got %d: %s", convRes.Code, convRes.Body.String())
	}
	var convOut docsync.PushItemResult
	_ = json.Unmarshal(convRes.Body.Bytes(), &convOut)
	if !convOut.Converged {
		t.Fatalf("expected converged=true, got %+v", convOut)
	}

	// Diverge and resolve with keep_local.
	f.gdrive.putFile("gd-md-2", "gd-root-2", "script.md", "text/markdown", "# Intro\nRemote version\n", true)
	conflictRes := f.doJSON(http.MethodPut, "/v1/docsync/items/"+item.ID, f.userA.token, docsync.PushItemInput{
		ExpectedBaseSHA256:    convOut.BaseSHA256,
		ExpectedRemoteVersion: convOut.RemoteVersion,
		Title:                 "script.md",
		MarkdownBody:          "# Intro\nLocal creator wins\n",
	})
	if conflictRes.Code != http.StatusConflict {
		t.Fatalf("expected 409 conflict, got %d: %s", conflictRes.Code, conflictRes.Body.String())
	}
	var conflictBody struct {
		Conflict docsync.ConflictPayload `json:"conflict"`
	}
	_ = json.Unmarshal(conflictRes.Body.Bytes(), &conflictBody)

	keepLocalRes := f.doJSON(http.MethodPost, "/v1/docsync/items/"+item.ID+"/resolve", f.userA.token, docsync.ResolveConflictInput{
		Strategy:              docsync.ResolveKeepLocal,
		ExpectedRemoteVersion: conflictBody.Conflict.RemoteVersion,
	})
	if keepLocalRes.Code != http.StatusOK {
		t.Fatalf("keep_local failed: %d %s", keepLocalRes.Code, keepLocalRes.Body.String())
	}
	if f.gdrive.files["gd-md-2"].Content != "# Intro\nLocal creator wins\n" {
		t.Fatalf("expected Google Drive file to receive keep_local markdown, got %q", f.gdrive.files["gd-md-2"].Content)
	}
}

func TestDocSyncLifecycleAccountDeletionWorkspacePurgeAndReplay(t *testing.T) {
	f := setupDocSyncFixture(t)
	ctx := context.Background()

	// 1. Account deletion request (PROCESSING/COMPLETED) blocks access and purges via CleanupDocSync.
	connA := f.connectProvider(f.userA, "notion", "notion-code-1")
	if _, err := f.db.SQL.ExecContext(ctx, `
		INSERT INTO account_deletion_request (id, "userId", status, "executeAfter", "completedAt")
		VALUES ($1, $2, 'COMPLETED', now(), now())`, "adr_"+cuid.New(), f.userA.userID); err != nil {
		t.Fatal(err)
	}
	if res := f.doJSON(http.MethodGet, "/v1/docsync/connections", f.userA.token, nil); res.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when account deletion is COMPLETED, got %d", res.Code)
	}
	purged, err := f.svc.CleanupDocSync(ctx)
	if err != nil || purged != 1 {
		t.Fatalf("CleanupDocSync after account deletion: purged=%d err=%v", purged, err)
	}
	if len(f.notion.revokedTokens) == 0 {
		t.Fatal("expected Notion token revoked on account deletion cleanup")
	}
	var count int
	if err := f.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM doc_source_connection WHERE id = $1`, connA).Scan(&count); err != nil || count != 0 {
		t.Fatalf("expected connA hard-deleted, count=%d err=%v", count, err)
	}

	// 2. ReplayDocSyncDeletion removes a backup-restored connection + R2 overflow blob.
	connB := f.connectProvider(f.userB, "google_drive", "personal-code")
	f.gdrive.putFile("gd-replay-dir", "root", "Replay", docsync.GoogleFolderMimeType, "", true)
	bigBody := "# Big\n" + strings.Repeat("Replay ledger line for overflow check.\n", 8000)
	f.gdrive.putFile("gd-replay-big", "gd-replay-dir", "big.md", "text/markdown", bigBody, true)

	bindRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userB.token, docsync.CreateBindingInput{
		ConnectionID:        connB,
		ExternalContainerID: "gd-replay-dir",
		ContainerKind:       docsync.ContainerGDriveFolder,
		DisplayName:         "Replay",
	})
	var bView docsync.BindingView
	_ = json.Unmarshal(bindRes.Body.Bytes(), &bView)
	if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userB.userID, bView.ID); err != nil {
		t.Fatal(err)
	}
	if !f.objects.hasPrefix("org/" + f.orgID + "/docsync/") {
		t.Fatal("expected overflow R2 object stored before replay")
	}
	changed, err := f.svc.ReplayDocSyncDeletion(ctx, "docsync_connection", f.orgID, connB)
	if err != nil || !changed {
		t.Fatalf("ReplayDocSyncDeletion changed=%v err=%v", changed, err)
	}
	if f.objects.hasPrefix("org/" + f.orgID + "/docsync/") {
		t.Fatal("expected R2 overflow objects deleted during ReplayDocSyncDeletion")
	}

	// 3. Workspace deletion (PURGED) blocks access and purges owner's connection via CleanupDocSync.
	connC := f.connectProvider(f.ownerC, "notion", "notion-code-2")
	if _, err := f.db.SQL.ExecContext(ctx, `
		INSERT INTO workspace_deletion (id, "organizationId", "requestedByUserId", status, "scheduledFor", "createdAt", "updatedAt")
		VALUES ($1, $2, $3, 'PURGED', now(), now(), now())`, "wd_"+cuid.New(), f.orgID, f.ownerC.userID); err != nil {
		t.Fatal(err)
	}
	if res := f.doJSON(http.MethodGet, "/v1/docsync/connections", f.ownerC.token, nil); res.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when workspace_deletion is PURGED, got %d", res.Code)
	}
	purged, err = f.svc.CleanupDocSync(ctx)
	if err != nil || purged != 1 {
		t.Fatalf("CleanupDocSync after workspace purge: purged=%d err=%v", purged, err)
	}
	if err := f.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM doc_source_connection WHERE id = $1`, connC).Scan(&count); err != nil || count != 0 {
		t.Fatalf("expected connC hard-deleted after workspace purge, count=%d err=%v", count, err)
	}
}

func signHMAC(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}
