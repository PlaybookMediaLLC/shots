package bluesky

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/credentialcipher"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/integrations"
	"github.com/golang-jwt/jwt/v5"
)

const testIssuer = "https://login.example.social"

func verifyDPoP(t *testing.T, r *http.Request, nonce, access string) string {
	t.Helper()
	var key string
	token, err := jwt.Parse(r.Header.Get("DPoP"), func(tok *jwt.Token) (any, error) {
		if tok.Header["typ"] != "dpop+jwt" {
			t.Fatal("wrong proof type")
		}
		jwk := tok.Header["jwk"].(map[string]any)
		if jwk["kty"] != "EC" || jwk["crv"] != "P-256" || jwk["d"] != nil {
			t.Fatal("wrong public key")
		}
		key = jwk["x"].(string)
		x, _ := base64.RawURLEncoding.DecodeString(key)
		y, _ := base64.RawURLEncoding.DecodeString(jwk["y"].(string))
		return &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}, nil
	}, jwt.WithValidMethods([]string{"ES256"}))
	if err != nil || !token.Valid {
		t.Fatal("invalid proof")
	}
	claims := token.Claims.(jwt.MapClaims)
	if claims["htm"] != r.Method || claims["htu"] != "https://"+r.URL.Host+r.URL.Path || claims["iat"] == nil || claims["jti"] == nil {
		t.Fatal("incorrect HTTP binding")
	}
	if nonce != "" && claims["nonce"] != nonce {
		t.Fatal("missing nonce")
	}
	if access != "" && (claims["ath"] != oauthHash(access) || r.Header.Get("Authorization") != "DPoP "+access) {
		t.Fatal("wrong proof binding")
	}
	if access == "" && (claims["ath"] != nil || r.Header.Get("Authorization") != "") {
		t.Fatal("unexpected credentials")
	}
	return key
}

