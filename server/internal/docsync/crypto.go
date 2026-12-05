package docsync

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/crypto/envelope"
)

const (
	credentialPurpose = "docsync-user-oauth"
)

// OAuthCredentials is the sensitive token payload sealed with per-user KMS
// envelope encryption inside doc_source_connection.encrypted_credentials.
type OAuthCredentials struct {
	AccessToken  string     `json:"accessToken"`
	RefreshToken string     `json:"refreshToken,omitempty"`
	TokenType    string     `json:"tokenType,omitempty"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty"`
}

// CredentialBinding builds the mandatory user-scoped KMS/AES-GCM AAD binding:
// Organization + "docsync-user-oauth" + "<ownerUserId>:<connectionId>" + Generation.
func CredentialBinding(orgID, ownerUserID, connectionID string, generation int) envelope.Binding {
	return envelope.Binding{
		Organization: orgID,
		Purpose:      credentialPurpose,
		Resource:     ownerUserID + ":" + connectionID,
		Generation:   generation,
	}
}

// CipherFromEnvironment builds the envelope.Cipher for docsync OAuth credentials.
// Uses AWS KMS when configured (PLATFORM_DOCSYNC_AWS_KMS_KEY_ID or fallback
// PLATFORM_CAPTURE_AWS_KMS_KEY_ID) with local AES-256-GCM fallback/rotation via
// PLATFORM_DOCSYNC_ENCRYPTION_KEY (+ PLATFORM_DOCSYNC_ENCRYPTION_PREVIOUS_KEY).
func CipherFromEnvironment() (*envelope.Cipher, error) {
	var localKeys [][]byte
	for _, name := range []string{"PLATFORM_DOCSYNC_ENCRYPTION_KEY", "PLATFORM_DOCSYNC_ENCRYPTION_PREVIOUS_KEY"} {
		raw := strings.TrimSpace(os.Getenv(name))
		if raw == "" {
			continue
		}
		decoded, err := decodeKey32(raw)
		if err != nil {
			return nil, fmt.Errorf("%s must encode 32 bytes: %w", name, err)
		}
		localKeys = append(localKeys, decoded)
	}

	var local *envelope.LocalProvider
	if len(localKeys) > 0 {
		var err error
		local, err = envelope.NewLocalProvider(localKeys...)
		if err != nil {
			return nil, err
		}
	}

	kmsProvider, err := envelope.AWSKMSFromEnvironmentWithKey("PLATFORM_DOCSYNC_AWS_KMS_KEY_ID")
	if err != nil {
		return nil, err
	}
	if kmsProvider == nil {
		kmsProvider, err = envelope.AWSKMSFromEnvironment()
		if err != nil {
			return nil, err
		}
	}

	switch {
	case kmsProvider != nil && local != nil:
		return &envelope.Cipher{Primary: kmsProvider, Fallbacks: []envelope.KeyProvider{local}}, nil
	case kmsProvider != nil:
		return &envelope.Cipher{Primary: kmsProvider}, nil
	case local != nil:
		return &envelope.Cipher{Primary: local}, nil
	default:
		return nil, nil
	}
}

func decodeKey32(raw string) ([]byte, error) {
	for _, decode := range []func(string) ([]byte, error){
		base64.StdEncoding.DecodeString,
		base64.RawStdEncoding.DecodeString,
		base64.URLEncoding.DecodeString,
		base64.RawURLEncoding.DecodeString,
		hex.DecodeString,
	} {
		if b, err := decode(raw); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	return nil, envelope.ErrInvalidConfig
}

func sealCredentials(ctx context.Context, cipher *envelope.Cipher, orgID, ownerUserID, connectionID string, generation int, creds OAuthCredentials) (string, error) {
	if cipher == nil {
		return "", userErr(ErrUnavailable, "ENCRYPTION_UNAVAILABLE", "DocSync credential encryption is not configured.")
	}
	payload, err := json.Marshal(creds)
	if err != nil {
		return "", err
	}
	defer clear(payload)
	sealed, err := cipher.Seal(ctx, payload, CredentialBinding(orgID, ownerUserID, connectionID, generation), "")
	if err != nil {
		return "", fmt.Errorf("seal docsync credentials: %w", err)
	}
	return sealed, nil
}

func openCredentials(ctx context.Context, cipher *envelope.Cipher, orgID, ownerUserID, connectionID string, generation int, sealed string) (OAuthCredentials, bool, error) {
	if cipher == nil {
		return OAuthCredentials{}, false, userErr(ErrUnavailable, "ENCRYPTION_UNAVAILABLE", "DocSync credential encryption is not configured.")
	}
	plain, stale, err := cipher.Open(ctx, sealed, CredentialBinding(orgID, ownerUserID, connectionID, generation))
	if err != nil {
		return OAuthCredentials{}, false, fmt.Errorf("open docsync credentials: %w", err)
	}
	defer clear(plain)
	var creds OAuthCredentials
	if err := json.Unmarshal(plain, &creds); err != nil {
		return OAuthCredentials{}, false, fmt.Errorf("decode docsync credentials: %w", err)
	}
	return creds, stale, nil
}

// lockUserProviderTx serializes connect, reconnect, disconnect, and token
// refresh per (organization, user, provider) via PostgreSQL transaction
// advisory lock, matching internal/notifications/slack_personal.go.
func lockUserProviderTx(ctx context.Context, tx *sql.Tx, orgID, ownerUserID string, provider Provider) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "docsync:"+orgID+":"+ownerUserID+":"+string(provider))
	return err
}

// lockUserRevisionTx serializes per-user doc_sync_revision_seq allocations inside
// short SQL-only write transactions so revisions become visible to GET
// /v1/docsync/changes strictly in commit order (preventing skipped deltas).
func lockUserRevisionTx(ctx context.Context, tx *sql.Tx, orgID, ownerUserID string) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "docsync-rev:"+orgID+":"+ownerUserID)
	return err
}

func randomToken(bytesLen int) (string, error) {
	buf := make([]byte, bytesLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// verifyNotionSignature checks Notion's X-Notion-Signature header ("sha256=<hex>").
func verifyNotionSignature(secret string, body []byte, signatureHeader string) bool {
	if secret == "" || signatureHeader == "" {
		return false
	}
	sigHex, ok := strings.CutPrefix(strings.TrimSpace(signatureHeader), "sha256=")
	if !ok || len(sigHex) != 64 {
		return false
	}
	provided, err := hex.DecodeString(sigHex)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := mac.Sum(nil)
	return subtle.ConstantTimeCompare(provided, expected) == 1
}

// verifyConstantTimeHex compares two hex-encoded digests in constant time.
func verifyConstantTimeHex(a, b string) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
