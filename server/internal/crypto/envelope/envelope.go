// Package envelope implements per-tenant envelope encryption backed by AWS KMS
// (TrentService.GenerateDataKey / Decrypt with mandatory EncryptionContext) or
// a local AES-256-GCM KEK fallback for local development and tests.
//
// Wire format: env1.<b64url(jsonHeader)>.<b64url(nonce||ciphertext||tag)>
// Plaintext and unknown versions are unconditionally refused.
package envelope

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
)

const (
	prefix        = "env1."
	dekBytes      = 32
	gcmNonceBytes = 12
)

var (
	// ErrRefused is returned for missing, malformed, tampered, or mismatched envelopes.
	ErrRefused = errors.New("envelope ciphertext could not be opened")
	// ErrInvalidConfig means KMS or local key configuration is malformed.
	ErrInvalidConfig = errors.New("invalid envelope encryption configuration")
	// ErrProviderUnavailable signals a transient KMS/network outage that callers may retry.
	ErrProviderUnavailable = errors.New("envelope encryption provider unavailable")
)

// Binding scopes every envelope cryptographically to one tenant, purpose,
// entity, and authorization generation. Both AWS KMS EncryptionContext and the
// local AES-256-GCM AAD bind every field.
type Binding struct {
	Organization string
	Purpose      string
	Resource     string
	Generation   int
}

func (b Binding) validate() error {
	if strings.TrimSpace(b.Organization) == "" || strings.TrimSpace(b.Purpose) == "" || strings.TrimSpace(b.Resource) == "" || b.Generation < 0 {
		return ErrRefused
	}
	return nil
}

// EncryptionContext returns the canonical key-value context passed to AWS KMS
// and serialized into AES-GCM AAD.
func (b Binding) EncryptionContext() map[string]string {
	return map[string]string{
		"generation":      strconv.Itoa(b.Generation),
		"organization_id": b.Organization,
		"purpose":         b.Purpose,
		"resource_id":     b.Resource,
	}
}

func (b Binding) aad(provider, keyID string) []byte {
	// JSON-array serialization prevents delimiter ambiguity when Resource contains '|'.
	raw, _ := json.Marshal([]any{"env1", provider, keyID, b.Organization, b.Purpose, b.Resource, b.Generation})
	return raw
}

// KeyProvider generates and unwraps 32-byte AES-256 data encryption keys (DEKs).
type KeyProvider interface {
	Name() string
	GenerateDataKey(ctx context.Context, keyIDOverride string, ec map[string]string) (plainDEK []byte, wrappedDEK []byte, keyID string, err error)
	DecryptDataKey(ctx context.Context, keyID string, wrappedDEK []byte, ec map[string]string) (plainDEK []byte, stale bool, err error)
}

type header struct {
	Version    int    `json:"v"`
	Provider   string `json:"p"`
	KeyID      string `json:"k"`
	WrappedDEK string `json:"w"`
	BYOK       bool   `json:"b,omitempty"`
}

// Cipher performs envelope encryption using a primary KeyProvider and optional
// fallback providers (for example opening local-KEK records after enabling AWS KMS).
type Cipher struct {
	Primary   KeyProvider
	Fallbacks []KeyProvider
}

// IsEnvelope reports whether raw carries the env1. envelope prefix.
func IsEnvelope(raw string) bool {
	return strings.HasPrefix(raw, prefix)
}

// Seal encrypts plaintext under a fresh 256-bit DEK wrapped by c.Primary.
func (c *Cipher) Seal(ctx context.Context, plaintext []byte, binding Binding, keyIDOverride string) (string, error) {
	if c == nil || c.Primary == nil {
		return "", ErrInvalidConfig
	}
	if err := binding.validate(); err != nil {
		return "", err
	}
	trimmedOverride := strings.TrimSpace(keyIDOverride)
	dek, wrappedDEK, keyID, err := c.Primary.GenerateDataKey(ctx, trimmedOverride, binding.EncryptionContext())
	if err != nil {
		return "", err
	}
	defer clear(dek)
	if len(dek) != dekBytes {
		return "", ErrRefused
	}
	block, err := aes.NewCipher(dek)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcmNonceBytes)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	hdr := header{
		Version:    1,
		Provider:   c.Primary.Name(),
		KeyID:      keyID,
		WrappedDEK: base64.RawURLEncoding.EncodeToString(wrappedDEK),
		BYOK:       trimmedOverride != "",
	}
	hdrJSON, err := json.Marshal(hdr)
	if err != nil {
		return "", err
	}
	aad := binding.aad(hdr.Provider, hdr.KeyID)
	sealed := gcm.Seal(nonce, nonce, plaintext, aad)
	return prefix + base64.RawURLEncoding.EncodeToString(hdrJSON) + "." + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Open unwraps the DEK and decrypts ciphertext, verifying the exact Binding.
