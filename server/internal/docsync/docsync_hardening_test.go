package docsync_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/docsync"
	"github.com/golang-jwt/jwt/v5"
	"github.com/lucsky/cuid"
)

func TestDocSyncOAuthCSRFDefenseAndAuthHardening(t *testing.T) {
	f := setupDocSyncFixture(t)
	ctx := context.Background()

	// 1. P0 OAuth CSRF Defense: User A starts OAuth, GET /callback only bounces
	//    to dante://docsync/callback with ZERO DB writes, and User B CANNOT
	//    redeem User A's state on POST /complete!
	startRes := f.doJSON(http.MethodPost, "/v1/docsync/connections/notion/start", f.userA.token, nil)
	if startRes.Code != http.StatusOK {
		t.Fatalf("start oauth: %d %s", startRes.Code, startRes.Body.String())
	}
	var startBody struct {
		AuthorizeURL string `json:"authorizeUrl"`
	}
	mustUnmarshalJSON(t, startRes.Body.Bytes(), &startBody)
	u, err := url.Parse(startBody.AuthorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	stateA := u.Query().Get("state")

	// Unauthenticated GET /callback bounces and creates zero connections.
	cbReq := httptest.NewRequest(http.MethodGet, "/v1/docsync/connections/notion/callback?state="+url.QueryEscape(stateA)+"&code=notion-code-1", nil)
	cbRec := httptest.NewRecorder()
	f.handler.ServeHTTP(cbRec, cbReq)
	if cbRec.Code != http.StatusFound || !strings.HasPrefix(cbRec.Header().Get("Location"), "dante://docsync/callback") {
		t.Fatalf("expected 302 deep-link bounce, got %d loc=%q", cbRec.Code, cbRec.Header().Get("Location"))
	}
	var connCount int
	if err := f.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM doc_source_connection WHERE organization_id = $1`, f.orgID).Scan(&connCount); err != nil || connCount != 0 {
		t.Fatalf("unauthenticated GET /callback must not create connections, got count=%d err=%v", connCount, err)
	}

	// Attacker User B tries to complete User A's state -> 400 and 0 connections.
	csrfRes := f.doJSON(http.MethodPost, "/v1/docsync/connections/notion/complete", f.userB.token, map[string]string{
		"state": stateA,
		"code":  "notion-code-1",
	})
	if csrfRes.Code != http.StatusBadRequest {
		t.Fatalf("expected cross-user OAuth complete rejected with 400, got %d: %s", csrfRes.Code, csrfRes.Body.String())
	}
	if err := f.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM doc_source_connection WHERE organization_id = $1`, f.orgID).Scan(&connCount); err != nil || connCount != 0 {
		t.Fatalf("cross-user CSRF attempt must create 0 connections, got %d", connCount)
	}

	// Legitimate User A can still complete their own state!
	okRes := f.doJSON(http.MethodPost, "/v1/docsync/connections/notion/complete", f.userA.token, map[string]string{
		"state": stateA,
		"code":  "notion-code-1",
	})
	if okRes.Code != http.StatusOK {
		t.Fatalf("expected owner complete 200, got %d: %s", okRes.Code, okRes.Body.String())
	}

	// 2. Comprehensive JWT & header rejection matrix.
	badTokens := []struct {
		name   string
		claims jwt.MapClaims
		want   int
	}{
		{
			name: "wrong issuer",
			claims: jwt.MapClaims{
				"iss": "https://evil.example/api/auth", "sub": f.userA.userID, "sid": f.userA.sessionID,
				"azp": docsync.DanteOAuthClientID, "aud": f.docSyncURL, "scope": "openid offline_access docsync",
				"exp": time.Now().Add(5 * time.Minute).Unix(),
			},
			want: http.StatusUnauthorized,
		},
		{
			name: "wrong audience",
			claims: jwt.MapClaims{
				"iss": f.authBaseURL + "/api/auth", "sub": f.userA.userID, "sid": f.userA.sessionID,
				"azp": docsync.DanteOAuthClientID, "aud": "https://other-api.example", "scope": "openid offline_access docsync",
				"exp": time.Now().Add(5 * time.Minute).Unix(),
			},
			want: http.StatusUnauthorized,
		},
		{
			name: "expired token",
			claims: jwt.MapClaims{
				"iss": f.authBaseURL + "/api/auth", "sub": f.userA.userID, "sid": f.userA.sessionID,
				"azp": docsync.DanteOAuthClientID, "aud": f.docSyncURL, "scope": "openid offline_access docsync",
				"exp": time.Now().Add(-5 * time.Minute).Unix(),
			},
			want: http.StatusUnauthorized,
		},
		{
			name: "missing offline_access scope",
			claims: jwt.MapClaims{
				"iss": f.authBaseURL + "/api/auth", "sub": f.userA.userID, "sid": f.userA.sessionID,
				"azp": docsync.DanteOAuthClientID, "aud": f.docSyncURL, "scope": "openid docsync",
				"exp": time.Now().Add(5 * time.Minute).Unix(),
			},
			want: http.StatusForbidden,
		},
	}
	for _, tc := range badTokens {
		t.Run(tc.name, func(t *testing.T) {
			tok := signES256JWT(t, f.privKey, f.kid, tc.claims)
			if res := f.doJSON(http.MethodGet, "/v1/docsync/connections", tok, nil); res.Code != tc.want {
				t.Fatalf("%s: got %d want %d (%s)", tc.name, res.Code, tc.want, res.Body.String())
			}
		})
	}

	// Unknown kid burst triggers cooldown without erroring.
	unknownTok := signES256JWT(t, f.privKey, "unknown-kid-burst", jwt.MapClaims{
		"iss": f.authBaseURL + "/api/auth", "sub": f.userA.userID, "sid": f.userA.sessionID,
		"azp": docsync.DanteOAuthClientID, "aud": f.docSyncURL, "scope": "openid offline_access docsync",
		"exp": time.Now().Add(5 * time.Minute).Unix(),
	})
	for i := 0; i < 5; i++ {
		if res := f.doJSON(http.MethodGet, "/v1/docsync/connections", unknownTok, nil); res.Code != http.StatusUnauthorized {
			t.Fatalf("unknown kid attempt %d: got %d want 401", i, res.Code)
		}
	}

	// X-Principal-Kind: api_key spoofing refused with 403.
	spoofReq := httptest.NewRequest(http.MethodGet, "/v1/docsync/connections", nil)
	spoofReq.Header.Set("Authorization", "Bearer "+f.userA.token)
	spoofReq.Header.Set("X-Organization-ID", f.orgID)
	spoofReq.Header.Set("X-Principal-Kind", "api_key")
	spoofRec := httptest.NewRecorder()
	f.handler.ServeHTTP(spoofRec, spoofReq)
	if spoofRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for X-Principal-Kind: api_key, got %d", spoofRec.Code)
	}

	// Missing X-Organization-ID refused with 400.
	noOrgReq := httptest.NewRequest(http.MethodGet, "/v1/docsync/connections", nil)
	noOrgReq.Header.Set("Authorization", "Bearer "+f.userA.token)
	noOrgRec := httptest.NewRecorder()
	f.handler.ServeHTTP(noOrgRec, noOrgReq)
	if noOrgRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing X-Organization-ID, got %d", noOrgRec.Code)
	}

	// Fail-closed authenticator when authBaseURL / audience are empty.
	unconfiguredAuth := docsync.NewAuthenticator(f.db.SQL, "", "")
	req := httptest.NewRequest(http.MethodGet, "/v1/docsync/connections", nil)
	req.Header.Set("Authorization", "Bearer "+f.userA.token)
	req.Header.Set("X-Organization-ID", f.orgID)
	if _, err := unconfiguredAuth.AuthenticateRequest(req); err == nil {
		t.Fatal("expected unconfigured authenticator to fail closed")
	}

	// Cross-organization isolation: User A is also a member of Org 2; Org 2 sees 0 Org 1 connections.
	org2ID := "org_" + cuid.New()
	if _, err := f.db.SQL.ExecContext(ctx, `INSERT INTO "organization" (id, name, slug, "createdAt") VALUES ($1, 'Org Two', $2, now())`, org2ID, "slug-"+org2ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.db.SQL.ExecContext(context.Background(), `DELETE FROM "organization" WHERE id = $1`, org2ID)
	})
	if _, err := f.db.SQL.ExecContext(ctx, `INSERT INTO "member" (id, "organizationId", "userId", role, "createdAt") VALUES ($1, $2, $3, 'member', now())`, "mem_"+cuid.New(), org2ID, f.userA.userID); err != nil {
		t.Fatal(err)
	}
	org2Req := httptest.NewRequest(http.MethodGet, "/v1/docsync/connections", nil)
	org2Req.Header.Set("Authorization", "Bearer "+f.userA.token)
	org2Req.Header.Set("X-Organization-ID", org2ID)
	org2Rec := httptest.NewRecorder()
	f.handler.ServeHTTP(org2Rec, org2Req)
	if org2Rec.Code != http.StatusOK {
		t.Fatalf("org2 list connections: %d %s", org2Rec.Code, org2Rec.Body.String())
	}
	var org2Conns struct {
		Connections []docsync.ConnectionView `json:"connections"`
	}
	mustUnmarshalJSON(t, org2Rec.Body.Bytes(), &org2Conns)
	if len(org2Conns.Connections) != 0 {
		t.Fatalf("cross-org leak: expected 0 connections in org2, got %d", len(org2Conns.Connections))
	}

	// Cancelled workspace deletion MUST NOT block access.
	wdID := "wd_" + cuid.New()
	if _, err := f.db.SQL.ExecContext(ctx, `
		INSERT INTO workspace_deletion (id, "organizationId", "requestedByUserId", status, "scheduledFor", "createdAt", "updatedAt")
		VALUES ($1, $2, $3, 'CANCELLED', now(), now(), now())`, wdID, f.orgID, f.ownerC.userID); err != nil {
		t.Fatal(err)
	}
	if res := f.doJSON(http.MethodGet, "/v1/docsync/connections", f.userA.token, nil); res.Code != http.StatusOK {
		t.Fatalf("cancelled workspace deletion must allow access, got %d", res.Code)
	}

	// Banned user -> 403; revoked grant -> 401; expired session -> 401.
	if _, err := f.db.SQL.ExecContext(ctx, `UPDATE "user" SET banned = true WHERE id = $1`, f.userB.userID); err != nil {
		t.Fatal(err)
	}
	if res := f.doJSON(http.MethodGet, "/v1/docsync/connections", f.userB.token, nil); res.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for banned user, got %d", res.Code)
	}
	if _, err := f.db.SQL.ExecContext(ctx, `UPDATE "user" SET banned = false WHERE id = $1`, f.userB.userID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.SQL.ExecContext(ctx, `UPDATE "oauthRefreshToken" SET revoked = now() WHERE "userId" = $1`, f.userB.userID); err != nil {
		t.Fatal(err)
	}
	if res := f.doJSON(http.MethodGet, "/v1/docsync/connections", f.userB.token, nil); res.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for revoked grant, got %d", res.Code)
	}
	if _, err := f.db.SQL.ExecContext(ctx, `UPDATE "session" SET "expiresAt" = now() - interval '1 minute' WHERE id = $1`, f.ownerC.sessionID); err != nil {
		t.Fatal(err)
	}
	if res := f.doJSON(http.MethodGet, "/v1/docsync/connections", f.ownerC.token, nil); res.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for expired session, got %d", res.Code)
	}
}

