package httpapi

import (
	"net/http"

	internalgraphql "github.com/PlaybookMediaLLC/screenshot-studio/services/internal/graphql"
)

const maxGraphQLBodyBytes = 1 << 20

// serveGraphQL handles POST /v1/graphql strictly on the internal API server.
// Authentication and workspace authorization are enforced by s.authenticateProduct;
// this handler caps the request body at 1 MiB, attaches the verified principal
// to ctx for Ent tenant interceptors/resolvers, and delegates to gqlgen.
func (s *Server) serveGraphQL(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxGraphQLBodyBytes)
	if s.graphql == nil {
		writeError(w, http.StatusServiceUnavailable, "GraphQL endpoint is not configured")
		return
	}
	actor := requestActor(r)
	if actor.OrganizationID == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	ctx := internalgraphql.WithPrincipal(r.Context(), actor)
	s.graphql.ServeHTTP(w, r.WithContext(ctx))
}
