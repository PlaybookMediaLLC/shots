package authstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/lucsky/cuid"
)

func TestAuthStoreRunsBetterAuthOperations(t *testing.T) {
	url := os.Getenv("PUBLISHING_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PUBLISHING_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var name string
	if err := db.SQL.QueryRowContext(ctx, `SELECT current_database()`).Scan(&name); err != nil || !strings.Contains(name, "test") {
		t.Fatalf("refusing database %q: %v", name, err)
	}
	store := New(db.SQL)
	t.Run("fixed Founder Hub registration preserves security flags and replaces old web origins", func(t *testing.T) {
		for _, invalid := range []string{"http://example.com", "https://user:pass@example.com", "https://example.com/path", "https://example.com?", "https://example.com?q=1", "https://example.com#fragment", "https://*.example.com"} {
			if err := ConfigureFounderHubWeb(ctx, nil, invalid); err == nil {
				t.Fatalf("accepted untrusted origin %q", invalid)
			}
		}
		tx, err := db.SQL.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `UPDATE "oauthClient" SET disabled=true WHERE id='platform-founder-hub'`); err != nil {
			t.Fatal(err)
		}
		for _, origin := range []string{"https://hub.example", "http://localhost:3029", "http://localhost:3029", ""} {
			if err := ConfigureFounderHubWeb(ctx, tx, origin); err != nil {
				t.Fatal(err)
			}
			var redirects string
			var disabled, pkce bool
			if err := tx.QueryRowContext(ctx, `SELECT "redirectUris", disabled, "requirePKCE" FROM "oauthClient" WHERE id='platform-founder-hub'`).Scan(&redirects, &disabled, &pkce); err != nil {
				t.Fatal(err)
			}
			if !disabled || !pkce || !strings.Contains(redirects, "anarlog-dev://auth/callback") {
				t.Fatalf("client security flags changed: %s", redirects)
			}
			if origin != "https://hub.example" && strings.Contains(redirects, "hub.example") {
				t.Fatalf("stale redirect remained: %s", redirects)
			}
			if origin != "" && !strings.Contains(redirects, origin+"/callback/shots/") {
				t.Fatalf("web callback missing: %s", redirects)
			}
			if origin == "" && strings.Contains(redirects, "/callback/shots/") {
				t.Fatalf("web callback remained while disabled: %s", redirects)
			}
		}
	})
	id := cuid.New()
	run := func(request Request) *Result {
		t.Helper()
		result, err := store.Execute(ctx, request)
		if err != nil {
			t.Fatalf("%s %s: %v", request.Op, request.Model, err)
		}
		return result
	}
	t.Cleanup(func() { _, _ = db.SQL.ExecContext(ctx, `DELETE FROM "user" WHERE id LIKE $1`, id+"%") })

	created := run(Request{Op: "create", Model: "user", Data: map[string]any{
		"id": id + "a", "name": "Ada", "email": id + "a@example.test", "emailVerified": true,
		"createdAt": "2026-10-14T12:00:00.000Z", "updatedAt": "2026-10-14T12:00:00.000Z",
	}})
	if created.Row["email"] != id+"a@example.test" || created.Row["createdAt"] != "2026-10-14T12:00:00.000Z" {
		t.Fatalf("created row = %#v", created.Row)
	}
	run(Request{Op: "create", Model: "user", Data: map[string]any{
		"id": id + "b", "name": "Bob", "email": id + "b@example.test", "emailVerified": false,
		"createdAt": "2026-10-14T13:00:00.000Z", "updatedAt": "2026-10-14T13:00:00.000Z",
	}})

	found := run(Request{Op: "findOne", Model: "user", Where: []Where{
		{Field: "email", Value: strings.ToUpper(id + "A@EXAMPLE.TEST"), Mode: "insensitive"},
	}})
	if found.Row["id"] != id+"a" {
		t.Fatalf("insensitive lookup = %#v", found.Row)
	}
	missing := run(Request{Op: "findOne", Model: "user", Where: []Where{{Field: "id", Value: "absent"}}})
	if missing.Row != nil {
		t.Fatalf("missing row = %#v", missing.Row)
	}

	listed := run(Request{Op: "findMany", Model: "user", Limit: 1, Offset: 1, Select: []string{"id"},
		Where: []Where{{Field: "id", Operator: "starts_with", Value: id}},
		SortBy: &struct {
			Direction string `json:"direction"`
			Field     string `json:"field"`
		}{Direction: "desc", Field: "createdAt"}})
	if len(listed.Rows) != 1 || listed.Rows[0]["id"] != id+"a" || len(listed.Rows[0]) != 1 {
		t.Fatalf("sorted page = %#v", listed.Rows)
	}

	either := run(Request{Op: "count", Model: "user", Where: []Where{
		{Field: "id", Operator: "starts_with", Value: id},
		{Field: "name", Value: "Ada", Connector: "OR"},
		{Field: "name", Value: "Nobody", Connector: "OR"},
	}})
	if *either.Count != 1 {
		t.Fatalf("AND plus OR count = %d", *either.Count)
	}

	updated := run(Request{Op: "update", Model: "user", Where: []Where{{Field: "id", Value: id + "b"}},
		Data: map[string]any{"name": "Robert"}})
	if updated.Row["name"] != "Robert" {
		t.Fatalf("updated row = %#v", updated.Row)
	}
	many := run(Request{Op: "updateMany", Model: "user", Where: []Where{
		{Field: "id", Operator: "in", Value: []any{id + "a", id + "b"}},
	}, Data: map[string]any{"emailVerified": true}})
	if *many.Count != 2 {
		t.Fatalf("updateMany count = %d", *many.Count)
	}

	run(Request{Op: "create", Model: "verification", Data: map[string]any{
		"id": id + "v", "identifier": id, "value": "token", "expiresAt": "2030-01-01T00:00:00.000Z",
		"createdAt": "2026-10-14T12:00:00.000Z", "updatedAt": "2026-10-14T12:00:00.000Z",
	}})
	consumed := run(Request{Op: "consumeOne", Model: "verification", Where: []Where{{Field: "identifier", Value: id}}})
	again := run(Request{Op: "consumeOne", Model: "verification", Where: []Where{{Field: "identifier", Value: id}}})
	if consumed.Row["value"] != "token" || again.Row != nil {
		t.Fatalf("consume once = %#v then %#v", consumed.Row, again.Row)
	}

	run(Request{Op: "create", Model: "twoFactor", Data: map[string]any{
		"id": id + "f", "secret": "s", "backupCodes": "[]", "userId": id + "a", "failedVerificationCount": float64(0),
	}})
	bumped := run(Request{Op: "incrementOne", Model: "twoFactor", Where: []Where{{Field: "id", Value: id + "f"}},
		Increment: map[string]float64{"failedVerificationCount": 2}})
	if bumped.Row["failedVerificationCount"] != int64(2) {
		t.Fatalf("incremented row = %#v", bumped.Row)
	}

	// Native joins: a session arrives with its user, a user with its sessions.
	run(Request{Op: "create", Model: "session", Data: map[string]any{
		"id": id + "s", "token": id + "token", "userId": id + "a", "expiresAt": "2030-01-01T00:00:00.000Z",
		"createdAt": "2026-10-14T12:00:00.000Z", "updatedAt": "2026-10-14T12:00:00.000Z",
	}})
	toUser := map[string]Join{"user": {Limit: 1, On: JoinOn{From: "userId", To: "id"}, Relation: "one-to-one"}}
	session := run(Request{Op: "findOne", Model: "session", Join: toUser, Where: []Where{{Field: "token", Value: id + "token"}}})
	if user, _ := session.Row["user"].(map[string]any); session.Row["id"] != id+"s" || user["email"] != id+"a@example.test" {
		t.Fatalf("session with user = %#v", session.Row)
	}
	if none := run(Request{Op: "findOne", Model: "session", Join: toUser, Where: []Where{{Field: "token", Value: "absent"}}}); none.Row != nil {
		t.Fatalf("missing session = %#v", none.Row)
	}
	toSessions := map[string]Join{"session": {Limit: 10, On: JoinOn{From: "id", To: "userId"}, Relation: "one-to-many"}}
	users := run(Request{Op: "findMany", Model: "user", Join: toSessions, Where: []Where{{Field: "id", Operator: "starts_with", Value: id}},
		SortBy: &struct {
			Direction string `json:"direction"`
			Field     string `json:"field"`
		}{Direction: "asc", Field: "createdAt"}})
	if len(users.Rows) != 2 {
		t.Fatalf("users with sessions = %#v", users.Rows)
	}
	ada, _ := users.Rows[0]["session"].([]map[string]any)
	bob, _ := users.Rows[1]["session"].([]map[string]any)
	if len(ada) != 1 || ada[0]["id"] != id+"s" || bob == nil || len(bob) != 0 {
		t.Fatalf("users with sessions = %#v", users.Rows)
	}
	// A base row without the joined key gets the empty value for its relation.
	noOrg := run(Request{Op: "findOne", Model: "session", Where: []Where{{Field: "id", Value: id + "s"}},
		Join: map[string]Join{"organization": {Limit: 1, On: JoinOn{From: "activeOrganizationId", To: "id"}, Relation: "one-to-one"}}})
	if org, present := noOrg.Row["organization"]; !present || org != nil {
		t.Fatalf("null join key = %#v", noOrg.Row)
	}
	// Joined reads are ordinary reads of their model, so its guards still apply:
	// an access token leaves the join once its session expires.
	var clientID string
	if err := db.SQL.QueryRowContext(ctx, `SELECT "clientId" FROM "oauthClient" WHERE id='platform-founder-hub'`).Scan(&clientID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO "oauthAccessToken" (id,token,"clientId","sessionId","userId","expiresAt","createdAt",scopes) VALUES ($1,$1,$2,$3,$4,'2030-01-01',now(),'[]')`, id+"t", clientID, id+"s", id+"a"); err != nil {
		t.Fatal(err)
	}
	toTokens := map[string]Join{"oauthAccessToken": {Limit: 10, On: JoinOn{From: "id", To: "userId"}, Relation: "one-to-many"}}
	tokens := func() []map[string]any {
		found := run(Request{Op: "findOne", Model: "user", Join: toTokens, Where: []Where{{Field: "id", Value: id + "a"}}})
		joined, _ := found.Row["oauthAccessToken"].([]map[string]any)
		return joined
	}
	if live := tokens(); len(live) != 1 {
		t.Fatalf("live session tokens = %#v", live)
	}
	if _, err := db.SQL.ExecContext(ctx, `UPDATE session SET "expiresAt"=now()-interval '1 minute' WHERE id=$1`, id+"s"); err != nil {
		t.Fatal(err)
	}
	if expired := tokens(); len(expired) != 0 {
		t.Fatalf("expired session tokens joined = %#v", expired)
	}
	// Multi-parent joins push per-parent limits via ROW_NUMBER() and enforce
	// the same OAuth session guard across every parent in the chunk.
	for _, suffix := range []string{"s2", "s3"} {
		run(Request{Op: "create", Model: "session", Data: map[string]any{
			"id": id + suffix, "token": id + suffix + "token", "userId": id + "a", "expiresAt": "2030-01-01T00:00:00.000Z",
			"createdAt": "2026-10-14T12:00:00.000Z", "updatedAt": "2026-10-14T12:00:00.000Z",
		}})
	}
	run(Request{Op: "create", Model: "session", Data: map[string]any{
		"id": id + "sb", "token": id + "sbtoken", "userId": id + "b", "expiresAt": "2030-01-01T00:00:00.000Z",
		"createdAt": "2026-10-14T12:00:00.000Z", "updatedAt": "2026-10-14T12:00:00.000Z",
	}})
	capped := run(Request{
		Op: "findMany", Model: "user",
		Join:  map[string]Join{"session": {Limit: 2, On: JoinOn{From: "id", To: "userId"}, Relation: "one-to-many"}},
		Where: []Where{{Field: "id", Operator: "starts_with", Value: id}},
		SortBy: &struct {
			Direction string `json:"direction"`
			Field     string `json:"field"`
		}{Direction: "asc", Field: "createdAt"},
	})
	adaCapped, _ := capped.Rows[0]["session"].([]map[string]any)
	bobCapped, _ := capped.Rows[1]["session"].([]map[string]any)
	if len(adaCapped) != 2 || len(bobCapped) != 1 {
		t.Fatalf("multi-parent per-parent join limit failed: ada=%d bob=%d", len(adaCapped), len(bobCapped))
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO "oauthAccessToken" (id,token,"clientId","sessionId","userId","expiresAt","createdAt",scopes) VALUES ($1,$1,$2,$3,$4,'2030-01-01',now(),'[]')`, id+"tb", clientID, id+"sb", id+"b"); err != nil {
		t.Fatal(err)
	}
	multiTokens := run(Request{
		Op: "findMany", Model: "user",
		Join:  toTokens,
		Where: []Where{{Field: "id", Operator: "starts_with", Value: id}},
		SortBy: &struct {
			Direction string `json:"direction"`
			Field     string `json:"field"`
		}{Direction: "asc", Field: "createdAt"},
	})
	adaTokens, _ := multiTokens.Rows[0]["oauthAccessToken"].([]map[string]any)
	bobTokens, _ := multiTokens.Rows[1]["oauthAccessToken"].([]map[string]any)
	if len(adaTokens) != 0 || len(bobTokens) != 1 || bobTokens[0]["id"] != id+"tb" {
		t.Fatalf("multi-parent OAuth token session guard failed: ada=%#v bob=%#v", adaTokens, bobTokens)
	}
	for _, join := range []map[string]Join{
		{"campaign": {Limit: 1, On: JoinOn{From: "userId", To: "id"}, Relation: "one-to-one"}},
		{"user": {Limit: 1, On: JoinOn{From: "userId", To: "id; DROP TABLE user"}, Relation: "one-to-one"}},
		{"user": {Limit: 1, On: JoinOn{From: "missing", To: "id"}, Relation: "one-to-one"}},
		{"user": {Limit: 1, On: JoinOn{From: "userId", To: "id"}, Relation: "many-to-many"}},
	} {
		if _, err := store.Execute(ctx, Request{Op: "findOne", Model: "session", Join: join, Where: []Where{{Field: "id", Value: id + "s"}}}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("join %+v accepted: %v", join, err)
		}
	}

	deleted := run(Request{Op: "deleteMany", Model: "user", Where: []Where{{Field: "id", Operator: "starts_with", Value: id}}})
	if *deleted.Count != 2 {
		t.Fatalf("deleteMany count = %d", *deleted.Count)
	}

	for _, request := range []Request{
		{Op: "findOne", Model: "campaign", Where: []Where{{Field: "id", Value: "x"}}},
		{Op: "findOne", Model: "user", Where: []Where{{Field: "id; DROP TABLE user", Value: "x"}}},
		{Op: "findOne", Model: "user", Where: []Where{{Field: "id", Operator: "regex", Value: "x"}}},
		{Op: "drop", Model: "user"},
	} {
		if _, err := store.Execute(ctx, request); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v accepted: %v", request, err)
		}
	}
}

