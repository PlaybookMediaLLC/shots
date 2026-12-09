package docsync

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// DanteOAuthClientID is the registered public PKCE native client ID for
	// Dante for Creators.
	DanteOAuthClientID = "dante-creator-studio"
	// FounderHubOAuthClientID is the registered public PKCE native client ID for
	// Shots Founder Hub, sharing the same Go + Temporal two-way DocSync engine.
	FounderHubOAuthClientID = "shots-founder-hub"
	// DanteDocSyncScope is the required OAuth scope for /v1/docsync/* requests.
	DanteDocSyncScope = "docsync"
	// DanteOfflineScope is required because live grant verification requires an
	// active Better Auth oauthRefreshToken bound to the user's session.
	DanteOfflineScope  = "offline_access"
	maxBearerTokenLen  = 16384
	maxKIDLen          = 128
	jwksCacheTTL       = 5 * time.Minute
	jwksReloadCooldown = 15 * time.Second
)

// Authenticator validates direct Dante OAuth2 PKCE user JWTs against Shots's
// PostgreSQL jwks, session, oauthClient, oauthRefreshToken, user, and member
// tables — keeping Next.js completely out of the DocSync/CASA data path.
type Authenticator struct {
	db          *sql.DB
	authBaseURL string
	audience    string
	now         func() time.Time

	jwksReloadMu sync.Mutex
	jwksMu       sync.RWMutex
	jwksLoaded   time.Time
	jwksByKID    map[string]jwkEntry
}

type jwkEntry struct {
	key       any
	alg       string
	expiresAt *time.Time
}

// NewAuthenticator creates a direct Go JWT + live-session authenticator.
func NewAuthenticator(db *sql.DB, authBaseURL, audience string) *Authenticator {
	return &Authenticator{
		db:          db,
		authBaseURL: strings.TrimRight(strings.TrimSpace(authBaseURL), "/"),
		audience:    strings.TrimRight(strings.TrimSpace(audience), "/"),
		now:         time.Now,
		jwksByKID:   map[string]jwkEntry{},
	}
}

// AuthenticateRequest enforces session-only Dante PKCE user authentication and
// organization membership directly in Go.
//
// Security invariants:
//   - Organization API keys ("ss_...") are unconditionally refused with 403.
//   - Only dante-creator-studio PKCE JWTs signed by Shots's active JWKS with
//     scopes "docsync" + "offline_access" and exact DocSync audience are accepted.
//   - Live Better Auth session, live oauthClient (not disabled), active
//     non-revoked oauthRefreshToken, live member row, non-banned user, no
//     in-progress/completed account deletion, and non-deleting organization
//     are verified on every request in a single PostgreSQL round-trip.
func (a *Authenticator) AuthenticateRequest(r *http.Request) (Principal, error) {
	ctx := r.Context()
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	rawToken, hasBearer := strings.CutPrefix(authHeader, "Bearer ")
	rawToken = strings.TrimSpace(rawToken)
	if !hasBearer || len(authHeader) > maxBearerTokenLen || rawToken == "" {
		return Principal{}, userErr(ErrUnauthorized, "UNAUTHORIZED", "A signed-in Dante user session is required.")
	}
	// Organization API keys (ss_...) are strictly refused per Blueprint Decision #3.
	if strings.HasPrefix(rawToken, "ss_") || strings.Count(rawToken, ".") != 2 {
		if strings.HasPrefix(rawToken, "ss_") {
			return Principal{}, userErr(ErrForbidden, "API_KEY_FORBIDDEN", "Organization API keys cannot access personal DocSync connections.")
		}
		return Principal{}, userErr(ErrUnauthorized, "UNAUTHORIZED", "A valid Dante OAuth access token is required.")
	}
	// Explicit API-key header spoofing is also refused unconditionally.
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Principal-Kind")), "api_key") || r.Header.Get("X-API-Key-ID") != "" {
		return Principal{}, userErr(ErrForbidden, "API_KEY_FORBIDDEN", "Organization API keys cannot access personal DocSync connections.")
	}

	orgID := strings.TrimSpace(r.Header.Get("X-Organization-ID"))
	if orgID == "" || len(orgID) > 128 {
		return Principal{}, userErr(ErrInvalid, "ORGANIZATION_REQUIRED", "X-Organization-ID header is required.")
	}

	claims, err := a.verifyJWT(ctx, rawToken)
	if err != nil {
		return Principal{}, err
	}

	principal, err := a.verifyLiveGrantAndMember(ctx, claims.sub, claims.sid, claims.azp, orgID)
	if err != nil {
		return Principal{}, err
	}
	principal.RequestID = sanitizeRequestID(r.Header.Get("X-Request-ID"))
	return principal, nil
}

