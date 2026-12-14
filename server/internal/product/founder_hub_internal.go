package product

import (
	"context"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/hubclient"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/google/uuid"
)

// WithFounderHubClient attaches the authenticated HTTP client used to call
// Founder Hub's `/internal/*` API (replacing direct `founder_hub.*` SQL).
func (c *Configuration) WithFounderHubClient(client *hubclient.Client) *Configuration {
	c.founderHubClient = client
	return c
}

// FounderHubAccountSnapshot is the Separate-DB Phase 3 internal identity view
// keyed by `accountUserId` (including deleting/deleted status for reconciliation).
type FounderHubAccountSnapshot struct {
	AccountUserID uuid.UUID             `json:"accountUserId"`
	Status        string                `json:"status"`
	Revision      string                `json:"revision"`
	EmailVerified bool                  `json:"emailVerified"`
	CreatedAt     time.Time             `json:"createdAt"`
	User          *CurrentUser          `json:"user,omitempty"`
	Workspaces    []FounderHubWorkspace `json:"workspaces"`
}

// FounderHubWorkspaceSnapshot is the Separate-DB Phase 3 internal workspace view
// keyed by `workspaceId`, including `validUntil` and `deleted`.
type FounderHubWorkspaceSnapshot struct {
	WorkspaceID    uuid.UUID          `json:"workspaceId"`
	OrganizationID string             `json:"organizationId"`
	Name           string             `json:"name"`
	OwnerUserID    uuid.UUID          `json:"ownerUserId"`
	Owner          *FounderHubMember  `json:"owner,omitempty"`
	Deleted        bool               `json:"deleted"`
	ValidUntil     *time.Time         `json:"validUntil"`
	Revision       string             `json:"revision"`
	Features       map[string]bool    `json:"features"`
	Members        []FounderHubMember `json:"members"`
}

// FounderHubChangeEntry is one change-feed event from `platform_founder_hub_change`.
type FounderHubChangeEntry struct {
	Seq  int64     `json:"seq"`
	Kind string    `json:"kind"`
	ID   uuid.UUID `json:"id"`
	At   time.Time `json:"at"`
}

// FounderHubChangesPage is returned by `GET /v1/internal/founder-hub/changes`.
type FounderHubChangesPage struct {
	Changes    []FounderHubChangeEntry `json:"changes"`
	NextCursor int64                   `json:"nextCursor"`
}

// FounderHubWorkspacesPage lists mapped workspace UUIDs for nightly full refresh.
type FounderHubWorkspacesPage struct {
	Workspaces []uuid.UUID `json:"workspaces"`
	NextCursor string      `json:"nextCursor,omitempty"`
}

// GetFounderHubAccountSnapshot resolves an account snapshot by accountUserId UUID,
// reporting `deleting` or `deleted` instead of 401 so the Hub reconciler can project it.
func (c *Configuration) GetFounderHubAccountSnapshot(ctx context.Context, accountUserID string) (*FounderHubAccountSnapshot, error) {
	ctx = withSystemViewer(ctx, "product:founder-hub-account-snapshot")
	parsedID, err := uuid.Parse(accountUserID)
	if err != nil {
		return nil, ErrInvalidInput
	}
	var shotsUserID string
	var status string
	err = c.client.PlatformQuery(ctx, `
		SELECT identity."userId",
		       CASE
		         WHEN u.id IS NULL THEN 'deleted'
		         WHEN EXISTS (
		           SELECT 1 FROM account_deletion_request adr
		           WHERE adr."userId" = u.id AND adr.status = 'COMPLETED'
		         ) THEN 'deleted'
		         WHEN EXISTS (
		           SELECT 1 FROM account_deletion_request adr
		           WHERE adr."userId" = u.id AND adr.status = 'PROCESSING'
		         ) THEN 'deleting'
		         ELSE 'active'
		       END AS status
		FROM platform_founder_hub_user identity
		LEFT JOIN "user" u ON u.id = identity."userId"
		WHERE identity."accountUserId" = $1`, []any{parsedID}, func(row entsql.ColumnScanner) error {
		return row.Scan(&shotsUserID, &status)
	})
	if err != nil {
		return nil, err
	}
	if shotsUserID == "" {
		return nil, publishing.ErrNotFound
	}
	if status != "active" {
		return &FounderHubAccountSnapshot{
			AccountUserID: parsedID,
			Status:        status,
			Revision:      "0",
			Workspaces:    []FounderHubWorkspace{},
		}, nil
	}
	profile, err := c.GetFounderHubProfile(ctx, shotsUserID)
	if err != nil {
		return nil, err
	}
	return &FounderHubAccountSnapshot{
		AccountUserID: profile.AccountUserID,
		Status:        "active",
		Revision:      profile.Revision,
		EmailVerified: profile.EmailVerified,
		CreatedAt:     profile.CreatedAt,
		User:          profile.User,
		Workspaces:    profile.Workspaces,
	}, nil
}

