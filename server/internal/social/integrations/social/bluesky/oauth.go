package bluesky

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/credentialcipher"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ids"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/instances"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/integrations"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/socialidentity"
)

// Public web client, with per-grant proof of possession and PKCE.
// https://atproto.com/specs/oauth
const oauthPrefix = "bluesky-oauth:"
const oauthScopes = "atproto transition:generic"

type oauthServer struct {
	Issuer          string   `json:"issuer"`
	Authorization   string   `json:"authorization_endpoint"`
	Token           string   `json:"token_endpoint"`
	PAR             string   `json:"pushed_authorization_request_endpoint"`
	Methods         []string `json:"code_challenge_methods_supported"`
	Proofs          []string `json:"dpop_signing_alg_values_supported"`
	IssuerParameter bool     `json:"authorization_response_iss_parameter_supported"`
	Scopes          []string `json:"scopes_supported"`
}

type oauthGrant struct {
	Issuer string `json:"issuer"`
	Token  string `json:"token"`
	Client string `json:"client"`
	Key    []byte `json:"key"`
}

type oauthAttempt struct {
	Credentials credentials
	Handle      string
	Verifier    string
}

func oauthClientOrigin() (string, error) {
	origin, err := instances.Origin(os.Getenv("FRONTEND_URL"))
	if err != nil || strings.TrimRight(os.Getenv("FRONTEND_URL"), "/") != origin {
		return "", errConnection
	}
	return origin, nil
}

