package paging

import (
	"bytes"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// CursorVersionV1 is the current opaque cursor token version.
	CursorVersionV1 = 1

	// CursorPrefixV1 is the canonical prefix for v1 signed cursor tokens.
	CursorPrefixV1 = "v1."

	// EnvCursorSecret is the environment variable from which DefaultCodecFromEnv
	// derives the cursor HMAC signing key.
	EnvCursorSecret = "PUBLISHING_SERVICE_TOKEN"

	cursorHKDFSalt = "shots.paging.cursor.salt.v1"
	cursorHKDFInfo = "shots.paging.cursor.hmac.v1"

	// defaultDevKeySeed is used only when PUBLISHING_SERVICE_TOKEN is unset in
	// local development or unit tests.
	defaultDevKeySeed = "shots.paging.cursor.dev-fallback.v1"

	maxCursorTokenBytes = 4096
)

var (
	versionedTokenRe = regexp.MustCompile(`^v[0-9]+\.`)
	legacyUUIDRe     = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	legacyCUIDRe     = regexp.MustCompile(`^c[a-z0-9]{20,31}$`)
)

// ValueKind identifies the typed sort value stored in a CursorKey.
type ValueKind string

const (
	// KindTime encodes a UTC timestamp with nanosecond precision (RFC3339Nano).
	KindTime ValueKind = "time"
	// KindString encodes a UTF-8 string sort value.
	KindString ValueKind = "string"
	// KindInt64 encodes a signed 64-bit integer sort value without float64 loss.
	KindInt64 ValueKind = "int64"
)

// CursorKey holds the typed composite keyset value (sortValue, id).
type CursorKey struct {
	Kind   ValueKind
	Time   time.Time
	String string
	Int64  int64
	ID     string
}

// NewTimeKey constructs a CursorKey for a timestamp sort column and row ID.
func NewTimeKey(t time.Time, id string) CursorKey {
	return CursorKey{
		Kind: KindTime,
		Time: t.UTC(),
		ID:   id,
	}
}

// NewStringKey constructs a CursorKey for a string sort column and row ID.
func NewStringKey(v string, id string) CursorKey {
	return CursorKey{
		Kind:   KindString,
		String: v,
		ID:     id,
	}
}

// NewInt64Key constructs a CursorKey for an int64 sort column and row ID.
func NewInt64Key(v int64, id string) CursorKey {
	return CursorKey{
		Kind:  KindInt64,
		Int64: v,
		ID:    id,
	}
}

// Validate checks that the key carries a non-empty ID and a recognized ValueKind.
func (k CursorKey) Validate() error {
	if strings.TrimSpace(k.ID) == "" {
		return fmt.Errorf("%w: cursor key id is required", ErrInvalidCursor)
	}
	if strings.ContainsRune(k.ID, '\x00') {
		return fmt.Errorf("%w: cursor key id contains NUL byte", ErrInvalidCursor)
	}
	switch k.Kind {
	case KindTime:
		return nil
	case KindString:
		if strings.ContainsRune(k.String, '\x00') {
			return fmt.Errorf("%w: cursor key string contains NUL byte", ErrInvalidCursor)
		}
		return nil
	case KindInt64:
		return nil
	default:
		return fmt.Errorf("%w: unsupported cursor value kind %q", ErrInvalidCursor, k.Kind)
	}
}

// Value returns the typed SQL bind parameter value for the sort column.
func (k CursorKey) Value() (any, error) {
	if err := k.Validate(); err != nil {
		return nil, err
	}
	switch k.Kind {
	case KindTime:
		return k.Time.UTC(), nil
	case KindString:
		return k.String, nil
	case KindInt64:
		return k.Int64, nil
	default:
		return nil, fmt.Errorf("%w: unsupported cursor value kind %q", ErrInvalidCursor, k.Kind)
	}
}

// Cursor represents a verified pagination cursor decoded from a signed token or
// resolved from a legacy raw ID.
type Cursor struct {
	Version   int
	SortField string
	SortDir   Direction
	Key       CursorKey
	Legacy    bool
}

type cursorPayload struct {
	V  int             `json:"v"`
	F  string          `json:"f"`
	D  Direction       `json:"d"`
	K  cursorWireValue `json:"k"`
	ID string          `json:"id"`
}

