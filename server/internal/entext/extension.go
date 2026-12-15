// Package entext provides reusable Ent codegen extensions, guardrail hooks,
// and schema-manifest emission for Shots.
package entext

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"entgo.io/ent/entc"
	"entgo.io/ent/entc/gen"
	"entgo.io/ent/schema/field"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/schema/entmeta"
)

const (
	defaultService             = "product"
	defaultTenantField         = "organization_id"
	defaultRedactedPlaceholder = "[REDACTED]"
	defaultManifestFile        = "schema_manifest_gen.go"
)

// Option configures a ShotsGuardrailsExtension.
type Option func(*ShotsGuardrailsExtension) error

// ShotsGuardrailsExtension enforces Shots Ent schema invariants during codegen,
// injects global entmeta.CodegenConfig annotations, loads external templates,
// and emits a deterministic schema manifest file.
type ShotsGuardrailsExtension struct {
	entc.DefaultExtension
	service             string
	tenantField         string
	redactedPlaceholder string
	manifestFile        string
	templates           []*gen.Template
	options             []entc.Option
}

// NewShotsGuardrailsExtension constructs a ShotsGuardrailsExtension with defaults
// suitable for the product Ent graph.
func NewShotsGuardrailsExtension(opts ...Option) (*ShotsGuardrailsExtension, error) {
	ext := &ShotsGuardrailsExtension{
		service:             defaultService,
		tenantField:         defaultTenantField,
		redactedPlaceholder: defaultRedactedPlaceholder,
		manifestFile:        defaultManifestFile,
	}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(ext); err != nil {
			return nil, err
		}
	}
	return ext, nil
}

// WithService sets the service label published via entmeta.CodegenConfig.
func WithService(service string) Option {
	return func(e *ShotsGuardrailsExtension) error {
		e.service = strings.TrimSpace(service)
		return nil
	}
}

// WithTenantField overrides the tenant scoping field name (default "organization_id").
func WithTenantField(fieldName string) Option {
	return func(e *ShotsGuardrailsExtension) error {
		if trimmed := strings.TrimSpace(fieldName); trimmed != "" {
			e.tenantField = trimmed
		}
		return nil
	}
}

// WithRedactedPlaceholder overrides the GoString() placeholder for Sensitive fields.
func WithRedactedPlaceholder(placeholder string) Option {
	return func(e *ShotsGuardrailsExtension) error {
		if trimmed := strings.TrimSpace(placeholder); trimmed != "" {
			e.redactedPlaceholder = trimmed
		}
		return nil
	}
}

// WithTemplateDir parses external Ent templates from dir and exposes them via Templates().
func WithTemplateDir(dir string) Option {
	return func(e *ShotsGuardrailsExtension) error {
		tmpl, err := gen.NewTemplate("shots").ParseDir(dir)
		if err != nil {
			return fmt.Errorf("parse ent templates from %q: %w", dir, err)
		}
		e.templates = append(e.templates, tmpl)
		return nil
	}
}

// WithManifestFile sets the generated manifest file name relative to gen.Config.Target.
// Passing an empty string disables manifest emission.
func WithManifestFile(filename string) Option {
	return func(e *ShotsGuardrailsExtension) error {
		e.manifestFile = strings.TrimSpace(filename)
		return nil
	}
}

// WithOptions appends additional entc.Options exposed by Options().
func WithOptions(opts ...entc.Option) Option {
	return func(e *ShotsGuardrailsExtension) error {
		e.options = append(e.options, opts...)
		return nil
	}
}

// Hooks returns the ordered list of codegen hooks enforced by Shots.
func (e *ShotsGuardrailsExtension) Hooks() []gen.Hook {
	hooks := []gen.Hook{
		RequireExplicitTableHook(),
		RequireImmutableIDHook(),
		RequireSensitiveSecretsHook(),
		RequireTenantLeadingIndexHook(e.tenantField),
	}
	if e.manifestFile != "" {
		hooks = append(hooks, EmitSchemaManifestHook(e.manifestFile, e.tenantField))
	}
	return hooks
}

// Annotations injects global entmeta.CodegenConfig into gen.Config.Annotations.
func (e *ShotsGuardrailsExtension) Annotations() []entc.Annotation {
	return []entc.Annotation{
		entmeta.CodegenConfig{
			Service:             e.service,
			TenantField:         e.tenantField,
			RedactedPlaceholder: e.redactedPlaceholder,
		},
	}
}

