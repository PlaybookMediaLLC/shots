package graphql

import (
	"context"
	"fmt"

	"github.com/99designs/gqlgen/graphql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

const (
	// DefaultComplexityLimit bounds the maximum query complexity accepted by
	// the internal GraphQL server.
	DefaultComplexityLimit = 200
	// DefaultMaxDepth bounds the maximum nested selection depth accepted by
	// the internal GraphQL server.
	DefaultMaxDepth = 8
	// MaxPageSize is the hard upper bound on Relay connection `first` / `last`.
	MaxPageSize = 100
	// DefaultPageSize is applied when neither `first` nor `last` is supplied so
	// root connections are always bounded.
	DefaultPageSize = 25
	// MaxNodesBatchSize bounds `nodes(ids: [...])` to prevent fan-out abuse.
	MaxNodesBatchSize = 100
)

// NormalizePagination validates Relay connection bounds and returns effective
// (first, last) arguments. Negative values, values > MaxPageSize, or supplying
// both first and last are rejected with product.ErrInvalidInput.
func NormalizePagination(first, last *int) (*int, *int, error) {
	if first != nil && last != nil {
		return nil, nil, fmt.Errorf("%w: cannot specify both first and last", product.ErrInvalidInput)
	}
	if first != nil {
		if *first < 0 || *first > MaxPageSize {
			return nil, nil, fmt.Errorf("%w: first must be between 0 and %d", product.ErrInvalidInput, MaxPageSize)
		}
		return first, nil, nil
	}
	if last != nil {
		if *last < 0 || *last > MaxPageSize {
			return nil, nil, fmt.Errorf("%w: last must be between 0 and %d", product.ErrInvalidInput, MaxPageSize)
		}
		return nil, last, nil
	}
	def := DefaultPageSize
	return &def, nil, nil
}

// MaxDepthExtension rejects GraphQL operations whose field selection nesting
// depth exceeds MaxDepth.
type MaxDepthExtension struct {
	MaxDepth int
}

var _ interface {
	graphql.HandlerExtension
	graphql.OperationInterceptor
} = MaxDepthExtension{}

func (MaxDepthExtension) ExtensionName() string {
	return "ShotsMaxQueryDepth"
}

func (e MaxDepthExtension) Validate(graphql.ExecutableSchema) error {
	if e.MaxDepth <= 0 {
		return fmt.Errorf("graphql: MaxDepth must be positive")
	}
	return nil
}

func (e MaxDepthExtension) InterceptOperation(ctx context.Context, next graphql.OperationHandler) graphql.ResponseHandler {
	oc := graphql.GetOperationContext(ctx)
	if oc != nil && oc.Operation != nil {
		depth := selectionSetDepth(oc.Operation.SelectionSet, oc.Doc, map[string]bool{})
		if depth > e.MaxDepth {
			return func(ctx context.Context) *graphql.Response {
				return &graphql.Response{
					Errors: gqlerror.List{
						&gqlerror.Error{
							Message: fmt.Sprintf("query depth %d exceeds maximum allowed depth of %d", depth, e.MaxDepth),
							Extensions: map[string]any{
								"code": "QUERY_DEPTH_LIMIT_EXCEEDED",
							},
						},
					},
				}
			}
		}
	}
	return next(ctx)
}

func selectionSetDepth(set ast.SelectionSet, doc *ast.QueryDocument, visiting map[string]bool) int {
	maxChild := 0
	for _, sel := range set {
		switch s := sel.(type) {
		case *ast.Field:
			// Introspection __typename leaf does not add meaningful nesting.
			d := 1 + selectionSetDepth(s.SelectionSet, doc, visiting)
			if d > maxChild {
				maxChild = d
			}
		case *ast.InlineFragment:
			d := selectionSetDepth(s.SelectionSet, doc, visiting)
			if d > maxChild {
				maxChild = d
			}
		case *ast.FragmentSpread:
			if doc == nil || visiting[s.Name] {
				continue
			}
			frag := doc.Fragments.ForName(s.Name)
			if frag == nil {
				continue
			}
			visiting[s.Name] = true
			d := selectionSetDepth(frag.SelectionSet, doc, visiting)
			delete(visiting, s.Name)
			if d > maxChild {
				maxChild = d
			}
		}
	}
	return maxChild
}

// DisableIntrospectionExtension rejects `__schema` and `__type` introspection
// queries when introspection is disabled (the production default). `__typename`
// remains allowed because Relay and GraphQL clients require it for interfaces.
type DisableIntrospectionExtension struct{}

var _ interface {
	graphql.HandlerExtension
	graphql.OperationInterceptor
} = DisableIntrospectionExtension{}

func (DisableIntrospectionExtension) ExtensionName() string {
	return "ShotsDisableIntrospection"
}

func (DisableIntrospectionExtension) Validate(graphql.ExecutableSchema) error {
	return nil
}

func (DisableIntrospectionExtension) InterceptOperation(ctx context.Context, next graphql.OperationHandler) graphql.ResponseHandler {
	oc := graphql.GetOperationContext(ctx)
	if oc != nil && oc.Operation != nil && hasIntrospectionField(oc.Operation.SelectionSet, oc.Doc, map[string]bool{}) {
		return func(ctx context.Context) *graphql.Response {
			return &graphql.Response{
				Errors: gqlerror.List{
					&gqlerror.Error{
						Message: "GraphQL introspection is disabled",
						Extensions: map[string]any{
							"code": "INTROSPECTION_DISABLED",
						},
					},
				},
			}
		}
	}
	return next(ctx)
}

func hasIntrospectionField(set ast.SelectionSet, doc *ast.QueryDocument, visiting map[string]bool) bool {
	for _, sel := range set {
		switch s := sel.(type) {
		case *ast.Field:
			if s.Name == "__schema" || s.Name == "__type" {
				return true
			}
			if hasIntrospectionField(s.SelectionSet, doc, visiting) {
				return true
			}
		case *ast.InlineFragment:
			if hasIntrospectionField(s.SelectionSet, doc, visiting) {
				return true
			}
		case *ast.FragmentSpread:
			if doc == nil || visiting[s.Name] {
				continue
			}
			frag := doc.Fragments.ForName(s.Name)
			if frag == nil {
				continue
			}
			visiting[s.Name] = true
			found := hasIntrospectionField(frag.SelectionSet, doc, visiting)
			delete(visiting, s.Name)
			if found {
				return true
			}
		}
	}
	return false
}
