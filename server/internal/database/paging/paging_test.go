package paging

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
)

func TestCodecRoundTripTypes(t *testing.T) {
	codec, err := NewCodec([]byte("test-signing-secret-material-32bytes"))
	if err != nil {
		t.Fatalf("NewCodec failed: %v", err)
	}

	loc := time.FixedZone("EST", -5*3600)
	ts := time.Date(2026, 4, 15, 10, 20, 30, 123456789, loc)

	tests := []struct {
		name      string
		sortField string
		sortDir   Direction
		key       CursorKey
		check     func(t *testing.T, got CursorKey)
	}{
		{
			name:      "time key normalized to UTC with nanosecond precision",
			sortField: "createdAt",
			sortDir:   Desc,
			key:       NewTimeKey(ts, "cly1234567890abcdefghijkl"),
			check: func(t *testing.T, got CursorKey) {
				if got.Kind != KindTime {
					t.Fatalf("expected KindTime, got %q", got.Kind)
				}
				if !got.Time.Equal(ts.UTC()) || got.Time.Location() != time.UTC {
					t.Fatalf("expected %v UTC, got %v (%v)", ts.UTC(), got.Time, got.Time.Location())
				}
				if got.ID != "cly1234567890abcdefghijkl" {
					t.Fatalf("unexpected id: %q", got.ID)
				}
			},
		},
		{
			name:      "string key with unicode and punctuation",
			sortField: "name",
			sortDir:   Asc,
			key:       NewStringKey("Launch v2.0 — café & co.", "550e8400-e29b-41d4-a716-446655440000"),
			check: func(t *testing.T, got CursorKey) {
				if got.Kind != KindString || got.String != "Launch v2.0 — café & co." {
					t.Fatalf("unexpected string key: %+v", got)
				}
				if got.ID != "550e8400-e29b-41d4-a716-446655440000" {
					t.Fatalf("unexpected id: %q", got.ID)
				}
			},
		},
		{
			name:      "empty string sort value",
			sortField: "title",
			sortDir:   Asc,
			key:       NewStringKey("", "cly0000000000000000000001"),
			check: func(t *testing.T, got CursorKey) {
				if got.Kind != KindString || got.String != "" {
					t.Fatalf("unexpected empty string key: %+v", got)
				}
			},
		},
		{
			name:      "int64 MaxInt64 preserves full 64-bit precision",
			sortField: "sequence",
			sortDir:   Desc,
			key:       NewInt64Key(math.MaxInt64, "cly1234567890abcdefghijkl"),
			check: func(t *testing.T, got CursorKey) {
				if got.Kind != KindInt64 || got.Int64 != math.MaxInt64 {
					t.Fatalf("expected MaxInt64 (%d), got %+v", int64(math.MaxInt64), got)
				}
			},
		},
		{
			name:      "int64 MinInt64 preserves negative 64-bit precision",
			sortField: "delta",
			sortDir:   Asc,
			key:       NewInt64Key(math.MinInt64, "cly1234567890abcdefghijkl"),
			check: func(t *testing.T, got CursorKey) {
				if got.Kind != KindInt64 || got.Int64 != math.MinInt64 {
					t.Fatalf("expected MinInt64 (%d), got %+v", int64(math.MinInt64), got)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tok, err := codec.Encode(tc.sortField, tc.sortDir, tc.key)
			if err != nil {
				t.Fatalf("Encode failed: %v", err)
			}
			if !strings.HasPrefix(tok, CursorPrefixV1) {
				t.Fatalf("expected token to start with %q, got %q", CursorPrefixV1, tok)
			}
			parts := strings.Split(tok, ".")
			if len(parts) != 3 {
				t.Fatalf("expected 3 dot-separated parts, got %d (%q)", len(parts), tok)
			}

			got, err := codec.Decode(tok, tc.sortField, tc.sortDir)
			if err != nil {
				t.Fatalf("Decode failed: %v", err)
			}
			if got.Version != CursorVersionV1 || got.SortField != tc.sortField || got.SortDir != tc.sortDir || got.Legacy {
				t.Fatalf("unexpected decoded metadata: %+v", got)
			}
			tc.check(t, got.Key)
		})
	}
}

func TestNewCodecAndEnvDerivation(t *testing.T) {
	if _, err := NewCodec(nil); err == nil {
		t.Fatal("expected error for nil secret")
	}
	if _, err := NewCodec([]byte{}); err == nil {
		t.Fatal("expected error for empty secret")
	}

	t.Setenv(EnvCursorSecret, "")
	fallbackA := DefaultCodecFromEnv()
	fallbackB := DefaultCodecFromEnv()
	key := NewInt64Key(42, "cly1234567890abcdefghijkl")
	tokA, err := fallbackA.Encode("seq", Desc, key)
	if err != nil {
		t.Fatalf("Encode failed: %v", err)
	}
	if _, err := fallbackB.Decode(tokA, "seq", Desc); err != nil {
		t.Fatalf("fallback codec should be deterministic across calls: %v", err)
	}

	t.Setenv(EnvCursorSecret, "prod-token-value-1234567890abcdef")
	envCodec := DefaultCodecFromEnv()
	if _, err := envCodec.Decode(tokA, "seq", Desc); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("expected ErrInvalidCursor when secret changes, got %v", err)
	}
	tokEnv, err := envCodec.Encode("seq", Desc, key)
	if err != nil {
		t.Fatalf("envCodec.Encode failed: %v", err)
	}
	if _, err := envCodec.Decode(tokEnv, "seq", Desc); err != nil {
		t.Fatalf("envCodec.Decode failed: %v", err)
	}
}

