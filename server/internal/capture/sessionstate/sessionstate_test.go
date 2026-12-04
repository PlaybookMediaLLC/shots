package sessionstate

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/crypto/envelope"
)

func TestSessionStateRefusesEverythingButItsOwnEnvelope(t *testing.T) {
	key, other := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	keys, err := NewKeys(key)
	if err != nil {
		t.Fatal(err)
	}
	binding := Binding{Organization: "org-a", Connection: "conn-a", Environment: "staging", Generation: 2}
	secret := []byte(`{"cookies":[{"name":"session","value":"dummy-secret"}]}`)
	sealed, err := keys.Seal(secret, binding)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "dummy-secret") {
		t.Fatal("the envelope contains the secret")
	}
	if again, _ := keys.Seal(secret, binding); again == sealed {
		t.Fatal("the nonce repeated")
	}
	opened, stale, err := keys.Open(sealed, binding)
	if err != nil || stale || !bytes.Equal(opened, secret) {
		t.Fatalf("open=%q stale=%v err=%v", opened, stale, err)
	}
	wrong := func(change func(*Binding)) Binding { b := binding; change(&b); return b }
	tampered := sealed[:len(sealed)-2] + map[bool]string{true: "AA", false: "BB"}[!strings.HasSuffix(sealed, "AA")]
	for name, attempt := range map[string]struct {
		value   string
		binding Binding
	}{
		"plaintext":          {string(secret), binding},
		"unprefixed":         {strings.TrimPrefix(sealed, prefix), binding},
		"unknown version":    {"scs2." + strings.TrimPrefix(sealed, prefix), binding},
		"altered ciphertext": {tampered, binding},
		"empty":              {"", binding},
		"wrong tenant":       {sealed, wrong(func(b *Binding) { b.Organization = "org-b" })},
		"wrong connection":   {sealed, wrong(func(b *Binding) { b.Connection = "conn-b" })},
		"wrong environment":  {sealed, wrong(func(b *Binding) { b.Environment = "production" })},
		"stale grant":        {sealed, wrong(func(b *Binding) { b.Generation = 1 })},
		"unbound":            {sealed, Binding{}},
		"unknown key id":     {prefix + strings.Repeat("0", 24) + "." + strings.SplitN(sealed, ".", 3)[2], binding},
		"truncated":          {prefix + strings.SplitN(sealed, ".", 3)[1] + ".AA", binding},
	} {
		if _, _, err := keys.Open(attempt.value, attempt.binding); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: err=%v", name, err)
		}
	}
	// The other key cannot read it until it is configured, and then asks for re-encryption.
	otherOnly, _ := NewKeys(other)
	if _, _, err := otherOnly.Open(sealed, binding); !errors.Is(err, ErrRefused) {
		t.Fatalf("missing key: %v", err)
	}
	rotated, _ := NewKeys(other, key)
	if opened, stale, err := rotated.Open(sealed, binding); err != nil || !stale || !bytes.Equal(opened, secret) {
		t.Fatalf("rotated open=%q stale=%v err=%v", opened, stale, err)
	}
	if _, err := NewKeys(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("no key: %v", err)
	}
	if _, err := NewKeys([]byte("short")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("short key: %v", err)
	}
}

func TestFromEnvironment(t *testing.T) {
	t.Setenv("PLATFORM_CAPTURE_STATE_KEY", "")
	if keys, err := FromEnvironment(); keys != nil || err != nil {
		t.Fatalf("no key must leave capture off: %v %v", keys, err)
	}
	t.Setenv("PLATFORM_CAPTURE_STATE_KEY", "not base64!")
	if _, err := FromEnvironment(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("bad key: %v", err)
	}
	t.Setenv("PLATFORM_CAPTURE_STATE_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	if keys, err := FromEnvironment(); keys == nil || err != nil {
		t.Fatalf("key: %v %v", keys, err)
	}
}

