// Package sessionstate seals browser session state for one app connection.
// Unlike the legacy credential reader, Open has no plaintext path: anything
// but a current, authenticated envelope bound to the same connection fails.
package sessionstate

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
	"os"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/crypto/envelope"
)

const prefix = "scs1."

// Canonical cryptographic purposes isolating ciphertext classes.
const (
	PurposeSession       = "shots.capture.session.v1"
	PurposeBootstrap     = "shots.capture.bootstrap.v1"
	PurposeAccessHeaders = "shots.capture.access_headers.v1"
	PurposeVaultSecret   = "shots.capture.vault_secret.v1"
)

// ErrUnavailable never contains session material or key configuration.
var ErrUnavailable = errors.New("capture session encryption is unavailable")

// ErrRefused covers every envelope that cannot be opened for this binding.
var ErrRefused = errors.New("capture session state refused")

// Binding is the associated data. State sealed for one tenant, connection,
// environment, or authorization generation opens for no other.
type Binding struct {
	Organization string `json:"organization"`
	Connection   string `json:"connection"`
	Environment  string `json:"environment"`
	Generation   int    `json:"generation"`
}

func (b Binding) associated() ([]byte, error) {
	if b.Organization == "" || b.Connection == "" || b.Environment == "" || b.Generation < 1 {
		return nil, ErrRefused
	}
	return json.Marshal(struct {
		Purpose string `json:"purpose"`
		Binding
	}{PurposeSession, b})
}

func (b Binding) bootstrapAssociated() ([]byte, error) {
	if b.Organization == "" || b.Connection == "" || b.Environment == "" {
		return nil, ErrRefused
	}
	return json.Marshal(struct {
		Purpose      string `json:"purpose"`
		Organization string `json:"organization"`
		Connection   string `json:"connection"`
		Environment  string `json:"environment"`
	}{PurposeBootstrap, b.Organization, b.Connection, b.Environment})
}

func (b Binding) purposeAssociated(purpose string) ([]byte, error) {
	if b.Organization == "" || b.Connection == "" || strings.TrimSpace(purpose) == "" || b.Generation < 0 {
		return nil, ErrRefused
	}
	return json.Marshal(struct {
		Purpose      string `json:"purpose"`
		Organization string `json:"organization"`
		Connection   string `json:"connection"`
		Environment  string `json:"environment,omitempty"`
		Generation   int    `json:"generation"`
	}{purpose, b.Organization, b.Connection, b.Environment, b.Generation})
}

func (b Binding) toEnvelope(purpose string, requireGen bool) (envelope.Binding, error) {
	if strings.TrimSpace(b.Organization) == "" || strings.TrimSpace(b.Connection) == "" || strings.TrimSpace(purpose) == "" {
		return envelope.Binding{}, ErrRefused
	}
	gen := b.Generation
	if requireGen {
		if b.Environment == "" || gen < 1 {
			return envelope.Binding{}, ErrRefused
		}
	} else if gen < 0 {
		return envelope.Binding{}, ErrRefused
	}
	resource := b.Connection
	if b.Environment != "" {
		resource = b.Connection + "|" + b.Environment
	}
	return envelope.Binding{
		Organization: b.Organization,
		Purpose:      purpose,
		Resource:     resource,
		Generation:   gen,
	}, nil
}

// Keys holds the writing key (local AES-256-GCM and/or AWS KMS envelope cipher)
// and any older keys still accepted for reading and seamless re-sealing.
type Keys struct {
	current  string
	all      map[string]cipher.AEAD
	envelope *envelope.Cipher
	useKMS   bool
}

// NewKeys builds keys from 32-byte values; the first one writes.
func NewKeys(values ...[]byte) (*Keys, error) {
	keys := &Keys{all: map[string]cipher.AEAD{}}
	for i, value := range values {
		if len(value) != 32 {
			return nil, ErrUnavailable
		}
		block, err := aes.NewCipher(value)
		if err != nil {
			return nil, ErrUnavailable
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, ErrUnavailable
		}
		sum := sha256.Sum256(value)
		id := hex.EncodeToString(sum[:12])
		if i == 0 {
			keys.current = id
		}
		keys.all[id] = aead
	}
	if keys.current == "" {
		return nil, ErrUnavailable
	}
	return keys, nil
}

// NewKeysWithEnvelope wraps an envelope.Cipher (for example AWS KMS) as the
// primary writer while optionally keeping legacy local scs1 keys for reading.
func NewKeysWithEnvelope(c *envelope.Cipher, legacyLocal ...[]byte) (*Keys, error) {
	if c == nil || c.Primary == nil {
		return nil, ErrUnavailable
	}
	var keys *Keys
	if len(legacyLocal) > 0 {
		var err error
		keys, err = NewKeys(legacyLocal...)
		if err != nil {
			return nil, err
		}
	} else {
		keys = &Keys{all: map[string]cipher.AEAD{}}
	}
	keys.envelope = c
	keys.useKMS = true
	return keys, nil
}