func TestCodecTamperDetection(t *testing.T) {
	codec, err := NewCodec([]byte("secret-one"))
	if err != nil {
		t.Fatalf("NewCodec failed: %v", err)
	}
	otherCodec, err := NewCodec([]byte("secret-two"))
	if err != nil {
		t.Fatalf("NewCodec failed: %v", err)
	}

	ts := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	validToken, err := codec.Encode("createdAt", Desc, NewTimeKey(ts, "cly1234567890abcdefghijkl"))
	if err != nil {
		t.Fatalf("Encode failed: %v", err)
	}
	parts := strings.Split(validToken, ".")

	// Flip a character in the payload.
	tamperedPayloadBytes := []byte(parts[1])
	if tamperedPayloadBytes[0] == 'A' {
		tamperedPayloadBytes[0] = 'B'
	} else {
		tamperedPayloadBytes[0] = 'A'
	}
	tamperedPayload := parts[0] + "." + string(tamperedPayloadBytes) + "." + parts[2]

	// Flip a character in the signature.
	tamperedSigBytes := []byte(parts[2])
	if tamperedSigBytes[0] == 'A' {
		tamperedSigBytes[0] = 'B'
	} else {
		tamperedSigBytes[0] = 'A'
	}
	tamperedSig := parts[0] + "." + parts[1] + "." + string(tamperedSigBytes)

	// Craft a token with valid HMAC over a v2 JSON payload.
	v2Raw, _ := json.Marshal(cursorPayload{
		V:  2,
		F:  "createdAt",
		D:  Desc,
		K:  cursorWireValue{T: KindInt64, V: "1"},
		ID: "cly1234567890abcdefghijkl",
	})
	v2Enc := base64.RawURLEncoding.EncodeToString(v2Raw)
	v2Mac := hmac.New(sha256.New, codec.key)
	_, _ = v2Mac.Write([]byte("v1." + v2Enc))
	signedV2Payload := "v1." + v2Enc + "." + base64.RawURLEncoding.EncodeToString(v2Mac.Sum(nil))

	// Craft a token with unknown JSON field signed with valid key.
	unknownJSON := `{"v":1,"f":"createdAt","d":"desc","k":{"t":"int64","v":"1"},"id":"cly1234567890abcdefghijkl","extra":true}`
	unknownEnc := base64.RawURLEncoding.EncodeToString([]byte(unknownJSON))
	unknownMac := hmac.New(sha256.New, codec.key)
	_, _ = unknownMac.Write([]byte("v1." + unknownEnc))
	signedUnknownField := "v1." + unknownEnc + "." + base64.RawURLEncoding.EncodeToString(unknownMac.Sum(nil))

	cases := []struct {
		name          string
		token         string
		expectedField string
		expectedDir   Direction
		useCodec      *Codec
	}{
		{"empty token", "", "createdAt", Desc, codec},
		{"tampered payload", tamperedPayload, "createdAt", Desc, codec},
		{"tampered signature", tamperedSig, "createdAt", Desc, codec},
		{"truncated signature", parts[0] + "." + parts[1] + "." + parts[2][:10], "createdAt", Desc, codec},
		{"wrong key", validToken, "createdAt", Desc, otherCodec},
		{"unsupported prefix v2", "v2." + parts[1] + "." + parts[2], "createdAt", Desc, codec},
		{"signed unsupported payload version 2", signedV2Payload, "createdAt", Desc, codec},
		{"signed unknown JSON field", signedUnknownField, "createdAt", Desc, codec},
		{"mismatched sortField", validToken, "updatedAt", Desc, codec},
		{"mismatched sortDir", validToken, "createdAt", Asc, codec},
		{"extra segment", validToken + ".extra", "createdAt", Desc, codec},
		{"oversized token", "v1." + strings.Repeat("a", maxCursorTokenBytes+10) + "." + parts[2], "createdAt", Desc, codec},
		{"missing expectedField", validToken, "", Desc, codec},
		{"invalid expectedDir", validToken, "createdAt", Direction("sideways"), codec},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.useCodec.Decode(tc.token, tc.expectedField, tc.expectedDir)
			if !errors.Is(err, ErrInvalidCursor) {
				t.Fatalf("expected ErrInvalidCursor, got %v", err)
			}
		})
	}
}

