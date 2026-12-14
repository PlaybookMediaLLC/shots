// Package entmeta defines custom Ent schema and codegen annotations used by
// Shots's Ent schemas, external templates, and ShotsGuardrailsExtension.
package entmeta

import (
	"encoding/json"

	"entgo.io/ent/schema"
)

const (
	// TenantScopeName is the Ent annotation key for TenantScope.
	TenantScopeName = "ShotsTenantScope"
	// SensitiveExemptName is the Ent annotation key for SensitiveExempt.
	SensitiveExemptName = "ShotsSensitiveExempt"
	// CodegenConfigName is the global Ent annotation key for CodegenConfig.
	CodegenConfigName = "ShotsCodegenConfig"
)

// TenantScope configures tenant-scoping metadata and index-guardrail opt-outs
// for a schema.
type TenantScope struct {
	// Field overrides the tenant column name (defaults to "organization_id").
	Field string `json:"field,omitempty"`
	// Exempt opts the schema out of tenant-scoping guardrails.
	Exempt bool `json:"exempt,omitempty"`
	// IndexExemptReason documents why a schema carrying organization_id does not
	// declare a leading organization_id index (for example, child tables indexed
	// by their parent foreign key or short-lived state rows looked up by ID).
	IndexExemptReason string `json:"index_exempt_reason,omitempty"`
}

// Name implements schema.Annotation.
func (TenantScope) Name() string { return TenantScopeName }

// Merge implements schema.Merger.
func (t TenantScope) Merge(other schema.Annotation) schema.Annotation {
	o, ok := decodeTenantScope(other)
	if !ok {
		return t
	}
	if o.Field != "" {
		t.Field = o.Field
	}
	if o.Exempt {
		t.Exempt = true
	}
	if o.IndexExemptReason != "" {
		t.IndexExemptReason = o.IndexExemptReason
	}
	return t
}

// TenantIndexExempt returns a TenantScope annotation that documents why a
// tenant-scoped schema does not require a leading organization_id index.
func TenantIndexExempt(reason string) TenantScope {
	return TenantScope{IndexExemptReason: reason}
}

// DecodeTenantScope extracts a TenantScope from a raw Ent annotation value
// (either a Go struct value or a JSON-decoded map[string]any).
func DecodeTenantScope(raw any) (TenantScope, bool) {
	return decodeTenantScope(raw)
}

func decodeTenantScope(raw any) (TenantScope, bool) {
	switch v := raw.(type) {
	case TenantScope:
		return v, true
	case *TenantScope:
		if v == nil {
			return TenantScope{}, false
		}
		return *v, true
	case map[string]any:
		data, err := json.Marshal(v)
		if err != nil {
			return TenantScope{}, false
		}
		var out TenantScope
		if err := json.Unmarshal(data, &out); err != nil {
			return TenantScope{}, false
		}
		return out, true
	default:
		return TenantScope{}, false
	}
}

// SensitiveExempt explicitly opts a field whose name matches a secret-field
// pattern out of the .Sensitive() requirement, with a documented justification.
type SensitiveExempt struct {
	// Reason explains why the field does not hold secret material.
	Reason string `json:"reason,omitempty"`
}

// Name implements schema.Annotation.
func (SensitiveExempt) Name() string { return SensitiveExemptName }

// Merge implements schema.Merger.
func (s SensitiveExempt) Merge(other schema.Annotation) schema.Annotation {
	o, ok := decodeSensitiveExempt(other)
	if !ok {
		return s
	}
	if o.Reason != "" {
		s.Reason = o.Reason
	}
	return s
}

// ExemptSensitive constructs a SensitiveExempt annotation with the given reason.
func ExemptSensitive(reason string) SensitiveExempt {
	return SensitiveExempt{Reason: reason}
}

// DecodeSensitiveExempt extracts a SensitiveExempt from a raw Ent annotation value.
func DecodeSensitiveExempt(raw any) (SensitiveExempt, bool) {
	return decodeSensitiveExempt(raw)
}

func decodeSensitiveExempt(raw any) (SensitiveExempt, bool) {
	switch v := raw.(type) {
	case SensitiveExempt:
		return v, true
	case *SensitiveExempt:
		if v == nil {
			return SensitiveExempt{}, false
		}
		return *v, true
	case map[string]any:
		data, err := json.Marshal(v)
		if err != nil {
			return SensitiveExempt{}, false
		}
		var out SensitiveExempt
		if err := json.Unmarshal(data, &out); err != nil {
			return SensitiveExempt{}, false
		}
		return out, true
	default:
		return SensitiveExempt{}, false
	}
}

// CodegenConfig is a global annotation injected via entc.Annotations(...)
// (and ShotsGuardrailsExtension.Annotations()) so external templates and hooks
// share consistent service metadata.
type CodegenConfig struct {
	// Service identifies the owning service boundary (e.g., "product").
	Service string `json:"service,omitempty"`
	// TenantField is the canonical tenant field name (defaults to "organization_id").
	TenantField string `json:"tenant_field,omitempty"`
	// RedactedPlaceholder is the placeholder rendered for Sensitive fields in GoString().
	RedactedPlaceholder string `json:"redacted_placeholder,omitempty"`
}

// Name implements schema.Annotation.
func (CodegenConfig) Name() string { return CodegenConfigName }

// Merge implements schema.Merger.
func (c CodegenConfig) Merge(other schema.Annotation) schema.Annotation {
	o, ok := decodeCodegenConfig(other)
	if !ok {
		return c
	}
	if o.Service != "" {
		c.Service = o.Service
	}
	if o.TenantField != "" {
		c.TenantField = o.TenantField
	}
	if o.RedactedPlaceholder != "" {
		c.RedactedPlaceholder = o.RedactedPlaceholder
	}
	return c
}

// DecodeCodegenConfig extracts a CodegenConfig from a raw Ent annotation value.
func DecodeCodegenConfig(raw any) (CodegenConfig, bool) {
	return decodeCodegenConfig(raw)
}

func decodeCodegenConfig(raw any) (CodegenConfig, bool) {
	switch v := raw.(type) {
	case CodegenConfig:
		return v, true
	case *CodegenConfig:
		if v == nil {
			return CodegenConfig{}, false
		}
		return *v, true
	case map[string]any:
		data, err := json.Marshal(v)
		if err != nil {
			return CodegenConfig{}, false
		}
		var out CodegenConfig
		if err := json.Unmarshal(data, &out); err != nil {
			return CodegenConfig{}, false
		}
		return out, true
	default:
		return CodegenConfig{}, false
	}
}

var (
	_ schema.Annotation = TenantScope{}
	_ schema.Merger     = TenantScope{}
	_ schema.Annotation = SensitiveExempt{}
	_ schema.Merger     = SensitiveExempt{}
	_ schema.Annotation = CodegenConfig{}
	_ schema.Merger     = CodegenConfig{}
)