func TestDocSyncWriteBackHardeningAnd3WayContinuity(t *testing.T) {
	f := setupDocSyncFixture(t)
	ctx := context.Background()

	f.gdrive.putFile("gd-dir-h", "root", "Scripts", docsync.GoogleFolderMimeType, "", true)
	v1 := "# Hook\nIntro v1\nMiddle A\nMiddle B\n# Outro\nOutro v1\n"
	f.gdrive.putFile("gd-doc-h", "gd-dir-h", "ep.md", "text/markdown", v1, true)

	connID := f.connectProvider(f.userA, "google_drive", "personal-code")
	bindRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
		ConnectionID:        connID,
		ExternalContainerID: "gd-dir-h",
		ContainerKind:       docsync.ContainerGDriveFolder,
		DisplayName:         "Scripts",
	})
	var binding docsync.BindingView
	mustUnmarshalJSON(t, bindRes.Body.Bytes(), &binding)
	if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, binding.ID); err != nil {
		t.Fatal(err)
	}

	// Remote advances v1 -> v2, client pulls v2.
	v2 := "# Hook\nIntro v2\nMiddle A\nMiddle B\n# Outro\nOutro v1\n"
	f.gdrive.putFile("gd-doc-h", "gd-dir-h", "ep.md", "text/markdown", v2, true)
	if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, binding.ID); err != nil {
		t.Fatal(err)
	}
	ch2Res := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
	var ch2 docsync.ChangesResponse
	mustUnmarshalJSON(t, ch2Res.Body.Bytes(), &ch2)
	if len(ch2.Items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(ch2.Items))
	}
	item := ch2.Items[0]

	// 1. Regression for PushItem || bug: supplying matching remoteVersion with a
	//    WRONG expectedBaseSha256 MUST return 409 Conflict, never overwrite!
	badBasePush := f.doJSON(http.MethodPut, "/v1/docsync/items/"+item.ID, f.userA.token, docsync.PushItemInput{
		ExpectedBaseSHA256:    docsync.SHA256Hex("wrong-base"),
		ExpectedRemoteVersion: item.RemoteVersion,
		MarkdownBody:          "# Hook\nAttempted clobber\n",
	})
	if badBasePush.Code != http.StatusConflict {
		t.Fatalf("expected 409 when expectedBaseSha256 mismatches even if expectedRemoteVersion matches, got %d: %s", badBasePush.Code, badBasePush.Body.String())
	}
	// Resolve that test conflict with keep_remote to return to clean v2 state.
	var c1 struct {
		Conflict docsync.ConflictPayload `json:"conflict"`
	}
	mustUnmarshalJSON(t, badBasePush.Body.Bytes(), &c1)
	if c1.Conflict.AutoMergeAvailable || c1.Conflict.BaseSHA256 != "" {
		t.Fatalf("expected unknown-base conflict to disable auto-merge and clear baseSha256, got %+v", c1.Conflict)
	}
	if res := f.doJSON(http.MethodPost, "/v1/docsync/items/"+item.ID+"/resolve", f.userA.token, docsync.ResolveConflictInput{
		Strategy:              docsync.ResolveKeepRemote,
		ExpectedRemoteVersion: c1.Conflict.RemoteVersion,
	}); res.Code != http.StatusOK {
		t.Fatalf("keep_remote reset failed: %d %s", res.Code, res.Body.String())
	}

	// 2. v2 (pulled) -> webhook v3 (Outro changed remotely) -> client pushes
	//    Hook edit based on v2 -> base_sha256 shifted to v2 so Diff3Merge succeeds!
	v3 := "# Hook\nIntro v2\nMiddle A\nMiddle B\n# Outro\nOutro v3 remote\n"
	f.gdrive.putFile("gd-doc-h", "gd-dir-h", "ep.md", "text/markdown", v3, true)
	if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, binding.ID); err != nil {
		t.Fatal(err)
	}
	localFromV2 := "# Hook (Dante Edit)\nIntro v2\nMiddle A\nMiddle B\n# Outro\nOutro v1\n"
	pushV2 := f.doJSON(http.MethodPut, "/v1/docsync/items/"+item.ID, f.userA.token, docsync.PushItemInput{
		ExpectedBaseSHA256: docsync.SHA256Hex(v2),
		MarkdownBody:       localFromV2,
	})
	if pushV2.Code != http.StatusConflict {
		t.Fatalf("expected 409 conflict on v2->v3 divergence, got %d: %s", pushV2.Code, pushV2.Body.String())
	}
	var cV3 struct {
		Conflict docsync.ConflictPayload `json:"conflict"`
	}
	mustUnmarshalJSON(t, pushV2.Body.Bytes(), &cV3)
	if !cV3.Conflict.AutoMergeAvailable || !strings.Contains(cV3.Conflict.AutoMergedMarkdown, "# Hook (Dante Edit)") || !strings.Contains(cV3.Conflict.AutoMergedMarkdown, "Outro v3 remote") {
		t.Fatalf("expected clean diff3 auto-merge from preserved v2 ancestor, got %+v", cV3.Conflict)
	}

	// 3. Stale ResolveConflict (remote moves v3 -> v4 during user review) MUST
	//    preserve original v2 base and localFromV2 draft in the refreshed 409!
	v4 := "# Hook\nIntro v2\nMiddle A\nMiddle B\n# Outro\nOutro v4 remote\n"
	f.gdrive.putFile("gd-doc-h", "gd-dir-h", "ep.md", "text/markdown", v4, true)
	staleResolve := f.doJSON(http.MethodPost, "/v1/docsync/items/"+item.ID+"/resolve", f.userA.token, docsync.ResolveConflictInput{
		Strategy:              docsync.ResolveApplyMerged,
		ExpectedRemoteVersion: cV3.Conflict.RemoteVersion,
		MergedMarkdown:        cV3.Conflict.AutoMergedMarkdown,
	})
	if staleResolve.Code != http.StatusConflict {
		t.Fatalf("expected 409 on stale ResolveConflict, got %d: %s", staleResolve.Code, staleResolve.Body.String())
	}
	var cV4 struct {
		Conflict docsync.ConflictPayload `json:"conflict"`
	}
	mustUnmarshalJSON(t, staleResolve.Body.Bytes(), &cV4)
	if cV4.Conflict.BaseSHA256 != docsync.SHA256Hex(v2) || cV4.Conflict.LocalSHA256 != docsync.SHA256Hex(localFromV2) || !cV4.Conflict.AutoMergeAvailable {
		t.Fatalf("stale ResolveConflict clobbered ancestor or local draft: %+v", cV4.Conflict)
	}

	// 4. Paused binding rejects keep_local / apply_merged on ResolveConflict.
	paused := true
	if res := f.doJSON(http.MethodPatch, "/v1/docsync/bindings/"+binding.ID, f.userA.token, docsync.UpdateBindingInput{Paused: &paused}); res.Code != http.StatusOK {
		t.Fatalf("pause binding failed: %d", res.Code)
	}
	if res := f.doJSON(http.MethodPost, "/v1/docsync/items/"+item.ID+"/resolve", f.userA.token, docsync.ResolveConflictInput{
		Strategy:              docsync.ResolveKeepLocal,
		ExpectedRemoteVersion: cV4.Conflict.RemoteVersion,
	}); res.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 BINDING_PAUSED on keep_local while paused, got %d: %s", res.Code, res.Body.String())
	}
	paused = false
	if res := f.doJSON(http.MethodPatch, "/v1/docsync/bindings/"+binding.ID, f.userA.token, docsync.UpdateBindingInput{Paused: &paused}); res.Code != http.StatusOK {
		t.Fatalf("resume binding failed: %d", res.Code)
	}

	// 5. REMOTE_DELETED atomically closes open doc_sync_conflict rows!
	delete(f.gdrive.files, "gd-doc-h")
	if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, binding.ID); err != nil {
		t.Fatal(err)
	}
	afterDelRes := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
	if afterDelRes.Code != http.StatusOK {
		t.Fatalf("changes after delete: got %d want 200 (%s)", afterDelRes.Code, afterDelRes.Body.String())
	}
	var afterDel docsync.ChangesResponse
	mustUnmarshalJSON(t, afterDelRes.Body.Bytes(), &afterDel)
	if len(afterDel.Conflicts) != 0 {
		t.Fatalf("expected 0 open conflicts after REMOTE_DELETED, got %d", len(afterDel.Conflicts))
	}
	var resStrategy string
	if err := f.db.SQL.QueryRowContext(ctx, `SELECT resolution_strategy FROM doc_sync_conflict WHERE id = $1`, cV4.Conflict.ConflictID).Scan(&resStrategy); err != nil || resStrategy != string(docsync.ResolveRemoteDeleted) {
		t.Fatalf("expected conflict closed with remote_deleted, got %q err=%v", resStrategy, err)
	}

	// 6. ExportArtifactToConnection: rejects GDRIVE_FILE, honors Idempotency-Key header,
	//    rejects payload mismatch (409), and overwrites expired idempotency rows.
	if badExp := f.doJSON(http.MethodPost, "/v1/docsync/exports", f.userA.token, docsync.ExportArtifactInput{
		ConnectionID:        connID,
		ExternalContainerID: "gd-some-file",
		ContainerKind:       docsync.ContainerGDriveFile,
		Title:               "Invalid",
		MarkdownBody:        "# Nope",
	}); badExp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 exporting to GDRIVE_FILE, got %d", badExp.Code)
	}

	expBody := docsync.ExportArtifactInput{
		ConnectionID:        connID,
		ExternalContainerID: "gd-dir-h",
		ContainerKind:       docsync.ContainerGDriveFolder,
		Title:               "Handoff",
		MarkdownBody:        "# Notes\nCut 1\n",
	}
	doExportWithHeader := func(idemKey string, payload docsync.ExportArtifactInput) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/docsync/exports", bytes.NewReader(mustMarshal(t, payload)))
		req.Header.Set("Authorization", "Bearer "+f.userA.token)
		req.Header.Set("X-Organization-ID", f.orgID)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", idemKey)
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		return rec
	}
	e1 := doExportWithHeader("exp-key-1", expBody)
	e2 := doExportWithHeader("exp-key-1", expBody)
	if e1.Code != http.StatusCreated || e2.Code != http.StatusCreated || e1.Body.String() != e2.Body.String() {
		t.Fatalf("expected identical idempotent export replay: e1=%d %s e2=%d %s", e1.Code, e1.Body.String(), e2.Code, e2.Body.String())
	}
	diffExp := expBody
	diffExp.MarkdownBody = "# Different\n"
	if e3 := doExportWithHeader("exp-key-1", diffExp); e3.Code != http.StatusConflict {
		t.Fatalf("expected 409 on idempotency payload mismatch, got %d", e3.Code)
	}
	// Expire the idempotency row and reuse the same key with a new payload -> must overwrite cleanly!
	if _, err := f.db.SQL.ExecContext(ctx, `UPDATE doc_sync_idempotency SET expires_at = now() - interval '1 minute' WHERE idempotency_key = 'exp-key-1'`); err != nil {
		t.Fatal(err)
	}
	e4 := doExportWithHeader("exp-key-1", diffExp)
	e5 := doExportWithHeader("exp-key-1", diffExp)
	if e4.Code != http.StatusCreated || e5.Code != http.StatusCreated || e4.Body.String() != e5.Body.String() {
		t.Fatalf("expected expired idempotency key reuse to persist and replay new receipt: e4=%d e5=%d", e4.Code, e5.Code)
	}

	// 7. Oversize JSON body (both declared Content-Length and chunked stream) returns 413 Payload Too Large.
	oversizeJSON := `{"displayName":"` + strings.Repeat("a", 80*1024) + `"}`
	bigReq := httptest.NewRequest(http.MethodPost, "/v1/docsync/bindings", strings.NewReader(oversizeJSON))
	bigReq.ContentLength = -1 // force streaming http.MaxBytesReader path
	bigReq.Header.Set("Authorization", "Bearer "+f.userA.token)
	bigReq.Header.Set("X-Organization-ID", f.orgID)
	bigReq.Header.Set("Content-Type", "application/json")
	bigRec := httptest.NewRecorder()
	f.handler.ServeHTTP(bigRec, bigReq)
	if bigRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 Payload Too Large, got %d: %s", bigRec.Code, bigRec.Body.String())
	}
}