func sanitizeRequestID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 128 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' || c == ':' {
			continue
		}
		return ""
	}
	return s
}

type verifiedClaims struct {
	sub   string
	sid   string
	azp   string
	scope string
}

func (a *Authenticator) verifyJWT(ctx context.Context, rawToken string) (verifiedClaims, error) {
	if a.db == nil {
		return verifiedClaims{}, userErr(ErrUnavailable, "AUTH_UNAVAILABLE", "Authentication store is unavailable.")
	}
	now := a.now()
	issuer := a.expectedIssuer()
	audience := a.expectedAudience()
	userInfoAud := a.expectedUserInfoAudience()
	// Fail closed: never verify JWTs when issuer or audience is unconfigured.
	if issuer == "" || audience == "" {
		return verifiedClaims{}, userErr(ErrUnavailable, "AUTH_MISCONFIGURED", "DocSync authentication issuer and audience must be configured.")
	}

	mapClaims := jwt.MapClaims{}
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{"ES256", "ES384", "ES512", "EdDSA", "RS256", "RS384", "RS512"}),
		jwt.WithTimeFunc(a.now),
		jwt.WithLeeway(15*time.Second),
		jwt.WithExpirationRequired(),
	)

	tok, err := parser.ParseWithClaims(rawToken, mapClaims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		if len(kid) > maxKIDLen {
			return nil, errors.New("invalid jwk kid")
		}
		alg, _ := t.Header["alg"].(string)
		entry, ok, err := a.lookupJWK(ctx, kid)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errors.New("unknown jwk kid")
		}
		if entry.expiresAt != nil && !entry.expiresAt.After(now) {
			return nil, errors.New("jwk expired")
		}
		if entry.alg != "" && entry.alg != alg {
			return nil, errors.New("jwk algorithm mismatch")
		}
		return entry.key, nil
	})
	if err != nil || tok == nil || !tok.Valid {
		return verifiedClaims{}, userErr(ErrUnauthorized, "INVALID_TOKEN", "Access token is invalid or expired.")
	}

	iss, _ := mapClaims.GetIssuer()
	if strings.TrimRight(iss, "/") != strings.TrimRight(issuer, "/") {
		return verifiedClaims{}, userErr(ErrUnauthorized, "INVALID_ISSUER", "Access token issuer mismatch.")
	}

	auds, err := mapClaims.GetAudience()
	if err != nil || len(auds) == 0 {
		return verifiedClaims{}, userErr(ErrUnauthorized, "INVALID_AUDIENCE", "Access token audience is missing.")
	}
	hasTarget := false
	for _, item := range auds {
		trimmed := strings.TrimRight(item, "/")
		if trimmed == audience {
			hasTarget = true
			continue
		}
		if userInfoAud != "" && trimmed == userInfoAud {
			continue
		}
		return verifiedClaims{}, userErr(ErrUnauthorized, "INVALID_AUDIENCE", "Access token is not valid for DocSync.")
	}
	if !hasTarget {
		return verifiedClaims{}, userErr(ErrUnauthorized, "INVALID_AUDIENCE", "Access token is not valid for DocSync.")
	}

	sub, _ := mapClaims.GetSubject()
	sid, _ := mapClaims["sid"].(string)
	azp, _ := mapClaims["azp"].(string)
	scopeStr, _ := mapClaims["scope"].(string)

	if sub == "" || sid == "" {
		return verifiedClaims{}, userErr(ErrUnauthorized, "INVALID_CLAIMS", "Access token is missing user or session identity.")
	}
	if azp != DanteOAuthClientID && azp != FounderHubOAuthClientID {
		return verifiedClaims{}, userErr(ErrForbidden, "INVALID_CLIENT", "Only Dante or Shots Founder Hub user sessions may call DocSync.")
	}
	scopes := strings.Fields(scopeStr)
	if !slices.Contains(scopes, DanteDocSyncScope) || !slices.Contains(scopes, DanteOfflineScope) {
		return verifiedClaims{}, userErr(ErrForbidden, "MISSING_SCOPE", "Access token is missing required docsync or offline_access scope.")
	}
	return verifiedClaims{sub: sub, sid: sid, azp: azp, scope: scopeStr}, nil
}

