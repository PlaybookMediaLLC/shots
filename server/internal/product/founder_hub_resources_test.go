package product

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/hubclient"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/google/uuid"
)

func TestFounderHubSharedLibraryUsesShotsIdentityAndRevocableAccess(t *testing.T) {
	w, guest := newTestWorkspace(t), newTestWorkspace(t)
	const hubToken = "test-hub-internal-service-token-thirty-two-bytes"

	type shareRecord struct {
		ID      string
		OwnerID string
		Guests  map[string]string // guestID -> email
	}
	var mu sync.Mutex
	shares := map[string]*shareRecord{}

	hubServer := httptest.NewServer(http.HandlerFunc(func(wr http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-hub-internal-service") != hubToken {
			wr.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/internal/resources" || r.Method != http.MethodPost {
			wr.WriteHeader(http.StatusNotFound)
			return
		}
		var req hubclient.ResourceActionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			wr.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch req.Action {
		case "publish":
			if !slices.Contains(req.Principal.Entitlements, "hyprnote_pro") {
				wr.WriteHeader(http.StatusForbidden)
				return
			}
			id := uuid.NewString()
			shares[id] = &shareRecord{ID: id, OwnerID: req.Principal.AccountUserID, Guests: map[string]string{}}
			_ = json.NewEncoder(wr).Encode([]map[string]any{{"share_id": id}})
		case "list":
			out := []map[string]any{}
			for _, s := range shares {
				if s.OwnerID == req.Principal.AccountUserID {
					out = append(out, map[string]any{"share_id": s.ID, "access_kind": "owner"})
					continue
				}
				for _, email := range s.Guests {
					if email == req.Principal.Email {
						out = append(out, map[string]any{"share_id": s.ID, "access_kind": "guest"})
						break
					}
				}
			}
			_ = json.NewEncoder(wr).Encode(out)
		case "delete":
			if req.ShareID == nil || shares[*req.ShareID] == nil || shares[*req.ShareID].OwnerID != req.Principal.AccountUserID {
				wr.WriteHeader(http.StatusForbidden)
				return
			}
			delete(shares, *req.ShareID)
			_, _ = wr.Write([]byte(`{"deleted":true}`))
		case "invite":
			if req.ShareID == nil || shares[*req.ShareID] == nil || shares[*req.ShareID].OwnerID != req.Principal.AccountUserID {
				wr.WriteHeader(http.StatusForbidden)
				return
			}
			guestID := uuid.NewString()
			shares[*req.ShareID].Guests[guestID] = req.Email
			_ = json.NewEncoder(wr).Encode([]map[string]any{{"guest_id": guestID}})
		case "revoke":
			if req.GuestID == nil {
				wr.WriteHeader(http.StatusBadRequest)
				return
			}
			for _, s := range shares {
				if s.OwnerID == req.Principal.AccountUserID {
					delete(s.Guests, *req.GuestID)
				}
			}
			_, _ = wr.Write([]byte(`{"revoked":true}`))
		default:
			wr.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer hubServer.Close()

	hubClient, err := hubclient.New(hubServer.URL, hubToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.repo.WithFounderHubClient(hubClient)
	guest.repo.WithFounderHubClient(hubClient)

	input := FounderHubResourceAction{Action: "publish", ResourceType: "template", SourceID: "private-template", Title: "Review", Payload: json.RawMessage(`{"version":1,"template":{"title":"Review","description":"","category":"","icon":{"type":"emoji","value":"📝"},"targets":[],"sections":[]}}`)}
	if _, err := w.repo.FounderHubResourceAction(w.ctx, w.owner, input); !errors.Is(err, publishing.ErrForbidden) {
		t.Fatal("unpaid sharing accepted", err)
	}
	subscribe(t, w.ctx, w.repo, w.org, "pro")
	result, err := w.repo.FounderHubResourceAction(w.ctx, w.owner, input)
	if err != nil {
		t.Fatal(err)
	}
	var published []struct {
		ID uuid.UUID `json:"share_id"`
	}
	if err := json.Unmarshal(result, &published); err != nil || len(published) != 1 {
		t.Fatalf("publish: %s %v", result, err)
	}
	shareID := published[0].ID
	list := FounderHubResourceAction{Action: "list", ResourceType: "template"}
	result, err = guest.repo.FounderHubResourceAction(guest.ctx, guest.owner, list)
	if err != nil || string(result) != "[]\n" && string(result) != "[]" {
		t.Fatalf("private library leaked: %s %v", result, err)
	}
	if _, err := guest.repo.FounderHubResourceAction(guest.ctx, guest.owner, FounderHubResourceAction{Action: "delete", ShareID: &shareID}); !errors.Is(err, publishing.ErrForbidden) {
		t.Fatal("foreign owner deleted a share", err)
	}
	person, err := guest.repo.GetCurrentUser(guest.ctx, guest.owner)
	if err != nil {
		t.Fatal(err)
	}
	result, err = w.repo.FounderHubResourceAction(w.ctx, w.owner, FounderHubResourceAction{Action: "invite", ShareID: &shareID, Email: person.Email})
	if err != nil {
		t.Fatal(err)
	}
	var grants []struct {
		ID uuid.UUID `json:"guest_id"`
	}
	if err := json.Unmarshal(result, &grants); err != nil || len(grants) != 1 {
		t.Fatalf("grant: %s %v", result, err)
	}
	result, err = guest.repo.FounderHubResourceAction(guest.ctx, guest.owner, list)
	if err != nil {
		t.Fatal(err)
	}
	var resources []struct {
		ID     uuid.UUID `json:"share_id"`
		Access string    `json:"access_kind"`
	}
	if err := json.Unmarshal(result, &resources); err != nil || len(resources) != 1 || resources[0].ID != shareID || resources[0].Access != "guest" {
		t.Fatalf("named guest access: %s %v", result, err)
	}
	if _, err := w.repo.FounderHubResourceAction(w.ctx, w.owner, FounderHubResourceAction{Action: "revoke", GuestID: &grants[0].ID}); err != nil {
		t.Fatal(err)
	}
	result, err = guest.repo.FounderHubResourceAction(guest.ctx, guest.owner, list)
	if err != nil || (string(result) != "[]" && string(result) != "[]\n") {
		t.Fatalf("revoked guest retained access: %s %v", result, err)
	}
	w.exec(t, `UPDATE "session" SET "expiresAt"=now()-interval '1 second' WHERE id=$1`, w.owner.SessionID)
	if _, err := w.repo.FounderHubResourceAction(w.ctx, w.owner, list); !errors.Is(err, publishing.ErrUnauthorized) {
		t.Fatal("expired Shots session accepted", err)
	}
}