// Templates returns external templates loaded by this extension.
func (e *ShotsGuardrailsExtension) Templates() []*gen.Template {
	out := make([]*gen.Template, len(e.templates))
	copy(out, e.templates)
	return out
}

// Options returns entc.Options applied to gen.Config before codegen.
func (e *ShotsGuardrailsExtension) Options() []entc.Option {
	opts := make([]entc.Option, 0, len(e.options)+1)
	opts = append(opts, ensureAnnotationsMapOption())
	opts = append(opts, e.options...)
	return opts
}

func ensureAnnotationsMapOption() entc.Option {
	return func(cfg *gen.Config) error {
		if cfg.Annotations == nil {
			cfg.Annotations = gen.Annotations{}
		}
		return nil
	}
}

// RequireExplicitTableHook fails codegen if any schema omits entsql.Annotation{Table: ...}.
func RequireExplicitTableHook() gen.Hook {
	return func(next gen.Generator) gen.Generator {
		return gen.GenerateFunc(func(g *gen.Graph) error {
			var violations []string
			for _, n := range g.Nodes {
				ann := n.EntSQL()
				if ann == nil || strings.TrimSpace(ann.Table) == "" {
					violations = append(violations, fmt.Sprintf("%s: missing explicit entsql.Annotation{Table: ...}", n.Name))
				}
			}
			if len(violations) > 0 {
				sort.Strings(violations)
				return fmt.Errorf("entext explicit-table guardrail failed:\n  - %s", strings.Join(violations, "\n  - "))
			}
			return next.Generate(g)
		})
	}
}

// RequireImmutableIDHook fails codegen if any schema's primary key id field is not Immutable().
func RequireImmutableIDHook() gen.Hook {
	return func(next gen.Generator) gen.Generator {
		return gen.GenerateFunc(func(g *gen.Graph) error {
			var violations []string
			for _, n := range g.Nodes {
				if !n.HasOneFieldID() {
					continue
				}
				if n.ID == nil || !n.ID.Immutable {
					violations = append(violations, fmt.Sprintf("%s: id field must be marked Immutable()", n.Name))
				}
			}
			if len(violations) > 0 {
				sort.Strings(violations)
				return fmt.Errorf("entext immutable-id guardrail failed:\n  - %s", strings.Join(violations, "\n  - "))
			}
			return next.Generate(g)
		})
	}
}

var secretNameSegments = map[string]bool{
	"password":    true,
	"passwd":      true,
	"passphrase":  true,
	"secret":      true,
	"token":       true,
	"credential":  true,
	"credentials": true,
	"ciphertext":  true,
	"encrypted":   true,
}

var secretNameSubstrings = []string{
	"private_key",
	"signing_key",
	"signing_secret",
	"api_key",
	"access_key",
	"refresh_key",
	"encryption_key",
	"master_key",
	"provider_key",
	"client_secret",
	"webhook_secret",
	"auth_secret",
	"bearer_token",
}

// IsSecretFieldName reports whether a schema field name matches Shots's secret
// naming patterns (e.g., password, secret, token, private_key, signing_secret).
func IsSecretFieldName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, seg := range strings.Split(lower, "_") {
		if secretNameSegments[seg] {
			return true
		}
	}
	for _, sub := range secretNameSubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

func fieldCanHoldSecretMaterial(f *gen.Field) bool {
	if f == nil || f.Type == nil {
		return false
	}
	switch f.Type.Type {
	case field.TypeString, field.TypeBytes, field.TypeJSON, field.TypeOther:
		return true
	case field.TypeInvalid, field.TypeBool, field.TypeTime, field.TypeUUID,
		field.TypeInt8, field.TypeInt16, field.TypeInt32, field.TypeInt, field.TypeInt64,
		field.TypeUint8, field.TypeUint16, field.TypeUint32, field.TypeUint, field.TypeUint64,
		field.TypeFloat32, field.TypeFloat64, field.TypeEnum:
		return false
	default:
		return false
	}
}

