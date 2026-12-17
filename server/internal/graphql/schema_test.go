package graphql

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/approval"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/creativevariant"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/publicationattempt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/release"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
)

func loadCompiledSchema(t *testing.T) *ast.Schema {
	t.Helper()
	entSDL, err := os.ReadFile(filepath.Join(".", "ent.graphql"))
	if err != nil {
		t.Fatalf("read ent.graphql: %v", err)
	}
	shotsSDL, err := os.ReadFile(filepath.Join(".", "shots.graphql"))
	if err != nil {
		t.Fatalf("read shots.graphql: %v", err)
	}
	schema, gqlErr := gqlparser.LoadSchema(
		&ast.Source{Name: "ent.graphql", Input: string(entSDL)},
		&ast.Source{Name: "shots.graphql", Input: string(shotsSDL)},
	)
	if gqlErr != nil {
		t.Fatalf("parse GraphQL schema: %v", gqlErr)
	}
	return schema
}

func TestDefaultDenySchemaAllowlist(t *testing.T) {
	schema := loadCompiledSchema(t)

	// 1. Exactly the 8 curated entities implement Node.
	wantNodes := []string{
		"Approval",
		"Asset",
		"Campaign",
		"ChannelConnection",
		"CreativeVariant",
		"PublicationAttempt",
		"Release",
		"ScheduledPost",
	}
	var gotNodes []string
	for name, def := range schema.Types {
		if def.Kind == ast.Object && slices.Contains(def.Interfaces, "Node") {
			gotNodes = append(gotNodes, name)
		}
	}
	slices.Sort(gotNodes)
	if !slices.Equal(gotNodes, wantNodes) {
		t.Fatalf("Node implementors = %v, want exact 8-entity curated slice %v", gotNodes, wantNodes)
	}

	// 2. Sensitive, auth, session, OAuth, API key, billing, support, and unexposed
	// schemas MUST NEVER appear in the GraphQL schema.
	forbiddenTypes := []string{
		"User",
		"Session",
		"Apikey",
		"Organization",
		"Member",
		"Invitation",
		"SupportAccessGrant",
		"SocialOAuthStart",
		"SocialTenantBinding",
		"StorePublishingCredential",
		"PlatformOauthAccessToken",
		"PlatformOauthRefreshToken",
		"PlatformOauthClient",
		"PlatformOauthJwk",
		"PlatformCaptureSecret",
		"WebhookSubscription",
		"WorkspaceDeletion",
		"WorkspaceEntitlement",
		"BillingEntitlementEvent",
		"ContentAngle",
		"CampaignAsset",
		"AuditLog",
	}
	for _, name := range forbiddenTypes {
		if _, exists := schema.Types[name]; exists {
			t.Errorf("forbidden/non-opted-in schema %q leaked into GraphQL schema", name)
		}
	}

	// 3. Verify sensitive/internal fields are skipped on both object types and WhereInputs.
	skippedFields := map[string][]string{
		"ScheduledPost":               {"triggerRunID", "idempotencyKey", "replies", "threadProgress", "metrics", "autoActions", "poll", "publishOptions"},
		"ScheduledPostWhereInput":     {"triggerRunID", "idempotencyKey"},
		"ChannelConnection":           {"secretReference", "providerSettings"},
		"ChannelConnectionWhereInput": {"secretReference", "providerSettings"},
		"Asset":                       {"uploadID", "objectKey"},
		"AssetWhereInput":             {"uploadID", "objectKey"},
		"Release":                     {"features", "campaigns"},
		"CampaignWhereInput":          {"hasRelease", "hasReleaseWith"},
	}
	for typeName, fields := range skippedFields {
		def := schema.Types[typeName]
		if def == nil {
			t.Fatalf("expected type %q in GraphQL schema", typeName)
		}
		for _, fieldName := range fields {
			if def.Fields.ForName(fieldName) != nil {
				t.Errorf("field %s.%s must be skipped from GraphQL schema", typeName, fieldName)
			}
		}
	}

	// 4. Verify indexed OrderField enums match the exact curated specification.
	wantOrderFields := map[string][]string{
		"ScheduledPostOrderField":      {"SCHEDULED_FOR", "UPDATED_AT"},
		"ChannelConnectionOrderField":  {"CREATED_AT"},
		"PublicationAttemptOrderField": {"STARTED_AT", "ATTEMPT_NUMBER"},
		"CreativeVariantOrderField":    {"CREATED_AT"},
		"ApprovalOrderField":           {"CREATED_AT"},
		"AssetOrderField":              {"CREATED_AT"},
		"CampaignOrderField":           {"CREATED_AT"},
		"ReleaseOrderField":            {"CREATED_AT", "UPDATED_AT"},
	}
	for enumName, wantValues := range wantOrderFields {
		def := schema.Types[enumName]
		if def == nil || def.Kind != ast.Enum {
			t.Fatalf("expected enum %q in GraphQL schema", enumName)
		}
		got := make([]string, 0, len(def.EnumValues))
		for _, v := range def.EnumValues {
			got = append(got, v.Name)
		}
		slices.Sort(got)
		sortedWant := slices.Clone(wantValues)
		slices.Sort(sortedWant)
		if !slices.Equal(got, sortedWant) {
			t.Errorf("%s = %v, want %v", enumName, got, sortedWant)
		}
	}

	// 5. Verify curated edges exist on the expected object types.
	wantEdges := map[string][]string{
		"ScheduledPost":      {"channelConnection", "attempts"},
		"ChannelConnection":  {"scheduledPosts"},
		"PublicationAttempt": {"scheduledPost"},
		"CreativeVariant":    {"sourceAsset", "approval"},
		"Approval":           {"variant"},
		"Asset":              {"variants"},
		"Campaign":           {"release"},
	}
	for typeName, edges := range wantEdges {
		def := schema.Types[typeName]
		if def == nil {
			t.Fatalf("expected type %q", typeName)
		}
		for _, edgeName := range edges {
			if def.Fields.ForName(edgeName) == nil {
				t.Errorf("expected edge %s.%s in GraphQL schema", typeName, edgeName)
			}
		}
	}
}

