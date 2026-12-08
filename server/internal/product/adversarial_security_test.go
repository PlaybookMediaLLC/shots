package product

import (
	"crypto/sha256"
	"encoding/base64"
	"math/rand/v2"
	"net/netip"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publicnet"
)

// TestAdversarialAuditDrainSSRF verifies REG-02 / INV-09: Go validDrainInput rejects
// every private, loopback, metadata, CGNAT, IPv6-mapped, and reserved hostname even when
// the web UI is completely bypassed.
func TestAdversarialAuditDrainSSRF(t *testing.T) {
	hostileEndpoints := []string{
		"http://logs.example.com/ingest",
		"https://localhost/ingest",
		"https://api.localhost/ingest",
		"https://service.local/ingest",
		"https://metadata.google.internal/computeMetadata/v1/",
		"https://127.0.0.1/ingest",
		"https://127.0.0.2/ingest",
		"https://0.0.0.0/ingest",
		"https://10.0.0.1/ingest",
		"https://172.16.0.1/ingest",
		"https://172.31.255.254/ingest",
		"https://192.168.1.1/ingest",
		"https://169.254.169.254/latest/meta-data/",
		"https://100.64.0.1/ingest",
		"https://[::1]/ingest",
		"https://[::]/ingest",
		"https://[fc00::1]/ingest",
		"https://[fd00::1]/ingest",
		"https://[fe80::1]/ingest",
		"https://[::ffff:127.0.0.1]/ingest",
		"https://[::ffff:169.254.169.254]/ingest",
		"https://[::ffff:7f00:1]/ingest",
		"https://[::ffff:a9fe:a9fe]/ingest",
		"https://0x7f000001/ingest",
		"https://2130706433/ingest",
		"https://0177.0.0.1/ingest",
		"https://127.1/ingest",
		"https://metadata/ingest",
		"https://redis/ingest",
		"https://127\u30020\u30020\u30021/ingest",
		"https://user:pass@logs.example.com/ingest",
		"ftp://logs.example.com/ingest",
	}
	for _, ep := range hostileEndpoints {
		input := CreateAuditDrainInput{
			Endpoint:               ep,
			Name:                   "SIEM",
			Provider:               "SPLUNK",
			EncryptedSigningSecret: "iv.tag.body",
		}
		if validDrainInput(input) {
			t.Fatalf("validDrainInput unexpectedly accepted hostile endpoint %q", ep)
		}
	}

	// Legitimate public HTTPS endpoints remain valid
	for _, ep := range []string{"https://logs.example.com/ingest", "https://93.184.216.34/ingest"} {
		input := CreateAuditDrainInput{
			Endpoint:               ep,
			Name:                   "SIEM",
			Provider:               "SPLUNK",
			EncryptedSigningSecret: "iv.tag.body",
		}
		if !validDrainInput(input) {
			t.Fatalf("validDrainInput rejected legitimate public endpoint %q", ep)
		}
	}
}

// TestPropertyPublicNetPrivateRanges fuzzes 1,000+ deterministic IPv4/IPv6 addresses
// to verify private/metadata/loopback/CGNAT/reserved ranges are always classified non-public.
func TestPropertyPublicNetPrivateRanges(t *testing.T) {
	rng := rand.New(rand.NewPCG(2026, 1206))
	for range 500 {
		b1, b2, b3 := byte(rng.IntN(256)), byte(rng.IntN(256)), byte(rng.IntN(256))
		mustBlock := []netip.Addr{
			netip.AddrFrom4([4]byte{0, b1, b2, b3}),
			netip.AddrFrom4([4]byte{10, b1, b2, b3}),
			netip.AddrFrom4([4]byte{127, b1, b2, b3}),
			netip.AddrFrom4([4]byte{169, 254, b2, b3}),
			netip.AddrFrom4([4]byte{192, 168, b2, b3}),
			netip.AddrFrom4([4]byte{198, 18 + b1%2, b2, b3}),
			netip.AddrFrom4([4]byte{100, 64 + b1%64, b2, b3}),
			netip.AddrFrom4([4]byte{172, 16 + b1%16, b2, b3}),
			netip.AddrFrom4([4]byte{224 + b1%32, b2, b3, 1}),
		}
		for _, addr := range mustBlock {
			if publicnet.IsPublic(addr) {
				t.Fatalf("publicnet.IsPublic(%s) = true, want false", addr)
			}
			// IPv4-mapped IPv6 must also be rejected
			mapped := netip.AddrFrom16([16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, addr.As4()[0], addr.As4()[1], addr.As4()[2], addr.As4()[3]})
			if publicnet.IsPublic(mapped) {
				t.Fatalf("publicnet.IsPublic(%s) = true, want false", mapped)
			}
		}
	}
	for _, rawV6 := range []string{"::1", "::", "fc00::1", "fd12:3456::1", "fe80::1", "2001:db8::1", "2001::1", "2002:7f00:1::1", "ff02::1"} {
		addr := netip.MustParseAddr(rawV6)
		if publicnet.IsPublic(addr) {
			t.Fatalf("publicnet.IsPublic(%s) = true, want false", rawV6)
		}
	}
}

// TestAdversarialPKCEVerifier verifies S256 PKCE matching rejects empty, wrong, or padded verifiers.
func TestAdversarialPKCEVerifier(t *testing.T) {
	verifier := "super-secret-pkce-verifier-value-0123456789abcdef"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	if !verifierMatches(&challenge, verifier) {
		t.Fatal("valid S256 verifier was rejected")
	}
	for _, bad := range []string{"", verifier + "x", verifier[:len(verifier)-1], challenge, "wrong"} {
		if verifierMatches(&challenge, bad) {
			t.Fatalf("verifierMatches accepted hostile verifier %q", bad)
		}
	}
}

// TestAdversarialReleaseBriefInjection verifies HTML/XSS, NUL bytes, and non-http URLs are blocked.
func TestAdversarialReleaseBriefInjection(t *testing.T) {
	xss := "<script>alert(1)</script>"
	if validReleaseBrief("Clean", "Clean", nil, &xss, nil) {
		t.Fatal("accepted HTML script in release description")
	}
	if validReleaseBrief("Clean", "Clean", &xss, nil, nil) {
		t.Fatal("accepted HTML script in release audience")
	}
	if validReleaseBrief("Clean\x00title", "Clean", nil, nil, nil) {
		t.Fatal("accepted NUL byte in release title")
	}
	if validReleaseBrief("Clean", "Hello\x00world", nil, nil, nil) {
		t.Fatal("accepted NUL byte in benefit statement")
	}
	if validReleaseBrief("Clean", "", nil, nil, []string{"javascript:alert(1)"}) {
		t.Fatal("accepted javascript: source URL")
	}
	if !validReleaseBrief("Shots v2.1", "Zero-downtime verification.", nil, nil, []string{"https://github.com/PlaybookMediaLLC/shots"}) {
		t.Fatal("rejected valid release brief")
	}
}
