package product

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/permissiongroup"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformoauthclient"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformoauthconsent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/platformoauthrefreshtoken"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacedeletion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/workspaceroles"
	"github.com/google/uuid"
)

type FounderHubMember struct {
	EmailVerified     bool         `json:"emailVerified"`
	CreatedAt         time.Time    `json:"createdAt"`
	User              *CurrentUser `json:"user"`
	AccountUserID     uuid.UUID    `json:"accountUserId"`
	Role              string       `json:"role"`
	DeniedPermissions []string     `json:"deniedPermissions"`
	Permissions       []string     `json:"permissions"`
}

type FounderHubWorkspace struct {
	OrganizationID    string             `json:"organizationId"`
	WorkspaceID       uuid.UUID          `json:"workspaceId"`
	OwnerUserID       uuid.UUID          `json:"ownerUserId"`
	Name              string             `json:"name"`
	Role              string             `json:"role"`
	DeniedPermissions []string           `json:"deniedPermissions"`
	Permissions       []string           `json:"permissions"`
	Features          map[string]bool    `json:"features"`
	Members           []FounderHubMember `json:"members"`
	Owner             *FounderHubMember  `json:"owner"`
}

type FounderHubProfile struct {
	EmailVerified bool                  `json:"emailVerified"`
	Revision      string                `json:"revision"`
	CreatedAt     time.Time             `json:"createdAt"`
	User          *CurrentUser          `json:"user"`
	AccountUserID uuid.UUID             `json:"accountUserId"`
	Workspaces    []FounderHubWorkspace `json:"workspaces"`
}