func TestEntEnumGraphQLMarshaling(t *testing.T) {
	checkEnum := func(t *testing.T, name string, valid any, marshal func(io.Writer), unmarshal func(any) error, wantQuoted string) {
		t.Helper()
		var buf bytes.Buffer
		marshal(&buf)
		if buf.String() != wantQuoted {
			t.Fatalf("%s MarshalGQL = %q, want %q", name, buf.String(), wantQuoted)
		}
		if err := unmarshal(valid); err != nil {
			t.Fatalf("%s UnmarshalGQL(%v) failed: %v", name, valid, err)
		}
		if err := unmarshal("DEFINITELY_INVALID_ENUM_VALUE"); err == nil {
			t.Fatalf("%s UnmarshalGQL accepted invalid enum value", name)
		}
	}

	var spStatus scheduledpost.Status
	checkEnum(t, "ScheduledPostStatus", "SCHEDULED", scheduledpost.StatusSCHEDULED.MarshalGQL, spStatus.UnmarshalGQL, `"SCHEDULED"`)

	var spMode scheduledpost.ScheduleMode
	checkEnum(t, "ScheduledPostScheduleMode", "queue", scheduledpost.ScheduleModeQueue.MarshalGQL, spMode.UnmarshalGQL, `"queue"`)

	var ccStatus channelconnection.Status
	checkEnum(t, "ChannelConnectionStatus", "ACTIVE", channelconnection.StatusACTIVE.MarshalGQL, ccStatus.UnmarshalGQL, `"ACTIVE"`)

	var paOutcome publicationattempt.Outcome
	checkEnum(t, "PublicationAttemptOutcome", "SUCCEEDED", publicationattempt.OutcomeSUCCEEDED.MarshalGQL, paOutcome.UnmarshalGQL, `"SUCCEEDED"`)

	var cvStatus creativevariant.Status
	checkEnum(t, "CreativeVariantStatus", "APPROVED", creativevariant.StatusAPPROVED.MarshalGQL, cvStatus.UnmarshalGQL, `"APPROVED"`)

	var apStatus approval.Status
	checkEnum(t, "ApprovalStatus", "PENDING", approval.StatusPENDING.MarshalGQL, apStatus.UnmarshalGQL, `"PENDING"`)

	var asStatus asset.Status
	checkEnum(t, "AssetStatus", "UPLOADED", asset.StatusUPLOADED.MarshalGQL, asStatus.UnmarshalGQL, `"UPLOADED"`)

	var cmpStatus campaign.Status
	checkEnum(t, "CampaignStatus", "DRAFT", campaign.StatusDRAFT.MarshalGQL, cmpStatus.UnmarshalGQL, `"DRAFT"`)

	var relStatus release.Status
	checkEnum(t, "ReleaseStatus", "READY", release.StatusREADY.MarshalGQL, relStatus.UnmarshalGQL, `"READY"`)
}