type cursorWireValue struct {
	T ValueKind `json:"t"`
	V string    `json:"v"`
}

// Codec encodes and verifies HMAC-SHA256 signed stateless pagination cursors.
type Codec struct {
	key []byte
}

// NewCodec derives a domain-separated 256-bit HMAC signing key from secret via
// HKDF-SHA256. It returns an error if secret is empty.
func NewCodec(secret []byte) (*Codec, error) {
	if len(secret) == 0 {
		return nil, errors.New("paging: cursor signing secret must not be empty")
	}
	derived, err := hkdf.Key(sha256.New, secret, []byte(cursorHKDFSalt), cursorHKDFInfo, sha256.Size)
	if err != nil {
		return nil, fmt.Errorf("paging: derive cursor signing key: %w", err)
	}
	return &Codec{key: derived}, nil
}

// DefaultCodecFromEnv constructs a Codec derived from PUBLISHING_SERVICE_TOKEN.
// When unset (e.g., in local dev or unit tests), it falls back to a deterministic
// non-production seed so callers do not panic.
func DefaultCodecFromEnv() *Codec {
	raw := os.Getenv(EnvCursorSecret)
	var secret []byte
	if strings.TrimSpace(raw) != "" {
		secret = []byte(raw)
	} else {
		secret = []byte(defaultDevKeySeed)
	}
	codec, err := NewCodec(secret)
	if err != nil {
		// Secret is guaranteed non-empty above, so HKDF-SHA256 cannot fail.
		panic(err)
	}
	return codec
}

// Encode serializes and HMAC-signs a v1 cursor token:
//
//	v1.<base64url(json)>.<base64url(hmac-sha256)>
func (c *Codec) Encode(sortField string, sortDir Direction, key CursorKey) (string, error) {
	if c == nil || len(c.key) == 0 {
		return "", fmt.Errorf("%w: codec is not initialized", ErrInvalidCursor)
	}
	if strings.TrimSpace(sortField) == "" {
		return "", fmt.Errorf("%w: sort field is required", ErrInvalidCursor)
	}
	if !sortDir.Valid() {
		return "", fmt.Errorf("%w: invalid sort direction %q", ErrInvalidCursor, sortDir)
	}
	if err := key.Validate(); err != nil {
		return "", err
	}

	wireVal, err := encodeWireValue(key)
	if err != nil {
		return "", err
	}

	payload := cursorPayload{
		V:  CursorVersionV1,
		F:  sortField,
		D:  sortDir,
		K:  wireVal,
		ID: key.ID,
	}

	rawJSON, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("paging: marshal cursor payload: %w", err)
	}

	encodedPayload := base64.RawURLEncoding.EncodeToString(rawJSON)
	signingInput := CursorPrefixV1 + encodedPayload
	sig := c.sign(signingInput)
	encodedSig := base64.RawURLEncoding.EncodeToString(sig)

	return signingInput + "." + encodedSig, nil
}

// Decode strictly verifies a v1 HMAC-signed cursor token and asserts that it
// matches expectedField and expectedDir.
func (c *Codec) Decode(token string, expectedField string, expectedDir Direction) (Cursor, error) {
	if c == nil || len(c.key) == 0 {
		return Cursor{}, fmt.Errorf("%w: codec is not initialized", ErrInvalidCursor)
	}
	if strings.TrimSpace(expectedField) == "" || !expectedDir.Valid() {
		return Cursor{}, fmt.Errorf("%w: expected sort field and direction are required", ErrInvalidCursor)
	}
	if token == "" || len(token) > maxCursorTokenBytes {
		return Cursor{}, ErrInvalidCursor
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != "v1" || parts[1] == "" || parts[2] == "" {
		return Cursor{}, ErrInvalidCursor
	}

	gotSig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(gotSig) != sha256.Size {
		return Cursor{}, ErrInvalidCursor
	}

	signingInput := parts[0] + "." + parts[1]
	wantSig := c.sign(signingInput)
	if !hmac.Equal(gotSig, wantSig) {
		return Cursor{}, ErrInvalidCursor
	}

	rawJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Cursor{}, ErrInvalidCursor
	}

	var payload cursorPayload
	dec := json.NewDecoder(bytes.NewReader(rawJSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		return Cursor{}, ErrInvalidCursor
	}
	// Ensure no trailing JSON data after the object.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Cursor{}, ErrInvalidCursor
	}

	if payload.V != CursorVersionV1 {
		return Cursor{}, ErrInvalidCursor
	}
	if payload.F != expectedField || payload.D != expectedDir {
		return Cursor{}, ErrInvalidCursor
	}

	key, err := decodeWireValue(payload.K, payload.ID)
	if err != nil {
		return Cursor{}, ErrInvalidCursor
	}

	return Cursor{
		Version:   payload.V,
		SortField: payload.F,
		SortDir:   payload.D,
		Key:       key,
		Legacy:    false,
	}, nil
}