func TestBootstrapSecretSealingAndIsolation(t *testing.T) {
	key, nextKey := bytes.Repeat([]byte{4}, 32), bytes.Repeat([]byte{5}, 32)
	keys, err := NewKeys(key)
	if err != nil {
		t.Fatal(err)
	}
	binding := Binding{Organization: "org-a", Connection: "conn-a", Environment: "production"}
	secret := []byte("super-secret-hmac-key-for-bootstrap")
	sealed, err := keys.SealBootstrap(secret, binding)
	if err != nil {
		t.Fatal(err)
	}
	opened, stale, err := keys.OpenBootstrap(sealed, binding)
	if err != nil || stale || !bytes.Equal(opened, secret) {
		t.Fatalf("open bootstrap=%q stale=%v err=%v", opened, stale, err)
	}
	// Cross-purpose isolation: a bootstrap envelope must never open as session state.
	sessionBinding := Binding{Organization: "org-a", Connection: "conn-a", Environment: "production", Generation: 1}
	if _, _, err := keys.Open(sealed, sessionBinding); !errors.Is(err, ErrRefused) {
		t.Fatalf("expected session Open to refuse bootstrap envelope, got %v", err)
	}
	sessionSealed, err := keys.Seal([]byte(`{"cookies":[]}`), sessionBinding)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := keys.OpenBootstrap(sessionSealed, binding); !errors.Is(err, ErrRefused) {
		t.Fatalf("expected OpenBootstrap to refuse session envelope, got %v", err)
	}
	// Key rotation marks the envelope stale so callers can re-seal it.
	rotated, err := NewKeys(nextKey, key)
	if err != nil {
		t.Fatal(err)
	}
	opened, stale, err = rotated.OpenBootstrap(sealed, binding)
	if err != nil || !stale || !bytes.Equal(opened, secret) {
		t.Fatalf("rotated open=%q stale=%v err=%v", opened, stale, err)
	}
}

func TestEnvelopeMigrationAndPurposeIsolation(t *testing.T) {
	legacyKey := bytes.Repeat([]byte{9}, 32)
	envelopeKey := bytes.Repeat([]byte{10}, 32)

	legacyKeys, err := NewKeys(legacyKey)
	if err != nil {
		t.Fatal(err)
	}
	binding := Binding{Organization: "org-1", Connection: "conn-1", Environment: "staging", Generation: 3}
	payload := []byte(`{"cookies":[{"name":"sid","value":"abc"}]}`)
	legacySealed, err := legacyKeys.Seal(payload, binding)
	if err != nil {
		t.Fatal(err)
	}

	prov, err := envelope.NewLocalProvider(envelopeKey)
	if err != nil {
		t.Fatal(err)
	}
	upgraded, err := NewKeysWithEnvelope(&envelope.Cipher{Primary: prov}, legacyKey)
	if err != nil {
		t.Fatal(err)
	}
	if !upgraded.UsesEnvelope() {
		t.Fatal("expected UsesEnvelope to be true")
	}

	// Opening legacy scs1 record succeeds and signals stale=true for migration.
	ctx := context.Background()
	plain, stale, err := upgraded.OpenContext(ctx, legacySealed, binding)
	if err != nil || !stale || !bytes.Equal(plain, payload) {
		t.Fatalf("legacy migration failed: plain=%q stale=%v err=%v", plain, stale, err)
	}

	// New writes use env1. envelope format.
	envSealed, err := upgraded.SealContext(ctx, payload, binding, "")
	if err != nil || !envelope.IsEnvelope(envSealed) {
		t.Fatalf("expected env1 envelope, got %q err=%v", envSealed, err)
	}
	plain, stale, err = upgraded.OpenContext(ctx, envSealed, binding)
	if err != nil || stale || !bytes.Equal(plain, payload) {
		t.Fatalf("env open failed: plain=%q stale=%v err=%v", plain, stale, err)
	}

	// Purpose isolation: access headers ciphertext cannot open as vault secret or session.
	hdrSealed, err := upgraded.SealPurpose(ctx, []byte(`[{"name":"x-bypass","value":"tok"}]`), binding, PurposeAccessHeaders, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := upgraded.OpenPurpose(ctx, hdrSealed, binding, PurposeVaultSecret); !errors.Is(err, ErrRefused) {
		t.Fatalf("expected cross-purpose refusal, got %v", err)
	}
	if _, _, err := upgraded.OpenContext(ctx, hdrSealed, binding); !errors.Is(err, ErrRefused) {
		t.Fatalf("expected session refusal of access-header envelope, got %v", err)
	}
	gotHdr, stale, err := upgraded.OpenPurpose(ctx, hdrSealed, binding, PurposeAccessHeaders)
	if err != nil || stale || !strings.Contains(string(gotHdr), "x-bypass") {
		t.Fatalf("OpenPurpose failed: %q stale=%v err=%v", gotHdr, stale, err)
	}
}
