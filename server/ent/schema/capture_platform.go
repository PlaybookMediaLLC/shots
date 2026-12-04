package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// PlatformEnvironmentProfile unifies staging/production/preview/development
// environment connectivity across product surfaces, authenticated connections,
// and deployment watchers. Encrypted access headers are write-only and scoped
// to explicit target hosts.
type PlatformEnvironmentProfile struct{ ent.Schema }

func (PlatformEnvironmentProfile) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "platform_environment_profile"}}
}

func (PlatformEnvironmentProfile) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("source_app_id").StorageKey("sourceAppId").Optional().Nillable(),
		field.String("slug").StorageKey("slug"),
		field.String("name").StorageKey("name"),
		field.Enum("runtime_provider").StorageKey("runtimeProvider").Values("cloudflare", "browserbase", "private_runner").Default("cloudflare"),
		field.Bool("allow_ephemeral_previews").StorageKey("allowEphemeralPreviews").Default(false),
		field.JSON("preview_host_patterns", []string{}).StorageKey("previewHostPatterns").Optional(),
		field.String("access_headers_ciphertext").StorageKey("accessHeadersCiphertext").Optional().Nillable().Sensitive(),
		field.JSON("header_host_scopes", []string{}).StorageKey("headerHostScopes").Optional(),
		field.String("waf_bypass_header_name").StorageKey("wafBypassHeaderName").Optional().Nillable(),
		field.String("private_runner_id").StorageKey("privateRunnerId").Optional().Nillable(),
		field.String("created_by_user_id").StorageKey("createdByUserId").Immutable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (PlatformEnvironmentProfile) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "slug").Unique(),
		index.Fields("organization_id", "source_app_id"),
	}
}

// PlatformCaptureSecret stores write-only staging test credentials and auth
// tokens encrypted via AWS KMS per-tenant envelope encryption (env1.). Values
// are never returned in API responses, Temporal history, logs, or LLM prompts.
type PlatformCaptureSecret struct{ ent.Schema }

func (PlatformCaptureSecret) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "platform_capture_secret"}}
}

func (PlatformCaptureSecret) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("connection_id").StorageKey("connectionId").Immutable(),
		field.Enum("kind").StorageKey("kind").Values("password_totp", "clerk_token", "supabase_admin"),
		field.String("label").StorageKey("label"),
		field.String("kms_key_id").StorageKey("kmsKeyId").Optional().Nillable(),
		field.String("ciphertext").StorageKey("ciphertext").Sensitive(),
		field.JSON("login_recipe", map[string]any{}).StorageKey("loginRecipe").Optional(),
		field.Int("revision").StorageKey("revision").Default(1),
		field.Time("rotated_at").StorageKey("rotatedAt").Optional().Nillable(),
		field.Time("revoked_at").StorageKey("revokedAt").Optional().Nillable(),
		field.String("created_by_user_id").StorageKey("createdByUserId").Immutable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (PlatformCaptureSecret) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "connection_id", "kind").Unique(),
		index.Fields("organization_id", "connection_id"),
	}
}

// CaptureActionCache compiles verified AI navigation steps into deterministic
// ARIA/locator steps for zero-token replay and single-step self-healing on
// subsequent releases.
type CaptureActionCache struct{ ent.Schema }

func (CaptureActionCache) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "capture_action_cache"}}
}

func (CaptureActionCache) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("recipe_id").StorageKey("recipeId").Immutable(),
		field.String("recipe_hash").StorageKey("recipeHash").Immutable(),
		field.String("objective_hash").StorageKey("objectiveHash").Immutable(),
		field.JSON("compiled_steps", []map[string]any{}).StorageKey("compiledSteps"),
		field.Int("hit_count").StorageKey("hitCount").Default(0),
		field.Int("heal_count").StorageKey("healCount").Default(0),
		field.Time("last_verified_at").StorageKey("lastVerifiedAt").Optional().Nillable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (CaptureActionCache) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "recipe_id", "recipe_hash", "objective_hash").Unique(),
		index.Fields("organization_id", "recipe_id"),
	}
}

