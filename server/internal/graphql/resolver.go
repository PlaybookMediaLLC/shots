package graphql

import (
	"context"
	stdsql "database/sql"
	"errors"
	"net/http"

	"entgo.io/contrib/entgql"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	gql "github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/extension"
	"github.com/99designs/gqlgen/graphql/handler/lru"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/99designs/gqlgen/graphql/playground"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	_ "github.com/PlaybookMediaLLC/screenshot-studio/services/ent/runtime"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/graphql/generated"
	"github.com/vektah/gqlparser/v2/ast"
)

// WorkflowScheduler cancels Temporal publishing workflows when a scheduled post
// is cancelled via GraphQL.
type WorkflowScheduler interface {
	Cancel(ctx context.Context, postID string) error
}

// Config configures the hardened internal GraphQL server.
// Either Driver or SQL must be supplied so NewServer always constructs isolated
// Ent clients carrying TenantReadInterceptor (queries) and
// TenantMutationInterceptor (mutations) without mutating any caller-owned
// *ent.Client.
type Config struct {
	// SQL opens a dedicated, non-closing Postgres dialect driver for tenant-scoped
	// read clients and SAVEPOINT-backed mutation transactions.
	SQL *stdsql.DB
	// Driver overrides the underlying Ent dialect.Driver (for example, a
	// dbtest.QueryRecorder driver in tests).
	Driver dialect.Driver
	// Scheduler optionally cancels Temporal workflows on cancelScheduledPost.
	Scheduler WorkflowScheduler
	// ComplexityLimit bounds maximum GraphQL query complexity (defaults to DefaultComplexityLimit).
	ComplexityLimit int
	// MaxDepth bounds maximum selection nesting depth (defaults to DefaultMaxDepth).
	MaxDepth int
	// EnableIntrospection opts into __schema/__type introspection (defaults to false).
	EnableIntrospection bool
	// EnablePlayground opts into creating a dev-only Playground handler via
	// DevPlaygroundHandler (defaults to false; NEVER mounted automatically).
	EnablePlayground bool
}

// Resolver holds dependencies for GraphQL query and mutation resolvers.
type Resolver struct {
	readClient *ent.Client
	scheduler  WorkflowScheduler
}

// NewServer constructs the hardened gqlgen *handler.Server with:
//   - POST-only transport (no unauthenticated GET queries or subscriptions)
//   - Dedicated tenant-scoped Ent read client carrying TenantReadInterceptor
//   - entgql.Transactioner with fail-closed tenant check and SAVEPOINT support
//   - Fixed complexity limit and max query depth enforcement
//   - Introspection disabled by default (opt-in via Config.EnableIntrospection)
//   - Safe error presenter mapping internal/product/user_errors.go sentinels
func NewServer(cfg Config) (*handler.Server, error) {
	var drv dialect.Driver
	switch {
	case cfg.Driver != nil:
		drv = nonClosingDriver{Driver: cfg.Driver}
	case cfg.SQL != nil:
		drv = nonClosingDriver{Driver: entsql.OpenDB(dialect.Postgres, cfg.SQL)}
	default:
		return nil, errors.New("graphql: one of Driver or SQL is required")
	}

	readClient := ent.NewClient(ent.Driver(drv))
	readClient.Intercept(TenantReadInterceptor())

	complexityLimit := cfg.ComplexityLimit
	if complexityLimit <= 0 {
		complexityLimit = DefaultComplexityLimit
	}
	maxDepth := cfg.MaxDepth
	if maxDepth <= 0 {
		maxDepth = DefaultMaxDepth
	}

	resolver := &Resolver{
		readClient: readClient,
		scheduler:  cfg.Scheduler,
	}
	es := generated.NewExecutableSchema(generated.Config{
		Resolvers: resolver,
	})

	srv := handler.New(es)
	srv.AddTransport(transport.POST{})
	srv.SetQueryCache(lru.New[*ast.QueryDocument](256))
	srv.Use(extension.FixedComplexityLimit(complexityLimit))
	srv.Use(MaxDepthExtension{MaxDepth: maxDepth})
	if cfg.EnableIntrospection {
		srv.Use(extension.Introspection{})
	} else {
		srv.Use(DisableIntrospectionExtension{})
	}
	srv.Use(entgql.Transactioner{
		TxOpener: newTxOpener(drv),
	})
	srv.SetErrorPresenter(PresentError)
	srv.SetRecoverFunc(func(_ context.Context, _ any) error {
		return errors.New("internal server error")
	})
	return srv, nil
}

// DevPlaygroundHandler returns a GraphQL Playground HTTP handler ONLY when
// cfg.EnablePlayground is explicitly true; otherwise it returns nil.
// Playground is disabled by default and never mounted on httpapi routes.
func DevPlaygroundHandler(cfg Config, endpoint string) http.Handler {
	if !cfg.EnablePlayground {
		return nil
	}
	if endpoint == "" {
		endpoint = "/v1/graphql"
	}
	return playground.Handler("Shots Internal GraphQL", endpoint)
}

// payloadSubFieldContext builds a child gqlgen FieldContext for a named field
// on a mutation payload type so Ent's CollectFields projects only requested
// columns and eager-loads requested edges. When running inside GraphQL and
// fieldName is absent from the selection set, selected is false so the caller
// can skip the query completely. Outside GraphQL execution (fc == nil),
// selected is true with ctx unchanged.
func payloadSubFieldContext(ctx context.Context, payloadType, fieldName string) (context.Context, bool) {
	fc := gql.GetFieldContext(ctx)
	if fc == nil {
		return ctx, true
	}
	opCtx := gql.GetOperationContext(ctx)
	if opCtx == nil {
		return ctx, true
	}
	var (
		matched    *gql.CollectedField
		selections ast.SelectionSet
	)
	for _, f := range gql.CollectFields(opCtx, fc.Field.Selections, []string{payloadType}) {
		if f.Name != fieldName {
			continue
		}
		if matched == nil {
			cp := f
			matched = &cp
		}
		selections = append(selections, f.Selections...)
	}
	if matched == nil {
		return nil, false
	}
	matched.Selections = selections
	subFC := &gql.FieldContext{
		Parent: fc,
		Field:  *matched,
	}
	return gql.WithFieldContext(ctx, subFC), true
}

// campaignProjection gives Ent one release edge for all its aliases. Ent stores
// one eager loader per singular edge, so a later alias would otherwise replace
// the earlier selection. The original response fields stay intact in gqlgen.
func campaignProjection(ctx context.Context, path ...string) context.Context {
	fc := gql.GetFieldContext(ctx)
	if fc == nil {
		return ctx
	}
	op := gql.GetOperationContext(ctx)
	field := fc.Field
	field.Selections = campaignSelections(op, field.Selections, path)
	return gql.WithFieldContext(ctx, &gql.FieldContext{Field: field})
}

func campaignSelections(op *gql.OperationContext, selections ast.SelectionSet, path []string) ast.SelectionSet {
	var types []string
	if len(path) == 0 {
		types = []string{"Campaign", "Node"}
	}
	var projected ast.SelectionSet
	for _, f := range gql.CollectFields(op, selections, types) {
		field := *f.Field
		field.SelectionSet = f.Selections
		if len(path) > 0 && f.Name == path[0] {
			field.Alias = f.Name
			field.SelectionSet = campaignSelections(op, f.Selections, path[1:])
		} else if len(path) == 0 && f.Name == "release" {
			field.Alias = f.Name
		}
		projected = append(projected, &field)
	}
	return projected
}
