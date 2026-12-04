package product

import (
	"context"
	"os"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/member"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspaceaddon"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspaceentitlement"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/workspaceplan"
)

var bootstrapFeatures = []string{
	"asset:create", "asset:read", "asset:update", "asset:delete", "release:create", "source-app:create",
	"workspace:use", "enterprise:audit-drain", "enterprise:sso", "enterprise:scim", "campaign:workflow",
	"content:drafts", "workspace:paid", "content:scheduling-advanced", OnboardingFeature, CreativeSetsFeature, WhitelabelFeature, PermissionGroupsFeature,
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
	var (
		person        *ent.User
		org           *Workspace
		membership    *ent.Member
		organizations []ListedWorkspace
		hasChannels   bool
		approvals     int
		attention     int
		entitlement   *ent.WorkspaceEntitlement
		xLinksRow     *ent.WorkspaceAddon
	)
	if err := runParallel(ctx, 4,
		func(ctx context.Context) error {
			var err error
			person, err = c.client.User.Get(ctx, actor.UserID)
			return err
		},
		func(ctx context.Context) error {
			var err error
			org, err = c.GetWorkspace(ctx, actor.OrganizationID)
			if err == nil && org == nil {
				return publishing.ErrNotFound
			}
			return err
		},
		func(ctx context.Context) error {
			var err error
			membership, err = c.client.Member.Query().Where(member.OrganizationID(actor.OrganizationID), member.UserID(actor.UserID)).Only(ctx)
			return err
		},
		func(ctx context.Context) error {
			var err error
			organizations, err = c.ListWorkspaces(ctx, actor)
			return err
		},
		func(ctx context.Context) error {
			return c.client.PlatformQuery(ctx, `SELECT
				EXISTS(SELECT 1 FROM channel_connection WHERE "organizationId"=$1 AND status='ACTIVE'),
				(SELECT COUNT(*)::int FROM campaign_post WHERE "organizationId"=$1 AND status='READY_FOR_REVIEW'),
				(SELECT COUNT(*)::int FROM scheduled_post WHERE "organizationId"=$1 AND status='FAILED')`,
				[]any{actor.OrganizationID}, func(row entsql.ColumnScanner) error {
					return row.Scan(&hasChannels, &approvals, &attention)
				})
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
	result.User.ID, result.User.Email, result.User.Name = person.ID, person.Email, person.Name
	result.Organization.ID, result.Organization.Logo = org.ID, org.Logo
	result.Organization.Name, result.Organization.Slug = org.Name, org.Slug
	result.Role = membership.Role
	if result.Role == "member" {
		result.Role = "viewer"
	}
	if org.WorkspaceSettings != nil {
		result.Settings = &struct {
			Locale             string `json:"locale"`
			TimeZone           string `json:"timeZone"`
			DefaultPublishTime string `json:"defaultPublishTime"`
		}{org.WorkspaceSettings.Locale, org.WorkspaceSettings.TimeZone, org.WorkspaceSettings.DefaultPublishTime}
	}
	now := time.Now().UTC()
	result.Entitlements.Plan, result.Entitlements.Status, result.Entitlements.Features = evaluateBootstrapEntitlement(entitlement, now)
	if xLinks, err := c.summarizeXLinksRow(ctx, actor.OrganizationID, result.Entitlements.Plan, xLinksRow, result.Entitlements.Features["workspace:use"], now); err == nil {
		result.Entitlements.Addons.XLinks = xLinks
	} else {
		return nil, err
	}
	result.Capabilities.Publishing = hasChannels
	result.Capabilities.AIAgent = result.Entitlements.Features["workspace:use"] && (org.WorkspaceSettings == nil || org.WorkspaceSettings.AiAgentEnabled)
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
		case "workspace:paid", "campaign:workflow", "content:scheduling-advanced":
			allowed = plan != "free"
		case "enterprise:audit-drain", "enterprise:sso", "enterprise:scim", WhitelabelFeature, PermissionGroupsFeature:
			allowed = plan == "enterprise"
		case CreativeSetsFeature:
			allowed = plan != "free" && os.Getenv("PLATFORM_CREATIVE_SETS") == "enabled"
		case OnboardingFeature:
			// PLATFORM_ONBOARDING_AGENT=internal limits it to workspaces an override grants.
			allowed = os.Getenv("PLATFORM_ONBOARDING_AGENT") != "internal"
		}
		if override, ok := overrides[feature].(bool); ok {
			allowed = override
		}
		features[feature] = active && allowed
	}
	if os.Getenv("PLATFORM_CAMPAIGN_WORKFLOW") == "enabled" && active && plan != "free" {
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