// CaptureQualityReport persists Stage 1 deterministic pixel/DOM checks, 64-bit
// perceptual dHash baseline diff, post-capture secret/PII category flags, and
// Stage 2 calibrated 6-check binary VLM rubric results per capture attempt.
type CaptureQualityReport struct{ ent.Schema }

func (CaptureQualityReport) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "capture_quality_report"}}
}

func (CaptureQualityReport) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("capture_attempt_id").StorageKey("captureAttemptId").Immutable(),
		field.Bool("pixel_blank_pass").StorageKey("pixelBlankPass").Default(true),
		field.Bool("broken_images_pass").StorageKey("brokenImagesPass").Default(true),
		field.Int("http_error_count").StorageKey("httpErrorCount").Default(0),
		field.String("phash_hex").StorageKey("phashHex").Default(""),
		field.Float("baseline_diff_ratio").StorageKey("baselineDiffRatio").Optional().Nillable(),
		field.String("baseline_surface_capture_id").StorageKey("baselineSurfaceCaptureId").Optional().Nillable(),
		field.JSON("vlm_rubric", map[string]any{}).StorageKey("vlmRubric").Optional(),
		field.JSON("pii_findings", []string{}).StorageKey("piiFindings").Optional(),
		field.Bool("passed").StorageKey("passed").Default(false),
		field.JSON("failure_reasons", []string{}).StorageKey("failureReasons").Optional(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
	}
}

func (CaptureQualityReport) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("capture_attempt_id").Unique(),
		index.Fields("organization_id", "created_at"),
	}
}

// PrivateRunnerNode registers a customer-hosted outbound-only shots-runner
// worker inside a private VPC or Kubernetes cluster for capturing internal
// staging environments with zero inbound ports.
type PrivateRunnerNode struct{ ent.Schema }

func (PrivateRunnerNode) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "private_runner_node"}}
}

func (PrivateRunnerNode) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("name").StorageKey("name"),
		field.String("token_hash").StorageKey("tokenHash").Sensitive(),
		field.String("task_queue").StorageKey("taskQueue").Immutable(),
		field.JSON("allowed_hosts", []string{}).StorageKey("allowedHosts").Optional(),
		field.JSON("allowed_cidrs", []string{}).StorageKey("allowedCidrs").Optional(),
		field.Enum("status").StorageKey("status").Values("ONLINE", "OFFLINE", "REVOKED").Default("OFFLINE"),
		field.String("version").StorageKey("version").Optional().Nillable(),
		field.Time("last_heartbeat_at").StorageKey("lastHeartbeatAt").Optional().Nillable(),
		field.Time("revoked_at").StorageKey("revokedAt").Optional().Nillable(),
		field.String("created_by_user_id").StorageKey("createdByUserId").Immutable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (PrivateRunnerNode) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "name").Unique(),
		index.Fields("task_queue").Unique(),
	}
}

// FeatureFlagSource watches LaunchDarkly or PostHog feature-flag rollout
// webhooks so dark-launched features trigger authenticated capture and
// marketing asset generation the moment a flag flips live.
type FeatureFlagSource struct{ ent.Schema }

func (FeatureFlagSource) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "feature_flag_source"}}
}

func (FeatureFlagSource) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("id").Immutable(),
		field.String("organization_id").StorageKey("organizationId").Immutable(),
		field.String("source_app_id").StorageKey("sourceAppId").Optional().Nillable(),
		field.Enum("provider").StorageKey("provider").Values("launchdarkly", "posthog"),
		field.String("name").StorageKey("name"),
		field.String("environment").StorageKey("environment").Default("production"),
		field.String("secret_ciphertext").StorageKey("secretCiphertext").Sensitive(),
		field.JSON("flag_tag_filter", []string{}).StorageKey("flagTagFilter").Optional(),
		field.Bool("enabled").StorageKey("enabled").Default(true),
		field.String("created_by_user_id").StorageKey("createdByUserId").Immutable(),
		field.Time("created_at").StorageKey("createdAt").Default(time.Now).Immutable(),
		field.Time("updated_at").StorageKey("updatedAt").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (FeatureFlagSource) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "name").Unique(),
		index.Fields("organization_id", "source_app_id"),
	}
}