// RequireSensitiveSecretsHook fails codegen if any field matching a secret naming
// pattern is neither marked .Sensitive() nor explicitly opted out with
// entmeta.SensitiveExempt{Reason: "..."}.
func RequireSensitiveSecretsHook() gen.Hook {
	return func(next gen.Generator) gen.Generator {
		return gen.GenerateFunc(func(g *gen.Graph) error {
			var violations []string
			for _, n := range g.Nodes {
				for _, f := range n.Fields {
					if !fieldCanHoldSecretMaterial(f) || !IsSecretFieldName(f.Name) {
						continue
					}
					if f.Sensitive() {
						continue
					}
					if raw, ok := f.Annotations[entmeta.SensitiveExemptName]; ok {
						if exempt, decoded := entmeta.DecodeSensitiveExempt(raw); decoded && strings.TrimSpace(exempt.Reason) != "" {
							continue
						}
						violations = append(violations, fmt.Sprintf("%s.%s: entmeta.SensitiveExempt requires a non-empty Reason", n.Name, f.Name))
						continue
					}
					violations = append(violations, fmt.Sprintf("%s.%s: matches secret naming pattern; mark .Sensitive() or annotate with entmeta.SensitiveExempt{Reason: ...}", n.Name, f.Name))
				}
			}
			if len(violations) > 0 {
				sort.Strings(violations)
				return fmt.Errorf("entext sensitive-secrets guardrail failed:\n  - %s", strings.Join(violations, "\n  - "))
			}
			return next.Generate(g)
		})
	}
}

// RequireTenantLeadingIndexHook fails codegen if any schema carrying tenantField
// (default "organization_id") neither declares a leading index on that column
// (or Unique() on the field) nor declares an explicit entmeta.TenantScope opt-out.
func RequireTenantLeadingIndexHook(tenantField string) gen.Hook {
	if strings.TrimSpace(tenantField) == "" {
		tenantField = defaultTenantField
	}
	return func(next gen.Generator) gen.Generator {
		return gen.GenerateFunc(func(g *gen.Graph) error {
			var violations []string
			for _, n := range g.Nodes {
				fieldName := tenantField
				var scope entmeta.TenantScope
				if raw, ok := n.Annotations[entmeta.TenantScopeName]; ok {
					if decoded, ok := entmeta.DecodeTenantScope(raw); ok {
						scope = decoded
						if strings.TrimSpace(scope.Field) != "" {
							fieldName = strings.TrimSpace(scope.Field)
						}
					}
				}
				tf := findField(n, fieldName)
				if tf == nil {
					continue
				}
				if scope.Exempt || strings.TrimSpace(scope.IndexExemptReason) != "" {
					continue
				}
				if tf.Unique || hasLeadingIndexOnColumn(n, tf.StorageKey()) {
					continue
				}
				violations = append(violations, fmt.Sprintf("%s (table=%s): has %s field without a leading index on %q or entmeta.TenantScope opt-out", n.Name, n.Table(), tf.Name, tf.StorageKey()))
			}
			if len(violations) > 0 {
				sort.Strings(violations)
				return fmt.Errorf("entext tenant-index guardrail failed:\n  - %s", strings.Join(violations, "\n  - "))
			}
			return next.Generate(g)
		})
	}
}

func findField(n *gen.Type, name string) *gen.Field {
	for _, f := range n.Fields {
		if f.Name == name {
			return f
		}
	}
	return nil
}

func hasLeadingIndexOnColumn(n *gen.Type, storageKey string) bool {
	for _, idx := range n.Indexes {
		if len(idx.Columns) > 0 && idx.Columns[0] == storageKey {
			return true
		}
	}
	return false
}

// CheckTableCollisions verifies that two Ent graphs (for example, product and
// social graphs sharing the Postgres public schema) do not claim any identical
// SQL table name.
func CheckTableCollisions(nameA string, graphA *gen.Graph, nameB string, graphB *gen.Graph) error {
	if graphA == nil || graphB == nil {
		return errors.New("entext: both graphs must be non-nil for collision check")
	}
	tablesA := make(map[string]string, len(graphA.Nodes))
	for _, n := range graphA.Nodes {
		tablesA[n.Table()] = n.Name
	}
	var collisions []string
	for _, n := range graphB.Nodes {
		if existing, ok := tablesA[n.Table()]; ok {
			collisions = append(collisions, fmt.Sprintf("table %q claimed by %s.%s and %s.%s", n.Table(), nameA, existing, nameB, n.Name))
		}
	}
	if len(collisions) > 0 {
		sort.Strings(collisions)
		return fmt.Errorf("entext cross-graph table collision:\n  - %s", strings.Join(collisions, "\n  - "))
	}
	return nil
}

var _ entc.Extension = (*ShotsGuardrailsExtension)(nil)
