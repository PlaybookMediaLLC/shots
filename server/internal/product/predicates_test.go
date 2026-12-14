package product

import (
	"errors"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/entql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdraft"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/release"
)

type captureEntQLFilter struct {
	pred entql.P
}

func (f *captureEntQLFilter) Where(p entql.P) {
	f.pred = p
}

func renderPredicateSQL(table string, pred func(*entsql.Selector)) (string, []any) {
	s := entsql.Dialect(dialect.Postgres).Select("id").From(entsql.Table(table))
	pred(s)
	return s.Query()
}

func TestDateRangeValidate(t *testing.T) {
	t1 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 6, 2, 10, 0, 0, 0, time.UTC)

	if err := (DateRange{}).Validate(); err != nil {
		t.Fatalf("empty range should be valid: %v", err)
	}
	if !(DateRange{}).IsEmpty() {
		t.Fatal("empty range should report IsEmpty=true")
	}
	if err := (DateRange{Start: &t1, End: &t2}).Validate(); err != nil {
		t.Fatalf("ordered range should be valid: %v", err)
	}
	if err := (DateRange{Start: &t1, End: &t1}).Validate(); err != nil {
		t.Fatalf("equal bounds should be valid: %v", err)
	}
	err := (DateRange{Start: &t2, End: &t1}).Validate()
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("reversed range err = %v, want ErrInvalidInput", err)
	}
}

