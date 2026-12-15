package graphql

import (
	"context"
	"errors"

	"github.com/99designs/gqlgen/graphql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// PresentError maps domain and user-facing errors (including wrapped sentinels
// from internal/product/user_errors.go) to safe GraphQL error codes and
// messages without leaking raw SQL, pgconn, or internal stack errors.
func PresentError(ctx context.Context, err error) *gqlerror.Error {
	if err == nil {
		return nil
	}

	gqlErr := graphql.DefaultErrorPresenter(ctx, err)
	unwrapped := errors.Unwrap(gqlErr)
	if unwrapped == nil {
		unwrapped = err
	}

	// Preserve structured errors already produced by gqlgen/gqlparser or our
	// hardening extensions (parse/validation/complexity/depth/introspection).
	if gqlErr.Extensions != nil {
		if code, ok := gqlErr.Extensions["code"].(string); ok && code != "" {
			switch code {
			case "GRAPHQL_PARSE_FAILED",
				"GRAPHQL_VALIDATION_FAILED",
				"COMPLEXITY_LIMIT_EXCEEDED",
				"QUERY_DEPTH_LIMIT_EXCEEDED",
				"INTROSPECTION_DISABLED",
				"BAD_USER_INPUT":
				return gqlErr
			}
		}
	}

	var prohibited *product.ProhibitedTermsError
	var notEntitled *product.FeatureNotEntitledError
	var atLimit *product.PlanLimitError
	var exceeded *product.QuotaExceededError
	var kitReadiness *product.KitReadinessError
	var sourceSelection *product.SourceSelectionError
	var qualification *product.QualificationError

	switch {
	case errors.As(unwrapped, &prohibited):
		return presented(gqlErr, "CONFLICT", unwrapped.Error())
	case errors.As(unwrapped, &notEntitled):
		return presented(gqlErr, "FORBIDDEN", unwrapped.Error())
	case errors.As(unwrapped, &atLimit):
		return presented(gqlErr, "FORBIDDEN", unwrapped.Error())
	case errors.As(unwrapped, &exceeded):
		return presented(gqlErr, "TOO_MANY_REQUESTS", unwrapped.Error())
	case errors.As(unwrapped, &kitReadiness):
		return presented(gqlErr, "CONFLICT", unwrapped.Error())
	case errors.As(unwrapped, &sourceSelection):
		if errors.Is(unwrapped, publishing.ErrForbidden) {
			return presented(gqlErr, "FORBIDDEN", unwrapped.Error())
		}
		return presented(gqlErr, "CONFLICT", unwrapped.Error())
	case errors.As(unwrapped, &qualification):
		if errors.Is(unwrapped, publishing.ErrForbidden) {
			return presented(gqlErr, "FORBIDDEN", unwrapped.Error())
		}
		return presented(gqlErr, "CONFLICT", unwrapped.Error())
	case errors.Is(unwrapped, publishing.ErrUnauthorized):
		return presented(gqlErr, "UNAUTHENTICATED", unwrapped.Error())
	case errors.Is(unwrapped, publishing.ErrForbidden):
		return presented(gqlErr, "FORBIDDEN", unwrapped.Error())
	case errors.Is(unwrapped, publishing.ErrNotFound), ent.IsNotFound(unwrapped):
		return presented(gqlErr, "NOT_FOUND", "resource was not found")
	case errors.Is(unwrapped, publishing.ErrConflict), errors.Is(unwrapped, publishing.ErrInvalidState):
		return presented(gqlErr, "CONFLICT", unwrapped.Error())
	case errors.Is(unwrapped, product.ErrInvalidInput), errors.Is(unwrapped, publishing.ErrNotEligible):
		return presented(gqlErr, "BAD_USER_INPUT", unwrapped.Error())
	case errors.Is(unwrapped, product.ErrRateLimited), errors.Is(unwrapped, product.ErrQuotaExceeded), errors.Is(unwrapped, product.ErrStorageQuota):
		return presented(gqlErr, "TOO_MANY_REQUESTS", unwrapped.Error())
	default:
		// If err was a direct *gqlerror.Error with no wrapped Go error (e.g.
		// gqlparser syntax/schema validation without an explicit code), keep
		// its message as BAD_USER_INPUT.
		var directGQL *gqlerror.Error
		if errors.As(err, &directGQL) && directGQL.Unwrap() == nil && len(directGQL.Locations) > 0 {
			return presented(gqlErr, "BAD_USER_INPUT", directGQL.Message)
		}
		return presented(gqlErr, "INTERNAL_SERVER_ERROR", "internal server error")
	}
}

func presented(base *gqlerror.Error, code, message string) *gqlerror.Error {
	return &gqlerror.Error{
		Message:    message,
		Path:       base.Path,
		Locations:  base.Locations,
		Extensions: map[string]any{"code": code},
	}
}
