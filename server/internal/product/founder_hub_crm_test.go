package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/hubclient"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
)

func TestFounderHubNangoListsOnlyRequestedUsersCRMConnections(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/connections" || r.URL.Query().Get("endUserId") != "user-1" {
			t.Errorf("unexpected Nango request: %s", r.URL.String())
		}
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("authorization header missing")
		}
		_, _ = w.Write([]byte(`{"connections":[{"provider_config_key":"hubspot","connection_id":"owned","end_user":{"id":"user-1"}},{"provider_config_key":"salesforce","connection_id":"foreign","end_user":{"id":"user-2"}},{"provider_config_key":"not-allowed","connection_id":"unexpected","end_user":{"id":"user-1"}}]}`))
	}))
	defer server.Close()

	got, err := NewFounderHubNangoClient("secret", server.URL, "").listConnections(context.Background(), "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].IntegrationID != "hubspot" || got[0].ConnectionID != "owned" {
		t.Fatalf("connections = %#v", got)
	}
}

func TestFounderHubNangoCreatesProviderScopedSession(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/connect/sessions" {
			t.Errorf("unexpected Nango request: %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			EndUser struct {
				ID    string `json:"id"`
				Email string `json:"email"`
			} `json:"end_user"`
			Allowed []string `json:"allowed_integrations"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.EndUser.ID != "user-1" || body.EndUser.Email != "user@example.com" || len(body.Allowed) != 1 || body.Allowed[0] != "attio" {
			t.Errorf("unexpected connect session body: %#v", body)
		}
		_, _ = w.Write([]byte(`{"data":{"token":"session-token","expires_at":"2026-11-10T20:00:00Z"}}`))
	}))
	defer server.Close()

	got, err := NewFounderHubNangoClient("secret", server.URL, "https://connect.example.test").createSession(context.Background(), "user-1", "user@example.com", nil, FounderHubCRMConnectInput{Provider: "attio", Mode: "connect"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Token != "session-token" || got.Mode != "connect" || got.APIURL != server.URL || got.ConnectURL != "https://connect.example.test" {
		t.Fatalf("session = %#v", got)
	}
}

func TestFounderHubNangoRejectsMissingConnectionList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	if _, err := NewFounderHubNangoClient("secret", server.URL, "").listConnections(context.Background(), "user-1"); err == nil {
		t.Fatal("malformed Nango response was accepted as an empty connection list")
	}
}

func TestFounderHubNangoGetConnectionEnforcesWorkspaceVsPersonalScope(t *testing.T) {
	wsA := "30000000-0000-4000-8000-000000000001"
	wsB := "30000000-0000-4000-8000-000000000002"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"connection_id":"conn-ws","provider_config_key":"hubspot","provider":"hubspot","end_user":{"id":"creator-1","tags":{"end_user_organization_id":"` + wsA + `"}},"organization":{"id":"` + wsA + `"}}}`))
	}))
	defer server.Close()

	client := NewFounderHubNangoClient("secret", server.URL, "")
	// Personal-scope (workspaceID == nil) MUST reject a workspace-tagged connection even for its creator.
	if _, err := client.getConnection(context.Background(), "creator-1", nil, "hubspot", "conn-ws"); !errors.Is(err, publishing.ErrForbidden) {
		t.Fatalf("personal getConnection on workspace-tagged connection = %v, want ErrForbidden", err)
	}
	// A different workspace admin (not the original creator) succeeds when workspaceID matches.
	if conn, err := client.getConnection(context.Background(), "admin-2", &wsA, "hubspot", "conn-ws"); err != nil || conn == nil || conn.ConnectionID != "conn-ws" {
		t.Fatalf("matching workspace admin getConnection = (%#v, %v), want conn-ws", conn, err)
	}
	// A mismatched workspaceID is rejected.
	if _, err := client.getConnection(context.Background(), "creator-1", &wsB, "hubspot", "conn-ws"); !errors.Is(err, publishing.ErrForbidden) {
		t.Fatalf("mismatched workspace getConnection = %v, want ErrForbidden", err)
	}
}

