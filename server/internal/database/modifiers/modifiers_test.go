package modifiers

import (
	"reflect"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
)

func newPGSelector(table string, cols ...string) *entsql.Selector {
	tbl := entsql.Table(table)
	sel := entsql.Dialect(dialect.Postgres).Select().From(tbl)
	if len(cols) > 0 {
		qualified := make([]string, len(cols))
		for i, c := range cols {
			qualified[i] = tbl.C(c)
		}
		sel.Select(qualified...)
	}
	return sel
}

func TestRowLockModifiers(t *testing.T) {
	cases := []struct {
		name    string
		mod     func(*entsql.Selector)
		wantSQL string
	}{
		{
			name:    "ForNoKeyUpdate default",
			mod:     ForNoKeyUpdate(),
			wantSQL: `SELECT "scheduled_posts"."id" FROM "scheduled_posts" FOR NO KEY UPDATE`,
		},
		{
			name:    "ForNoKeyUpdate with SkipLocked and table",
			mod:     ForNoKeyUpdate(entsql.WithLockTables("scheduled_posts"), entsql.WithLockAction(entsql.SkipLocked)),
			wantSQL: `SELECT "scheduled_posts"."id" FROM "scheduled_posts" FOR NO KEY UPDATE OF "scheduled_posts" SKIP LOCKED`,
		},
		{
			name:    "ForKeyShare default",
			mod:     ForKeyShare(),
			wantSQL: `SELECT "scheduled_posts"."id" FROM "scheduled_posts" FOR KEY SHARE`,
		},
		{
			name:    "ForKeyShare with NoWait",
			mod:     ForKeyShare(entsql.WithLockAction(entsql.NoWait)),
			wantSQL: `SELECT "scheduled_posts"."id" FROM "scheduled_posts" FOR KEY SHARE NOWAIT`,
		},
		{
			name:    "ForUpdateSkipLocked",
			mod:     ForUpdateSkipLocked(),
			wantSQL: `SELECT "scheduled_posts"."id" FROM "scheduled_posts" FOR UPDATE SKIP LOCKED`,
		},
		{
			name:    "ForUpdateNoWait",
			mod:     ForUpdateNoWait(),
			wantSQL: `SELECT "scheduled_posts"."id" FROM "scheduled_posts" FOR UPDATE NOWAIT`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sel := newPGSelector("scheduled_posts", "id")
			tc.mod(sel)
			if err := sel.Err(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			q, args := sel.Query()
			if q != tc.wantSQL {
				t.Fatalf("SQL mismatch:\n got: %s\nwant: %s", q, tc.wantSQL)
			}
			if len(args) != 0 {
				t.Fatalf("expected 0 args, got %v", args)
			}
		})
	}
}

func TestDistinctOn(t *testing.T) {
	t.Run("single column preserves multiple selected columns and clears Distinct flag", func(t *testing.T) {
		sel := newPGSelector("platform_evidence_clearance", "id", "evidenceVersionId", "createdAt")
		sel.Distinct() // ensure DistinctOn clears bare DISTINCT
		DistinctOn("evidenceVersionId")(sel)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, args := sel.Query()
		want := `SELECT DISTINCT ON ("platform_evidence_clearance"."evidenceVersionId") "platform_evidence_clearance"."id", "platform_evidence_clearance"."evidenceVersionId", "platform_evidence_clearance"."createdAt" FROM "platform_evidence_clearance"`
		if q != want || len(args) != 0 {
			t.Fatalf("SQL mismatch:\n got: %s (%v)\nwant: %s", q, args, want)
		}
	})

	t.Run("multiple columns with single selected column", func(t *testing.T) {
		sel := newPGSelector("platform_evidence_clearance", "id")
		DistinctOn("organizationId", "evidenceVersionId")(sel)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, _ := sel.Query()
		want := `SELECT DISTINCT ON ("platform_evidence_clearance"."organizationId", "platform_evidence_clearance"."evidenceVersionId") "platform_evidence_clearance"."id" FROM "platform_evidence_clearance"`
		if q != want {
			t.Fatalf("SQL mismatch:\n got: %s\nwant: %s", q, want)
		}
	})

	t.Run("no explicit selected columns falls back to star", func(t *testing.T) {
		sel := newPGSelector("platform_evidence_clearance")
		DistinctOn("evidenceVersionId")(sel)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, _ := sel.Query()
		want := `SELECT DISTINCT ON ("platform_evidence_clearance"."evidenceVersionId") * FROM "platform_evidence_clearance"`
		if q != want {
			t.Fatalf("SQL mismatch:\n got: %s\nwant: %s", q, want)
		}
	})

	t.Run("rejects empty column list and unsafe identifier", func(t *testing.T) {
		selEmpty := newPGSelector("platform_evidence_clearance", "id")
		DistinctOn()(selEmpty)
		if selEmpty.Err() == nil || !strings.Contains(selEmpty.Err().Error(), ErrInvalidIdentifier.Error()) {
			t.Fatalf("expected ErrInvalidIdentifier for empty cols, got %v", selEmpty.Err())
		}

		selBad := newPGSelector("platform_evidence_clearance", "id")
		DistinctOn("id); DROP TABLE users;--")(selBad)
		if selBad.Err() == nil || !strings.Contains(selBad.Err().Error(), ErrInvalidIdentifier.Error()) {
			t.Fatalf("expected ErrInvalidIdentifier for unsafe col, got %v", selBad.Err())
		}
	})
}