func TestDocSyncNotionHardeningAndReconnectRecovery(t *testing.T) {
	f := setupDocSyncFixture(t)
	ctx := context.Background()

	// Database with custom title property key "Name" (NOT "title").
	f.notion.dbTitleKey["db-custom"] = "Name"
	f.notion.setPage("p-custom-1", "db-custom", "Episode One", "# Hook\nDraft 1\n", false)
	// Use a current-minute timestamp to simulate an active live Notion edit.
	liveMinute := time.Now().UTC().Truncate(time.Minute).Format(time.RFC3339)
	f.notion.pages["p-custom-1"].LastEditedTime = liveMinute
	f.notion.databases["db-custom"] = []string{"p-custom-1"}

	connID := f.connectProvider(f.userA, "notion", "notion-code-1")
	bindRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
		ConnectionID:        connID,
		ExternalContainerID: "db-custom",
		ContainerKind:       docsync.ContainerNotionDatabase,
		DisplayName:         "Custom Title DB",
	})
	var binding docsync.BindingView
	mustUnmarshalJSON(t, bindRes.Body.Bytes(), &binding)
	if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, binding.ID); err != nil {
		t.Fatal(err)
	}

	// 1. CreateItemInBinding discovers "Name" via GET /v1/data_sources/db-custom.
	created := f.doJSON(http.MethodPost, "/v1/docsync/bindings/"+binding.ID+"/items", f.userA.token, docsync.CreateItemInput{
		Title:        "Episode Two",
		MarkdownBody: "# Intro\nCreated in Name column\n",
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating page in custom 'Name' DB, got %d: %s", created.Code, created.Body.String())
	}
	var createdItem docsync.ItemDelta
	mustUnmarshalJSON(t, created.Body.Bytes(), &createdItem)

	// 2. Renaming + editing via PushItem uses discovered TitlePropertyKey "Name" and allow_async=false.
	pushed := f.doJSON(http.MethodPut, "/v1/docsync/items/"+createdItem.ID, f.userA.token, docsync.PushItemInput{
		ExpectedBaseSHA256:    createdItem.BaseSHA256,
		ExpectedRemoteVersion: createdItem.RemoteVersion,
		Title:                 "Episode Two Renamed",
		MarkdownBody:          "# Intro\nUpdated body\n",
	})
	if pushed.Code != http.StatusOK {
		t.Fatalf("expected 200 renaming custom 'Name' page, got %d: %s", pushed.Code, pushed.Body.String())
	}
	if f.notion.lastPatchAllowAsync == nil || *f.notion.lastPatchAllowAsync {
		t.Fatalf("expected allow_async=false on Notion PATCH, got %v", f.notion.lastPatchAllowAsync)
	}
	if f.notion.pages[createdItem.ExternalItemID].Title != "Episode Two Renamed" {
		t.Fatalf("expected Notion title updated via 'Name' property, got %q", f.notion.pages[createdItem.ExternalItemID].Title)
	}

	// 3. Same-minute Notion edit (identical last_edited_time, new body) MUST NOT be skipped!
	f.notion.pages["p-custom-1"].Markdown = "# Hook\nSame-minute second edit!\n"
	f.notion.pages["p-custom-1"].LastEditedTime = liveMinute
	n, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, binding.ID)
	if err != nil || n != 1 {
		t.Fatalf("expected same-minute Notion edit to sync (n=1), got n=%d err=%v", n, err)
	}

	// 4. Notion verification_token handshake + real webhook edit dispatch.
	challengeBody := []byte(`{"verification_token":"tok_verify_123"}`)
	chReq := httptest.NewRequest(http.MethodPost, "/webhooks/notion", bytes.NewReader(challengeBody))
	chReq.Header.Set("X-Notion-Signature", "sha256="+signHMAC(f.notionSecret, challengeBody))
	chRec := httptest.NewRecorder()
	f.handler.ServeHTTP(chRec, chReq)
	if chRec.Code != http.StatusOK || !strings.Contains(chRec.Body.String(), "tok_verify_123") {
		t.Fatalf("expected Notion verification challenge echoed, got %d %s", chRec.Code, chRec.Body.String())
	}

	f.notion.setPage("p-custom-1", "db-custom", "Episode One", "# Hook\nEdited via Notion webhook!\n", false)
	evBody := []byte(`{"type":"page.content_updated","workspace_id":"ws-notion-1","entity":{"id":"p-custom-1","type":"page"},"data":{"parent":{"id":"db-custom","type":"data_source"}}}`)
	evReq := httptest.NewRequest(http.MethodPost, "/webhooks/notion", bytes.NewReader(evBody))
	evReq.Header.Set("X-Notion-Signature", "sha256="+signHMAC(f.notionSecret, evBody))
	evRec := httptest.NewRecorder()
	f.handler.ServeHTTP(evRec, evReq)
	if evRec.Code != http.StatusOK || !strings.Contains(evRec.Body.String(), `"dispatched":1`) {
		t.Fatalf("expected Notion webhook dispatch=1, got %d %s", evRec.Code, evRec.Body.String())
	}

	// 5. Revoked token marks connection NEEDS_RECONNECT (424) and binding ERROR;
	//    reconnecting via OAuth restores connection HEALTH=CONNECTED and binding STATUS=ACTIVE!
	f.notion.rejectAccessTokens["ntn_access_ws-notion-1"] = true
	f.notion.failRefresh = true
	if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, binding.ID); err == nil {
		t.Fatal("expected SyncBinding to fail when token & refresh revoked")
	}
	if browseRes := f.doJSON(http.MethodGet, "/v1/docsync/connections/"+connID+"/browse", f.userA.token, nil); browseRes.Code != http.StatusFailedDependency {
		t.Fatalf("expected 424 Failed Dependency when connection NEEDS_RECONNECT, got %d: %s", browseRes.Code, browseRes.Body.String())
	}
	var bindStatus string
	if err := f.db.SQL.QueryRowContext(ctx, `SELECT status FROM doc_sync_binding WHERE id = $1`, binding.ID).Scan(&bindStatus); err != nil || bindStatus != string(docsync.BindingError) {
		t.Fatalf("expected binding status ERROR, got %q err=%v", bindStatus, err)
	}

	// Reconnect with fresh healthy token -> binding automatically returns to ACTIVE!
	delete(f.notion.rejectAccessTokens, "ntn_access_ws-notion-1")
	f.notion.failRefresh = false
	reStart := f.doJSON(http.MethodPost, "/v1/docsync/connections/notion/start", f.userA.token, map[string]string{"reconnectConnectionId": connID})
	var reStartBody struct {
		AuthorizeURL string `json:"authorizeUrl"`
	}
	mustUnmarshalJSON(t, reStart.Body.Bytes(), &reStartBody)
	ru, _ := url.Parse(reStartBody.AuthorizeURL)
	reComp := f.doJSON(http.MethodPost, "/v1/docsync/connections/notion/complete", f.userA.token, map[string]string{
		"state": ru.Query().Get("state"),
		"code":  "notion-code-1",
	})
	if reComp.Code != http.StatusOK {
		t.Fatalf("reconnect complete failed: %d %s", reComp.Code, reComp.Body.String())
	}
	if err := f.db.SQL.QueryRowContext(ctx, `SELECT status FROM doc_sync_binding WHERE id = $1`, binding.ID).Scan(&bindStatus); err != nil || bindStatus != string(docsync.BindingActive) {
		t.Fatalf("expected binding status restored to ACTIVE on reconnect, got %q err=%v", bindStatus, err)
	}
}

