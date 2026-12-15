//go:build ignore

package main

import (
	"log"

	"entgo.io/contrib/entgql"
	"entgo.io/ent/entc"
	"entgo.io/ent/entc/gen"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/entext"
)

// defaultDenyEntGQLHook marks every Ent schema with entgql.Skip(entgql.SkipAll)
// unless the schema explicitly opts in via entgql.RelayConnection() or
// entgql.QueryField(...). As defense-in-depth on opted-in schemas, it also
// skips any .Sensitive() field and any edge targeting a non-opted-in schema.
func defaultDenyEntGQLHook() gen.Hook {
	annName := entgql.Annotation{}.Name()
	return func(next gen.Generator) gen.Generator {
		return gen.GenerateFunc(func(g *gen.Graph) error {
			allowed := make(map[string]bool)
			for _, n := range g.Nodes {
				if isExplicitlyOptedInEntGQL(n, annName) {
					allowed[n.Name] = true
				}
			}
			for _, n := range g.Nodes {
				if !allowed[n.Name] {
					if n.Annotations == nil {
						n.Annotations = make(map[string]any)
					}
					n.Annotations[annName] = entgql.Skip(entgql.SkipAll)
					continue
				}
				for _, f := range n.Fields {
					if f.Sensitive() {
						if f.Annotations == nil {
							f.Annotations = make(map[string]any)
						}
						f.Annotations[annName] = entgql.Skip(entgql.SkipAll)
					}
				}
				for _, e := range n.Edges {
					if e.Type != nil && !allowed[e.Type.Name] {
						if e.Annotations == nil {
							e.Annotations = make(map[string]any)
						}
						e.Annotations[annName] = entgql.Skip(entgql.SkipAll)
					}
				}
			}
			return next.Generate(g)
		})
	}
}

func isExplicitlyOptedInEntGQL(n *gen.Type, annName string) bool {
	if n == nil || n.Annotations == nil {
		return false
	}
	raw, ok := n.Annotations[annName]
	if !ok || raw == nil {
		return false
	}
	var ann entgql.Annotation
	if err := ann.Decode(raw); err != nil {
		return false
	}
	if ann.Skip.Is(entgql.SkipType) {
		return false
	}
	return ann.RelayConnection || ann.QueryField != nil
}

func main() {
	ext, err := entext.NewShotsGuardrailsExtension(
		entext.WithService("product"),
		entext.WithTemplateDir("./template"),
		entext.WithManifestFile("schema_manifest_gen.go"),
	)
	if err != nil {
		log.Fatalf("creating shots guardrails extension: %v", err)
	}
	gqlExt, err := entgql.NewExtension(
		entgql.WithSchemaGenerator(),
		entgql.WithWhereInputs(true),
		entgql.WithConfigPath("../internal/graphql/gqlgen.yml"),
		entgql.WithSchemaPath("../internal/graphql/ent.graphql"),
	)
	if err != nil {
		log.Fatalf("creating entgql extension: %v", err)
	}
	err = entc.Generate(
		"./schema",
		&gen.Config{
			Hooks: []gen.Hook{
				defaultDenyEntGQLHook(),
			},
			Features: []gen.Feature{
				gen.FeatureVersionedMigration,
				gen.FeaturePrivacy,
				gen.FeatureIntercept,
				gen.FeatureEntQL,
				gen.FeatureUpsert,
				gen.FeatureModifier,
				gen.FeatureLock,
				gen.FeatureExecQuery,
				gen.FeatureNamedEdges,
				gen.FeatureSnapshot,
			},
		},
		entc.Extensions(ext, gqlExt),
	)
	if err != nil {
		log.Fatalf("running ent codegen: %v", err)
	}
}