// UsesEnvelope reports whether new writes use envelope encryption (e.g. AWS KMS).
func (k *Keys) UsesEnvelope() bool {
	return k != nil && k.useKMS && k.envelope != nil
}

// FromEnvironment reads PLATFORM_CAPTURE_AWS_KMS_KEY_ID (AWS KMS envelope
// encryption) and/or PLATFORM_CAPTURE_STATE_KEY + PLATFORM_CAPTURE_STATE_KEY_PREVIOUS
// (base64 32-byte keys). When AWS KMS is configured, new ciphertexts seal via
// AWS KMS while existing scs1 local records remain readable and marked stale
// for automatic migration. Returns nil when neither is configured.
func FromEnvironment() (*Keys, error) {
	current := strings.TrimSpace(os.Getenv("PLATFORM_CAPTURE_STATE_KEY"))
	values := [][]byte{}
	for _, raw := range []string{current, strings.TrimSpace(os.Getenv("PLATFORM_CAPTURE_STATE_KEY_PREVIOUS"))} {
		if raw == "" {
			continue
		}
		value, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return nil, ErrUnavailable
		}
		values = append(values, value)
	}
	kmsProvider, err := envelope.AWSKMSFromEnvironment()
	if err != nil {
		return nil, ErrUnavailable
	}
	if kmsProvider != nil {
		return NewKeysWithEnvelope(&envelope.Cipher{Primary: kmsProvider}, values...)
	}
	if current == "" {
		return nil, nil
	}
	return NewKeys(values...)
}

// Seal encrypts state with a fresh nonce (or AWS KMS DEK) under the current key.
func (k *Keys) Seal(state []byte, binding Binding) (string, error) {
	return k.SealContext(context.Background(), state, binding, "")
}

// SealContext encrypts browser session state with optional per-tenant AWS KMS BYOK key ID.
func (k *Keys) SealContext(ctx context.Context, state []byte, binding Binding, kmsKeyID string) (string, error) {
	if k == nil {
		return "", ErrUnavailable
	}
	if k.useKMS && k.envelope != nil {
		eb, err := binding.toEnvelope(PurposeSession, true)
		if err != nil {
			return "", err
		}
		out, err := k.envelope.Seal(ctx, state, eb, kmsKeyID)
		if err != nil {
			return "", ErrUnavailable
		}
		return out, nil
	}
	associated, err := binding.associated()
	if err != nil {
		return "", err
	}
	return k.sealWithAssociated(state, associated)
}

// SealBootstrap encrypts a connection's HMAC bootstrap secret under a distinct
// purpose binding that is invariant across session generations and cannot open
// as browser session state.
func (k *Keys) SealBootstrap(secret []byte, binding Binding) (string, error) {
	return k.SealBootstrapContext(context.Background(), secret, binding, "")
}

// SealBootstrapContext encrypts a connection's HMAC bootstrap secret with optional AWS KMS BYOK key.
func (k *Keys) SealBootstrapContext(ctx context.Context, secret []byte, binding Binding, kmsKeyID string) (string, error) {
	if k == nil {
		return "", ErrUnavailable
	}
	if k.useKMS && k.envelope != nil {
		if binding.Environment == "" {
			return "", ErrRefused
		}
		b := binding
		b.Generation = 0
		eb, err := b.toEnvelope(PurposeBootstrap, false)
		if err != nil {
			return "", err
		}
		out, err := k.envelope.Seal(ctx, secret, eb, kmsKeyID)
		if err != nil {
			return "", ErrUnavailable
		}
		return out, nil
	}
	associated, err := binding.bootstrapAssociated()
	if err != nil {
		return "", err
	}
	return k.sealWithAssociated(secret, associated)
}

// SealPurpose encrypts an arbitrary capture secret (access headers, vault credential)
// under an explicit cryptographic purpose and optional AWS KMS BYOK key ID.
func (k *Keys) SealPurpose(ctx context.Context, plaintext []byte, binding Binding, purpose, kmsKeyID string) (string, error) {
	if k == nil {
		return "", ErrUnavailable
	}
	if k.useKMS && k.envelope != nil {
		eb, err := binding.toEnvelope(purpose, false)
		if err != nil {
			return "", err
		}
		out, err := k.envelope.Seal(ctx, plaintext, eb, kmsKeyID)
		if err != nil {
			return "", ErrUnavailable
		}
		return out, nil
	}
	associated, err := binding.purposeAssociated(purpose)
	if err != nil {
		return "", err
	}
	return k.sealWithAssociated(plaintext, associated)
}