func TestDocSyncDriveHardeningStrategiesHandshakeAndRateLimits(t *testing.T) {
	f := setupDocSyncFixture(t)
	ctx := context.Background()

	// 1. Synchronous "sync" webhook handshake fired DURING StartWatch verifies cleanly!
	var syncHandshakeStatus int
	f.gdrive.onStartWatch = func(channelID, resourceID, token string) {
		wh := httptest.NewRequest(http.MethodPost, "/webhooks/gdrive", nil)
		wh.Header.Set("X-Goog-Channel-ID", channelID)
		wh.Header.Set("X-Goog-Resource-ID", resourceID)
		wh.Header.Set("X-Goog-Resource-State", "sync")
		wh.Header.Set("X-Goog-Channel-Token", token)
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, wh)
		syncHandshakeStatus = rec.Code
	}

	connID := f.connectProvider(f.userA, "google_drive", "personal-code")
	if syncHandshakeStatus != http.StatusNoContent {
		t.Fatalf("expected synchronous Drive 'sync' handshake during StartWatch to return 204, got %d", syncHandshakeStatus)
	}
	f.gdrive.onStartWatch = nil

	// Seed root + subfolder + file + one 403-forbidden file.
	f.gdrive.putFile("gd-parent", "root", "Projects", docsync.GoogleFolderMimeType, "", true)
	f.gdrive.putFile("gd-sub", "gd-parent", "Season 2", docsync.GoogleFolderMimeType, "", true)
	f.gdrive.putFile("gd-flat-md", "gd-sub", "ep1.md", "text/markdown", "# Ep 1\nBody v1\n", true)
	f.gdrive.putFile("gd-403-md", "gd-parent", "restricted.md", "text/markdown", "# Secret\n", true)
	f.gdrive.forbiddenFileIDs["gd-403-md"] = true

	// 2. FLATTEN_WITH_PREFIX + overlapping subfolder binding (proves (binding_id, external_item_id) uniqueness!)
	flatRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
		ConnectionID:        connID,
		ExternalContainerID: "gd-parent",
		ContainerKind:       docsync.ContainerGDriveFolder,
		DisplayName:         "Projects",
		SubfolderStrategy:   docsync.SubfolderFlattenWithPrefix,
	})
	var flatBinding docsync.BindingView
	mustUnmarshalJSON(t, flatRes.Body.Bytes(), &flatBinding)

	subRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
		ConnectionID:        connID,
		ExternalContainerID: "gd-sub",
		ContainerKind:       docsync.ContainerGDriveFolder,
		DisplayName:         "Season 2 Direct",
	})
	var subBinding docsync.BindingView
	mustUnmarshalJSON(t, subRes.Body.Bytes(), &subBinding)

	// Sync BOTH overlapping bindings — 403 single-file error must NOT brick connection!
	if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, flatBinding.ID); err != nil {
		t.Fatalf("flat binding sync failed: %v", err)
	}
	if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, subBinding.ID); err != nil {
		t.Fatalf("overlapping subfolder binding sync failed: %v", err)
	}
	var connHealth string
	if err := f.db.SQL.QueryRowContext(ctx, `SELECT health FROM doc_source_connection WHERE id = $1`, connID).Scan(&connHealth); err != nil || connHealth != string(docsync.HealthConnected) {
		t.Fatalf("single-file 403 insufficientFilePermissions must NOT mark connection NEEDS_RECONNECT, got health=%q", connHealth)
	}

	changesRes := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
	var changes docsync.ChangesResponse
	mustUnmarshalJSON(t, changesRes.Body.Bytes(), &changes)
	var flatItem docsync.ItemDelta
	for _, it := range changes.Items {
		if it.BindingID == flatBinding.ID && it.ExternalItemID == "gd-flat-md" {
			flatItem = it
		}
	}
	if flatItem.Title != "Season 2 / ep1.md" || flatItem.SubfolderName != "" {
		t.Fatalf("expected FLATTEN_WITH_PREFIX title 'Season 2 / ep1.md' and empty subfolderName, got title=%q sub=%q", flatItem.Title, flatItem.SubfolderName)
	}

	// Body-only push on FLATTEN_WITH_PREFIX MUST keep raw Drive filename "ep1.md" AND preserve local prefix!
	pushFlat := f.doJSON(http.MethodPut, "/v1/docsync/items/"+flatItem.ID, f.userA.token, docsync.PushItemInput{
		ExpectedBaseSHA256:    flatItem.BaseSHA256,
		ExpectedRemoteVersion: flatItem.RemoteVersion,
		MarkdownBody:          "# Ep 1\nBody v2 from Dante\n",
	})
	if pushFlat.Code != http.StatusOK {
		t.Fatalf("push flat item failed: %d %s", pushFlat.Code, pushFlat.Body.String())
	}
	if f.gdrive.files["gd-flat-md"].Name != "ep1.md" {
		t.Fatalf("FLATTEN_WITH_PREFIX leaked prefix into Google Drive filename: %q", f.gdrive.files["gd-flat-md"].Name)
	}
	var storedFlatTitle string
	if err := f.db.SQL.QueryRowContext(ctx, `SELECT title FROM doc_sync_item WHERE id = $1`, flatItem.ID).Scan(&storedFlatTitle); err != nil || storedFlatTitle != "Season 2 / ep1.md" {
		t.Fatalf("expected local FLATTEN_WITH_PREFIX display title preserved, got %q", storedFlatTitle)
	}

	// 3. Google Drive 410 Gone expired startPageToken recovers cleanly!
	f.gdrive.putFile("gd-flat-md", "gd-sub", "ep1.md", "text/markdown", "# Ep 1\nRecovered after 410\n", true)
	f.gdrive.expireNextChanges = true
	if n, err := f.svc.ProcessDriveChanges(ctx, f.orgID, f.userA.userID, connID); err != nil || n == 0 {
		t.Fatalf("expected 410 Gone recovery to sync bindings cleanly, got n=%d err=%v", n, err)
	}

	// 4. Multi-page changes.list (>20 pages) checkpoints NextPageToken cleanly without stalling!
	f.gdrive.pagedChanges = make([][]string, 22)
	for i := range f.gdrive.pagedChanges {
		f.gdrive.pagedChanges[i] = []string{}
	}
	if _, err := f.svc.ProcessDriveChanges(ctx, f.orgID, f.userA.userID, connID); err != nil {
		t.Fatalf("22-page changes.list checkpoint failed: %v", err)
	}
	var checkpointTok string
	if err := f.db.SQL.QueryRowContext(ctx, `SELECT drive_start_page_token FROM doc_source_connection WHERE id = $1`, connID).Scan(&checkpointTok); err != nil || !strings.HasPrefix(checkpointTok, "next-") {
		t.Fatalf("expected NextPageToken checkpointed after 20-page cap, got %q err=%v", checkpointTok, err)
	}

	// 5. Manual sync cooldown (429), DELETE binding (with deletion ledger), and DELETE connection.
	if s1 := f.doJSON(http.MethodPost, "/v1/docsync/bindings/"+flatBinding.ID+"/sync", f.userA.token, nil); s1.Code != http.StatusOK {
		t.Fatalf("first manual sync failed: %d %s", s1.Code, s1.Body.String())
	}
	if s2 := f.doJSON(http.MethodPost, "/v1/docsync/bindings/"+flatBinding.ID+"/sync", f.userA.token, nil); s2.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 SYNC_COOLDOWN on immediate repeat manual sync, got %d", s2.Code)
	}
	if delBind := f.doJSON(http.MethodDelete, "/v1/docsync/bindings/"+subBinding.ID, f.userA.token, nil); delBind.Code != http.StatusNoContent {
		t.Fatalf("expected 204 deleting binding, got %d: %s", delBind.Code, delBind.Body.String())
	}
	if delConn := f.doJSON(http.MethodDelete, "/v1/docsync/connections/"+connID, f.userA.token, nil); delConn.Code != http.StatusNoContent {
		t.Fatalf("expected 204 disconnecting connection, got %d: %s", delConn.Code, delConn.Body.String())
	}
	if !f.objects.hasLedgerEntry() || len(f.gdrive.revokedTokens) == 0 {
		t.Fatalf("expected deletion ledger and external token revocation on disconnect (ledger=%v revoked=%d)", f.objects.hasLedgerEntry(), len(f.gdrive.revokedTokens))
	}
	// Verify second sync on deleted binding returns 404.
	if missing := f.doJSON(http.MethodPost, "/v1/docsync/bindings/"+flatBinding.ID+"/sync", f.userA.token, nil); missing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after connection disconnect, got %d", missing.Code)
	}
}