func TestOrderNulls(t *testing.T) {
	cases := []struct {
		name    string
		mod     func(*entsql.Selector)
		wantSQL string
	}{
		{
			name:    "OrderNullsLast ASC",
			mod:     OrderNullsLast("publishedAt", false),
			wantSQL: `SELECT "campaigns"."id" FROM "campaigns" ORDER BY "campaigns"."publishedAt" ASC NULLS LAST`,
		},
		{
			name:    "OrderNullsLast DESC",
			mod:     OrderNullsLast("publishedAt", true),
			wantSQL: `SELECT "campaigns"."id" FROM "campaigns" ORDER BY "campaigns"."publishedAt" DESC NULLS LAST`,
		},
		{
			name:    "OrderNullsFirst ASC",
			mod:     OrderNullsFirst("publishedAt", false),
			wantSQL: `SELECT "campaigns"."id" FROM "campaigns" ORDER BY "campaigns"."publishedAt" ASC NULLS FIRST`,
		},
		{
			name:    "OrderNullsFirst DESC",
			mod:     OrderNullsFirst("publishedAt", true),
			wantSQL: `SELECT "campaigns"."id" FROM "campaigns" ORDER BY "campaigns"."publishedAt" DESC NULLS FIRST`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sel := newPGSelector("campaigns", "id")
			tc.mod(sel)
			if err := sel.Err(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			q, args := sel.Query()
			if q != tc.wantSQL || len(args) != 0 {
				t.Fatalf("SQL mismatch:\n got: %s (%v)\nwant: %s", q, args, tc.wantSQL)
			}
		})
	}

	t.Run("rejects unsafe column", func(t *testing.T) {
		sel := newPGSelector("campaigns", "id")
		OrderNullsLast("publishedAt DESC; --", true)(sel)
		if sel.Err() == nil || !strings.Contains(sel.Err().Error(), ErrInvalidIdentifier.Error()) {
			t.Fatalf("expected ErrInvalidIdentifier, got %v", sel.Err())
		}
	})
}

func TestWhereTextArrayAny(t *testing.T) {
	t.Run("binds []string copy with ANY($1)", func(t *testing.T) {
		input := []string{"ev_1", "ev_2"}
		sel := newPGSelector("platform_evidence_clearance", "id")
		WhereTextArrayAny("evidenceVersionId", input)(sel)
		// Mutating caller slice must not affect bound query arg.
		input[0] = "mutated"

		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, args := sel.Query()
		wantSQL := `SELECT "platform_evidence_clearance"."id" FROM "platform_evidence_clearance" WHERE "platform_evidence_clearance"."evidenceVersionId" = ANY($1)`
		if q != wantSQL {
			t.Fatalf("SQL mismatch:\n got: %s\nwant: %s", q, wantSQL)
		}
		wantArgs := []any{[]string{"ev_1", "ev_2"}}
		if !reflect.DeepEqual(args, wantArgs) {
			t.Fatalf("args mismatch: got %#v, want %#v", args, wantArgs)
		}
	})

	t.Run("nil slice becomes non-nil empty []string", func(t *testing.T) {
		sel := newPGSelector("platform_evidence_clearance", "id")
		WhereTextArrayAny("evidenceVersionId", nil)(sel)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		_, args := sel.Query()
		if len(args) != 1 {
			t.Fatalf("expected 1 arg, got %v", args)
		}
		gotSlice, ok := args[0].([]string)
		if !ok || gotSlice == nil || len(gotSlice) != 0 {
			t.Fatalf("expected non-nil empty []string, got %#v", args[0])
		}
	})

	t.Run("rejects unsafe column", func(t *testing.T) {
		sel := newPGSelector("platform_evidence_clearance", "id")
		WhereTextArrayAny("id = 1 OR id", []string{"a"})(sel)
		if sel.Err() == nil || !strings.Contains(sel.Err().Error(), ErrInvalidIdentifier.Error()) {
			t.Fatalf("expected ErrInvalidIdentifier, got %v", sel.Err())
		}
	})
}

