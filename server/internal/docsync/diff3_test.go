package docsync

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/crypto/envelope"
)

func TestNormalizeMarkdown(t *testing.T) {
	t.Run("normalizes CRLF, CR, and strips UTF-8 BOM", func(t *testing.T) {
		raw := "\xEF\xBB\xBF# Intro\r\nLine one\rLine two\n"
		got, sha, err := NormalizeMarkdown(raw)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "# Intro\nLine one\nLine two\n"
		if got != want {
			t.Fatalf("got %q want %q", got, want)
		}
		if sha != SHA256Hex(want) || len(sha) != 64 {
			t.Fatalf("unexpected sha %q", sha)
		}
	})

	t.Run("rejects NUL bytes, invalid UTF-8, and >4 MiB documents", func(t *testing.T) {
		if _, _, err := NormalizeMarkdown("hello\x00world"); err == nil {
			t.Fatal("expected NUL byte rejection")
		}
		if _, _, err := NormalizeBytes([]byte{0xff, 0xfe, 0x41}); err == nil {
			t.Fatal("expected invalid UTF-8 rejection")
		}
		oversize := strings.Repeat("a", MaxDocumentBytes+1)
		if _, _, err := NormalizeMarkdown(oversize); err == nil {
			t.Fatal("expected oversize rejection")
		}
	})
}

func TestDiff3Merge(t *testing.T) {
	t.Run("merges non-overlapping edits cleanly", func(t *testing.T) {
		base := "# Hook\nLine 1\nLine 2\nLine 3\n# Outro\nSubscribe!\n"
		local := "# Hook (Updated in Dante)\nLine 1\nLine 2\nLine 3\n# Outro\nSubscribe!\n"
		remote := "# Hook\nLine 1\nLine 2\nLine 3\n# Outro\nLike and subscribe!\n"

		merged, ok := Diff3Merge(base, local, remote)
		if !ok {
			t.Fatal("expected clean non-overlapping merge")
		}
		want := "# Hook (Updated in Dante)\nLine 1\nLine 2\nLine 3\n# Outro\nLike and subscribe!\n"
		if merged != want {
			t.Fatalf("merged=%q want=%q", merged, want)
		}
	})

	t.Run("merges identical convergent edits cleanly", func(t *testing.T) {
		base := "A\nB\nC\n"
		edited := "A\nB-fixed\nC\n"
		merged, ok := Diff3Merge(base, edited, edited)
		if !ok || merged != edited {
			t.Fatalf("expected convergent merge, got ok=%v merged=%q", ok, merged)
		}
	})

	t.Run("refuses overlapping edits instead of guessing", func(t *testing.T) {
		base := "Line 1\nLine 2\nLine 3\n"
		local := "Line 1\nLocal rewrite\nLine 3\n"
		remote := "Line 1\nRemote rewrite\nLine 3\n"

		merged, ok := Diff3Merge(base, local, remote)
		if ok || merged != "" {
			t.Fatalf("expected conflict (ok=false), got ok=%v merged=%q", ok, merged)
		}
	})

	t.Run("refuses touching adjacent edits instead of silently splicing", func(t *testing.T) {
		base := "A\nB\nC\nD\n"
		local := "A\nB-local\nC\nD\n"
		remote := "A\nB\nC-remote\nD\n"

		merged, ok := Diff3Merge(base, local, remote)
		if ok || merged != "" {
			t.Fatalf("expected conflict on touching hunks (ok=false), got ok=%v merged=%q", ok, merged)
		}
	})

	t.Run("refuses conflicting insertions at the same point", func(t *testing.T) {
		base := "Start\nEnd\n"
		local := "Start\nLocal middle\nEnd\n"
		remote := "Start\nRemote middle\nEnd\n"

		merged, ok := Diff3Merge(base, local, remote)
		if ok || merged != "" {
			t.Fatalf("expected insertion conflict (ok=false), got ok=%v merged=%q", ok, merged)
		}
	})

	t.Run("fast-forwards when only one side changed", func(t *testing.T) {
		base := "A\nB\n"
		remote := "A\nB\nC\n"
		if merged, ok := Diff3Merge(base, base, remote); !ok || merged != remote {
			t.Fatalf("expected fast-forward to remote, got ok=%v merged=%q", ok, merged)
		}
		if merged, ok := Diff3Merge(base, remote, base); !ok || merged != remote {
			t.Fatalf("expected fast-forward to local, got ok=%v merged=%q", ok, merged)
		}
	})

	t.Run("falls back safely when LCS cell budget is exceeded", func(t *testing.T) {
		var baseB, localB, remoteB strings.Builder
		for i := 0; i < 1200; i++ {
			fmt.Fprintf(&baseB, "line-%d\n", i)
			fmt.Fprintf(&localB, "local-%d\n", i)
			fmt.Fprintf(&remoteB, "remote-%d\n", i)
		}
		merged, ok := Diff3Merge(baseB.String(), localB.String(), remoteB.String())
		if ok || merged != "" {
			t.Fatalf("expected safe cap fallback (ok=false), got ok=%v", ok)
		}
	})
}