func (a *Authenticator) expectedIssuer() string {
	if a.authBaseURL == "" {
		return ""
	}
	u, err := url.Parse(a.authBaseURL)
	if err != nil || u.Host == "" {
		return ""
	}
	u.Path = "/api/auth"
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}

func (a *Authenticator) expectedUserInfoAudience() string {
	if a.authBaseURL == "" {
		return ""
	}
	u, err := url.Parse(a.authBaseURL)
	if err != nil || u.Host == "" {
		return ""
	}
	u.Path = "/api/auth/oauth2/userinfo"
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}

func (a *Authenticator) expectedAudience() string {
	if a.audience != "" {
		return strings.TrimRight(a.audience, "/")
	}
	if a.authBaseURL != "" {
		u, err := url.Parse(a.authBaseURL)
		if err == nil && u.Host != "" {
			u.Path = "/v1/docsync"
			u.RawQuery = ""
			u.Fragment = ""
			return strings.TrimRight(u.String(), "/")
		}
	}
	return ""
}

func (a *Authenticator) lookupCachedJWKLocked(kid string) (jwkEntry, bool) {
	entry, ok := a.jwksByKID[kid]
	if !ok && kid == "" && len(a.jwksByKID) == 1 {
		for _, only := range a.jwksByKID {
			entry = only
			ok = true
		}
	}
	return entry, ok
}

func (a *Authenticator) lookupJWK(ctx context.Context, kid string) (jwkEntry, bool, error) {
	now := a.now()
	a.jwksMu.RLock()
	loaded := a.jwksLoaded
	fresh := !loaded.IsZero() && now.Sub(loaded) < jwksCacheTTL
	entry, ok := a.lookupCachedJWKLocked(kid)
	a.jwksMu.RUnlock()
	if fresh && ok {
		return entry, true, nil
	}
	// Negative-lookup cooldown prevents unauthenticated unknown-kid bursts on
	// PUBLIC_PORT from exhausting the PostgreSQL connection pool.
	if !loaded.IsZero() && now.Sub(loaded) < jwksReloadCooldown {
		return entry, ok, nil
	}

	// Coalesce concurrent reloads behind jwksReloadMu.
	a.jwksReloadMu.Lock()
	defer a.jwksReloadMu.Unlock()

	now = a.now()
	a.jwksMu.RLock()
	loaded = a.jwksLoaded
	fresh = !loaded.IsZero() && now.Sub(loaded) < jwksCacheTTL
	entry, ok = a.lookupCachedJWKLocked(kid)
	a.jwksMu.RUnlock()
	if (fresh && ok) || (!loaded.IsZero() && now.Sub(loaded) < jwksReloadCooldown) {
		return entry, ok, nil
	}

	if err := a.reloadJWKS(ctx); err != nil {
		return jwkEntry{}, false, err
	}

	a.jwksMu.RLock()
	defer a.jwksMu.RUnlock()
	entry, ok = a.lookupCachedJWKLocked(kid)
	return entry, ok, nil
}