// GetFounderHubWorkspaceSnapshot resolves a workspace snapshot by workspaceId UUID.
func (c *Configuration) GetFounderHubWorkspaceSnapshot(ctx context.Context, workspaceID string) (*FounderHubWorkspaceSnapshot, error) {
	ctx = withSystemViewer(ctx, "product:founder-hub-workspace-snapshot")
	parsedID, err := uuid.Parse(workspaceID)
	if err != nil {
		return nil, ErrInvalidInput
	}
	var orgID, name string
	var deleted bool
	var ownerShotsUserID string
	err = c.client.PlatformQuery(ctx, `
		SELECT mapping."organizationId",
		       COALESCE(o.name, ''),
		       (o.id IS NULL OR EXISTS (
		         SELECT 1 FROM workspace_deletion wd
		         WHERE wd."organizationId" = mapping."organizationId" AND wd.status <> 'CANCELLED'
		       )) AS deleted,
		       COALESCE((
		         SELECT m."userId" FROM member m
		         WHERE m."organizationId" = mapping."organizationId" AND position('owner' in m.role) > 0
		         ORDER BY m."createdAt" ASC LIMIT 1
		       ), '') AS owner_user_id
		FROM platform_founder_hub_workspace mapping
		LEFT JOIN organization o ON o.id = mapping."organizationId"
		WHERE mapping."workspaceId" = $1`, []any{parsedID}, func(row entsql.ColumnScanner) error {
		return row.Scan(&orgID, &name, &deleted, &ownerShotsUserID)
	})
	if err != nil {
		return nil, err
	}
	if orgID == "" {
		return nil, publishing.ErrNotFound
	}
	if deleted || ownerShotsUserID == "" {
		return &FounderHubWorkspaceSnapshot{
			WorkspaceID:    parsedID,
			OrganizationID: orgID,
			Name:           name,
			Deleted:        true,
			Revision:       "0",
			Features:       map[string]bool{},
			Members:        []FounderHubMember{},
		}, nil
	}
	profile, err := c.GetFounderHubProfile(ctx, ownerShotsUserID)
	if err != nil {
		return nil, err
	}
	for _, ws := range profile.Workspaces {
		if ws.WorkspaceID == parsedID {
			var validUntil *time.Time
			if err := c.client.PlatformQuery(ctx, `
				SELECT COALESCE("validUntil", "graceUntil")
				FROM workspace_entitlement
				WHERE "organizationId" = $1`, []any{orgID}, func(row entsql.ColumnScanner) error {
				return row.Scan(&validUntil)
			}); err != nil {
				return nil, err
			}
			return &FounderHubWorkspaceSnapshot{
				WorkspaceID:    ws.WorkspaceID,
				OrganizationID: ws.OrganizationID,
				Name:           ws.Name,
				OwnerUserID:    ws.OwnerUserID,
				Owner:          ws.Owner,
				Deleted:        false,
				ValidUntil:     validUntil,
				Revision:       profile.Revision,
				Features:       ws.Features,
				Members:        ws.Members,
			}, nil
		}
	}
	// Mapping exists in platform_founder_hub_workspace, but the workspace is no longer
	// active in the owner's authority view; return a deleted snapshot so the reconciler
	// cleanly soft-deletes the mirror instead of wedging on 404.
	return &FounderHubWorkspaceSnapshot{
		WorkspaceID:    parsedID,
		OrganizationID: orgID,
		Name:           name,
		Deleted:        true,
		Revision:       "0",
		Features:       map[string]bool{},
		Members:        []FounderHubMember{},
	}, nil
}

// ListFounderHubChanges returns ordered authority changes after `afterSeq`.
func (c *Configuration) ListFounderHubChanges(ctx context.Context, afterSeq int64, limit int) (*FounderHubChangesPage, error) {
	ctx = withSystemViewer(ctx, "product:founder-hub-changes")
	if limit <= 0 {
		limit = 200
	}
	if limit > 500 {
		limit = 500
	}
	changes := []FounderHubChangeEntry{}
	nextCursor := afterSeq
	err := c.client.PlatformQuery(ctx, `
		SELECT seq, kind, entity_id, at
		FROM platform_founder_hub_change
		WHERE seq > $1
		ORDER BY seq ASC
		LIMIT $2`, []any{afterSeq, limit}, func(row entsql.ColumnScanner) error {
		var entry FounderHubChangeEntry
		if err := row.Scan(&entry.Seq, &entry.Kind, &entry.ID, &entry.At); err != nil {
			return err
		}
		changes = append(changes, entry)
		if entry.Seq > nextCursor {
			nextCursor = entry.Seq
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &FounderHubChangesPage{Changes: changes, NextCursor: nextCursor}, nil
}

// ListFounderHubWorkspaces returns a cursor-paginated list of mapped workspace UUIDs.
func (c *Configuration) ListFounderHubWorkspaces(ctx context.Context, afterID string, limit int) (*FounderHubWorkspacesPage, error) {
	ctx = withSystemViewer(ctx, "product:founder-hub-workspaces")
	if limit <= 0 {
		limit = 200
	}
	if limit > 500 {
		limit = 500
	}
	workspaces := []uuid.UUID{}
	var err error
	if afterID == "" {
		err = c.client.PlatformQuery(ctx, `
			SELECT "workspaceId"
			FROM platform_founder_hub_workspace
			ORDER BY "workspaceId" ASC
			LIMIT $1`, []any{limit}, func(row entsql.ColumnScanner) error {
			var id uuid.UUID
			if err := row.Scan(&id); err != nil {
				return err
			}
			workspaces = append(workspaces, id)
			return nil
		})
	} else {
		parsedAfter, parseErr := uuid.Parse(afterID)
		if parseErr != nil {
			return nil, ErrInvalidInput
		}
		err = c.client.PlatformQuery(ctx, `
			SELECT "workspaceId"
			FROM platform_founder_hub_workspace
			WHERE "workspaceId" > $1
			ORDER BY "workspaceId" ASC
			LIMIT $2`, []any{parsedAfter, limit}, func(row entsql.ColumnScanner) error {
			var id uuid.UUID
			if err := row.Scan(&id); err != nil {
				return err
			}
			workspaces = append(workspaces, id)
			return nil
		})
	}
	if err != nil {
		return nil, err
	}
	nextCursor := ""
	if len(workspaces) == limit {
		nextCursor = workspaces[len(workspaces)-1].String()
	}
	return &FounderHubWorkspacesPage{Workspaces: workspaces, NextCursor: nextCursor}, nil
}