// stale is true when opened using a fallback provider or rotated previous key,
// signaling callers to re-seal under c.Primary.
func (c *Cipher) Open(ctx context.Context, encoded string, binding Binding) ([]byte, bool, error) {
	if c == nil || c.Primary == nil {
		return nil, false, ErrRefused
	}
	if err := binding.validate(); err != nil {
		return nil, false, ErrRefused
	}
	rest, ok := strings.CutPrefix(encoded, prefix)
	if !ok {
		return nil, false, ErrRefused
	}
	hdrPart, bodyPart, ok := strings.Cut(rest, ".")
	if !ok || hdrPart == "" || bodyPart == "" {
		return nil, false, ErrRefused
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(hdrPart)
	if err != nil {
		return nil, false, ErrRefused
	}
	var hdr header
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil || hdr.Version != 1 || hdr.Provider == "" || hdr.KeyID == "" || hdr.WrappedDEK == "" {
		return nil, false, ErrRefused
	}
	wrappedDEK, err := base64.RawURLEncoding.DecodeString(hdr.WrappedDEK)
	if err != nil || len(wrappedDEK) == 0 {
		return nil, false, ErrRefused
	}
	body, err := base64.RawURLEncoding.DecodeString(bodyPart)
	if err != nil || len(body) < gcmNonceBytes+16 {
		return nil, false, ErrRefused
	}
	provider, isFallback := c.resolveProvider(hdr.Provider)
	if provider == nil {
		return nil, false, ErrRefused
	}
	dek, keyStale, err := provider.DecryptDataKey(ctx, hdr.KeyID, wrappedDEK, binding.EncryptionContext())
	if err != nil {
		if errors.Is(err, ErrProviderUnavailable) {
			return nil, false, ErrProviderUnavailable
		}
		return nil, false, ErrRefused
	}
	if len(dek) != dekBytes {
		clear(dek)
		return nil, false, ErrRefused
	}
	defer clear(dek)
	block, err := aes.NewCipher(dek)
	if err != nil {
		return nil, false, ErrRefused
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, false, ErrRefused
	}
	aad := binding.aad(hdr.Provider, hdr.KeyID)
	plain, err := gcm.Open(nil, body[:gcmNonceBytes], body[gcmNonceBytes:], aad)
	if err != nil {
		return nil, false, ErrRefused
	}
	// Per-tenant BYOK envelopes are intentionally wrapped under a customer CMK,
	// so they must not be treated as stale relative to the platform default key.
	if hdr.BYOK {
		keyStale = false
	}
	return plain, isFallback || keyStale, nil
}

func (c *Cipher) resolveProvider(name string) (KeyProvider, bool) {
	if c.Primary != nil && c.Primary.Name() == name {
		return c.Primary, false
	}
	for _, fb := range c.Fallbacks {
		if fb != nil && fb.Name() == name {
			return fb, true
		}
	}
	return nil, false
}

// LocalProvider wraps per-record DEKs with AES-256-GCM symmetric master keys
// loaded from environment variables (dev/test/fallback when AWS KMS is off).
type LocalProvider struct {
	keys []localKEK
}

type localKEK struct {
	id  string
	key []byte
}

// NewLocalProvider builds a LocalProvider from one or more 32-byte raw keys.
func NewLocalProvider(rawKeys ...[]byte) (*LocalProvider, error) {
	if len(rawKeys) == 0 {
		return nil, ErrInvalidConfig
	}
	p := &LocalProvider{keys: make([]localKEK, 0, len(rawKeys))}
	for _, raw := range rawKeys {
		if len(raw) != dekBytes {
			return nil, ErrInvalidConfig
		}
		sum := sha256.Sum256(raw)
		copied := make([]byte, len(raw))
		copy(copied, raw)
		p.keys = append(p.keys, localKEK{id: hex.EncodeToString(sum[:12]), key: copied})
	}
	return p, nil
}

func (l *LocalProvider) Name() string { return "local" }

func canonicalECBytes(ec map[string]string) []byte {
	raw, _ := json.Marshal([]string{ec["organization_id"], ec["purpose"], ec["resource_id"], ec["generation"]})
	return raw
}

func (l *LocalProvider) GenerateDataKey(_ context.Context, _ string, ec map[string]string) ([]byte, []byte, string, error) {
	dek := make([]byte, dekBytes)
	if _, err := io.ReadFull(rand.Reader, dek); err != nil {
		return nil, nil, "", err
	}
	kek := l.keys[0]
	block, err := aes.NewCipher(kek.key)
	if err != nil {
		clear(dek)
		return nil, nil, "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		clear(dek)
		return nil, nil, "", err
	}
	nonce := make([]byte, gcmNonceBytes)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		clear(dek)
		return nil, nil, "", err
	}
	wrapped := gcm.Seal(nonce, nonce, dek, canonicalECBytes(ec))
	return dek, wrapped, kek.id, nil
}

func (l *LocalProvider) DecryptDataKey(_ context.Context, keyID string, wrappedDEK []byte, ec map[string]string) ([]byte, bool, error) {
	if len(wrappedDEK) < gcmNonceBytes+16 {
		return nil, false, ErrRefused
	}
	aad := canonicalECBytes(ec)
	for i, kek := range l.keys {
		if kek.id != keyID {
			continue
		}
		block, err := aes.NewCipher(kek.key)
		if err != nil {
			return nil, false, ErrRefused
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return nil, false, ErrRefused
		}
		dek, err := gcm.Open(nil, wrappedDEK[:gcmNonceBytes], wrappedDEK[gcmNonceBytes:], aad)
		if err != nil {
			return nil, false, ErrRefused
		}
		return dek, i > 0, nil
	}
	return nil, false, ErrRefused
}
