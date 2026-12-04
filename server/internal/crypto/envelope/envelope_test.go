package envelope

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials"
)

func TestLocalEnvelopeSealOpenAndRotation(t *testing.T) {
	ctx := context.Background()
	key1 := bytes.Repeat([]byte{0x11}, 32)
	key2 := bytes.Repeat([]byte{0x22}, 32)
	p1, err := NewLocalProvider(key1)
	if err != nil {
		t.Fatal(err)
	}
	c1 := &Cipher{Primary: p1}
	binding := Binding{Organization: "org_a", Purpose: "shots.capture.secret.v1", Resource: "conn_1", Generation: 2}
	sealed, err := c1.Seal(ctx, []byte("super-secret-password"), binding, "")
	if err != nil {
		t.Fatal(err)
	}
	if !IsEnvelope(sealed) || strings.Contains(sealed, "super-secret") {
		t.Fatalf("unexpected envelope format: %s", sealed)
	}
	plain, stale, err := c1.Open(ctx, sealed, binding)
	if err != nil || stale || string(plain) != "super-secret-password" {
		t.Fatalf("open failed: plain=%q stale=%v err=%v", plain, stale, err)
	}

	// Cross-tenant, cross-purpose, and cross-generation replays MUST fail.
	for _, wrong := range []Binding{
		{Organization: "org_b", Purpose: binding.Purpose, Resource: binding.Resource, Generation: binding.Generation},
		{Organization: binding.Organization, Purpose: "other", Resource: binding.Resource, Generation: binding.Generation},
		{Organization: binding.Organization, Purpose: binding.Purpose, Resource: "conn_2", Generation: binding.Generation},
		{Organization: binding.Organization, Purpose: binding.Purpose, Resource: binding.Resource, Generation: 3},
	} {
		if _, _, err := c1.Open(ctx, sealed, wrong); err == nil {
			t.Fatalf("opened ciphertext with mismatched binding %+v", wrong)
		}
	}

	// Delimiter collision check: JSON AAD prevents pipe-split ambiguity across fields.
	bA := Binding{Organization: "org", Purpose: "a|b", Resource: "c", Generation: 1}
	bB := Binding{Organization: "org", Purpose: "a", Resource: "b|c", Generation: 1}
	sealedA, err := c1.Seal(ctx, []byte("no-collide"), bA, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c1.Open(ctx, sealedA, bB); err == nil {
		t.Fatal("AAD delimiter collision allowed cross-field decrypt")
	}

	// Rotate to key2 primary with key1 previous -> opens with stale=true.
	p2, err := NewLocalProvider(key2, key1)
	if err != nil {
		t.Fatal(err)
	}
	c2 := &Cipher{Primary: p2}
	plain, stale, err = c2.Open(ctx, sealed, binding)
	if err != nil || !stale || string(plain) != "super-secret-password" {
		t.Fatalf("rotated open failed: plain=%q stale=%v err=%v", plain, stale, err)
	}

	// Plaintext and malformed envelopes are unconditionally refused.
	if _, _, err := c2.Open(ctx, "plaintext-not-sealed", binding); err == nil {
		t.Fatal("accepted plaintext")
	}
}

func TestAWSKMSSigV4EnvelopeRoundTripAndContextIsolation(t *testing.T) {
	ctx := context.Background()
	type storedDEK struct {
		plain []byte
		ec    map[string]string
		keyID string
	}
	vault := map[string]storedDEK{}
	const defaultARN = "arn:aws:kms:us-east-1:123456789012:key/test-cmk"
	const byokARN = "arn:aws:kms:us-east-1:123456789012:key/tenant-byok-cmk"
	statusOverride := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if statusOverride != 0 {
			http.Error(w, `{"__type":"ThrottlingException","message":"rate exceeded"}`, statusOverride)
			return
		}
		if got := r.Header.Get("Authorization"); !strings.HasPrefix(got, "AWS4-HMAC-SHA256 ") {
			t.Errorf("missing AWS SigV4 header: %q", got)
			http.Error(w, "unsigned", http.StatusForbidden)
			return
		}
		if r.Header.Get("Content-Type") != kmsContentType {
			http.Error(w, "bad content type", http.StatusBadRequest)
			return
		}
		target := r.Header.Get("X-Amz-Target")
		switch target {
		case "TrentService.GenerateDataKey":
			var req struct {
				KeyID             string            `json:"KeyId"`
				KeySpec           string            `json:"KeySpec"`
				EncryptionContext map[string]string `json:"EncryptionContext"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if req.KeySpec != "AES_256" || req.EncryptionContext["organization_id"] == "" {
				http.Error(w, "invalid generate request", http.StatusBadRequest)
				return
			}
			resolvedARN := req.KeyID
			if resolvedARN == "alias/shots-default" {
				resolvedARN = defaultARN
			}
			dek := make([]byte, 32)
			_, _ = rand.Read(dek)
			blob := "wrapped-" + resolvedARN + "-" + req.EncryptionContext["organization_id"]
			vault[blob] = storedDEK{plain: dek, ec: req.EncryptionContext, keyID: resolvedARN}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"KeyId":          resolvedARN,
				"Plaintext":      base64.StdEncoding.EncodeToString(dek),
				"CiphertextBlob": base64.StdEncoding.EncodeToString([]byte(blob)),
			})
		case "TrentService.Decrypt":
			var req struct {
				CiphertextBlob    string            `json:"CiphertextBlob"`
				EncryptionContext map[string]string `json:"EncryptionContext"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			rawBlob, err := base64.StdEncoding.DecodeString(req.CiphertextBlob)
			if err != nil {
				http.Error(w, "bad blob", http.StatusBadRequest)
				return
			}
			entry, ok := vault[string(rawBlob)]
			if !ok {
				http.Error(w, "not found", http.StatusBadRequest)
				return
			}
			for k, v := range entry.ec {
				if req.EncryptionContext[k] != v {
					http.Error(w, "InvalidCiphertextException", http.StatusBadRequest)
					return
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"KeyId":     entry.keyID,
				"Plaintext": base64.StdEncoding.EncodeToString(entry.plain),
			})
		default:
			http.Error(w, "unknown target", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	localFallback, _ := NewLocalProvider(bytes.Repeat([]byte{0x33}, 32))
	kms := &AWSKMSProvider{
		DefaultKeyID: "alias/shots-default",
		Region:       "us-east-1",
		Endpoint:     srv.URL,
		Credentials:  credentials.NewStaticCredentialsProvider("AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", ""), // secret-scan: allow
		HTTP:         srv.Client(),
		Now:          func() time.Time { return time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC) },
	}
	cipher := &Cipher{Primary: kms, Fallbacks: []KeyProvider{localFallback}}

	binding := Binding{Organization: "org_tenant1", Purpose: "shots.capture.secret.v1", Resource: "conn_abc", Generation: 1}
	sealed, err := cipher.Seal(ctx, []byte(`{"password":"staging-pass","totp":"JBSWY3DPEHPK3PXP"}`), binding, "")
	if err != nil {
		t.Fatalf("AWS KMS seal failed: %v", err)
	}
	// Alias default key resolving to ARN must report stale == false.
	plain, stale, err := cipher.Open(ctx, sealed, binding)
	if err != nil || stale || !strings.Contains(string(plain), "staging-pass") {
		t.Fatalf("AWS KMS alias open failed: plain=%q stale=%v err=%v", plain, stale, err)
	}

	// Tenant BYOK override must mark envelope BYOK and report stale == false on open.
	byokSealed, err := cipher.Seal(ctx, []byte("tenant-byok-secret"), binding, byokARN)
	if err != nil {
		t.Fatalf("AWS KMS BYOK seal failed: %v", err)
	}
	byokPlain, byokStale, err := cipher.Open(ctx, byokSealed, binding)
	if err != nil || byokStale || string(byokPlain) != "tenant-byok-secret" {
		t.Fatalf("AWS KMS BYOK open failed: plain=%q stale=%v err=%v", byokPlain, byokStale, err)
	}

	// Cross-tenant open must fail via AWS KMS EncryptionContext check.
	otherTenant := binding
	otherTenant.Organization = "org_tenant2"
	if _, _, err := cipher.Open(ctx, sealed, otherTenant); err == nil {
		t.Fatal("AWS KMS allowed cross-tenant decrypt")
	}

	// Transient AWS KMS 429 and 503 errors MUST be classified as ErrProviderUnavailable.
	for _, code := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		statusOverride = code
		if _, _, err := cipher.Open(ctx, sealed, binding); !errors.Is(err, ErrProviderUnavailable) {
			t.Fatalf("KMS status %d: expected ErrProviderUnavailable, got %v", code, err)
		}
		if _, err := cipher.Seal(ctx, []byte("x"), binding, ""); !errors.Is(err, ErrProviderUnavailable) {
			t.Fatalf("KMS seal status %d: expected ErrProviderUnavailable, got %v", code, err)
		}
	}
	statusOverride = 0

	// Fallback migration: envelope sealed locally opens under KMS cipher with stale=true.
	localOnly := &Cipher{Primary: localFallback}
	legacySealed, err := localOnly.Seal(ctx, []byte("migrated-secret"), binding, "")
	if err != nil {
		t.Fatal(err)
	}
	migrated, stale, err := cipher.Open(ctx, legacySealed, binding)
	if err != nil || !stale || string(migrated) != "migrated-secret" {
		t.Fatalf("fallback migration open failed: plain=%q stale=%v err=%v", migrated, stale, err)
	}
}