func (k *Keys) sealWithAssociated(plaintext, associated []byte) (string, error) {
	aead, ok := k.all[k.current]
	if !ok {
		return "", ErrUnavailable
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", ErrUnavailable
	}
	sealed := aead.Seal(nonce, nonce, plaintext, associated)
	return prefix + k.current + "." + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func mapEnvelopeOpenError(err error) error {
	if errors.Is(err, envelope.ErrProviderUnavailable) {
		return ErrUnavailable
	}
	return ErrRefused
}

// Open returns the state and whether a newer key or AWS KMS envelope should re-encrypt it.
func (k *Keys) Open(sealed string, binding Binding) ([]byte, bool, error) {
	return k.OpenContext(context.Background(), sealed, binding)
}

// OpenContext opens browser session state from either env1 (AWS KMS) or legacy scs1.
func (k *Keys) OpenContext(ctx context.Context, sealed string, binding Binding) ([]byte, bool, error) {
	if k == nil {
		return nil, false, ErrRefused
	}
	if envelope.IsEnvelope(sealed) {
		if k.envelope == nil {
			return nil, false, ErrRefused
		}
		eb, err := binding.toEnvelope(PurposeSession, true)
		if err != nil {
			return nil, false, ErrRefused
		}
		plain, stale, err := k.envelope.Open(ctx, sealed, eb)
		if err != nil {
			return nil, false, mapEnvelopeOpenError(err)
		}
		return plain, stale, nil
	}
	associated, err := binding.associated()
	if err != nil {
		return nil, false, err
	}
	plain, stale, err := k.openWithAssociated(sealed, associated)
	if err != nil {
		return nil, false, err
	}
	return plain, stale || k.useKMS, nil
}

// OpenBootstrap decrypts a connection's bootstrap secret and reports whether
// a newer key or AWS KMS envelope should re-encrypt it.
func (k *Keys) OpenBootstrap(sealed string, binding Binding) ([]byte, bool, error) {
	return k.OpenBootstrapContext(context.Background(), sealed, binding)
}

// OpenBootstrapContext decrypts a bootstrap secret from either env1 or legacy scs1.
func (k *Keys) OpenBootstrapContext(ctx context.Context, sealed string, binding Binding) ([]byte, bool, error) {
	if k == nil {
		return nil, false, ErrRefused
	}
	if envelope.IsEnvelope(sealed) {
		if k.envelope == nil || binding.Environment == "" {
			return nil, false, ErrRefused
		}
		b := binding
		b.Generation = 0
		eb, err := b.toEnvelope(PurposeBootstrap, false)
		if err != nil {
			return nil, false, ErrRefused
		}
		plain, stale, err := k.envelope.Open(ctx, sealed, eb)
		if err != nil {
			return nil, false, mapEnvelopeOpenError(err)
		}
		return plain, stale, nil
	}
	associated, err := binding.bootstrapAssociated()
	if err != nil {
		return nil, false, err
	}
	plain, stale, err := k.openWithAssociated(sealed, associated)
	if err != nil {
		return nil, false, err
	}
	return plain, stale || k.useKMS, nil
}

// OpenPurpose decrypts an explicit-purpose capture secret (access headers, vault credential).
func (k *Keys) OpenPurpose(ctx context.Context, sealed string, binding Binding, purpose string) ([]byte, bool, error) {
	if k == nil {
		return nil, false, ErrRefused
	}
	if envelope.IsEnvelope(sealed) {
		if k.envelope == nil {
			return nil, false, ErrRefused
		}
		eb, err := binding.toEnvelope(purpose, false)
		if err != nil {
			return nil, false, ErrRefused
		}
		plain, stale, err := k.envelope.Open(ctx, sealed, eb)
		if err != nil {
			return nil, false, mapEnvelopeOpenError(err)
		}
		return plain, stale, nil
	}
	associated, err := binding.purposeAssociated(purpose)
	if err != nil {
		return nil, false, err
	}
	plain, stale, err := k.openWithAssociated(sealed, associated)
	if err != nil {
		return nil, false, err
	}
	return plain, stale || k.useKMS, nil
}

func (k *Keys) openWithAssociated(sealed string, associated []byte) ([]byte, bool, error) {
	rest, ok := strings.CutPrefix(sealed, prefix)
	if !ok {
		return nil, false, ErrRefused
	}
	id, body, ok := strings.Cut(rest, ".")
	aead, known := k.all[id]
	if !ok || !known {
		return nil, false, ErrRefused
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil || len(raw) < aead.NonceSize() {
		return nil, false, ErrRefused
	}
	state, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], associated)
	if err != nil {
		return nil, false, ErrRefused
	}
	return state, id != k.current, nil
}