func TestDecodeOrResolveLegacyAndForgedV1(t *testing.T) {
	codec, err := NewCodec([]byte("legacy-compat-secret"))
	if err != nil {
		t.Fatalf("NewCodec failed: %v", err)
	}

	ts := time.Date(2026, 7, 1, 8, 30, 0, 0, time.UTC)
	validV1, err := codec.Encode("createdAt", Desc, NewTimeKey(ts, "cly1234567890abcdefghijkl"))
	if err != nil {
		t.Fatalf("Encode failed: %v", err)
	}

	t.Run("valid v1 token skips legacy resolver", func(t *testing.T) {
		called := false
		cur, err := codec.DecodeOrResolve(validV1, "createdAt", Desc, func(id string) (CursorKey, error) {
			called = true
			return CursorKey{}, errors.New("should not be called")
		})
		if err != nil {
			t.Fatalf("DecodeOrResolve failed: %v", err)
		}
		if called {
			t.Fatal("legacy resolver must not be called for valid v1 cursor")
		}
		if cur.Legacy || cur.Version != CursorVersionV1 || !cur.Key.Time.Equal(ts) {
			t.Fatalf("unexpected cursor: %+v", cur)
		}
	})

	t.Run("forged v1 token NEVER falls back to legacy resolver", func(t *testing.T) {
		called := false
		forged := validV1[:len(validV1)-4] + "AAAA"
		_, err := codec.DecodeOrResolve(forged, "createdAt", Desc, func(id string) (CursorKey, error) {
			called = true
			return NewTimeKey(ts, id), nil
		})
		if !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("expected ErrInvalidCursor, got %v", err)
		}
		if called {
			t.Fatal("forged v1 token must NEVER invoke legacy resolver")
		}
	})

	t.Run("unsupported v2 token NEVER falls back to legacy resolver", func(t *testing.T) {
		called := false
		_, err := codec.DecodeOrResolve("v2.abc.def", "createdAt", Desc, func(id string) (CursorKey, error) {
			called = true
			return NewTimeKey(ts, id), nil
		})
		if !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("expected ErrInvalidCursor, got %v", err)
		}
		if called {
			t.Fatal("v2 token must NEVER invoke legacy resolver")
		}
	})

	t.Run("legacy CUID resolves via callback", func(t *testing.T) {
		legacyCUID := "cly1234567890abcdefghijkl"
		var resolvedID string
		cur, err := codec.DecodeOrResolve(legacyCUID, "createdAt", Desc, func(id string) (CursorKey, error) {
			resolvedID = id
			return NewTimeKey(ts, id), nil
		})
		if err != nil {
			t.Fatalf("DecodeOrResolve failed: %v", err)
		}
		if resolvedID != legacyCUID || !cur.Legacy || cur.Version != 0 || cur.Key.ID != legacyCUID {
			t.Fatalf("unexpected legacy cursor: %+v", cur)
		}
	})

	t.Run("legacy UUID resolves via callback", func(t *testing.T) {
		legacyUUID := "550e8400-e29b-41d4-a716-446655440000"
		cur, err := codec.DecodeOrResolve(legacyUUID, "createdAt", Desc, func(id string) (CursorKey, error) {
			return NewTimeKey(ts, id), nil
		})
		if err != nil {
			t.Fatalf("DecodeOrResolve failed: %v", err)
		}
		if !cur.Legacy || cur.Key.ID != legacyUUID {
			t.Fatalf("unexpected legacy UUID cursor: %+v", cur)
		}
	})

	t.Run("non-CUID/UUID garbage rejected without calling resolver", func(t *testing.T) {
		called := false
		for _, bad := range []string{"not-an-id", "'; DROP TABLE users;--", "short", "v1.", "12345"} {
			_, err := codec.DecodeOrResolve(bad, "createdAt", Desc, func(id string) (CursorKey, error) {
				called = true
				return NewTimeKey(ts, id), nil
			})
			if !errors.Is(err, ErrInvalidCursor) {
				t.Fatalf("input %q: expected ErrInvalidCursor, got %v", bad, err)
			}
		}
		if called {
			t.Fatal("resolver must not be called for non-legacy IDs")
		}
	})

	t.Run("legacy resolver error propagates", func(t *testing.T) {
		errNotFound := errors.New("row not found")
		_, err := codec.DecodeOrResolve("cly1234567890abcdefghijkl", "createdAt", Desc, func(id string) (CursorKey, error) {
			return CursorKey{}, errNotFound
		})
		if !errors.Is(err, errNotFound) {
			t.Fatalf("expected resolver error, got %v", err)
		}
	})

	t.Run("mismatched sortField v1 token NEVER falls back to legacy resolver", func(t *testing.T) {
		called := false
		_, err := codec.DecodeOrResolve(validV1, "updatedAt", Desc, func(id string) (CursorKey, error) {
			called = true
			return NewTimeKey(ts, id), nil
		})
		if !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("expected ErrInvalidCursor, got %v", err)
		}
		if called {
			t.Fatal("mismatched v1 token must NEVER invoke legacy resolver")
		}
	})

	t.Run("nil resolver rejects legacy ID", func(t *testing.T) {
		_, err := codec.DecodeOrResolve("cly1234567890abcdefghijkl", "createdAt", Desc, nil)
		if !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("expected ErrInvalidCursor, got %v", err)
		}
	})
}