func TestUserBoundEnvelopeIsolationAndRotation(t *testing.T) {
	ctx := context.Background()
	key1 := make([]byte, 32)
	key2 := make([]byte, 32)
	_, _ = rand.Read(key1)
	_, _ = rand.Read(key2)

	p1, err := envelope.NewLocalProvider(key1)
	if err != nil {
		t.Fatal(err)
	}
	cipher1 := &envelope.Cipher{Primary: p1}

	creds := OAuthCredentials{AccessToken: "secret-access", RefreshToken: "secret-refresh"}
	sealed, err := sealCredentials(ctx, cipher1, "org_1", "user_a", "conn_1", 1, creds)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "secret-access") || strings.Contains(sealed, "secret-refresh") {
		t.Fatal("sealed ciphertext leaked plaintext credentials")
	}

	// Exact binding opens cleanly.
	opened, stale, err := openCredentials(ctx, cipher1, "org_1", "user_a", "conn_1", 1, sealed)
	if err != nil || stale || opened.AccessToken != "secret-access" || opened.RefreshToken != "secret-refresh" {
		t.Fatalf("unexpected open result: creds=%+v stale=%v err=%v", opened, stale, err)
	}

	// Cross-user, cross-org, cross-connection, and cross-generation bindings MUST fail.
	for _, bad := range []struct {
		name string
		org  string
		user string
		conn string
		gen  int
	}{
		{"wrong user", "org_1", "user_b", "conn_1", 1},
		{"wrong org", "org_2", "user_a", "conn_1", 1},
		{"wrong connection", "org_1", "user_a", "conn_2", 1},
		{"wrong generation", "org_1", "user_a", "conn_1", 2},
	} {
		t.Run(bad.name, func(t *testing.T) {
			if _, _, err := openCredentials(ctx, cipher1, bad.org, bad.user, bad.conn, bad.gen, sealed); err == nil {
				t.Fatalf("expected AAD mismatch failure for %s", bad.name)
			}
		})
	}

	// Key rotation marks old envelopes as stale while still decrypting them.
	rotatedProvider, err := envelope.NewLocalProvider(key2, key1)
	if err != nil {
		t.Fatal(err)
	}
	cipherRotated := &envelope.Cipher{Primary: rotatedProvider}
	opened, stale, err = openCredentials(ctx, cipherRotated, "org_1", "user_a", "conn_1", 1, sealed)
	if err != nil || !stale || opened.AccessToken != "secret-access" {
		t.Fatalf("expected stale=true on rotated key, got stale=%v err=%v", stale, err)
	}
}

func TestWebhookSignaturesAndHelpers(t *testing.T) {
	body := []byte(`{"type":"page.content_updated","entity":{"id":"page-1"}}`)
	mac := hmac.New(sha256.New, []byte("whsec_test_123"))
	mac.Write(body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !verifyNotionSignature("whsec_test_123", body, sig) {
		t.Fatal("expected valid Notion signature to pass")
	}
	if verifyNotionSignature("whsec_test_123", body, "sha256="+strings.Repeat("0", 64)) {
		t.Fatal("expected tampered Notion signature to fail")
	}
	if verifyNotionSignature("whsec_test_123", body, "") {
		t.Fatal("expected missing Notion signature to fail")
	}

	if got := escapeDriveQueryLiteral(`it's a \test`); got != `it\'s a \\test` {
		t.Fatalf("escapeDriveQueryLiteral=%q", got)
	}

	id1 := SubfolderDanteID("bind_1", "folder_a")
	id2 := SubfolderDanteID("bind_1", "folder_a")
	id3 := SubfolderDanteID("bind_1", "folder_b")
	if id1 != id2 || id1 == id3 {
		t.Fatalf("expected deterministic distinct subfolder UUIDs, got %s %s %s", id1, id2, id3)
	}
}

func TestMapGoogleHTTPErrorClassification(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{
			name:   "401 revokes connection",
			status: 401,
			body:   `{"error":{"code":401,"errors":[{"reason":"authError"}]}}`,
			want:   ErrProviderRevoked,
		},
		{
			name:   "403 insufficientFilePermissions is read-only not revoked",
			status: 403,
			body:   `{"error":{"code":403,"errors":[{"reason":"insufficientFilePermissions"}]}}`,
			want:   ErrReadOnly,
		},
		{
			name:   "403 cannotModifyContentRestriction is read-only",
			status: 403,
			body:   `{"error":{"code":403,"errors":[{"reason":"cannotModifyContentRestriction"}]}}`,
			want:   ErrReadOnly,
		},
		{
			name:   "403 exportSizeLimitExceeded is invalid not revoked",
			status: 403,
			body:   `{"error":{"code":403,"errors":[{"reason":"exportSizeLimitExceeded"}]}}`,
			want:   ErrInvalid,
		},
		{
			name:   "403 insufficientPermissions requires reconnect",
			status: 403,
			body:   `{"error":{"code":403,"errors":[{"reason":"insufficientPermissions"}]}}`,
			want:   ErrProviderRevoked,
		},
		{
			name:   "403 userRateLimitExceeded is rate limited",
			status: 403,
			body:   `{"error":{"code":403,"errors":[{"reason":"userRateLimitExceeded"}]}}`,
			want:   ErrRateLimited,
		},
		{
			name:   "403 unknown reason defaults to forbidden without bricking connection",
			status: 403,
			body:   `{"error":{"code":403,"message":"forbidden on file"}}`,
			want:   ErrForbidden,
		},
		{
			name:   "410 marks change token expired",
			status: 410,
			body:   `{"error":{"code":410,"message":"token expired"}}`,
			want:   ErrChangeTokenExpired,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := mapGoogleHTTPError(tc.status, []byte(tc.body))
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want errors.Is(%v)", err, tc.want)
			}
		})
	}
}