func TestFounderHubCRMRegistrationPersistsForNativeConsumersAndDisconnectRemovesIt(t *testing.T) {
	w := newTestWorkspace(t)
	profile, err := w.repo.GetFounderHubProfile(w.ctx, w.owner.UserID)
	if err != nil {
		t.Fatal(err)
	}
	userID := profile.AccountUserID.String()
	const hubToken = "test-hub-internal-service-token-thirty-two-bytes"
	var registered atomic.Int32
	hubServer := httptest.NewServer(http.HandlerFunc(func(wr http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-hub-internal-service") != hubToken {
			wr.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/internal/nango/connections" {
			wr.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.Method {
		case http.MethodPost:
			registered.Add(1)
			wr.WriteHeader(http.StatusNoContent)
		case http.MethodDelete:
			if registered.Load() > 0 {
				registered.Add(-1)
			}
			wr.WriteHeader(http.StatusNoContent)
		default:
			wr.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer hubServer.Close()
	hubClient, err := hubclient.New(hubServer.URL, hubToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	var listRequests atomic.Int32
	var unhealthy atomic.Bool
	var remoteDeleted atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(wr http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/connections/conn-1":
			if remoteDeleted.Load() {
				wr.WriteHeader(http.StatusNotFound)
			} else if unhealthy.Load() {
				_, _ = fmt.Fprintf(wr, `{"connection_id":"conn-1","provider_config_key":"hubspot","provider":"hubspot","end_user":{"id":%q},"errors":[{"type":"auth"}]}`, userID)
			} else {
				_, _ = fmt.Fprintf(wr, `{"connection_id":"conn-1","provider_config_key":"hubspot","provider":"hubspot","end_user":{"id":%q},"errors":[]}`, userID)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/connections":
			listRequests.Add(1)
			if remoteDeleted.Load() {
				_, _ = wr.Write([]byte(`{"connections":[]}`))
			} else if unhealthy.Load() {
				_, _ = fmt.Fprintf(wr, `{"connections":[{"provider_config_key":"hubspot","provider":"hubspot","connection_id":"conn-1","end_user":{"id":%q},"errors":[{"type":"auth"}]}]}`, userID)
			} else {
				_, _ = fmt.Fprintf(wr, `{"connections":[{"provider_config_key":"hubspot","provider":"hubspot","connection_id":"conn-1","end_user":{"id":%q},"errors":[]}]}`, userID)
			}
		case r.Method == http.MethodDelete && r.URL.Path == "/connections/conn-1":
			remoteDeleted.Store(true)
			wr.WriteHeader(http.StatusNoContent)
		default:
			wr.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	repo := w.repo.WithFounderHubNango(NewFounderHubNangoClient("secret", server.URL, "")).WithFounderHubClient(hubClient)
	input := FounderHubCRMRegisterInput{Provider: "hubspot", ConnectionID: "conn-1"}
	unhealthy.Store(true)
	if err := repo.RegisterFounderHubCRMConnection(w.ctx, w.owner, input); !errors.Is(err, publishing.ErrConflict) {
		t.Fatalf("unhealthy remote connection registration error=%v", err)
	}
	unhealthy.Store(false)
	if err := repo.RegisterFounderHubCRMConnection(w.ctx, w.owner, input); err != nil {
		t.Fatal(err)
	}
	if registered.Load() != 1 {
		t.Fatalf("native connection rows=%d", registered.Load())
	}
	if err := repo.DeleteFounderHubCRMConnection(w.ctx, w.owner, "hubspot", "conn-1"); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteFounderHubCRMConnection(w.ctx, w.owner, "hubspot", "conn-1"); err != nil {
		t.Fatalf("repeated disconnect after Nango deletion failed: %v", err)
	}
	if registered.Load() != 0 {
		t.Fatalf("native connection rows after disconnect=%d", registered.Load())
	}
	if _, err := w.db.SQL.ExecContext(w.ctx, `DELETE FROM session WHERE id=$1`, w.owner.SessionID); err != nil {
		t.Fatal(err)
	}
	before := listRequests.Load()
	if _, err := repo.ListFounderHubCRMConnections(w.ctx, w.owner); err == nil {
		t.Fatal("revoked Shots session still listed CRM connections")
	}
	if listRequests.Load() != before {
		t.Fatal("Nango was called after the Shots session was revoked")
	}
}

func TestFounderHubCRMReconnectRejectsAnotherUsersConnection(t *testing.T) {
	w := newTestWorkspace(t)
	var sessionRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(wr http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/connections/foreign" {
			_, _ = wr.Write([]byte(`{"connection_id":"foreign","provider_config_key":"hubspot","provider":"hubspot","end_user":{"id":"someone-else"},"errors":[]}`))
			return
		}
		if r.Method == http.MethodPost {
			sessionRequests.Add(1)
		}
		wr.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	repo := w.repo.WithFounderHubNango(NewFounderHubNangoClient("secret", server.URL, ""))
	_, err := repo.CreateFounderHubCRMConnectSession(w.ctx, w.owner, FounderHubCRMConnectInput{Provider: "hubspot", Mode: "reconnect", ConnectionID: "foreign"})
	if !errors.Is(err, publishing.ErrForbidden) {
		t.Fatalf("foreign reconnect error=%v", err)
	}
	if sessionRequests.Load() != 0 {
		t.Fatal("Nango reconnect session was requested for another user's connection")
	}
}