func TestJSONBModifiers(t *testing.T) {
	t.Run("WhereJSONBContains root object", func(t *testing.T) {
		sel := newPGSelector("content_drafts", "id")
		WhereJSONBContains("metadata", map[string]any{"channel": "linkedin"})(sel)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, args := sel.Query()
		wantSQL := `SELECT "content_drafts"."id" FROM "content_drafts" WHERE "content_drafts"."metadata" @> $1`
		if q != wantSQL {
			t.Fatalf("SQL mismatch:\n got: %s\nwant: %s", q, wantSQL)
		}
		wantArgs := []any{`{"channel":"linkedin"}`}
		if !reflect.DeepEqual(args, wantArgs) {
			t.Fatalf("args mismatch: got %#v, want %#v", args, wantArgs)
		}
	})

	t.Run("WhereJSONBContains nested path", func(t *testing.T) {
		sel := newPGSelector("content_drafts", "id")
		WhereJSONBContains("metadata", "release", "tags")(sel)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, args := sel.Query()
		wantSQL := `SELECT "content_drafts"."id" FROM "content_drafts" WHERE ("content_drafts"."metadata"->'tags')::jsonb @> $1`
		if q != wantSQL {
			t.Fatalf("SQL mismatch:\n got: %s\nwant: %s", q, wantSQL)
		}
		wantArgs := []any{`"release"`}
		if !reflect.DeepEqual(args, wantArgs) {
			t.Fatalf("args mismatch: got %#v, want %#v", args, wantArgs)
		}
	})

	t.Run("WhereJSONBHasKey", func(t *testing.T) {
		sel := newPGSelector("content_drafts", "id")
		WhereJSONBHasKey("metadata", "approval", "reviewerId")(sel)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, args := sel.Query()
		wantSQL := `SELECT "content_drafts"."id" FROM "content_drafts" WHERE "content_drafts"."metadata"->'approval'->'reviewerId' IS NOT NULL`
		if q != wantSQL || len(args) != 0 {
			t.Fatalf("SQL mismatch:\n got: %s (%v)\nwant: %s", q, args, wantSQL)
		}
	})

	t.Run("WhereJSONBPathEQ string and int", func(t *testing.T) {
		sel := newPGSelector("content_drafts", "id")
		WhereJSONBPathEQ("metadata", "approved", "review", "state")(sel)
		WhereJSONBPathEQ("metadata", 3, "review", "round")(sel)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, args := sel.Query()
		wantSQL := `SELECT "content_drafts"."id" FROM "content_drafts" WHERE "content_drafts"."metadata"->'review'->>'state' = $1 AND ("content_drafts"."metadata"->'review'->>'round')::int = $2`
		if q != wantSQL {
			t.Fatalf("SQL mismatch:\n got: %s\nwant: %s", q, wantSQL)
		}
		wantArgs := []any{"approved", 3}
		if !reflect.DeepEqual(args, wantArgs) {
			t.Fatalf("args mismatch: got %#v, want %#v", args, wantArgs)
		}
	})

	t.Run("WhereJSONBPathNEQ", func(t *testing.T) {
		sel := newPGSelector("content_drafts", "id")
		WhereJSONBPathNEQ("metadata", "archived", "state")(sel)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, args := sel.Query()
		wantSQL := `SELECT "content_drafts"."id" FROM "content_drafts" WHERE "content_drafts"."metadata"->>'state' <> $1`
		if q != wantSQL || !reflect.DeepEqual(args, []any{"archived"}) {
			t.Fatalf("SQL mismatch:\n got: %s (%v)\nwant: %s", q, args, wantSQL)
		}
	})

	t.Run("WhereJSONBPathIn non-empty and empty", func(t *testing.T) {
		sel := newPGSelector("content_drafts", "id")
		WhereJSONBPathIn("metadata", []any{"draft", "ready"}, "state")(sel)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, args := sel.Query()
		wantSQL := `SELECT "content_drafts"."id" FROM "content_drafts" WHERE "content_drafts"."metadata"->>'state' IN ($1, $2)`
		if q != wantSQL || !reflect.DeepEqual(args, []any{"draft", "ready"}) {
			t.Fatalf("SQL mismatch:\n got: %s (%v)\nwant: %s", q, args, wantSQL)
		}

		selEmpty := newPGSelector("content_drafts", "id")
		WhereJSONBPathIn("metadata", nil, "state")(selEmpty)
		if err := selEmpty.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		qEmpty, argsEmpty := selEmpty.Query()
		wantEmpty := `SELECT "content_drafts"."id" FROM "content_drafts" WHERE FALSE`
		if qEmpty != wantEmpty || len(argsEmpty) != 0 {
			t.Fatalf("SQL mismatch:\n got: %s (%v)\nwant: %s", qEmpty, argsEmpty, wantEmpty)
		}
	})

	t.Run("WhereJSONBStringContains", func(t *testing.T) {
		sel := newPGSelector("content_drafts", "id")
		WhereJSONBStringContains("metadata", "launch", "summary")(sel)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, args := sel.Query()
		wantSQL := `SELECT "content_drafts"."id" FROM "content_drafts" WHERE "content_drafts"."metadata"->>'summary' LIKE $1`
		if q != wantSQL || !reflect.DeepEqual(args, []any{"%launch%"}) {
			t.Fatalf("SQL mismatch:\n got: %s (%v)\nwant: %s", q, args, wantSQL)
		}
	})

	t.Run("WhereJSONBPathEQ supports array index path segment", func(t *testing.T) {
		sel := newPGSelector("content_drafts", "id")
		WhereJSONBPathEQ("metadata", "twitter", "channels", "[0]", "provider")(sel)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, args := sel.Query()
		wantSQL := `SELECT "content_drafts"."id" FROM "content_drafts" WHERE "content_drafts"."metadata"->'channels'->0->>'provider' = $1`
		if q != wantSQL || !reflect.DeepEqual(args, []any{"twitter"}) {
			t.Fatalf("SQL mismatch:\n got: %s (%v)\nwant: %s", q, args, wantSQL)
		}
	})

	t.Run("rejects single-quote injection in JSONB path", func(t *testing.T) {
		sel := newPGSelector("content_drafts", "id")
		WhereJSONBPathEQ("metadata", "x", "state') OR 1=1 --")(sel)
		if sel.Err() == nil || !strings.Contains(sel.Err().Error(), ErrInvalidJSONPath.Error()) {
			t.Fatalf("expected ErrInvalidJSONPath, got %v", sel.Err())
		}
	})
}