type FounderHubSession struct {
	*FounderHubProfile
	SessionID string    `json:"sessionId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type FounderHubAuthorization struct {
	UserID    string    `json:"userId"`
	SessionID string    `json:"sessionId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Frequent device polls need live grant checks, not every workspace member's identity.
func (c *Configuration) AuthorizeFounderHubSession(ctx context.Context, actor Actor) (*FounderHubAuthorization, error) {
	ctx = withSystemViewer(ctx, "auth:founder-hub-session")
	current, err := c.authorizeFounderHubGrant(ctx, actor, "shots-founder-hub", "")
	if err != nil {
		return nil, err
	}
	return &FounderHubAuthorization{UserID: actor.UserID, SessionID: current.ID, ExpiresAt: current.ExpiresAt}, nil
}

// Founder Hub credentials are usable only while their Shots session and OAuth grant live.
func (c *Configuration) GetFounderHubSession(ctx context.Context, actor Actor) (*FounderHubSession, error) {
	ctx = withSystemViewer(ctx, "auth:founder-hub-session")
	return c.founderHubSession(ctx, actor, "shots-founder-hub", "")
}

// Opaque API keys have no short JWT expiry, so a revoked refresh grant cannot authorize them.
func (c *Configuration) GetFounderHubKeySession(ctx context.Context, actor Actor) (*FounderHubSession, error) {
	ctx = withSystemViewer(ctx, "auth:founder-hub-session")
	return c.founderHubSession(ctx, actor, "shots-founder-hub", "founder-hub")
}

func (c *Configuration) GetFounderHubConnectorSession(ctx context.Context, actor Actor, clientID string) (*FounderHubSession, error) {
	ctx = withSystemViewer(ctx, "auth:founder-hub-session")
	if clientID == "" || clientID == "shots-founder-hub" || len(clientID) > 160 {
		return nil, publishing.ErrUnauthorized
	}
	return c.founderHubSession(ctx, actor, clientID, "founder-hub:meetings:read")
}

func (c *Configuration) founderHubSession(ctx context.Context, actor Actor, clientID, scope string) (*FounderHubSession, error) {
	current, err := c.authorizeFounderHubGrant(ctx, actor, clientID, scope)
	if err != nil {
		return nil, err
	}
	profile, err := c.GetFounderHubProfile(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	return &FounderHubSession{FounderHubProfile: profile, SessionID: current.ID, ExpiresAt: current.ExpiresAt}, nil
}

func (c *Configuration) authorizeFounderHubGrant(ctx context.Context, actor Actor, clientID, scope string) (*ent.Session, error) {
	current, err := c.auth.AuthorizeSession(ctx, actor.UserID, actor.SessionID)
	if err != nil {
		return nil, err
	}
	if clientID == "shots-founder-hub" {
		now := time.Now()
		var active bool
		if scope == "" {
			err = c.client.PlatformQuery(ctx, `SELECT EXISTS(
				SELECT 1
				FROM "oauthRefreshToken" rt
				JOIN "oauthClient" c ON c."clientId" = rt."clientId"
				WHERE rt."clientId" = $1
				  AND rt."userId" = $2
				  AND rt."sessionId" = $3
				  AND rt."expiresAt" > $4
				  AND COALESCE(c.disabled, false) = false
			)`, []any{clientID, actor.UserID, actor.SessionID, now}, func(row entsql.ColumnScanner) error {
				return row.Scan(&active)
			})
		} else {
			err = c.client.PlatformQuery(ctx, `SELECT rt.scopes
				FROM "oauthRefreshToken" rt
				JOIN "oauthClient" c ON c."clientId" = rt."clientId"
				WHERE rt."clientId" = $1
				  AND rt."userId" = $2
				  AND rt."sessionId" = $3
				  AND rt."expiresAt" > $4
				  AND rt.revoked IS NULL
				  AND COALESCE(c.disabled, false) = false`,
				[]any{clientID, actor.UserID, actor.SessionID, now}, func(row entsql.ColumnScanner) error {
					var raw string
					if err := row.Scan(&raw); err != nil {
						return err
					}
					if founderHubHasScope(raw, scope) && founderHubHasScope(raw, "offline_access") {
						active = true
					}
					return nil
				})
		}
		if err != nil {
			return nil, err
		}
		if !active {
			return nil, publishing.ErrUnauthorized
		}
		return current, nil
	}
	clientCtx := withSystemViewer(ctx, "product:oauth-client-lookup")
	client, err := c.client.PlatformOAuthClient.Query().Where(platformoauthclient.ClientID(clientID)).Only(clientCtx)
	if ent.IsNotFound(err) {
		return nil, publishing.ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	if client.Disabled != nil && *client.Disabled {
		return nil, publishing.ErrUnauthorized
	}
	if client.Scopes == nil || !founderHubHasScope(*client.Scopes, scope) || client.SkipConsent != nil && *client.SkipConsent {
		return nil, publishing.ErrUnauthorized
	}
	consents, err := c.client.PlatformOAuthConsent.Query().Where(
		platformoauthconsent.ClientID(clientID), platformoauthconsent.UserID(actor.UserID),
	).Select(platformoauthconsent.FieldScopes).Strings(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(consents, func(value string) bool { return founderHubHasScope(value, scope) }) {
		return nil, publishing.ErrUnauthorized
	}
	grants := c.client.PlatformOAuthRefreshToken.Query().Where(
		platformoauthrefreshtoken.ClientID(clientID),
		platformoauthrefreshtoken.UserID(actor.UserID),
		platformoauthrefreshtoken.SessionID(actor.SessionID),
		platformoauthrefreshtoken.ExpiresAtGT(time.Now()),
		platformoauthrefreshtoken.RevokedIsNil(),
	)
	scopes, err := grants.Select(platformoauthrefreshtoken.FieldScopes).Strings(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(scopes, func(value string) bool {
		return founderHubHasScope(value, scope) && founderHubHasScope(value, "offline_access")
	}) {
		return nil, publishing.ErrUnauthorized
	}
	return current, nil
}

func founderHubHasScope(value, scope string) bool {
	var scopes []string
	return json.Unmarshal([]byte(value), &scopes) == nil && slices.Contains(scopes, scope)
}

// Private authority snapshot used by the issuer and trusted Founder Hub gateway.
func (c *Configuration) GetFounderHubProfile(ctx context.Context, userID string) (*FounderHubProfile, error) {
	ctx = withSystemViewer(ctx, "product:founder-hub-profile")
	tx, err := c.client.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	snapshot := *c
	snapshot.client = tx.Client()
	profile, err := snapshot.founderHubProfile(ctx, userID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return profile, nil
}

func (c *Configuration) founderHubProfile(ctx context.Context, userID string) (*FounderHubProfile, error) {
	var (
		deleting        bool
		revision        sql.NullInt64
		email, name     string
		image           sql.NullString
		emailVerified   bool
		createdAt       time.Time
		banned          sql.NullBool
		banExpires      sql.NullTime
		hubAccountIDRaw sql.NullString
		foundUser       bool
	)
	err := c.client.PlatformQuery(ctx, `SELECT
		EXISTS(SELECT 1 FROM account_deletion_request adr WHERE adr."userId" = $1 AND adr.status IN ('PROCESSING', 'COMPLETED')) AS deleting,
		(SELECT rev.revision FROM platform_founder_hub_revision rev WHERE rev.id = 'authority') AS revision,
		u.email, u.name, u.image, u."emailVerified", u."createdAt", u.banned, u."banExpires",
		fhu."accountUserId"::text
		FROM "user" u
		LEFT JOIN platform_founder_hub_user fhu ON fhu."userId" = u.id
		WHERE u.id = $1`,
		[]any{userID},
		func(row entsql.ColumnScanner) error {
			foundUser = true
			return row.Scan(&deleting, &revision, &email, &name, &image, &emailVerified, &createdAt, &banned, &banExpires, &hubAccountIDRaw)
		},
	)
	if err != nil {
		return nil, err
	}
	if deleting {
		return nil, publishing.ErrUnauthorized
	}
	if !foundUser || !revision.Valid || !hubAccountIDRaw.Valid {
		return nil, &ent.NotFoundError{}
	}
	accountUserID, err := uuid.Parse(hubAccountIDRaw.String)
	if err != nil {
		return nil, err
	}
	actorPerson := &ent.User{
		ID:            userID,
		Email:         email,
		Name:          name,
		Image:         nullStringPtr(image),
		EmailVerified: emailVerified,
		CreatedAt:     createdAt,
		Banned:        nullBoolPtr(banned),
		BanExpires:    nullTimePtr(banExpires),
	}
	result := &FounderHubProfile{
		EmailVerified: actorPerson.EmailVerified,
		Revision:      strconv.FormatInt(revision.Int64, 10),
		User:          &CurrentUser{ID: actorPerson.ID, Email: actorPerson.Email, Name: actorPerson.Name, Image: actorPerson.Image},
		AccountUserID: accountUserID,
		CreatedAt:     actorPerson.CreatedAt,
		Workspaces:    []FounderHubWorkspace{},
	}
	type activeWorkspace struct {
		id          string
		name        string
		role        string
		workspaceID uuid.UUID
		entitlement *ent.WorkspaceEntitlement
	}
	activeWorkspaces := []activeWorkspace{}
	orgIDs := []string{}
	missingHubWorkspace := false
	err = c.client.PlatformQuery(ctx, `SELECT
		m."organizationId", m.role, o.name,
		d.status,
		fhw."workspaceId"::text,
		we.plan, we.status, we."featureOverrides", we."validUntil", we."graceUntil"
		FROM member m
		JOIN organization o ON o.id = m."organizationId"
		LEFT JOIN workspace_deletion d ON d."organizationId" = o.id
		LEFT JOIN platform_founder_hub_workspace fhw ON fhw."organizationId" = o.id
		LEFT JOIN workspace_entitlement we ON we."organizationId" = o.id
		WHERE m."userId" = $1
		ORDER BY m."createdAt" ASC`,
		[]any{userID},
		func(row entsql.ColumnScanner) error {
			var (
				orgID, role, wsName string
				delStatus           sql.NullString
				hubWorkspaceID      sql.NullString
				wePlan, weStatus    sql.NullString
				weOverridesRaw      []byte
				weValidUntil        sql.NullTime
				weGraceUntil        sql.NullTime
			)
			if err := row.Scan(&orgID, &role, &wsName, &delStatus, &hubWorkspaceID, &wePlan, &weStatus, &weOverridesRaw, &weValidUntil, &weGraceUntil); err != nil {
				return err
			}
			if delStatus.Valid && delStatus.String != string(workspacedeletion.StatusCANCELLED) {
				return nil
			}
			if role == "member" {
				role = "viewer"
			}
			if !hubWorkspaceID.Valid {
				missingHubWorkspace = true
				return nil
			}
			parsedWSID, err := uuid.Parse(hubWorkspaceID.String)
			if err != nil {
				return err
			}
			var entRow *ent.WorkspaceEntitlement
			if wePlan.Valid && weStatus.Valid {
				var overrides map[string]any
				if len(weOverridesRaw) > 0 {
					if err := json.Unmarshal(weOverridesRaw, &overrides); err != nil {
						return err
					}
				}
				entRow = &ent.WorkspaceEntitlement{
					ID:               orgID,
					Plan:             wePlan.String,
					Status:           weStatus.String,
					FeatureOverrides: overrides,
					ValidUntil:       nullTimePtr(weValidUntil),
					GraceUntil:       nullTimePtr(weGraceUntil),
				}
			}
			activeWorkspaces = append(activeWorkspaces, activeWorkspace{
				id:          orgID,
				name:        wsName,
				role:        role,
				workspaceID: parsedWSID,
				entitlement: entRow,
			})
			orgIDs = append(orgIDs, orgID)
			return nil
		},
	)
	if err != nil {
		return nil, err
	}
	if missingHubWorkspace {
		return nil, &ent.NotFoundError{}
	}
	if len(orgIDs) == 0 {
		return result, nil
	}
	type rosterRow struct {
		memberID          string
		userID            string
		role              string
		permissionGroupID *string
	}
	membersByOrg := make(map[string][]rosterRow, len(orgIDs))
	peopleByID := map[string]*ent.User{userID: actorPerson}
	deletingSet := map[string]bool{}
	identitiesByID := map[string]uuid.UUID{userID: accountUserID}
	err = c.client.PlatformQuery(ctx, `SELECT
		m.id, m."organizationId", m."userId", m.role,
		pgm."permissionGroupId",
		u.email, u.name, u.image, u."emailVerified", u."createdAt", u.banned, u."banExpires",
		(m."userId" <> $2 AND EXISTS(SELECT 1 FROM account_deletion_request adr WHERE adr."userId" = m."userId" AND adr.status IN ('PROCESSING', 'COMPLETED'))) AS deleting,
		fhu."accountUserId"::text
		FROM member m
		LEFT JOIN permission_group_member pgm ON pgm."memberId" = m.id
		LEFT JOIN "user" u ON u.id = m."userId" AND m."userId" <> $2
		LEFT JOIN platform_founder_hub_user fhu ON fhu."userId" = m."userId" AND m."userId" <> $2
		WHERE m."organizationId" = ANY($1::text[])`,
		[]any{orgIDs, userID},
		func(row entsql.ColumnScanner) error {
			var (
				mID, mOrgID, mUserID, mRole string
				pgmGroupID                  sql.NullString
				uEmail, uName, uImage       sql.NullString
				uEmailVerified              sql.NullBool
				uCreatedAt                  sql.NullTime
				uBanned                     sql.NullBool
				uBanExpires                 sql.NullTime
				mDeleting                   bool
				fhuAccountID                sql.NullString
			)
			if err := row.Scan(&mID, &mOrgID, &mUserID, &mRole, &pgmGroupID, &uEmail, &uName, &uImage, &uEmailVerified, &uCreatedAt, &uBanned, &uBanExpires, &mDeleting, &fhuAccountID); err != nil {
				return err
			}
			membersByOrg[mOrgID] = append(membersByOrg[mOrgID], rosterRow{
				memberID:          mID,
				userID:            mUserID,
				role:              mRole,
				permissionGroupID: nullStringPtr(pgmGroupID),
			})
			if mUserID == userID {
				return nil
			}
			if mDeleting {
				deletingSet[mUserID] = true
				return nil
			}
			if uEmail.Valid {
				peopleByID[mUserID] = &ent.User{
					ID:            mUserID,
					Email:         uEmail.String,
					Name:          uName.String,
					Image:         nullStringPtr(uImage),
					EmailVerified: uEmailVerified.Bool,
					CreatedAt:     uCreatedAt.Time,
					Banned:        nullBoolPtr(uBanned),
					BanExpires:    nullTimePtr(uBanExpires),
				}
			}
			if fhuAccountID.Valid {
				parsed, err := uuid.Parse(fhuAccountID.String)
				if err != nil {
					return err
				}
				identitiesByID[mUserID] = parsed
			}
			return nil
		},
	)
	if err != nil {
		return nil, err
	}
	allGroups, err := c.client.PermissionGroup.Query().Where(permissiongroup.OrganizationIDIn(orgIDs...)).All(ctx)
	if err != nil {
		return nil, err
	}
	groupsByOrg := make(map[string][]*ent.PermissionGroup, len(orgIDs))
	for _, g := range allGroups {
		groupsByOrg[g.OrganizationID] = append(groupsByOrg[g.OrganizationID], g)
	}
	now := time.Now()
	for _, membership := range activeWorkspaces {
		rows := membersByOrg[membership.id]
		groups := groupsByOrg[membership.id]
		var actorDenied []string
		members := make([]FounderHubMember, 0, len(rows))
		var owner *FounderHubMember
		for _, row := range rows {
			if deletingSet[row.userID] {
				continue
			}
			person := peopleByID[row.userID]
			mapped, exists := identitiesByID[row.userID]
			if person == nil || !exists {
				return nil, publishing.ErrConflict
			}
			var assignment *ent.PermissionGroupMember
			if row.permissionGroupID != nil {
				assignment = &ent.PermissionGroupMember{ID: row.memberID, PermissionGroupID: *row.permissionGroupID}
			}
			denied := memberDeniedPermissions(row.role, groups, assignment)
			if row.userID == userID {
				actorDenied = denied
			}
			projected := FounderHubMember{EmailVerified: person.EmailVerified, CreatedAt: person.CreatedAt, AccountUserID: mapped,
				User: &CurrentUser{ID: person.ID, Email: person.Email, Name: person.Name, Image: person.Image},
				Role: row.role, DeniedPermissions: denied}
			if row.role == "owner" {
				if owner != nil {
					return nil, publishing.ErrConflict
				}
				owner = &projected
			}
			banned := person.Banned != nil && *person.Banned && (person.BanExpires == nil || person.BanExpires.After(now))
			if banned && !slices.Contains(projected.DeniedPermissions, "workspace:read") {
				projected.DeniedPermissions = append(projected.DeniedPermissions, "workspace:read")
			}
			projected.Permissions = founderHubPermissions(projected.Role, projected.DeniedPermissions)
			members = append(members, projected)
		}
		if owner == nil {
			return nil, publishing.ErrConflict
		}
		_, _, features := evaluateBootstrapEntitlement(membership.entitlement, now)
		result.Workspaces = append(result.Workspaces, FounderHubWorkspace{
			OrganizationID: membership.id, WorkspaceID: membership.workspaceID, Name: membership.name,
			OwnerUserID: owner.AccountUserID, Owner: owner, Members: members,
			Role: membership.role, DeniedPermissions: actorDenied, Permissions: founderHubPermissions(membership.role, actorDenied), Features: features,
		})
	}
	return result, nil
}

func nullBoolPtr(v sql.NullBool) *bool {
	if !v.Valid {
		return nil
	}
	b := v.Bool
	return &b
}

func nullTimePtr(v sql.NullTime) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}

func founderHubPermissions(role string, denied []string) []string {
	return slices.DeleteFunc(workspaceroles.ForRole(role), func(permission string) bool { return slices.Contains(denied, permission) })
}

func (c *Configuration) RevokeFounderHubSession(ctx context.Context, actor Actor) error {
	ctx = withSystemViewer(ctx, "auth:founder-hub-session")
	if err := c.AuthorizeSession(ctx, actor); err != nil {
		return err
	}
	return c.client.Session.DeleteOneID(actor.SessionID).Exec(ctx)
}