func TestNormalizeSearchTerm(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"", "", false},
		{"   \t\n  ", "", false},
		{"\x00  \x00", "", false},
		{"  hello   world\t! ", "hello world !", true},
		{"abc\x00def", "abcdef", true},
	}
	for _, tc := range cases {
		got, ok := NormalizeSearchTerm(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("NormalizeSearchTerm(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestComposableDomainPredicates(t *testing.T) {
	loc := time.FixedZone("UTC+2", 2*3600)
	start := time.Date(2026, 7, 1, 12, 0, 0, 0, loc) // 10:00 UTC
	end := time.Date(2026, 7, 2, 12, 0, 0, 0, loc)   // 10:00 UTC

	t.Run("AuditLog", func(t *testing.T) {
		rangePred, ok, err := AuditLogCreatedBetween(DateRange{Start: &start, End: &end})
		if err != nil || !ok {
			t.Fatalf("AuditLogCreatedBetween: ok=%v err=%v", ok, err)
		}
		q, args := renderPredicateSQL(auditlog.Table, auditlog.And(
			AuditLogInOrg("org_1"),
			rangePred,
			AuditLogNotSucceeded(),
		))
		if !strings.Contains(q, `"audit_log"."organizationId" = $1`) ||
			!strings.Contains(q, `"audit_log"."createdAt" >= $2`) ||
			!strings.Contains(q, `"audit_log"."createdAt" <= $3`) ||
			!strings.Contains(q, `NOT ("audit_log"."outcome" = $4)`) {
			t.Fatalf("unexpected AuditLog SQL: %s", q)
		}
		if len(args) != 4 {
			t.Fatalf("args len = %d, want 4 (%v)", len(args), args)
		}
		if ts, ok := args[1].(time.Time); !ok || ts.Location() != time.UTC || ts.Hour() != 10 {
			t.Fatalf("start arg not normalized to UTC: %v", args[1])
		}

		if _, ok := AuditLogSearch("   "); ok {
			t.Fatal("blank AuditLogSearch should return ok=false")
		}
		searchPred, ok := AuditLogSearch("  publish   post ")
		if !ok {
			t.Fatal("AuditLogSearch should return ok=true")
		}
		sq, sargs := renderPredicateSQL(auditlog.Table, searchPred)
		if !strings.Contains(sq, `"searchText" ILIKE`) || len(sargs) != 1 || sargs[0] != "%publish post%" {
			t.Fatalf("unexpected AuditLogSearch SQL=%s args=%v", sq, sargs)
		}

		if _, ok := AuditLogOutcomes(); ok {
			t.Fatal("empty AuditLogOutcomes should return ok=false")
		}
		outPred, ok := AuditLogOutcomes(auditlog.OutcomeFAILED, auditlog.OutcomeDENIED)
		if !ok {
			t.Fatal("AuditLogOutcomes should return ok=true")
		}
		oq, _ := renderPredicateSQL(auditlog.Table, outPred)
		if !strings.Contains(oq, `"outcome" IN`) {
			t.Fatalf("unexpected AuditLogOutcomes SQL: %s", oq)
		}
	})

	t.Run("Campaign", func(t *testing.T) {
		searchPred, ok := CampaignSearch("  Q3   Launch ")
		if !ok {
			t.Fatal("CampaignSearch should return ok=true")
		}
		statusPred, ok := CampaignStatuses(campaign.StatusDRAFT, campaign.StatusREADY_FOR_REVIEW)
		if !ok {
			t.Fatal("CampaignStatuses should return ok=true")
		}
		q, _ := renderPredicateSQL(campaign.Table, campaign.And(
			CampaignInOrg("org_1"),
			CampaignActive(),
			statusPred,
			searchPred,
		))
		if !strings.Contains(q, `NOT ("campaign"."status" = `) ||
			!strings.Contains(q, `"campaign"."status" IN`) ||
			!strings.Contains(q, `"campaign"."name" ILIKE`) ||
			!strings.Contains(q, `OR "campaign"."objective" ILIKE`) {
			t.Fatalf("unexpected Campaign SQL: %s", q)
		}
	})

	t.Run("ContentDraft", func(t *testing.T) {
		plannedPred, ok, err := ContentDraftPlannedBetween(DateRange{Start: &start})
		if err != nil || !ok {
			t.Fatalf("ContentDraftPlannedBetween: ok=%v err=%v", ok, err)
		}
		searchPred, ok := ContentDraftSearch("roadmap")
		if !ok {
			t.Fatal("ContentDraftSearch should return ok=true")
		}
		q, _ := renderPredicateSQL(contentdraft.Table, contentdraft.And(
			ContentDraftInOrg("org_1"),
			ContentDraftActive(),
			plannedPred,
			searchPred,
		))
		if !strings.Contains(q, `NOT ("content_draft"."status" = `) ||
			!strings.Contains(q, `"content_draft"."plannedFor" >= `) ||
			!strings.Contains(q, `"content_draft"."title" ILIKE`) ||
			!strings.Contains(q, `OR "content_draft"."plainText" ILIKE`) {
			t.Fatalf("unexpected ContentDraft SQL: %s", q)
		}
	})

	t.Run("Release", func(t *testing.T) {
		updatedPred, ok, err := ReleaseUpdatedBetween(DateRange{End: &end})
		if err != nil || !ok {
			t.Fatalf("ReleaseUpdatedBetween: ok=%v err=%v", ok, err)
		}
		searchPred, ok := ReleaseSearch("v2.5")
		if !ok {
			t.Fatal("ReleaseSearch should return ok=true")
		}
		q, _ := renderPredicateSQL(release.Table, release.And(
			ReleaseInOrg("org_1"),
			ReleaseActive(),
			updatedPred,
			searchPred,
		))
		if !strings.Contains(q, `NOT ("release"."status" IN`) ||
			!strings.Contains(q, `"release"."updatedAt" <= `) ||
			!strings.Contains(q, `"release"."title" ILIKE`) ||
			!strings.Contains(q, `OR "release"."benefitStatement" ILIKE`) {
			t.Fatalf("unexpected Release SQL: %s", q)
		}
	})
}

func TestCompileEntQLAllowedFields(t *testing.T) {
	now := time.Date(2026, 8, 10, 15, 30, 0, 0, time.UTC)

	tests := []struct {
		name  string
		spec  FilterSpec
		check func(t *testing.T, p entql.P)
	}{
		{
			name: "empty rules returns nil predicate",
			spec: FilterSpec{Entity: FilterEntityAuditLog},
			check: func(t *testing.T, p entql.P) {
				if p != nil {
					t.Fatalf("expected nil predicate for empty rules, got %v", p)
				}
			},
		},
		{
			name: "audit_log indexed filters AND",
			spec: FilterSpec{
				Entity: FilterEntityAuditLog,
				Rules: []FilterRule{
					{Field: "action", Op: FilterOpHasPrefix, Value: "campaign."},
					{Field: "actor_user_id", Op: FilterOpEQ, Value: "usr_1"},
					{Field: "entityType", Op: FilterOpIn, Value: []string{"CAMPAIGN", "RELEASE"}},
					{Field: "created_at", Op: FilterOpGTE, Value: now.Format(time.RFC3339)},
					{Field: "search_text", Op: FilterOpContainsFold, Value: "  approved  "},
				},
			},
			check: func(t *testing.T, p entql.P) {
				if p == nil {
					t.Fatal("expected non-nil predicate")
				}
				s := p.String()
				for _, want := range []string{"action", "actorUserId", "entityType", "createdAt", "searchText", "&&"} {
					if !strings.Contains(s, want) {
						t.Errorf("compiled predicate %q missing %q", s, want)
					}
				}
			},
		},
		{
			name: "campaign indexed filters OR",
			spec: FilterSpec{
				Entity:   FilterEntityCampaign,
				MatchAny: true,
				Rules: []FilterRule{
					{Field: "release_id", Op: FilterOpEQ, Value: "rel_1"},
					{Field: "productSurfaceId", Op: FilterOpIsNull},
					{Field: "name", Op: FilterOpContainsFold, Value: "launch"},
				},
			},
			check: func(t *testing.T, p entql.P) {
				s := p.String()
				if !strings.Contains(s, "||") || !strings.Contains(s, "releaseId") || !strings.Contains(s, "productSurfaceId") {
					t.Fatalf("unexpected campaign predicate: %s", s)
				}
			},
		},
		{
			name: "content_draft indexed filters",
			spec: FilterSpec{
				Entity: FilterEntityContentDraft,
				Rules: []FilterRule{
					{Field: "social_set_id", Op: FilterOpEQ, Value: "set_1"},
					{Field: "planned_for", Op: FilterOpNotNull},
					{Field: "updated_at", Op: FilterOpLTE, Value: now},
					{Field: "title", Op: FilterOpContainsFold, Value: "announcement"},
				},
			},
			check: func(t *testing.T, p entql.P) {
				s := p.String()
				for _, want := range []string{"socialSetId", "plannedFor", "updatedAt", "title"} {
					if !strings.Contains(s, want) {
						t.Errorf("compiled predicate %q missing %q", s, want)
					}
				}
			},
		},
		{
			name: "release indexed enum and time filters",
			spec: FilterSpec{
				Entity: FilterEntityRelease,
				Rules: []FilterRule{
					{Field: "status", Op: FilterOpIn, Values: []any{"DRAFT", "READY"}},
					{Field: "product_surface_id", Op: FilterOpNotIn, Value: []string{"surf_x"}},
					{Field: "created_at", Op: FilterOpGT, Value: now},
					{Field: "title", Op: FilterOpContainsFold, Value: "v3"},
				},
			},
			check: func(t *testing.T, p entql.P) {
				s := p.String()
				for _, want := range []string{"status", "productSurfaceId", "createdAt", "title"} {
					if !strings.Contains(s, want) {
						t.Errorf("compiled predicate %q missing %q", s, want)
					}
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileFilterSpec(tc.spec)
			if err != nil {
				t.Fatalf("CompileFilterSpec failed: %v", err)
			}
			tc.check(t, p)

			f := &captureEntQLFilter{}
			if err := ApplyFilterSpec(f, tc.spec); err != nil {
				t.Fatalf("ApplyFilterSpec failed: %v", err)
			}
			if (p == nil) != (f.pred == nil) {
				t.Fatalf("ApplyFilterSpec mismatch: compiled=%v applied=%v", p, f.pred)
			}
		})
	}
}

func TestCompileEntQLRejectsDisallowedAndInjectionInputs(t *testing.T) {
	disallowedCases := []struct {
		name   string
		entity FilterEntity
		rules  []FilterRule
	}{
		{
			name:   "unknown entity",
			entity: FilterEntity("apikey"),
			rules:  []FilterRule{{Field: "id", Op: FilterOpEQ, Value: "k1"}},
		},
		{
			name:   "audit_log tenant override organization_id",
			entity: FilterEntityAuditLog,
			rules:  []FilterRule{{Field: "organization_id", Op: FilterOpEQ, Value: "other_org"}},
		},
		{
			name:   "audit_log tenant override organizationId",
			entity: FilterEntityAuditLog,
			rules:  []FilterRule{{Field: "organizationId", Op: FilterOpEQ, Value: "other_org"}},
		},
		{
			name:   "audit_log sensitive ip_hash",
			entity: FilterEntityAuditLog,
			rules:  []FilterRule{{Field: "ip_hash", Op: FilterOpEQ, Value: "deadbeef"}},
		},
		{
			name:   "audit_log sensitive metadata jsonb",
			entity: FilterEntityAuditLog,
			rules:  []FilterRule{{Field: "metadata", Op: FilterOpEQ, Value: "{}"}},
		},
		{
			name:   "campaign tenant override organizationId",
			entity: FilterEntityCampaign,
			rules:  []FilterRule{{Field: "organizationId", Op: FilterOpEQ, Value: "other_org"}},
		},
		{
			name:   "campaign replay token idempotency_key",
			entity: FilterEntityCampaign,
			rules:  []FilterRule{{Field: "idempotency_key", Op: FilterOpEQ, Value: "tok"}},
		},
		{
			name:   "campaign unindexed status",
			entity: FilterEntityCampaign,
			rules:  []FilterRule{{Field: "status", Op: FilterOpEQ, Value: "DRAFT"}},
		},
		{
			name:   "content_draft secret shareToken",
			entity: FilterEntityContentDraft,
			rules:  []FilterRule{{Field: "shareToken", Op: FilterOpEQ, Value: "secret"}},
		},
		{
			name:   "content_draft secret share_token",
			entity: FilterEntityContentDraft,
			rules:  []FilterRule{{Field: "share_token", Op: FilterOpEQ, Value: "secret"}},
		},
		{
			name:   "content_draft internal scratchpad",
			entity: FilterEntityContentDraft,
			rules:  []FilterRule{{Field: "scratchpad", Op: FilterOpContainsFold, Value: "private"}},
		},
		{
			name:   "content_draft unindexed body",
			entity: FilterEntityContentDraft,
			rules:  []FilterRule{{Field: "body", Op: FilterOpEQ, Value: "[]"}},
		},
		{
			name:   "content_draft binary collab_state",
			entity: FilterEntityContentDraft,
			rules:  []FilterRule{{Field: "collab_state", Op: FilterOpIsNull}},
		},
		{
			name:   "release tenant override organization_id",
			entity: FilterEntityRelease,
			rules:  []FilterRule{{Field: "organization_id", Op: FilterOpEQ, Value: "other_org"}},
		},
		{
			name:   "release unindexed notes",
			entity: FilterEntityRelease,
			rules:  []FilterRule{{Field: "notes", Op: FilterOpContainsFold, Value: "internal"}},
		},
		{
			name:   "SQL injection in field name",
			entity: FilterEntityAuditLog,
			rules:  []FilterRule{{Field: `id" OR 1=1 --`, Op: FilterOpEQ, Value: "x"}},
		},
		{
			name:   "NUL byte in field name",
			entity: FilterEntityAuditLog,
			rules:  []FilterRule{{Field: "id\x00", Op: FilterOpEQ, Value: "x"}},
		},
		{
			name:   "NUL byte in string value",
			entity: FilterEntityAuditLog,
			rules:  []FilterRule{{Field: "id", Op: FilterOpEQ, Value: "bad\x00val"}},
		},
		{
			name:   "disallowed operator contains_fold on id",
			entity: FilterEntityAuditLog,
			rules:  []FilterRule{{Field: "id", Op: FilterOpContainsFold, Value: "abc"}},
		},
		{
			name:   "is_null on non-nullable id",
			entity: FilterEntityCampaign,
			rules:  []FilterRule{{Field: "id", Op: FilterOpIsNull}},
		},
		{
			name:   "invalid enum value on release status",
			entity: FilterEntityRelease,
			rules:  []FilterRule{{Field: "status", Op: FilterOpEQ, Value: "DELETED_BY_SQLI"}},
		},
		{
			name:   "empty in list",
			entity: FilterEntityRelease,
			rules:  []FilterRule{{Field: "status", Op: FilterOpIn, Value: []string{}}},
		},
		{
			name:   "invalid timestamp format",
			entity: FilterEntityAuditLog,
			rules:  []FilterRule{{Field: "created_at", Op: FilterOpGTE, Value: "not-a-timestamp"}},
		},
		{
			name:   "zero time.Time",
			entity: FilterEntityAuditLog,
			rules:  []FilterRule{{Field: "created_at", Op: FilterOpGTE, Value: time.Time{}}},
		},
		{
			name:   "blank search value for contains_fold",
			entity: FilterEntityRelease,
			rules:  []FilterRule{{Field: "title", Op: FilterOpContainsFold, Value: "   "}},
		},
	}

	for _, tc := range disallowedCases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileEntQL(tc.entity, tc.rules)
			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("CompileEntQL(%q) = (%v, %v), want ErrInvalidInput", tc.entity, p, err)
			}
			if p != nil {
				t.Fatalf("expected nil predicate on error, got %v", p)
			}
		})
	}

	t.Run("too many rules rejected", func(t *testing.T) {
		rules := make([]FilterRule, MaxFilterRules+1)
		for i := range rules {
			rules[i] = FilterRule{Field: "id", Op: FilterOpEQ, Value: "x"}
		}
		if _, err := CompileEntQL(FilterEntityAuditLog, rules); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for >MaxFilterRules, got %v", err)
		}
	})

	t.Run("oversized in list rejected", func(t *testing.T) {
		vals := make([]string, MaxFilterInValues+1)
		for i := range vals {
			vals[i] = "id"
		}
		rules := []FilterRule{{Field: "id", Op: FilterOpIn, Value: vals}}
		if _, err := CompileEntQL(FilterEntityAuditLog, rules); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for >MaxFilterInValues, got %v", err)
		}
	})

	t.Run("nil filter rejected by ApplyEntQLFilter", func(t *testing.T) {
		err := ApplyEntQLFilter(nil, FilterEntityAuditLog, []FilterRule{{Field: "id", Op: FilterOpEQ, Value: "1"}})
		if !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for nil filter, got %v", err)
		}
	})
}