func TestOAuthDiscoveryChallengeBindingAndRefresh(t *testing.T) {
	ctx := context.Background()
	t.Setenv("FRONTEND_URL", "https://shots.example.social")
	t.Setenv("PLATFORM_SOCIAL_ENCRYPTION_KEY", "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=")
	for _, scenario := range []string{"connect", "wrong issuer", "changed DID", "untrusted token URL", "wrong state", "missing scope", "rotated PDS", "unsigned token", "rejected write", "PAR unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			f := newConnectionFixture(t)
			var state, challenge, key string
			token := "first-token"
			f.override = func(w http.ResponseWriter, r *http.Request) bool {
				write := func(v any) bool { _ = json.NewEncoder(w).Encode(v); return true }
				switch r.URL.Path {
				case "/.well-known/oauth-protected-resource":
					if r.URL.Host != "pds.example.social" {
						t.Fatal("unverified PDS")
					}
					issuer := testIssuer
					if scenario == "rotated PDS" && state != "" {
						issuer = "https://replacement.example.social"
					}
					return write(map[string]any{"resource": connectionOrigin, "authorization_servers": []string{issuer}})
				case "/.well-known/oauth-authorization-server":
					tokenURL := testIssuer + "/token"
					if scenario == "untrusted token URL" {
						tokenURL = "https://other.example.social/token"
					}
					return write(map[string]any{"issuer": testIssuer, "authorization_endpoint": testIssuer + "/authorize", "token_endpoint": tokenURL, "pushed_authorization_request_endpoint": testIssuer + "/par", "code_challenge_methods_supported": []string{"S256"}, "dpop_signing_alg_values_supported": []string{"ES256"}, "scopes_supported": []string{"atproto", "transition:generic"}, "authorization_response_iss_parameter_supported": true})
				case "/par":
					if scenario == "PAR unavailable" {
						w.WriteHeader(429)
						return true
					}
					if r.Method != "POST" || r.ParseForm() != nil || r.PostForm.Get("login_hint") != connectionHandle || r.PostForm.Get("code_challenge_method") != "S256" || r.PostForm.Get("redirect_uri") != "https://shots.example.social/integrations/social/bluesky" {
						t.Fatal("wrong PAR")
					}
					if f.calls["/par"] == 1 {
						key = verifyDPoP(t, r, "", "")
						w.Header().Set("DPoP-Nonce", "grant")
						w.WriteHeader(400)
						return write(map[string]string{"error": "use_dpop_nonce"})
					}
					if key != verifyDPoP(t, r, "grant", "") {
						t.Fatal("PAR key changed")
					}
					state, challenge = r.PostForm.Get("state"), r.PostForm.Get("code_challenge")
					w.WriteHeader(201)
					return write(map[string]any{"request_uri": "urn:ietf:params:oauth:request_uri:test", "expires_in": 60})
				case "/token":
					if key != verifyDPoP(t, r, "", "") || r.ParseForm() != nil || r.PostForm.Get("client_id") != "https://shots.example.social/oauth-client-metadata.json" {
						t.Fatal("token key or client changed")
					}
					if r.PostForm.Get("grant_type") == "refresh_token" {
						if r.PostForm.Get("refresh_token") != "refresh-first-token" {
							t.Fatal("wrong refresh credential")
						}
						token = "next-token"
					} else if oauthHash(r.PostForm.Get("code_verifier")) != challenge || r.PostForm.Get("code") != "response" {
						t.Fatal("wrong code or PKCE")
					}
					did, scope, kind := connectionDID, "atproto transition:generic", "DPoP"
					if scenario == "changed DID" {
						did = "did:plc:zyxwvutsrqponmlkjihgfedc"
					}
					if scenario == "missing scope" {
						scope = "atproto"
					}
					if scenario == "unsigned token" {
						kind = "Bearer"
					}
					return write(map[string]any{"token_type": kind, "access_token": token, "expires_in": 3600, "refresh_token": "refresh-" + token, "scope": scope, "sub": did})
				case "/xrpc/app.bsky.actor.getProfile":
					if f.calls[r.URL.Path] == 1 {
						w.Header().Set("DPoP-Nonce", "pds")
						w.Header().Set("WWW-Authenticate", `DPoP error="use_dpop_nonce"`)
						w.WriteHeader(401)
						return write(map[string]string{"error": "use_dpop_nonce"})
					}
					if key != verifyDPoP(t, r, "", token) {
						t.Fatal("PDS key changed")
					}
					return write(f.profile)
				case "/xrpc/com.atproto.repo.createRecord":
					verifyDPoP(t, r, "", token)
					w.Header().Set("DPoP-Nonce", "changed")
					w.WriteHeader(401)
					return write(map[string]string{"error": "use_dpop_nonce"})
				}
				return false
			}
			start, err := f.provider.GenerateBlueskyOAuth(ctx, connectionHandle)
			if scenario == "untrusted token URL" || scenario == "PAR unavailable" {
				if err == nil || f.calls["/par"] > 1 {
					t.Fatal("accepted unsafe metadata or retried an unavailable server")
				}
				return
			}
			if err != nil || state == "" || start.State != state || strings.Contains(start.CodeVerifier, connectionDID) {
				t.Fatalf("start: %v", err)
			}
			target, err := url.Parse(start.URL)
			if err != nil || target.Host != "login.example.social" || target.Query().Get("request_uri") == "" || len(target.Query()) != 2 {
				t.Fatal("authorization URL leaked state or PKCE")
			}
			issuer := testIssuer
			if scenario == "wrong issuer" {
				issuer = "https://other.example.social"
			}
			if scenario == "wrong state" {
				state = "unrelated"
			}
			callback, _ := json.Marshal(map[string]string{"state": state, "iss": issuer, "code": "response"})
			result, err := f.provider.Authenticate(ctx, integrations.AuthenticateParams{Code: string(callback), CodeVerifier: start.CodeVerifier}, nil)
			if scenario != "connect" && scenario != "rejected write" {
				if err == nil || result != nil {
					t.Fatal("accepted invalid OAuth response")
				}
				if (scenario == "wrong issuer" || scenario == "wrong state" || scenario == "rotated PDS") && f.calls["/token"] != 0 {
					t.Fatal("sent code before identity verification")
				}
				return
			}
			if err != nil || result.ID != connectionDID || result.CredentialDetails == nil || strings.Contains(*result.CredentialDetails, "first-token") || result.Verification.Validate("bluesky", connectionDID) != nil {
				t.Fatalf("incomplete OAuth exchange: %v", err)
			}
			sealed, err := credentialcipher.Seal(*result.CredentialDetails, "custom-instance")
			if err != nil {
				t.Fatal(err)
			}
			in := &ent.Integration{InternalID: result.ID, Token: result.AccessToken, RefreshToken: &result.RefreshToken, CustomInstanceDetails: &sealed, VerifiedScopes: result.Verification.GrantedScopes, VerifiedCapabilities: &result.Verification.Capabilities}
			if scenario == "rejected write" {
				a, err := f.provider.loginAgent(ctx, in)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = a.createRecord(ctx, "app.bsky.feed.post", map[string]any{"text": "test"}); err == nil || f.calls["/xrpc/com.atproto.repo.createRecord"] != 1 {
					t.Fatal("retried or accepted a rejected mutation")
				}
				return
			}
			rotated, err := f.provider.RefreshIntegration(ctx, in)
			if err != nil || rotated.AccessToken != "next-token" || rotated.RefreshToken != "refresh-next-token" || rotated.ID != result.ID || f.calls["/xrpc/com.atproto.server.createSession"] != 0 {
				t.Fatalf("refresh: %v", err)
			}
		})
	}
}