func TestNewServiceFromEnvironmentValidation(t *testing.T) {
	clearDocSyncEnv := func(t *testing.T) {
		for _, k := range []string{
			"PLATFORM_DOCSYNC_URL",
			"PLATFORM_DOCSYNC_ENCRYPTION_KEY",
			"PLATFORM_DOCSYNC_ENCRYPTION_PREVIOUS_KEY",
			"PLATFORM_DOCSYNC_AWS_KMS_KEY_ID",
			"PLATFORM_CAPTURE_AWS_KMS_KEY_ID",
			"NOTION_CLIENT_ID",
			"NOTION_CLIENT_SECRET",
			"GOOGLE_DRIVE_CLIENT_ID",
			"GOOGLE_DRIVE_CLIENT_SECRET",
		} {
			t.Setenv(k, "")
		}
	}

	t.Run("returns nil service when disabled", func(t *testing.T) {
		clearDocSyncEnv(t)
		svc, err := NewServiceFromEnvironment(nil, nil, nil)
		if err != nil || svc != nil {
			t.Fatalf("expected (nil, nil) when unconfigured, got svc=%v err=%v", svc, err)
		}
	})

	t.Run("does not activate when only capture KMS key is configured", func(t *testing.T) {
		clearDocSyncEnv(t)
		t.Setenv("PLATFORM_CAPTURE_AWS_KMS_KEY_ID", "arn:aws:kms:us-east-1:123456789012:key/capture-only")
		t.Setenv("AWS_REGION", "us-east-1")
		t.Setenv("AWS_ACCESS_KEY_ID", "AKIAEXAMPLE")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
		svc, err := NewServiceFromEnvironment(nil, nil, nil)
		if err != nil || svc != nil {
			t.Fatalf("expected (nil, nil) when only capture KMS key is set, got svc=%v err=%v", svc, err)
		}
	})

	t.Run("rejects malformed PLATFORM_DOCSYNC_URL", func(t *testing.T) {
		for _, bad := range []string{
			"http://dante-sync.playbookmedia.io",
			"https://dante-sync.playbookmedia.io/subpath",
			"https://user:pass@dante-sync.playbookmedia.io",
			"https://dante-sync.playbookmedia.io?foo=bar",
		} {
			clearDocSyncEnv(t)
			t.Setenv("PLATFORM_DOCSYNC_URL", bad)
			if svc, err := NewServiceFromEnvironment(nil, nil, nil); err == nil || svc != nil {
				t.Fatalf("expected error for PLATFORM_DOCSYNC_URL=%q, got svc=%v err=%v", bad, svc, err)
			}
		}
	})

	t.Run("accepts loopback HTTP for local development and valid local key", func(t *testing.T) {
		clearDocSyncEnv(t)
		rawKey := make([]byte, 32)
		_, _ = rand.Read(rawKey)
		t.Setenv("PLATFORM_DOCSYNC_URL", "http://127.0.0.1:3000")
		t.Setenv("PLATFORM_DOCSYNC_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(rawKey))
		svc, err := NewServiceFromEnvironment(nil, nil, nil)
		if err != nil || svc == nil {
			t.Fatalf("expected valid service, got svc=%v err=%v", svc, err)
		}
	})
}