// DecodeOrResolve decodes a signed v1 cursor or, for backwards compatibility
// with ADR-0009, resolves a legacy raw CUID/UUID cursor via resolveLegacy.
//
// Any token starting with "v1." (or any "v<n>." version prefix) is verified
// strictly as a signed cursor and NEVER falls back to resolveLegacy.
func (c *Codec) DecodeOrResolve(
	raw string,
	expectedField string,
	expectedDir Direction,
	resolveLegacy func(id string) (CursorKey, error),
) (Cursor, error) {
	if strings.TrimSpace(expectedField) == "" || !expectedDir.Valid() {
		return Cursor{}, fmt.Errorf("%w: expected sort field and direction are required", ErrInvalidCursor)
	}
	if raw == "" || len(raw) > maxCursorTokenBytes {
		return Cursor{}, ErrInvalidCursor
	}

	if strings.HasPrefix(raw, CursorPrefixV1) || versionedTokenRe.MatchString(raw) {
		return c.Decode(raw, expectedField, expectedDir)
	}

	if !IsLegacyID(raw) || resolveLegacy == nil {
		return Cursor{}, ErrInvalidCursor
	}

	key, err := resolveLegacy(raw)
	if err != nil {
		return Cursor{}, err
	}
	if err := key.Validate(); err != nil {
		return Cursor{}, fmt.Errorf("%w: legacy resolver returned invalid key", ErrInvalidCursor)
	}

	return Cursor{
		Version:   0,
		SortField: expectedField,
		SortDir:   expectedDir,
		Key:       key,
		Legacy:    true,
	}, nil
}

// IsLegacyID reports whether raw matches a canonical legacy CUID or UUID ID.
func IsLegacyID(raw string) bool {
	return legacyUUIDRe.MatchString(raw) || legacyCUIDRe.MatchString(raw)
}

func (c *Codec) sign(input string) []byte {
	mac := hmac.New(sha256.New, c.key)
	_, _ = mac.Write([]byte(input))
	return mac.Sum(nil)
}

func encodeWireValue(k CursorKey) (cursorWireValue, error) {
	switch k.Kind {
	case KindTime:
		return cursorWireValue{T: KindTime, V: k.Time.UTC().Format(time.RFC3339Nano)}, nil
	case KindString:
		return cursorWireValue{T: KindString, V: k.String}, nil
	case KindInt64:
		return cursorWireValue{T: KindInt64, V: strconv.FormatInt(k.Int64, 10)}, nil
	default:
		return cursorWireValue{}, fmt.Errorf("%w: unsupported cursor value kind %q", ErrInvalidCursor, k.Kind)
	}
}

func decodeWireValue(w cursorWireValue, id string) (CursorKey, error) {
	switch w.T {
	case KindTime:
		parsed, err := time.Parse(time.RFC3339Nano, w.V)
		if err != nil {
			return CursorKey{}, ErrInvalidCursor
		}
		key := NewTimeKey(parsed, id)
		if err := key.Validate(); err != nil {
			return CursorKey{}, err
		}
		return key, nil
	case KindString:
		key := NewStringKey(w.V, id)
		if err := key.Validate(); err != nil {
			return CursorKey{}, err
		}
		return key, nil
	case KindInt64:
		parsed, err := strconv.ParseInt(w.V, 10, 64)
		if err != nil {
			return CursorKey{}, ErrInvalidCursor
		}
		key := NewInt64Key(parsed, id)
		if err := key.Validate(); err != nil {
			return CursorKey{}, err
		}
		return key, nil
	default:
		return CursorKey{}, ErrInvalidCursor
	}
}
