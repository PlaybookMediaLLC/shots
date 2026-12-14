package product

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/hubclient"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/google/uuid"
)

type FounderHubResourceAction struct {
	Action       string          `json:"action"`
	ResourceType string          `json:"resourceType"`
	SourceID     string          `json:"sourceId"`
	Title        string          `json:"title"`
	Payload      json.RawMessage `json:"payload"`
	WorkspaceID  *uuid.UUID      `json:"workspaceId"`
	ShareID      *uuid.UUID      `json:"shareId"`
	GuestID      *uuid.UUID      `json:"guestId"`
	Email        string          `json:"email"`
}

type FounderHubShareWorkspace struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

func (c *Configuration) FounderHubShareWorkspaces(ctx context.Context, actor Actor) ([]FounderHubShareWorkspace, error) {
	ctx = ensureActorViewer(ctx, actor)
	if !actor.IsSession() {
		return nil, publishing.ErrForbidden
	}
	if err := c.AuthorizeSession(ctx, actor); err != nil {
		return nil, err
	}
	profile, err := c.GetFounderHubProfile(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	result := []FounderHubShareWorkspace{}
	for _, workspace := range profile.Workspaces {
		if slices.Contains(workspace.Permissions, "workspace:read") {
			result = append(result, FounderHubShareWorkspace{ID: workspace.WorkspaceID, Name: workspace.Name})
		}
	}
	return result, nil
}

// FounderHubResourceAction forwards shared-resource management over Founder
// Hub's authenticated `/internal/resources` HTTP API (Separate-DB Phase 4).
func (c *Configuration) FounderHubResourceAction(ctx context.Context, actor Actor, input FounderHubResourceAction) (json.RawMessage, error) {
	ctx = ensureActorViewer(ctx, actor)
	if !actor.IsSession() {
		return nil, publishing.ErrForbidden
	}
	if c.founderHubClient == nil {
		return nil, ErrStorageUnavailable
	}
	switch input.Action {
	case "list":
	case "publish":
		if !json.Valid(input.Payload) || len(input.Payload) > 1_900_000 {
			return nil, ErrInvalidInput
		}
	case "guests", "delete":
		if input.ShareID == nil {
			return nil, ErrInvalidInput
		}
	case "invite":
		if input.ShareID == nil || len(input.Email) > 320 {
			return nil, ErrInvalidInput
		}
	case "revoke":
		if input.GuestID == nil {
			return nil, ErrInvalidInput
		}
	default:
		return nil, ErrInvalidInput
	}
	if (input.Action == "list" || input.Action == "publish") && !slices.Contains([]string{"folder", "template", "automation"}, input.ResourceType) {
		return nil, ErrInvalidInput
	}
	if err := c.AuthorizeSession(ctx, actor); err != nil {
		return nil, err
	}
	profile, err := c.GetFounderHubProfile(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	entitlements := []string{}
	for _, ws := range profile.Workspaces {
		if (ws.Features["founder_hub:pro"] || ws.Features["workspace:paid"]) && slices.Contains(ws.Permissions, "workspace:read") {
			entitlements = []string{"hyprnote_pro"}
			break
		}
	}
	email := ""
	if profile.User != nil {
		email = profile.User.Email
	}
	req := hubclient.ResourceActionRequest{
		Principal: hubclient.Principal{
			AccountUserID: profile.AccountUserID.String(),
			Email:         email,
			Revision:      profile.Revision,
			SessionID:     actor.SessionID,
			Entitlements:  entitlements,
		},
		Action:       input.Action,
		ResourceType: input.ResourceType,
		SourceID:     input.SourceID,
		Title:        input.Title,
		Payload:      input.Payload,
		Email:        input.Email,
	}
	if input.WorkspaceID != nil {
		ws := input.WorkspaceID.String()
		req.WorkspaceID = &ws
	}
	if input.ShareID != nil {
		s := input.ShareID.String()
		req.ShareID = &s
	}
	if input.GuestID != nil {
		g := input.GuestID.String()
		req.GuestID = &g
	}
	result, err := c.founderHubClient.ResourceAction(ctx, req)
	if err != nil {
		return nil, mapHubClientError(err)
	}
	return result, nil
}
