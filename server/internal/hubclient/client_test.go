package hubclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

const testServiceToken = "hub-internal-service-token-thirty-two-bytes"

func TestNewValidatesOriginAndToken(t *testing.T) {
	if _, err := New("https://hub.example", "too-short", nil); err == nil {
		t.Fatal("expected short token to fail")
	}
	if _, err := New("http://hub.example", testServiceToken, nil); err == nil {
		t.Fatal("expected non-loopback http origin to fail")
	}
	if _, err := New("http://127.0.0.1:3001", testServiceToken, nil); err != nil {
		t.Fatalf("expected loopback http to succeed: %v", err)
	}
	if _, err := New("https://hub.example", testServiceToken, nil); err != nil {
		t.Fatalf("expected https origin to succeed: %v", err)
	}
}

func TestClientCallsInternalEndpointsWithServiceHeader(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(ServiceTokenHeader) != testServiceToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/internal/nango/connections":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/internal/nango/connections":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/internal/accounts/acct-1/deletion-blockers":
			_ = json.NewEncoder(w).Encode(DeletionBlockersResponse{
				Blockers: []DeletionBlocker{{WorkspaceID: "ws-1", OrganizationID: "org-1"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/internal/accounts/acct-1/deletion":
			_ = json.NewEncoder(w).Encode(AccountDeletionResponse{State: "complete"})
		case r.Method == http.MethodPost && r.URL.Path == "/internal/resources":
			http.Error(w, "forbidden", http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := New(server.URL, testServiceToken, server.Client())
	if err != nil {
		t.Fatal(err)
	}

	wsID := "db2ddcf4-8e8e-45a7-b5b2-97b5fa0a0737"
	if err := client.UpsertNangoConnection(context.Background(), UpsertNangoConnectionRequest{
		AccountUserID: "acct-1",
		WorkspaceID:   &wsID,
		IntegrationID: "hubspot",
		ConnectionID:  "conn-1",
		Provider:      "hubspot",
	}); err != nil {
		t.Fatalf("upsert failed: %v", err)
	}
	if err := client.DeleteNangoConnection(context.Background(), DeleteNangoConnectionRequest{
		AccountUserID: "acct-1",
		WorkspaceID:   &wsID,
		IntegrationID: "hubspot",
		ConnectionID:  "conn-1",
	}); err != nil {
		t.Fatalf("delete failed: %v", err)
	}

	blockers, err := client.DeletionBlockers(context.Background(), "acct-1")
	if err != nil || len(blockers) != 1 || blockers[0].OrganizationID != "org-1" {
		t.Fatalf("unexpected blockers=%v err=%v", blockers, err)
	}

	status, err := client.BeginAccountDeletion(context.Background(), "acct-1")
	if err != nil || status.State != "complete" {
		t.Fatalf("unexpected deletion status=%v err=%v", status, err)
	}

	if _, err := client.ResourceAction(context.Background(), ResourceActionRequest{Action: "list"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}
