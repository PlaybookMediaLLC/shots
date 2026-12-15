package product

import (
	"context"
	"database/sql"
	"os"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspaceaddon"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspaceentitlement"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/workspaceplan"
)

var bootstrapFeatures = []string{
	"asset:create", "asset:read", "asset:update", "asset:delete", "release:create", "source-app:create",
	"workspace:use", "enterprise:audit-drain", "enterprise:sso", "enterprise:scim", "campaign:workflow",
	"content:drafts", "workspace:paid", "founder_hub:pro", "content:scheduling-advanced", OnboardingFeature, CreativeSetsFeature, WhitelabelFeature, PermissionGroupsFeature,
}

type BootstrapSnapshot struct {
	User struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"user"`
	Organization struct {
		ID   string  `json:"id"`
		Logo *string `json:"logo"`
		Name string  `json:"name"`
		Slug string  `json:"slug"`
	} `json:"organization"`
	Organizations []ListedWorkspace `json:"organizations"`
	Role          string            `json:"role"`
	Settings      *struct {
		Locale             string `json:"locale"`
		TimeZone           string `json:"timeZone"`
		DefaultPublishTime string `json:"defaultPublishTime"`
	} `json:"settings"`
	Entitlements struct {
		Addons   WorkspaceAddonsSummary `json:"addons"`
		Features map[string]bool        `json:"features"`
		Plan     string                 `json:"plan"`
		Status   string                 `json:"status"`
	} `json:"entitlements"`
	Capabilities struct {
		// AIAgent is the workspace's AI kill switch (on unless an admin turned it off).
		AIAgent           bool `json:"aiAgent"`
		BrowserAutomation bool `json:"browserAutomation"`
		EngineeringAgent  bool `json:"engineeringAgent"`
		Publishing        bool `json:"publishing"`
		VoiceCapture      bool `json:"voiceCapture"`
		Workflows         bool `json:"workflows"`
	} `json:"capabilities"`
	Counters struct {
		Approvals int `json:"approvals"`
		Attention int `json:"attention"`
	} `json:"counters"`
}

type CurrentUser struct {
	ID    string  `json:"id"`
	Email string  `json:"email"`
	Image *string `json:"image"`
	Name  string  `json:"name"`
}

func (c *Configuration) GetCurrentUser(ctx context.Context, actor Actor) (*CurrentUser, error) {
	ctx = ensureActorViewer(ctx, actor)
	if err := c.AuthorizeSession(ctx, actor); err != nil {
		return nil, err
	}
	person, err := c.client.User.Get(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	return &CurrentUser{ID: person.ID, Email: person.Email, Image: person.Image, Name: person.Name}, nil
}

func (c *Configuration) Bootstrap(ctx context.Context, actor Actor) (*BootstrapSnapshot, error) {
	ctx = withSystemViewer(ctx, "product:bootstrap")
	var (
		foundCore            bool
		userID               string
		userEmail            string
		userName             string
		orgID                string
		orgLogo              sql.NullString
		orgName              string
		orgSlug              string
		memberRole           string
		wsOrgID              sql.NullString
		wsLocale             sql.NullString
		wsTimeZone           sql.NullString
		wsDefaultPublishTime sql.NullString
		wsAIAgentEnabled     sql.NullBool
		organizations        []ListedWorkspace
		hasChannels          bool
		approvals            int
		attention            int
		entitlement          *ent.WorkspaceEntitlement
		xLinksRow            *ent.WorkspaceAddon
	)
	if err := runParallel(ctx, 2,
		func(ctx context.Context) error {
			err := c.client.PlatformQuery(ctx, `SELECT
				u.id, u.email, u.name,
				o.id, o.logo, o.name, o.slug,
				m.role,
				ws."organizationId", ws.locale, ws."timeZone", ws."defaultPublishTime", ws."aiAgentEnabled",
				EXISTS(SELECT 1 FROM channel_connection WHERE "organizationId"=$1 AND status='ACTIVE'),
				(SELECT COUNT(*)::int FROM campaign_post WHERE "organizationId"=$1 AND status='READY_FOR_REVIEW'),
				(SELECT COUNT(*)::int FROM scheduled_post WHERE "organizationId"=$1 AND status='FAILED')
				FROM "user" u
				JOIN organization o ON o.id = $1
				JOIN member m ON m."organizationId" = o.id AND m."userId" = u.id
				LEFT JOIN workspace_settings ws ON ws."organizationId" = o.id
				WHERE u.id = $2`,
				[]any{actor.OrganizationID, actor.UserID},
				func(row entsql.ColumnScanner) error {
					foundCore = true
					return row.Scan(
						&userID, &userEmail, &userName,
						&orgID, &orgLogo, &orgName, &orgSlug,
						&memberRole,
						&wsOrgID, &wsLocale, &wsTimeZone, &wsDefaultPublishTime, &wsAIAgentEnabled,
						&hasChannels, &approvals, &attention,
					)
				},
			)
			if err != nil {
				return err
			}
			if !foundCore {
				return publishing.ErrNotFound
			}
			return nil
		},
		func(ctx context.Context) error {
			var err error
			organizations, err = c.ListWorkspaces(ctx, actor)
			return err
		},
		func(ctx context.Context) error {
			row, err := c.client.WorkspaceEntitlement.Query().Where(workspaceentitlement.ID(actor.OrganizationID)).Only(ctx)
			if err != nil && !ent.IsNotFound(err) {
				return err
			}
			entitlement = row
			return nil
		},
		func(ctx context.Context) error {
			row, err := c.client.WorkspaceAddon.Query().Where(
				workspaceaddon.OrganizationID(actor.OrganizationID),
				workspaceaddon.AddonKey(AddonXLinks),
			).Only(ctx)
			if err != nil && !ent.IsNotFound(err) {
				return err
			}
			xLinksRow = row
			return nil
		},
	); err != nil {
		return nil, err
	}
	result := &BootstrapSnapshot{Organizations: organizations}
	result.User.ID, result.User.Email, result.User.Name = userID, userEmail, userName
	result.Organization.ID = orgID
	if orgLogo.Valid {
		logo := orgLogo.String
		result.Organization.Logo = &logo
	}
	result.Organization.Name, result.Organization.Slug = orgName, orgSlug
	result.Role = memberRole
	if result.Role == "member" {
		result.Role = "viewer"
	}
	aiAgentEnabled := true
	if wsOrgID.Valid {
		result.Settings = &struct {
			Locale             string `json:"locale"`
			TimeZone           string `json:"timeZone"`
			DefaultPublishTime string `json:"defaultPublishTime"`
		}{wsLocale.String, wsTimeZone.String, wsDefaultPublishTime.String}
		aiAgentEnabled = wsAIAgentEnabled.Bool
	}
	now := time.Now().UTC()
	result.Entitlements.Plan, result.Entitlements.Status, result.Entitlements.Features = evaluateBootstrapEntitlement(entitlement, now)
	if xLinks, err := c.summarizeXLinksRow(ctx, actor.OrganizationID, result.Entitlements.Plan, xLinksRow, result.Entitlements.Features["workspace:use"], now); err == nil {
		result.Entitlements.Addons.XLinks = xLinks
	} else {
		return nil, err
	}
	result.Capabilities.Publishing = hasChannels
	result.Capabilities.AIAgent = result.Entitlements.Features["workspace:use"] && aiAgentEnabled
	result.Counters.Approvals, result.Counters.Attention = approvals, attention
	return result, nil
}

func evaluateBootstrapEntitlement(entitlement *ent.WorkspaceEntitlement, now time.Time) (string, string, map[string]bool) {
	plan, status, active := workspaceplan.Resolve(entitlement, now)
	var overrides map[string]any
	if entitlement != nil {
		overrides = entitlement.FeatureOverrides
	}
	features := make(map[string]bool, len(bootstrapFeatures))
	for _, feature := range bootstrapFeatures {
		allowed := false
		switch feature {
		// Starter Free Sandbox grants core drafting, assets, and onboarding.
		case "workspace:use", "content:drafts", "asset:create", "asset:read", "asset:update", "asset:delete",
			"release:create", "source-app:create":
			allowed = true
		case "workspace:paid", "founder_hub:pro", "content:scheduling-advanced":
			allowed = plan != "free"
		case "campaign:workflow":
			allowed = plan != "free" && plan != "founder_hub"
		case "enterprise:audit-drain", "enterprise:sso", "enterprise:scim", WhitelabelFeature, PermissionGroupsFeature:
			allowed = plan == "enterprise"
		case CreativeSetsFeature:
			allowed = plan != "free" && plan != "founder_hub" && os.Getenv("PLATFORM_CREATIVE_SETS") == "enabled"
		case OnboardingFeature:
			// PLATFORM_ONBOARDING_AGENT=internal limits it to workspaces an override grants.
			allowed = os.Getenv("PLATFORM_ONBOARDING_AGENT") != "internal"
		}
		if override, ok := overrides[feature].(bool); ok {
			allowed = override
		}
		features[feature] = active && allowed
	}
	if os.Getenv("PLATFORM_CAMPAIGN_WORKFLOW") == "enabled" && active && plan != "free" && plan != "founder_hub" {
		features["campaign:workflow"] = true
	}
	// The rollback switch: onboarding becomes manual-only everywhere.
	if os.Getenv("PLATFORM_ONBOARDING_AGENT") == "disabled" {
		features[OnboardingFeature] = false
	}
	if os.Getenv("PLATFORM_CREATIVE_SETS") == "disabled" || !features["workspace:use"] {
		features[CreativeSetsFeature] = false
	}
	return plan, status, features
}