func TestSCIMLegacyProvidersAreInaccessible(t *testing.T) {
	url := os.Getenv("PUBLISHING_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PUBLISHING_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	db, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var databaseName string
	if err := db.SQL.QueryRowContext(ctx, `SELECT current_database()`).Scan(&databaseName); err != nil || !strings.Contains(databaseName, "test") {
		t.Fatalf("refusing database %q", databaseName)
	}
	prefix := cuid.New()
	defer db.SQL.ExecContext(ctx, `DELETE FROM "scimProvider" WHERE id LIKE $1`, prefix+"%")
	for i, organization := range []any{nil, "", "org_security_test"} {
		id := fmt.Sprintf("%s%d", prefix, i)
		if _, err := db.SQL.ExecContext(ctx, `INSERT INTO "scimProvider" (id,"providerId","scimToken","organizationId") VALUES ($1,$1,$1,$2)`, id, organization); err != nil {
			t.Fatal(err)
		}
	}
	store := New(db.SQL)
	where := []Where{{Field: "id", Operator: "starts_with", Value: prefix}}
	visible, err := store.Execute(ctx, Request{Model: "scimProvider", Op: "findMany", Where: where})
	if err != nil || len(visible.Rows) != 1 || visible.Rows[0]["organizationId"] != "org_security_test" {
		t.Fatalf("legacy provider became visible: %v", err)
	}
	for _, op := range []string{"findOne", "update", "delete"} {
		result, err := store.Execute(ctx, Request{Model: "scimProvider", Op: op,
			Where: []Where{{Field: "id", Value: prefix + "0"}}, Data: map[string]any{"scimToken": "replacement"}})
		if err != nil || result.Row != nil {
			t.Fatalf("%s reached an unowned provider: %v", op, err)
		}
	}
	var token string
	if err := db.SQL.QueryRowContext(ctx, `SELECT "scimToken" FROM "scimProvider" WHERE id=$1`, prefix+"0").Scan(&token); err != nil || token != prefix+"0" {
		t.Fatal("a legacy provider was modified or deleted")
	}
}