func TestPageRequestNormalize(t *testing.T) {
	t.Run("applies defaults", func(t *testing.T) {
		norm, err := (PageRequest{}).Normalize()
		if err != nil {
			t.Fatalf("Normalize failed: %v", err)
		}
		if norm.Limit != DefaultPageLimit || norm.DefaultLimit != DefaultPageLimit || norm.MaxLimit != MaxPageLimit || norm.SortDir != Desc {
			t.Fatalf("unexpected normalized defaults: %+v", norm)
		}
		if norm.FetchLimit() != DefaultPageLimit+1 {
			t.Fatalf("expected FetchLimit %d, got %d", DefaultPageLimit+1, norm.FetchLimit())
		}
		if norm.HasCursor() || norm.IsBackward() || norm.CursorToken() != "" {
			t.Fatalf("expected no cursor flags on default request: %+v", norm)
		}
		fwd := PageRequest{After: "tokA"}
		if !fwd.HasCursor() || fwd.IsBackward() || fwd.CursorToken() != "tokA" {
			t.Fatalf("unexpected forward cursor helpers: %+v", fwd)
		}
		bwd := PageRequest{Before: "tokB"}
		if !bwd.HasCursor() || !bwd.IsBackward() || bwd.CursorToken() != "tokB" {
			t.Fatalf("unexpected backward cursor helpers: %+v", bwd)
		}
	})

	t.Run("clamps implicit default to custom max limit", func(t *testing.T) {
		norm, err := (PageRequest{MaxLimit: 10}).Normalize()
		if err != nil {
			t.Fatalf("Normalize failed: %v", err)
		}
		if norm.Limit != 10 || norm.DefaultLimit != 10 || norm.MaxLimit != 10 {
			t.Fatalf("unexpected normalized request: %+v", norm)
		}
	})

	invalidCases := []struct {
		name    string
		req     PageRequest
		wantErr error
	}{
		{"negative limit", PageRequest{Limit: -1}, ErrInvalidPageRequest},
		{"limit exceeds default max", PageRequest{Limit: 101}, ErrInvalidPageRequest},
		{"limit exceeds custom max", PageRequest{Limit: 20, MaxLimit: 15}, ErrInvalidPageRequest},
		{"default exceeds max", PageRequest{DefaultLimit: 50, MaxLimit: 25}, ErrInvalidPageRequest},
		{"negative max", PageRequest{MaxLimit: -5}, ErrInvalidPageRequest},
		{"negative default", PageRequest{DefaultLimit: -5}, ErrInvalidPageRequest},
		{"both after and before", PageRequest{After: "a", Before: "b"}, ErrInvalidPageRequest},
		{"whitespace after", PageRequest{After: "   "}, ErrInvalidCursor},
		{"whitespace before", PageRequest{Before: "\t"}, ErrInvalidCursor},
		{"negative offset", PageRequest{Offset: -1}, ErrInvalidPageRequest},
		{"offset with after", PageRequest{Offset: 10, After: "a"}, ErrInvalidPageRequest},
		{"offset with before", PageRequest{Offset: 10, Before: "b"}, ErrInvalidPageRequest},
		{"invalid sort dir", PageRequest{SortDir: Direction("random")}, ErrInvalidPageRequest},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.req.Validate(); !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected %v, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestKeysetPredicateAndOrderBySQL(t *testing.T) {
	ts := time.Date(2026, 8, 10, 14, 0, 0, 0, time.UTC)
	key := NewTimeKey(ts, "cly1234567890abcdefghijkl")

	cases := []struct {
		name     string
		sortCol  string
		idCol    string
		dir      Direction
		backward bool
		wantSQL  string
		wantArgs []any
	}{
		{
			name:     "DESC forward",
			sortCol:  "createdAt",
			idCol:    "id",
			dir:      Desc,
			backward: false,
			wantSQL:  `SELECT "campaigns"."id" FROM "campaigns" WHERE ("campaigns"."createdAt", "campaigns"."id") < ($1, $2) ORDER BY "campaigns"."createdAt" DESC, "campaigns"."id" DESC`,
			wantArgs: []any{ts, "cly1234567890abcdefghijkl"},
		},
		{
			name:     "DESC backward inverts operator and order",
			sortCol:  "createdAt",
			idCol:    "id",
			dir:      Desc,
			backward: true,
			wantSQL:  `SELECT "campaigns"."id" FROM "campaigns" WHERE ("campaigns"."createdAt", "campaigns"."id") > ($1, $2) ORDER BY "campaigns"."createdAt" ASC, "campaigns"."id" ASC`,
			wantArgs: []any{ts, "cly1234567890abcdefghijkl"},
		},
		{
			name:     "ASC forward",
			sortCol:  "createdAt",
			idCol:    "id",
			dir:      Asc,
			backward: false,
			wantSQL:  `SELECT "campaigns"."id" FROM "campaigns" WHERE ("campaigns"."createdAt", "campaigns"."id") > ($1, $2) ORDER BY "campaigns"."createdAt" ASC, "campaigns"."id" ASC`,
			wantArgs: []any{ts, "cly1234567890abcdefghijkl"},
		},
		{
			name:     "ASC backward inverts operator and order",
			sortCol:  "createdAt",
			idCol:    "id",
			dir:      Asc,
			backward: true,
			wantSQL:  `SELECT "campaigns"."id" FROM "campaigns" WHERE ("campaigns"."createdAt", "campaigns"."id") < ($1, $2) ORDER BY "campaigns"."createdAt" DESC, "campaigns"."id" DESC`,
			wantArgs: []any{ts, "cly1234567890abcdefghijkl"},
		},
		{
			name:     "single column when sortCol equals idCol",
			sortCol:  "id",
			idCol:    "id",
			dir:      Desc,
			backward: false,
			wantSQL:  `SELECT "campaigns"."id" FROM "campaigns" WHERE "campaigns"."id" < $1 ORDER BY "campaigns"."id" DESC`,
			wantArgs: []any{ts},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tbl := entsql.Table("campaigns")
			sel := entsql.Dialect(dialect.Postgres).Select(tbl.C("id")).From(tbl)
			KeysetPredicate(tc.sortCol, tc.idCol, tc.dir, key, tc.backward)(sel)
			OrderBy(tc.sortCol, tc.idCol, tc.dir, tc.backward)(sel)
			if err := sel.Err(); err != nil {
				t.Fatalf("unexpected selector error: %v", err)
			}
			q, args := sel.Query()
			if q != tc.wantSQL {
				t.Fatalf("SQL mismatch:\n got: %s\nwant: %s", q, tc.wantSQL)
			}
			if len(args) != len(tc.wantArgs) {
				t.Fatalf("args len mismatch: got %d (%v), want %d (%v)", len(args), args, len(tc.wantArgs), tc.wantArgs)
			}
			for i := range args {
				if args[i] != tc.wantArgs[i] {
					t.Fatalf("arg[%d] mismatch: got %#v, want %#v", i, args[i], tc.wantArgs[i])
				}
			}
		})
	}

	t.Run("rejects unsafe column identifier", func(t *testing.T) {
		tbl := entsql.Table("campaigns")
		sel := entsql.Dialect(dialect.Postgres).Select(tbl.C("id")).From(tbl)
		KeysetPredicate("createdAt; DROP TABLE campaigns--", "id", Desc, key, false)(sel)
		if sel.Err() == nil || !strings.Contains(sel.Err().Error(), ErrInvalidPageRequest.Error()) {
			t.Fatalf("expected error containing %q, got %v", ErrInvalidPageRequest.Error(), sel.Err())
		}
	})
}

func TestBuildPageEdgeCases(t *testing.T) {
	type row struct {
		ID  string
		Seq int64
	}
	codec, err := NewCodec([]byte("build-page-test-secret"))
	if err != nil {
		t.Fatalf("NewCodec failed: %v", err)
	}
	keyFn := func(r row) CursorKey { return NewInt64Key(r.Seq, r.ID) }

	t.Run("zero items", func(t *testing.T) {
		total := 0
		page, err := BuildPage(codec, PageRequest{Limit: 3, SortField: "seq", SortDir: Desc}, nil, keyFn, &total)
		if err != nil {
			t.Fatalf("BuildPage failed: %v", err)
		}
		if page.Items == nil || len(page.Items) != 0 {
			t.Fatalf("expected non-nil empty slice, got %#v", page.Items)
		}
		if page.HasNextPage || page.HasPrevPage || page.NextCursor != nil || page.PrevCursor != nil {
			t.Fatalf("unexpected cursor flags on empty page: %+v", page)
		}
		if page.TotalCount == nil || *page.TotalCount != 0 {
			t.Fatalf("unexpected total count: %+v", page.TotalCount)
		}
	})

	t.Run("exact limit without extra row", func(t *testing.T) {
		rows := []row{{ID: "id3", Seq: 3}, {ID: "id2", Seq: 2}, {ID: "id1", Seq: 1}}
		page, err := BuildPage(codec, PageRequest{Limit: 3, SortField: "seq", SortDir: Desc}, rows, keyFn, nil)
		if err != nil {
			t.Fatalf("BuildPage failed: %v", err)
		}
		if len(page.Items) != 3 || page.HasNextPage || page.HasPrevPage || page.NextCursor != nil || page.PrevCursor != nil {
			t.Fatalf("unexpected exact-limit page: %+v", page)
		}
	})

	t.Run("limit plus 1 forward page", func(t *testing.T) {
		rows := []row{{ID: "id4", Seq: 4}, {ID: "id3", Seq: 3}, {ID: "id2", Seq: 2}, {ID: "id1", Seq: 1}}
		page, err := BuildPage(codec, PageRequest{Limit: 3, SortField: "seq", SortDir: Desc}, rows, keyFn, nil)
		if err != nil {
			t.Fatalf("BuildPage failed: %v", err)
		}
		if len(page.Items) != 3 || !page.HasNextPage || page.HasPrevPage || page.NextCursor == nil || page.PrevCursor != nil {
			t.Fatalf("unexpected limit+1 page: %+v", page)
		}
		decoded, err := codec.Decode(*page.NextCursor, "seq", Desc)
		if err != nil || decoded.Key.ID != "id2" || decoded.Key.Int64 != 2 {
			t.Fatalf("unexpected NextCursor decode: cur=%+v err=%v", decoded, err)
		}
	})

	t.Run("forward middle page sets both PrevCursor and NextCursor", func(t *testing.T) {
		afterTok, _ := codec.Encode("seq", Desc, NewInt64Key(10, "id10"))
		rows := []row{{ID: "id9", Seq: 9}, {ID: "id8", Seq: 8}, {ID: "id7", Seq: 7}}
		page, err := BuildPage(codec, PageRequest{Limit: 2, After: afterTok, SortField: "seq", SortDir: Desc}, rows, keyFn, nil)
		if err != nil {
			t.Fatalf("BuildPage failed: %v", err)
		}
		if len(page.Items) != 2 || !page.HasNextPage || !page.HasPrevPage || page.NextCursor == nil || page.PrevCursor == nil {
			t.Fatalf("unexpected middle page: %+v", page)
		}
		prev, err := codec.Decode(*page.PrevCursor, "seq", Desc)
		if err != nil || prev.Key.ID != "id9" {
			t.Fatalf("unexpected PrevCursor: %+v err=%v", prev, err)
		}
		next, err := codec.Decode(*page.NextCursor, "seq", Desc)
		if err != nil || next.Key.ID != "id8" {
			t.Fatalf("unexpected NextCursor: %+v err=%v", next, err)
		}
	})

	t.Run("backward page reverses into logical order without mutating input", func(t *testing.T) {
		beforeTok, _ := codec.Encode("seq", Desc, NewInt64Key(5, "id5"))
		// DB query ran ASC for DESC+backward: [6, 7, 8, 9] (limit=3 + 1 extra)
		fetched := []row{{ID: "id6", Seq: 6}, {ID: "id7", Seq: 7}, {ID: "id8", Seq: 8}, {ID: "id9", Seq: 9}}
		page, err := BuildPage(codec, PageRequest{Limit: 3, Before: beforeTok, SortField: "seq", SortDir: Desc}, fetched, keyFn, nil)
		if err != nil {
			t.Fatalf("BuildPage failed: %v", err)
		}
		// Input slice must remain untouched.
		if fetched[0].ID != "id6" || fetched[2].ID != "id8" {
			t.Fatalf("BuildPage mutated caller slice: %+v", fetched)
		}
		// Logical DESC order should be [8, 7, 6].
		if len(page.Items) != 3 || page.Items[0].ID != "id8" || page.Items[1].ID != "id7" || page.Items[2].ID != "id6" {
			t.Fatalf("unexpected reversed items: %+v", page.Items)
		}
		if !page.HasPrevPage || !page.HasNextPage || page.PrevCursor == nil || page.NextCursor == nil {
			t.Fatalf("unexpected backward page flags: %+v", page)
		}
		prev, err := codec.Decode(*page.PrevCursor, "seq", Desc)
		if err != nil || prev.Key.ID != "id8" {
			t.Fatalf("unexpected PrevCursor: %+v err=%v", prev, err)
		}
		next, err := codec.Decode(*page.NextCursor, "seq", Desc)
		if err != nil || next.Key.ID != "id6" {
			t.Fatalf("unexpected NextCursor: %+v err=%v", next, err)
		}
	})

	t.Run("backward page reaching start has HasPrevPage=false", func(t *testing.T) {
		beforeTok, _ := codec.Encode("seq", Desc, NewInt64Key(7, "id7"))
		// Only 2 rows precede id7, fetched in ASC order: [8, 9]
		fetched := []row{{ID: "id8", Seq: 8}, {ID: "id9", Seq: 9}}
		page, err := BuildPage(codec, PageRequest{Limit: 3, Before: beforeTok, SortField: "seq", SortDir: Desc}, fetched, keyFn, nil)
		if err != nil {
			t.Fatalf("BuildPage failed: %v", err)
		}
		if len(page.Items) != 2 || page.Items[0].ID != "id9" || page.Items[1].ID != "id8" {
			t.Fatalf("unexpected items: %+v", page.Items)
		}
		if page.HasPrevPage || page.PrevCursor != nil || !page.HasNextPage || page.NextCursor == nil {
			t.Fatalf("unexpected boundary flags: %+v", page)
		}
	})
}

func TestBoundedOffset(t *testing.T) {
	if got, err := ValidateOffset(0, 0); err != nil || got != 0 {
		t.Fatalf("expected 0, got %d err=%v", got, err)
	}
	if got, err := ValidateOffset(50, 100); err != nil || got != 50 {
		t.Fatalf("expected 50, got %d err=%v", got, err)
	}
	if _, err := ValidateOffset(-1, 100); !errors.Is(err, ErrInvalidPageRequest) {
		t.Fatalf("expected ErrInvalidPageRequest for negative offset, got %v", err)
	}
	if _, err := ValidateOffset(101, 100); !errors.Is(err, ErrInvalidPageRequest) {
		t.Fatalf("expected ErrInvalidPageRequest for offset > max, got %v", err)
	}

	tbl := entsql.Table("assistant_threads")
	sel := entsql.Dialect(dialect.Postgres).Select(tbl.C("id")).From(tbl)
	ApplyOffset(20, 40, 500)(sel)
	if err := sel.Err(); err != nil {
		t.Fatalf("unexpected selector error: %v", err)
	}
	q, args := sel.Query()
	want := `SELECT "assistant_threads"."id" FROM "assistant_threads" LIMIT 20 OFFSET 40`
	if q != want || len(args) != 0 {
		t.Fatalf("SQL mismatch:\n got: %s (%v)\nwant: %s", q, args, want)
	}

	selErr := entsql.Dialect(dialect.Postgres).Select(tbl.C("id")).From(tbl)
	ApplyOffset(20, 600, 500)(selErr)
	if selErr.Err() == nil || !strings.Contains(selErr.Err().Error(), ErrInvalidPageRequest.Error()) {
		t.Fatalf("expected error containing %q for excessive offset, got %v", ErrInvalidPageRequest.Error(), selErr.Err())
	}
}
