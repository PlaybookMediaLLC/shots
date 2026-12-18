package bluesky

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/social/ids"
	"github.com/golang-jwt/jwt/v5"
)

func oauthHash(value string) string {
	digest := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// Keep authorization-server and PDS nonces separate, even on a shared origin.
// The underlying transport pins the HTTPS origin, rejects redirects and limits
// error bodies. Each proof covers one HTTP method and the path without query.
type proofTransport struct {
	inner  http.RoundTripper
	key    *ecdsa.PrivateKey
	access string
	mu     sync.Mutex
	nonce  string
}

func (t *proofTransport) proof(r *http.Request) (string, error) {
	t.mu.Lock()
	nonce := t.nonce
	t.mu.Unlock()
	claims := jwt.MapClaims{"jti": ids.Secure(32), "iat": time.Now().Unix(), "htm": r.Method,
		"htu": r.URL.Scheme + "://" + r.URL.Host + r.URL.EscapedPath()}
	if nonce != "" {
		claims["nonce"] = nonce
	}
	if t.access != "" {
		claims["ath"] = oauthHash(t.access)
	}
	token := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	token.Header["typ"] = "dpop+jwt"
	public, err := t.key.PublicKey.Bytes()
	if err != nil || len(public) != 65 {
		return "", errConnection
	}
	token.Header["jwk"] = map[string]string{"kty": "EC", "crv": "P-256",
		"x": base64.RawURLEncoding.EncodeToString(public[1:33]),
		"y": base64.RawURLEncoding.EncodeToString(public[33:])}
	return token.SignedString(t.key)
}

func (t *proofTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req := r.Clone(r.Context())
		if attempt > 0 && r.Body != nil {
			body, err := r.GetBody()
			if err != nil {
				return nil, errConnection
			}
			req.Body = body
		}
		proof, err := t.proof(req)
		if err != nil {
			if req.Body != nil {
				_ = req.Body.Close()
			}
			return nil, errConnection
		}
		req.Header.Set("DPoP", proof)
		if t.access != "" {
			req.Header.Set("Authorization", "DPoP "+t.access)
		}
		response, err := t.inner.RoundTrip(req)
		if err != nil {
			return nil, err
		}
		nonce := response.Header.Get("DPoP-Nonce")
		if nonce == "" || len(nonce) > 1024 {
			return response, nil
		}
		t.mu.Lock()
		t.nonce = nonce
		t.mu.Unlock()
		// A challenge rejects the first proof. Repeat only explicit challenges
		// on discovery reads or OAuth forms. Never repeat a provider mutation.
		if attempt != 0 || (t.access != "" && r.Method != http.MethodGet) || (r.Body != nil && r.GetBody == nil) ||
			(response.StatusCode != http.StatusBadRequest && response.StatusCode != http.StatusUnauthorized) {
			return response, nil
		}
		var failure struct {
			Error string `json:"error"`
		}
		data, readErr := io.ReadAll(io.LimitReader(response.Body, 4096))
		_ = response.Body.Close()
		if readErr != nil {
			return nil, errConnection
		}
		challenge := response.StatusCode == http.StatusUnauthorized && strings.Contains(response.Header.Get("WWW-Authenticate"), `error="use_dpop_nonce"`)
		bodyChallenge := json.Unmarshal(data, &failure) == nil && failure.Error == "use_dpop_nonce"
		if !challenge && !bodyChallenge {
			response.Body = io.NopCloser(strings.NewReader(string(data)))
			return response, nil
		}
	}
}

func (p *Provider) proofClient(origin string, raw []byte, access string) (*http.Client, error) {
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, errConnection
	}
	client := connectionHTTP(p.connectionClient, origin)
	client.Transport = &proofTransport{inner: client.Transport, key: key, access: access}
	return client, nil
}
