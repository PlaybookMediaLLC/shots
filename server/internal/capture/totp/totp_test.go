package totp

import (
	"context"
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

// RFC 6238 Appendix B test vectors for SHA1, SHA256, and SHA512 (8 digits, period 30s).
func TestRFC6238Vectors(t *testing.T) {
	// ASCII "12345678901234567890" -> Base32 "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	spec, err := Parse("otpauth://totp/Staging:demo@acme.io?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&digits=8&period=30&algorithm=SHA1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(spec.String(), "GEZD") {
		t.Fatal("Spec.String() leaked secret")
	}
	vectors := []struct {
		unix int64
		want string
	}{
		{59, "94287082"},
		{1111111109, "07081804"},
		{1111111111, "14050471"},
		{1234567890, "89005924"},
		{2000000000, "69279037"},
	}
	for _, v := range vectors {
		got, err := Generate(spec, time.Unix(v.unix, 0).UTC())
		if err != nil {
			t.Fatalf("unix %d: %v", v.unix, err)
		}
		if got != v.want {
			t.Errorf("unix %d: got %s want %s", v.unix, got, v.want)
		}
	}

	// RFC 6238 SHA256 (32-byte key "12345678901234567890123456789012")
	sha256Key := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890123456789012"))
	spec256, err := Parse("otpauth://totp/Test?secret=" + sha256Key + "&digits=8&period=30&algorithm=SHA256")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Generate(spec256, time.Unix(59, 0).UTC()); err != nil || got != "46119246" {
		t.Fatalf("SHA256 unix=59: got %q err=%v want 46119246", got, err)
	}

	// RFC 6238 SHA512 (64-byte key "1234567890123456789012345678901234567890123456789012345678901234")
	sha512Key := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("1234567890123456789012345678901234567890123456789012345678901234"))
	spec512, err := Parse("otpauth://totp/Test?secret=" + sha512Key + "&digits=8&period=30&algorithm=SHA512")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Generate(spec512, time.Unix(59, 0).UTC()); err != nil || got != "90693936" {
		t.Fatalf("SHA512 unix=59: got %q err=%v want 90693936", got, err)
	}
}

func TestParseRawSecretAndWaitFresh(t *testing.T) {
	spec, err := Parse("JBSW Y3DP EHPK 3PXP")
	if err != nil {
		t.Fatal(err)
	}
	code, rem, err := GenerateFresh(spec, time.Unix(1700000000, 0).UTC())
	if err != nil || len(code) != 6 || rem <= 0 || rem > 30*time.Second {
		t.Fatalf("code=%q rem=%v err=%v", code, rem, err)
	}
	// WaitFresh with 0 minRemaining returns immediately without blocking.
	freshCode, err := WaitFresh(context.Background(), spec, 0)
	if err != nil || len(freshCode) != 6 {
		t.Fatalf("WaitFresh(0) code=%q err=%v", freshCode, err)
	}
	// Context cancellation is honored cleanly when minRemaining forces a wait.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := WaitFresh(ctx, spec, 60*time.Second); err == nil {
		t.Fatal("expected cancelled context error from WaitFresh")
	}
	if _, err := Parse("short"); err == nil {
		t.Fatal("accepted short secret")
	}
	if _, err := Parse("otpauth://hotp/Test?secret=JBSWY3DPEHPK3PXP"); err == nil {
		t.Fatal("accepted non-totp URI")
	}
}