func (a *Authenticator) reloadJWKS(ctx context.Context) error {
	rows, err := a.db.QueryContext(ctx, `SELECT id, "publicKey", "expiresAt" FROM "jwks"`)
	if err != nil {
		return fmt.Errorf("load jwks: %w", err)
	}
	defer rows.Close()

	loaded := make(map[string]jwkEntry)
	for rows.Next() {
		var id, pubJSON string
		var expires sql.NullTime
		if err := rows.Scan(&id, &pubJSON, &expires); err != nil {
			return err
		}
		key, alg, err := parsePublicJWK(pubJSON)
		if err != nil {
			continue
		}
		var expPtr *time.Time
		if expires.Valid {
			t := expires.Time
			expPtr = &t
		}
		loaded[id] = jwkEntry{key: key, alg: alg, expiresAt: expPtr}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	a.jwksMu.Lock()
	a.jwksByKID = loaded
	a.jwksLoaded = a.now()
	a.jwksMu.Unlock()
	return nil
}

func parsePublicJWK(raw string) (any, string, error) {
	var j struct {
		Kty string `json:"kty"`
		Crv string `json:"crv"`
		Alg string `json:"alg"`
		X   string `json:"x"`
		Y   string `json:"y"`
		N   string `json:"n"`
		E   string `json:"e"`
	}
	if err := json.Unmarshal([]byte(raw), &j); err != nil {
		return nil, "", err
	}
	switch j.Kty {
	case "EC":
		var curve elliptic.Curve
		defaultAlg := ""
		switch j.Crv {
		case "P-256":
			curve = elliptic.P256()
			defaultAlg = "ES256"
		case "P-384":
			curve = elliptic.P384()
			defaultAlg = "ES384"
		case "P-521":
			curve = elliptic.P521()
			defaultAlg = "ES512"
		default:
			return nil, "", fmt.Errorf("unsupported EC curve %q", j.Crv)
		}
		xb, err := base64.RawURLEncoding.DecodeString(j.X)
		if err != nil {
			return nil, "", err
		}
		yb, err := base64.RawURLEncoding.DecodeString(j.Y)
		if err != nil {
			return nil, "", err
		}
		x := new(big.Int).SetBytes(xb)
		y := new(big.Int).SetBytes(yb)
		if !curve.IsOnCurve(x, y) {
			return nil, "", errors.New("ec key point not on curve")
		}
		alg := j.Alg
		if alg == "" {
			alg = defaultAlg
		}
		return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, alg, nil

	case "OKP":
		if j.Crv != "Ed25519" {
			return nil, "", fmt.Errorf("unsupported OKP curve %q", j.Crv)
		}
		xb, err := base64.RawURLEncoding.DecodeString(j.X)
		if err != nil || len(xb) != ed25519.PublicKeySize {
			return nil, "", errors.New("invalid Ed25519 key")
		}
		alg := j.Alg
		if alg == "" {
			alg = "EdDSA"
		}
		return ed25519.PublicKey(xb), alg, nil

	case "RSA":
		nb, err := base64.RawURLEncoding.DecodeString(j.N)
		if err != nil {
			return nil, "", err
		}
		eb, err := base64.RawURLEncoding.DecodeString(j.E)
		if err != nil {
			return nil, "", err
		}
		eInt := int(new(big.Int).SetBytes(eb).Int64())
		if eInt <= 0 {
			return nil, "", errors.New("invalid RSA exponent")
		}
		alg := j.Alg
		if alg == "" {
			alg = "RS256"
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: eInt}, alg, nil
	default:
		return nil, "", fmt.Errorf("unsupported JWK kty %q", j.Kty)
	}
}

// verifyLiveGrantAndMember verifies live Better Auth session, user ban state,
// account deletion, enabled oauthClient, active non-revoked docsync PKCE
// refresh grant, workspace deletion, and live organization membership in a
// single PostgreSQL round-trip.
func (a *Authenticator) verifyLiveGrantAndMember(ctx context.Context, userID, sessionID, clientID, orgID string) (Principal, error) {
	if clientID != DanteOAuthClientID && clientID != FounderHubOAuthClientID {
		return Principal{}, userErr(ErrForbidden, "INVALID_CLIENT", "OAuth client is not authorized for DocSync.")
	}
	now := a.now()

	var (
		email           string
		banned          sql.NullBool
		banExpires      sql.NullTime
		sessionExpires  time.Time
		accountDeleting bool
		clientExists    bool
		clientDisabled  sql.NullBool
		grantActive     bool
		orgDeleting     bool
		memberID        sql.NullString
	)
	err := a.db.QueryRowContext(ctx, `
		SELECT u.email,
		       u.banned,
		       u."banExpires",
		       s."expiresAt",
		       EXISTS (
		           SELECT 1 FROM account_deletion_request adr
		           WHERE adr."userId" = u.id AND adr.status IN ('PROCESSING', 'COMPLETED')
		       ),
		       (oc."clientId" IS NOT NULL),
		       oc.disabled,
		       EXISTS (
		           SELECT 1 FROM "oauthRefreshToken" rt
		           WHERE rt."clientId" = $3
		             AND rt."userId" = u.id
		             AND rt."sessionId" = s.id
		             AND rt."expiresAt" > $4
		             AND rt.revoked IS NULL
		             AND CASE
		                 WHEN left(rt.scopes, 1) = '[' THEN (rt.scopes::jsonb ? $5 AND rt.scopes::jsonb ? $7)
		                 ELSE false
		             END
		       ),
		       EXISTS (
		           SELECT 1 FROM workspace_deletion wd
		           WHERE wd."organizationId" = $6 AND wd.status <> 'CANCELLED'
		       ),
		       m.id
		FROM "session" s
		JOIN "user" u ON u.id = s."userId"
		LEFT JOIN "oauthClient" oc ON oc."clientId" = $3
		LEFT JOIN "member" m ON m."organizationId" = $6 AND m."userId" = u.id
		WHERE s.id = $1 AND s."userId" = $2`,
		sessionID, userID, clientID, now, DanteDocSyncScope, orgID, DanteOfflineScope).Scan(
		&email, &banned, &banExpires, &sessionExpires,
		&accountDeleting, &clientExists, &clientDisabled,
		&grantActive, &orgDeleting, &memberID,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, userErr(ErrUnauthorized, "SESSION_EXPIRED", "Session is no longer active.")
	}
	if err != nil {
		return Principal{}, err
	}
	if !sessionExpires.After(now) {
		return Principal{}, userErr(ErrUnauthorized, "SESSION_EXPIRED", "Session has expired.")
	}
	if banned.Valid && banned.Bool && (!banExpires.Valid || banExpires.Time.After(now)) {
		return Principal{}, userErr(ErrForbidden, "ACCOUNT_BANNED", "Account is suspended.")
	}
	if accountDeleting {
		return Principal{}, userErr(ErrUnauthorized, "ACCOUNT_DELETING", "Account deletion is in progress.")
	}
	if !clientExists || (clientDisabled.Valid && clientDisabled.Bool) {
		return Principal{}, userErr(ErrUnauthorized, "CLIENT_DISABLED", "OAuth client is disabled.")
	}
	if !grantActive {
		return Principal{}, userErr(ErrUnauthorized, "GRANT_REVOKED", "OAuth grant is no longer active.")
	}
	if orgDeleting {
		return Principal{}, userErr(ErrForbidden, "WORKSPACE_UNAVAILABLE", "This workspace is no longer active.")
	}
	if !memberID.Valid || memberID.String == "" {
		return Principal{}, userErr(ErrForbidden, "NOT_A_MEMBER", "You are not a member of this workspace.")
	}

	return Principal{
		OrganizationID: orgID,
		UserID:         userID,
		MemberID:       memberID.String,
		SessionID:      sessionID,
		ClientID:       clientID,
		Display:        email,
	}, nil
}