func oauthEndpoint(issuer, raw string) bool {
	endpoint, err := url.Parse(raw)
	return err == nil && endpoint.User == nil && endpoint.RawQuery == "" && endpoint.Fragment == "" && !endpoint.ForceQuery &&
		endpoint.Scheme+"://"+endpoint.Host == issuer && strings.HasPrefix(endpoint.Path, "/") && !strings.Contains(raw, `\`) && len(raw) <= 2048
}

func (p *Provider) authorizationServer(ctx context.Context, origin string) (*oauthServer, error) {
	var resource struct {
		Resource string   `json:"resource"`
		Servers  []string `json:"authorization_servers"`
	}
	if err := p.connectionJSON(ctx, origin+"/.well-known/oauth-protected-resource", &resource); err != nil || resource.Resource != origin || len(resource.Servers) != 1 {
		return nil, errConnection
	}
	issuer, err := instances.Origin(resource.Servers[0])
	if err != nil || issuer != resource.Servers[0] {
		return nil, errConnection
	}
	var server oauthServer
	if err := p.connectionJSON(ctx, issuer+"/.well-known/oauth-authorization-server", &server); err != nil ||
		server.Issuer != issuer || !server.IssuerParameter || !slices.Contains(server.Methods, "S256") ||
		!slices.Contains(server.Proofs, "ES256") || !slices.Contains(server.Scopes, "atproto") ||
		!oauthEndpoint(issuer, server.Authorization) || !oauthEndpoint(issuer, server.PAR) || !oauthEndpoint(issuer, server.Token) {
		return nil, errConnection
	}
	return &server, nil
}

func (g *oauthGrant) submit(ctx context.Context, p *Provider, endpoint string, form url.Values, out any) error {
	issuer, err := instances.Origin(g.Issuer)
	if err != nil || issuer != g.Issuer || !oauthEndpoint(issuer, endpoint) {
		return errConnection
	}
	client, err := p.proofClient(issuer, g.Key, "")
	if err != nil {
		return err
	}
	form.Set("client_id", g.Client+"/oauth-client-metadata.json")
	if form.Get("grant_type") != "refresh_token" {
		form.Set("redirect_uri", g.Client+"/integrations/social/bluesky")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return errConnection
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	response, err := client.Do(req)
	if err != nil {
		return integrations.ErrRefreshUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, connectionResponseLimit+1))
	closeErr := response.Body.Close()
	if err != nil || closeErr != nil || len(data) > connectionResponseLimit || response.StatusCode < 200 || response.StatusCode > 201 || json.Unmarshal(data, out) != nil {
		return errConnection
	}
	return nil
}

// GenerateBlueskyOAuth resolves both directions of the account binding before
// starting PAR. Only the resulting public authorization URL leaves the server.
func (p *Provider) GenerateBlueskyOAuth(ctx context.Context, handle string) (*integrations.GenerateAuthURLResponse, error) {
	client, err := oauthClientOrigin()
	if err != nil {
		return nil, err
	}
	normalized, err := socialidentity.BlueskyHandle(handle)
	if err != nil {
		return nil, errConnection
	}
	did, origin, err := p.discoverAccount(ctx, normalized)
	if err != nil {
		return nil, err
	}
	server, err := p.authorizationServer(ctx, origin)
	if err != nil {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, errConnection
	}
	raw, err := key.Bytes()
	if err != nil {
		return nil, errConnection
	}
	grant := &oauthGrant{Issuer: server.Issuer, Token: server.Token, Key: raw, Client: client}
	attempt := oauthAttempt{Handle: normalized, Verifier: ids.Secure(64), Credentials: credentials{Version: 2, Service: origin, Identifier: did, OAuth: grant}}
	state := ids.Secure(40)
	packed, err := json.Marshal(attempt)
	if err != nil {
		return nil, errConnection
	}
	sealed, err := credentialcipher.Seal(string(packed), oauthPrefix+state)
	if err != nil {
		return nil, errConnection
	}
	var par struct {
		URI     string `json:"request_uri"`
		Expires int    `json:"expires_in"`
	}
	err = grant.submit(ctx, p, server.PAR, url.Values{
		"response_type": {"code"}, "scope": {oauthScopes}, "state": {state}, "login_hint": {normalized},
		"code_challenge_method": {"S256"}, "code_challenge": {oauthHash(attempt.Verifier)},
	}, &par)
	if err != nil || par.URI == "" || len(par.URI) > 2048 || par.Expires <= 0 {
		return nil, errConnection
	}
	query := url.Values{"client_id": {client + "/oauth-client-metadata.json"}, "request_uri": {par.URI}}
	return &integrations.GenerateAuthURLResponse{State: state, URL: server.Authorization + "?" + query.Encode(), CodeVerifier: oauthPrefix + sealed}, nil
}

func (p *Provider) authenticateOAuth(ctx context.Context, params integrations.AuthenticateParams) (*integrations.AuthTokenDetails, error) {
	var reply struct {
		Code   string `json:"code"`
		State  string `json:"state"`
		Issuer string `json:"iss"`
	}
	if len(params.Code) > 8192 || json.Unmarshal([]byte(params.Code), &reply) != nil || reply.Code == "" || reply.State == "" {
		return nil, errConnection
	}
	plain, err := credentialcipher.Open(strings.TrimPrefix(params.CodeVerifier, oauthPrefix), oauthPrefix+reply.State)
	var attempt oauthAttempt
	if err != nil || json.Unmarshal([]byte(plain), &attempt) != nil || attempt.Verifier == "" {
		return nil, errConnection
	}
	c := attempt.Credentials
	if c.Version != 2 || c.OAuth == nil || reply.Issuer != c.OAuth.Issuer {
		return nil, errConnection
	}
	// Resolve again after the browser round trip. Never send the code to an
	// endpoint that appeared after approval, even if the PDS changed its issuer.
	did, origin, err := p.discoverAccount(ctx, attempt.Handle)
	if err != nil || did != c.Identifier || origin != c.Service {
		return nil, errAccountMismatch
	}
	server, err := p.authorizationServer(ctx, origin)
	if err != nil || server.Issuer != c.OAuth.Issuer || server.Token != c.OAuth.Token {
		return nil, errConnection
	}
	caps, serverDID, err := p.serverCapabilities(ctx, origin)
	if err != nil {
		return nil, err
	}
	c.ServerDID = serverDID
	return p.exchangeGrant(ctx, c, attempt.Handle, caps, url.Values{"grant_type": {"authorization_code"}, "code": {reply.Code}, "code_verifier": {attempt.Verifier}})
}

func (p *Provider) oauthAgent(c credentials, did, token string) (*agent, error) {
	origin, err := instances.Origin(c.Service)
	if err != nil || origin != c.Service || c.Version != 2 || c.OAuth == nil || c.Password != "" || !socialidentity.BlueskyDID(c.ServerDID) ||
		!socialidentity.BlueskyDID(c.Identifier) || did != c.Identifier || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return nil, errConnection
	}
	client, err := p.proofClient(origin, c.OAuth.Key, token)
	if err != nil {
		return nil, err
	}
	service, err := url.Parse(origin)
	if err != nil {
		return nil, errConnection
	}
	// The integration refresher owns token rotation. The XRPC client deliberately
	// has no refresh token and cannot retry a write with an ad-hoc session.
	return &agent{service: service, serverDID: c.ServerDID, client: client, session: &session{Did: did, AccessJwt: token}}, nil
}

func (p *Provider) exchangeGrant(ctx context.Context, c credentials, handle string, caps socialidentity.BlueskyCapabilities, form url.Values) (*integrations.AuthTokenDetails, error) {
	client, err := oauthClientOrigin()
	if err != nil || c.OAuth == nil || c.OAuth.Client != client {
		return nil, errConnection
	}
	var result struct {
		Sub     string `json:"sub"`
		Scope   string `json:"scope"`
		Type    string `json:"token_type"`
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Expiry  int64  `json:"expires_in"`
	}
	if err := c.OAuth.submit(ctx, p, c.OAuth.Token, form, &result); err != nil {
		return nil, err
	}
	if result.Sub != c.Identifier || !strings.EqualFold(result.Type, "DPoP") || result.Access == "" || len(result.Access) > 32768 || result.Refresh == "" ||
		len(result.Refresh) > 32768 || result.Expiry < 1 || result.Expiry > 86400 {
		return nil, errConnection
	}
	proof := &socialidentity.Verification{AccountKey: "bluesky:" + c.Identifier, AccountKind: "profile", GrantedScopes: strings.Fields(result.Scope), Capabilities: socialidentity.Capabilities{Version: 1, Bluesky: &caps}}
	if !socialidentity.BlueskyOAuthScopes(proof.GrantedScopes) || proof.Validate("bluesky", c.Identifier) != nil {
		return nil, errConnection
	}
	auth := &integrations.AuthTokenDetails{ID: c.Identifier, AccessToken: result.Access, RefreshToken: result.Refresh, ExpiresIn: result.Expiry, Verification: proof}
	// A rotated refresh token must not be lost to a subsequent profile read.
	if form.Get("grant_type") == "refresh_token" {
		return auth, nil
	}
	a, err := p.oauthAgent(c, result.Sub, result.Access)
	if err != nil {
		return nil, err
	}
	profile, err := a.getProfile(ctx, c.Identifier)
	if err != nil || profile.Did != c.Identifier || profile.Handle != handle {
		return nil, errAccountMismatch
	}
	p.captureVideoPermission(ctx, a, &caps)
	return finishConnection(auth, c, profile)
}