func TestDocSyncRound2HardeningRegressions(t *testing.T) {
	t.Run("overflow_conflict_rollback_preserves_committed_blobs", func(t *testing.T) {
		f := setupDocSyncFixture(t)
		ctx := context.Background()

		f.gdrive.putFile("gd-rb-dir", "root", "Overflow", docsync.GoogleFolderMimeType, "", true)
		baseLarge := "# Top\n" + strings.Repeat("alpha-line\n", 26000) + "# End\nbase-tail\n"
		f.gdrive.putFile("gd-rb-doc", "gd-rb-dir", "big.md", "text/markdown", baseLarge, true)

		connID := f.connectProvider(f.userA, "google_drive", "rb-code")
		bindRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
			ConnectionID:        connID,
			ExternalContainerID: "gd-rb-dir",
			ContainerKind:       docsync.ContainerGDriveFolder,
			DisplayName:         "Overflow",
		})
		if bindRes.Code != http.StatusCreated {
			t.Fatalf("create binding: %d %s", bindRes.Code, bindRes.Body.String())
		}
		var binding docsync.BindingView
		mustUnmarshalJSON(t, bindRes.Body.Bytes(), &binding)
		if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, binding.ID); err != nil {
			t.Fatal(err)
		}

		chRes := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
		if chRes.Code != http.StatusOK {
			t.Fatalf("changes: %d", chRes.Code)
		}
		var ch docsync.ChangesResponse
		mustUnmarshalJSON(t, chRes.Body.Bytes(), &ch)
		item := ch.Items[0]

		// Create an open >256 KiB conflict whose base/local/remote blobs live in R2.
		remoteV2 := "# Top\n" + strings.Repeat("alpha-line\n", 26000) + "# End\nremote-v2-tail\n"
		f.gdrive.putFile("gd-rb-doc", "gd-rb-dir", "big.md", "text/markdown", remoteV2, true)
		localDraft := "# Top Local\n" + strings.Repeat("alpha-line\n", 26000) + "# End\nbase-tail\n"
		c1Res := f.doJSON(http.MethodPut, "/v1/docsync/items/"+item.ID, f.userA.token, docsync.PushItemInput{
			ExpectedBaseSHA256:    item.BaseSHA256,
			ExpectedRemoteVersion: item.RemoteVersion,
			MarkdownBody:          localDraft,
		})
		if c1Res.Code != http.StatusConflict {
			t.Fatalf("expected 409 conflict, got %d: %s", c1Res.Code, c1Res.Body.String())
		}
		var c1 struct {
			Conflict docsync.ConflictPayload `json:"conflict"`
		}
		mustUnmarshalJSON(t, c1Res.Body.Bytes(), &c1)

		var baseObjKey, localObjKey string
		if err := f.db.SQL.QueryRowContext(ctx, `
			SELECT base_object_key, local_object_key
			FROM doc_sync_conflict
			WHERE id = $1`, c1.Conflict.ConflictID).Scan(&baseObjKey, &localObjKey); err != nil {
			t.Fatalf("query conflict keys: %v", err)
		}
		if baseObjKey == "" || localObjKey == "" {
			t.Fatalf("expected overflow R2 keys on >256 KiB conflict, got base=%q local=%q", baseObjKey, localObjKey)
		}

		// Remote advances again; inject R2 Put failure on the 3rd Put of the stale
		// conflict refresh (after conflict-base and conflict-local are re-uploaded).
		remoteV3 := "# Top\n" + strings.Repeat("alpha-line\n", 26000) + "# End\nremote-v3-tail\n"
		f.gdrive.putFile("gd-rb-doc", "gd-rb-dir", "big.md", "text/markdown", remoteV3, true)
		f.objects.mu.Lock()
		f.objects.failPutOnCall = f.objects.putCalls + 3
		f.objects.mu.Unlock()

		failRes := f.doJSON(http.MethodPost, "/v1/docsync/items/"+item.ID+"/resolve", f.userA.token, docsync.ResolveConflictInput{
			Strategy:              docsync.ResolveKeepLocal,
			ExpectedRemoteVersion: c1.Conflict.RemoteVersion,
		})
		f.objects.mu.Lock()
		f.objects.failPutOnCall = 0
		f.objects.mu.Unlock()
		if failRes.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 on injected R2 Put failure, got %d: %s", failRes.Code, failRes.Body.String())
		}

		// Rollback MUST NOT delete committed R2 blobs still referenced by the open conflict!
		if !f.objects.hasKey(baseObjKey) || !f.objects.hasKey(localObjKey) {
			t.Fatalf("rollback destroyed still-referenced conflict R2 blobs: baseExists=%v localExists=%v",
				f.objects.hasKey(baseObjKey), f.objects.hasKey(localObjKey))
		}
		afterRes := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
		if afterRes.Code != http.StatusOK {
			t.Fatalf("changes after rollback failed: %d %s", afterRes.Code, afterRes.Body.String())
		}
		var after docsync.ChangesResponse
		mustUnmarshalJSON(t, afterRes.Body.Bytes(), &after)
		if len(after.Conflicts) != 1 || after.Conflicts[0].BaseMarkdownURL == "" || after.Conflicts[0].LocalMarkdownURL == "" {
			t.Fatalf("expected intact open overflow conflict after rollback, got %+v", after.Conflicts)
		}
	})

	t.Run("unknown_ancestor_stays_disabled_across_sync_and_stale_resolve", func(t *testing.T) {
		f := setupDocSyncFixture(t)
		ctx := context.Background()

		f.gdrive.putFile("gd-unk-dir", "root", "UnknownBase", docsync.GoogleFolderMimeType, "", true)
		f.gdrive.putFile("gd-unk-doc", "gd-unk-dir", "draft.md", "text/markdown", "# Hook\nV1\n\n# Body\nKeep\n\n# Outro\nEnd V1\n", true)

		connID := f.connectProvider(f.userA, "google_drive", "unk-code")
		bindRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
			ConnectionID:        connID,
			ExternalContainerID: "gd-unk-dir",
			ContainerKind:       docsync.ContainerGDriveFolder,
			DisplayName:         "UnknownBase",
		})
		var binding docsync.BindingView
		mustUnmarshalJSON(t, bindRes.Body.Bytes(), &binding)
		if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, binding.ID); err != nil {
			t.Fatal(err)
		}
		chRes := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
		var ch docsync.ChangesResponse
		mustUnmarshalJSON(t, chRes.Body.Bytes(), &ch)
		item := ch.Items[0]

		// Push with unknown base -> 409 with AutoMergeAvailable=false & empty BaseSHA256.
		c1Res := f.doJSON(http.MethodPut, "/v1/docsync/items/"+item.ID, f.userA.token, docsync.PushItemInput{
			ExpectedBaseSHA256: docsync.SHA256Hex("unknown-ancestor"),
			MarkdownBody:       "# Hook\nLocal V2\n\n# Body\nKeep\n\n# Outro\nEnd V1\n",
		})
		if c1Res.Code != http.StatusConflict {
			t.Fatalf("expected 409, got %d", c1Res.Code)
		}
		var c1 struct {
			Conflict docsync.ConflictPayload `json:"conflict"`
		}
		mustUnmarshalJSON(t, c1Res.Body.Bytes(), &c1)
		if c1.Conflict.AutoMergeAvailable || c1.Conflict.BaseSHA256 != "" {
			t.Fatalf("expected unknown ancestor on initial 409, got %+v", c1.Conflict)
		}

		// Non-overlapping remote edit + SyncBinding MUST keep AutoMergeAvailable=false.
		f.gdrive.putFile("gd-unk-doc", "gd-unk-dir", "draft.md", "text/markdown", "# Hook\nV1\n\n# Body\nKeep\n\n# Outro\nEnd V2 Remote\n", true)
		if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, binding.ID); err != nil {
			t.Fatal(err)
		}
		afterSyncRes := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
		if afterSyncRes.Code != http.StatusOK {
			t.Fatalf("changes after sync: %d", afterSyncRes.Code)
		}
		var afterSync docsync.ChangesResponse
		mustUnmarshalJSON(t, afterSyncRes.Body.Bytes(), &afterSync)
		if len(afterSync.Conflicts) != 1 || afterSync.Conflicts[0].AutoMergeAvailable || afterSync.Conflicts[0].BaseSHA256 != "" {
			t.Fatalf("follow-up SyncBinding flipped unknown ancestor into AutoMergeAvailable: %+v", afterSync.Conflicts)
		}

		// Second remote edit + stale ResolveConflict MUST ALSO keep AutoMergeAvailable=false.
		f.gdrive.putFile("gd-unk-doc", "gd-unk-dir", "draft.md", "text/markdown", "# Hook\nV1\n\n# Body\nKeep\n\n# Outro\nEnd V3 Remote\n", true)
		staleRes := f.doJSON(http.MethodPost, "/v1/docsync/items/"+item.ID+"/resolve", f.userA.token, docsync.ResolveConflictInput{
			Strategy:              docsync.ResolveKeepLocal,
			ExpectedRemoteVersion: afterSync.Conflicts[0].RemoteVersion,
		})
		if staleRes.Code != http.StatusConflict {
			t.Fatalf("expected 409 on stale resolve, got %d", staleRes.Code)
		}
		var cStale struct {
			Conflict docsync.ConflictPayload `json:"conflict"`
		}
		mustUnmarshalJSON(t, staleRes.Body.Bytes(), &cStale)
		if cStale.Conflict.AutoMergeAvailable || cStale.Conflict.BaseSHA256 != "" {
			t.Fatalf("stale ResolveConflict flipped unknown ancestor into AutoMergeAvailable: %+v", cStale.Conflict)
		}
	})

	t.Run("lossy_markdown_reexport_echo_and_consecutive_pushes", func(t *testing.T) {
		f := setupDocSyncFixture(t)
		ctx := context.Background()
		f.gdrive.normalizeExportBullets = true
		f.notion.normalizeBullets = true

		// Classic Google Doc: `- bullet` exports back as `* bullet`.
		f.gdrive.putFile("gd-lossy-dir", "root", "Docs", docsync.GoogleFolderMimeType, "", true)
		f.gdrive.putFile("gd-classic", "gd-lossy-dir", "Script", docsync.ClassicGoogleDocMimeType, "# Outline\n- initial\n", true)
		gdConn := f.connectProvider(f.userA, "google_drive", "lossy-gd")
		gdBindRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
			ConnectionID:        gdConn,
			ExternalContainerID: "gd-lossy-dir",
			ContainerKind:       docsync.ContainerGDriveFolder,
			DisplayName:         "Docs",
		})
		var gdBind docsync.BindingView
		mustUnmarshalJSON(t, gdBindRes.Body.Bytes(), &gdBind)
		if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, gdBind.ID); err != nil {
			t.Fatal(err)
		}
		chRes := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
		var ch docsync.ChangesResponse
		mustUnmarshalJSON(t, chRes.Body.Bytes(), &ch)
		classicItem := ch.Items[0]

		push1Res := f.doJSON(http.MethodPut, "/v1/docsync/items/"+classicItem.ID, f.userA.token, docsync.PushItemInput{
			ExpectedBaseSHA256:    classicItem.BaseSHA256,
			ExpectedRemoteVersion: classicItem.RemoteVersion,
			MarkdownBody:          "# Outline\n- first point\n",
		})
		if push1Res.Code != http.StatusOK {
			t.Fatalf("classic doc push #1 failed: %d %s", push1Res.Code, push1Res.Body.String())
		}
		var push1 docsync.PushItemResult
		mustUnmarshalJSON(t, push1Res.Body.Bytes(), &push1)
		if push1.BaseSHA256 != docsync.SHA256Hex("# Outline\n* first point\n") {
			t.Fatalf("expected canonicalized exported BaseSHA256, got %q", push1.BaseSHA256)
		}

		// Drive change echo must be suppressed (0 new deltas).
		f.gdrive.mu.Lock()
		f.gdrive.pendingChanges = []string{"gd-classic"}
		f.gdrive.mu.Unlock()
		if _, err := f.svc.ProcessDriveChanges(ctx, f.orgID, f.userA.userID, gdConn); err != nil {
			t.Fatal(err)
		}
		echoRes := f.doJSON(http.MethodGet, fmt.Sprintf("/v1/docsync/changes?cursor=%d", push1.Revision), f.userA.token, nil)
		if echoRes.Code != http.StatusOK {
			t.Fatalf("changes after classic echo: %d", echoRes.Code)
		}
		var echoCh docsync.ChangesResponse
		mustUnmarshalJSON(t, echoRes.Body.Bytes(), &echoCh)
		if len(echoCh.Items) != 0 {
			t.Fatalf("expected classic doc echo suppressed, got %d deltas", len(echoCh.Items))
		}

		// Consecutive push #2 must succeed with 200 (zero false 409 self-conflict!).
		push2Res := f.doJSON(http.MethodPut, "/v1/docsync/items/"+classicItem.ID, f.userA.token, docsync.PushItemInput{
			ExpectedBaseSHA256:    push1.BaseSHA256,
			ExpectedRemoteVersion: push1.RemoteVersion,
			MarkdownBody:          "# Outline\n- first point\n- second point\n",
		})
		if push2Res.Code != http.StatusOK {
			t.Fatalf("classic doc consecutive push #2 caused false conflict: %d %s", push2Res.Code, push2Res.Body.String())
		}

		// Notion page: `- bullet` reads back as `* bullet`.
		f.notion.setPage("n-lossy-1", "n-lossy-db", "Notes", "# Notes\n- start\n", false)
		f.notion.databases["n-lossy-db"] = []string{"n-lossy-1"}
		nConn := f.connectProvider(f.userA, "notion", "notion-code-1")
		nBindRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
			ConnectionID:        nConn,
			ExternalContainerID: "n-lossy-db",
			ContainerKind:       docsync.ContainerNotionDatabase,
			DisplayName:         "Lossy DB",
		})
		var nBind docsync.BindingView
		mustUnmarshalJSON(t, nBindRes.Body.Bytes(), &nBind)
		if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, nBind.ID); err != nil {
			t.Fatal(err)
		}
		nChRes := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
		var nCh docsync.ChangesResponse
		mustUnmarshalJSON(t, nChRes.Body.Bytes(), &nCh)
		var nItem docsync.ItemDelta
		for _, it := range nCh.Items {
			if it.ExternalItemID == "n-lossy-1" {
				nItem = it
			}
		}
		nPush1Res := f.doJSON(http.MethodPut, "/v1/docsync/items/"+nItem.ID, f.userA.token, docsync.PushItemInput{
			ExpectedBaseSHA256:    nItem.BaseSHA256,
			ExpectedRemoteVersion: nItem.RemoteVersion,
			MarkdownBody:          "# Notes\n- bullet one\n",
		})
		if nPush1Res.Code != http.StatusOK {
			t.Fatalf("notion push #1 failed: %d %s", nPush1Res.Code, nPush1Res.Body.String())
		}
		var nPush1 docsync.PushItemResult
		mustUnmarshalJSON(t, nPush1Res.Body.Bytes(), &nPush1)
		nPush2Res := f.doJSON(http.MethodPut, "/v1/docsync/items/"+nItem.ID, f.userA.token, docsync.PushItemInput{
			ExpectedBaseSHA256:    nPush1.BaseSHA256,
			ExpectedRemoteVersion: nPush1.RemoteVersion,
			MarkdownBody:          "# Notes\n- bullet one\n- bullet two\n",
		})
		if nPush2Res.Code != http.StatusOK {
			t.Fatalf("notion consecutive push #2 caused false conflict: %d %s", nPush2Res.Code, nPush2Res.Body.String())
		}
	})

	t.Run("drive_octet_stream_discovery_subfolder_move_and_error_isolation", func(t *testing.T) {
		f := setupDocSyncFixture(t)
		ctx := context.Background()

		f.gdrive.putFile("gd-mv-root", "root", "Workspace", docsync.GoogleFolderMimeType, "", true)
		f.gdrive.putFile("gd-mv-a", "gd-mv-root", "Folder A", docsync.GoogleFolderMimeType, "", true)
		f.gdrive.putFile("gd-mv-b", "gd-mv-root", "Folder B", docsync.GoogleFolderMimeType, "", true)
		f.gdrive.putFile("gd-oct-md", "gd-mv-a", "notes.md", "application/octet-stream", "# Notes\nV1\n", true)

		connID := f.connectProvider(f.userA, "google_drive", "mv-code")
		bindRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
			ConnectionID:        connID,
			ExternalContainerID: "gd-mv-root",
			ContainerKind:       docsync.ContainerGDriveFolder,
			DisplayName:         "Workspace",
		})
		var bind docsync.BindingView
		mustUnmarshalJSON(t, bindRes.Body.Bytes(), &bind)

		// Also create a sibling binding marked ERROR; ProcessDriveChanges must skip it cleanly.
		errBindRes := f.doJSON(http.MethodPost, "/v1/docsync/bindings", f.userA.token, docsync.CreateBindingInput{
			ConnectionID:        connID,
			ExternalContainerID: "gd-missing-folder",
			ContainerKind:       docsync.ContainerGDriveFolder,
			DisplayName:         "Broken",
		})
		var errBind docsync.BindingView
		mustUnmarshalJSON(t, errBindRes.Body.Bytes(), &errBind)
		if _, err := f.db.SQL.ExecContext(ctx, `UPDATE doc_sync_binding SET status = 'ERROR' WHERE id = $1`, errBind.ID); err != nil {
			t.Fatal(err)
		}

		if _, err := f.svc.SyncBinding(ctx, f.orgID, f.userA.userID, bind.ID); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(f.gdrive.lastFilesQuery, "application/octet-stream") {
			t.Fatalf("expected drive discovery query to include application/octet-stream, got %q", f.gdrive.lastFilesQuery)
		}
		chRes := f.doJSON(http.MethodGet, "/v1/docsync/changes?cursor=0", f.userA.token, nil)
		var ch docsync.ChangesResponse
		mustUnmarshalJSON(t, chRes.Body.Bytes(), &ch)
		if len(ch.Items) != 1 || ch.Items[0].SubfolderName != "Workspace / Folder A" {
			t.Fatalf("expected application/octet-stream notes.md in Workspace / Folder A, got %+v", ch.Items)
		}
		item := ch.Items[0]

		// Push an edit, then move file to Folder B without changing body -> MUST emit delta!
		pushRes := f.doJSON(http.MethodPut, "/v1/docsync/items/"+item.ID, f.userA.token, docsync.PushItemInput{
			ExpectedBaseSHA256:    item.BaseSHA256,
			ExpectedRemoteVersion: item.RemoteVersion,
			MarkdownBody:          "# Notes\nV2 pushed\n",
		})
		if pushRes.Code != http.StatusOK {
			t.Fatalf("push octet-stream md failed: %d %s", pushRes.Code, pushRes.Body.String())
		}
		var pushOut docsync.PushItemResult
		mustUnmarshalJSON(t, pushRes.Body.Bytes(), &pushOut)

		f.gdrive.mu.Lock()
		f.gdrive.files["gd-oct-md"].Parents = []string{"gd-mv-b"}
		f.gdrive.pendingChanges = []string{"gd-oct-md"}
		f.gdrive.mu.Unlock()

		if _, err := f.svc.ProcessDriveChanges(ctx, f.orgID, f.userA.userID, connID); err != nil {
			t.Fatalf("ProcessDriveChanges failed with sibling ERROR binding: %v", err)
		}
		mvRes := f.doJSON(http.MethodGet, fmt.Sprintf("/v1/docsync/changes?cursor=%d", pushOut.Revision), f.userA.token, nil)
		if mvRes.Code != http.StatusOK {
			t.Fatalf("changes after move: %d", mvRes.Code)
		}
		var mvCh docsync.ChangesResponse
		mustUnmarshalJSON(t, mvRes.Body.Bytes(), &mvCh)
		if len(mvCh.Items) != 1 || mvCh.Items[0].SubfolderName != "Workspace / Folder B" || mvCh.Items[0].DanteFolderID == item.DanteFolderID {
			t.Fatalf("expected folder move delta to Workspace / Folder B (not suppressed as echo), got %+v", mvCh.Items)
		}
	})

	t.Run("casa_headers_cross_org_replay_isolation_and_cross_process_refresh_recovery", func(t *testing.T) {
		f := setupDocSyncFixture(t)
		ctx := context.Background()

		// 1. CASA DAST defensive security headers across public, authenticated, and OAuth callback routes.
		for _, req := range []*http.Request{
			httptest.NewRequest(http.MethodGet, "/v1/docsync/health", nil),
			httptest.NewRequest(http.MethodGet, "/v1/docsync/connections/notion/callback?state=s&code=c", nil),
		} {
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			for hdr, want := range map[string]string{
				"Cache-Control":           "no-store",
				"X-Content-Type-Options":  "nosniff",
				"Referrer-Policy":         "no-referrer",
				"X-Frame-Options":         "DENY",
				"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
			} {
				if got := rec.Header().Get(hdr); got != want {
					t.Fatalf("%s header %s=%q want %q", req.URL.Path, hdr, got, want)
				}
			}
		}

		// 2. Single-use rotating refresh token raced across two separate Service instances!
		f.gdrive.singleUseRefresh = true
		f.gdrive.refreshDelay = 40 * time.Millisecond
		connID := f.connectProvider(f.userA, "google_drive", "race-code")
		f.gdrive.mu.Lock()
		f.gdrive.rejectAccessTokens["gd_access_race-code"] = true
		f.gdrive.mu.Unlock()
		if _, err := f.db.SQL.ExecContext(ctx, `
			UPDATE doc_source_connection
			SET token_expires_at = now() - interval '10 minutes'
			WHERE id = $1`, connID); err != nil {
			t.Fatal(err)
		}

		svc2 := docsync.NewService(docsync.Config{
			DB:      f.db.SQL,
			Cipher:  f.cipher,
			Objects: f.objects,
			Auth:    docsync.NewAuthenticator(f.db.SQL, f.authBaseURL, f.docSyncURL),
			GoogleDrive: &docsync.GoogleDriveClient{
				ClientID:     "gdrive-cid",
				ClientSecret: "gdrive-csec",
				AuthBaseURL:  f.gdrive.server.URL + "/auth",
				TokenURL:     f.gdrive.server.URL + "/token",
				RevokeURL:    f.gdrive.server.URL + "/revoke",
				APIBaseURL:   f.gdrive.server.URL,
				HTTP:         f.gdrive.server.Client(),
			},
			PublicBaseURL: f.docSyncURL,
		})

		p := docsync.Principal{OrganizationID: f.orgID, UserID: f.userA.userID, MemberID: f.userA.memberID}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, errs[0] = f.svc.BrowseConnection(ctx, p, connID, "", "", "")
		}()
		go func() {
			defer wg.Done()
			_, errs[1] = svc2.BrowseConnection(ctx, p, connID, "", "", "")
		}()
		wg.Wait()
		if errs[0] != nil || errs[1] != nil {
			t.Fatalf("expected both processes to survive single-use refresh token race, got err0=%v err1=%v", errs[0], errs[1])
		}
		var health string
		if err := f.db.SQL.QueryRowContext(ctx, `SELECT health FROM doc_source_connection WHERE id = $1`, connID).Scan(&health); err != nil || health != string(docsync.HealthConnected) {
			t.Fatalf("expected connection to remain CONNECTED after cross-process refresh race, got %q err=%v", health, err)
		}

		// 3. Cross-org deletion-ledger replay isolation: wrong orgID MUST NOT purge User A's connection or R2 blobs!
		dummyKey := fmt.Sprintf("org/%s/docsync/%s/item-1/base-1234.md", f.orgID, f.userA.userID)
		_ = f.objects.Put(ctx, dummyKey, "text/markdown", strings.NewReader("keep me"))
		changed, err := f.svc.ReplayDocSyncDeletion(ctx, "docsync_connection", "org_other_unrelated", connID)
		if err != nil || changed {
			t.Fatalf("cross-org ReplayDocSyncDeletion must be a no-op, got changed=%v err=%v", changed, err)
		}
		var stillExists int
		if err := f.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM doc_source_connection WHERE id = $1`, connID).Scan(&stillExists); err != nil || stillExists != 1 {
			t.Fatalf("cross-org replay deleted connection! count=%d err=%v", stillExists, err)
		}
		if !f.objects.hasKey(dummyKey) {
			t.Fatal("cross-org replay deleted another org's R2 overflow blob!")
		}
	})
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