func TestAggregateHelpers(t *testing.T) {
	t.Run("CoalesceSum and CountDistinct inside GroupBy selector", func(t *testing.T) {
		sel := newPGSelector("workspace_credit_grants")
		colOrg := sel.C("organizationId")
		sumExpr := entsql.As(CoalesceSum("remaining")(sel), "remaining_total")
		distinctExpr := entsql.As(CountDistinct("grantType")(sel), "grant_types")
		sel.Select(colOrg, sumExpr, distinctExpr).GroupBy(colOrg)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, args := sel.Query()
		want := `SELECT "workspace_credit_grants"."organizationId", COALESCE(SUM("workspace_credit_grants"."remaining"), 0) AS "remaining_total", COUNT(DISTINCT "workspace_credit_grants"."grantType") AS "grant_types" FROM "workspace_credit_grants" GROUP BY "workspace_credit_grants"."organizationId"`
		if q != want || len(args) != 0 {
			t.Fatalf("SQL mismatch:\n got: %s (%v)\nwant: %s", q, args, want)
		}
	})

	t.Run("ConditionalCount static predicate", func(t *testing.T) {
		sel := newPGSelector("content_drafts")
		expr := entsql.As(ConditionalCount(`"content_drafts"."status" = 'READY'`)(sel), "ready_count")
		sel.Select(expr)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, _ := sel.Query()
		want := `SELECT COUNT(*) FILTER (WHERE "content_drafts"."status" = 'READY') AS "ready_count" FROM "content_drafts"`
		if q != want {
			t.Fatalf("SQL mismatch:\n got: %s\nwant: %s", q, want)
		}
	})

	t.Run("ConditionalCount rejects injection attempts", func(t *testing.T) {
		badPredicates := []string{
			"",
			"   ",
			`status = 'READY'; DROP TABLE content_drafts`,
			`status = 'READY' -- comment`,
			`status = 'READY' /* block */`,
			`status = 'READY`,
			`(status = 'READY'`,
			`status = 'READY')`,
			"status = 'READY\x00'",
		}
		for _, bad := range badPredicates {
			sel := newPGSelector("content_drafts")
			_ = ConditionalCount(bad)(sel)
			if sel.Err() == nil || !strings.Contains(sel.Err().Error(), ErrInvalidPredicate.Error()) {
				t.Fatalf("predicate %q: expected ErrInvalidPredicate, got %v", bad, sel.Err())
			}
		}
	})

	t.Run("ConditionalCountWhere safe typed builders and quote escaping", func(t *testing.T) {
		sel := newPGSelector("content_drafts")
		c1 := entsql.As(ConditionalCountEQ("status", "O'Brien")(sel), "escaped_count")
		c2 := entsql.As(ConditionalCountIn("status", "DRAFT", "REVIEW")(sel), "active_count")
		c3 := entsql.As(ConditionalCountBool("archived", false)(sel), "unarchived_count")
		c4 := entsql.As(ConditionalCountIsNull("deletedAt")(sel), "live_count")
		c5 := entsql.As(ConditionalCountIsNotNull("publishedAt")(sel), "published_count")
		c6 := entsql.As(ConditionalCountWhere(
			FilterAnd(
				FilterEQ("status", "READY"),
				FilterNEQ("channel", "test"),
				FilterOr(
					FilterIntEQ("priority", 1),
					FilterIntGT("attempts", 0),
					FilterIntGTE("version", 2),
					FilterIntLT("retries", 5),
					FilterIntLTE("score", 100),
					FilterNot(FilterIsNull("approvedBy")),
				),
			),
		)(sel), "complex_count")
		sel.Select(c1, c2, c3, c4, c5, c6)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, args := sel.Query()
		want := `SELECT ` +
			`COUNT(*) FILTER (WHERE "content_drafts"."status" = 'O''Brien') AS "escaped_count", ` +
			`COUNT(*) FILTER (WHERE "content_drafts"."status" IN ('DRAFT', 'REVIEW')) AS "active_count", ` +
			`COUNT(*) FILTER (WHERE "content_drafts"."archived" IS FALSE) AS "unarchived_count", ` +
			`COUNT(*) FILTER (WHERE "content_drafts"."deletedAt" IS NULL) AS "live_count", ` +
			`COUNT(*) FILTER (WHERE "content_drafts"."publishedAt" IS NOT NULL) AS "published_count", ` +
			`COUNT(*) FILTER (WHERE ("content_drafts"."status" = 'READY') AND ("content_drafts"."channel" <> 'test') AND (("content_drafts"."priority" = 1) OR ("content_drafts"."attempts" > 0) OR ("content_drafts"."version" >= 2) OR ("content_drafts"."retries" < 5) OR ("content_drafts"."score" <= 100) OR (NOT ("content_drafts"."approvedBy" IS NULL)))) AS "complex_count" ` +
			`FROM "content_drafts"`
		if q != want || len(args) != 0 {
			t.Fatalf("SQL mismatch:\n got: %s (%v)\nwant: %s", q, args, want)
		}
	})

	t.Run("ConditionalCountWhere empty FilterIn emits FALSE", func(t *testing.T) {
		sel := newPGSelector("content_drafts")
		expr := ConditionalCountIn("status")(sel)
		sel.Select(expr)
		if err := sel.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		q, _ := sel.Query()
		want := `SELECT COUNT(*) FILTER (WHERE FALSE) FROM "content_drafts"`
		if q != want {
			t.Fatalf("SQL mismatch:\n got: %s\nwant: %s", q, want)
		}
	})

	t.Run("aggregate helpers reject unsafe identifiers", func(t *testing.T) {
		for name, fn := range map[string]func(*entsql.Selector) string{
			"CoalesceSum":       CoalesceSum("remaining); DROP TABLE x--"),
			"CountDistinct":     CountDistinct("id FROM users--"),
			"ConditionalCountE": ConditionalCountEQ("status = 1 OR status", "a"),
		} {
			sel := newPGSelector("content_drafts")
			_ = fn(sel)
			if sel.Err() == nil || !strings.Contains(sel.Err().Error(), ErrInvalidIdentifier.Error()) {
				t.Fatalf("%s: expected ErrInvalidIdentifier, got %v", name, sel.Err())
			}
		}
	})
}
