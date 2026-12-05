package dbtest

import (
	"context"
	stdsql "database/sql"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
)

type stubDriver struct {
	delay  time.Duration
	closed bool
}

func (s *stubDriver) Exec(context.Context, string, any, any) error {
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	return nil
}
func (s *stubDriver) Query(context.Context, string, any, any) error {
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	return nil
}
func (s *stubDriver) Tx(context.Context) (dialect.Tx, error) { return &stubTx{delay: s.delay}, nil }
func (s *stubDriver) Close() error                           { s.closed = true; return nil }
func (s *stubDriver) Dialect() string                        { return dialect.Postgres }

type stubBeginTxDriver struct {
	stubDriver
	lastOpts *stdsql.TxOptions
}

func (s *stubBeginTxDriver) BeginTx(_ context.Context, opts *stdsql.TxOptions) (dialect.Tx, error) {
	s.lastOpts = opts
	return &stubTx{delay: s.delay}, nil
}

type stubTx struct{ delay time.Duration }

func (t *stubTx) Exec(context.Context, string, any, any) error {
	if t.delay > 0 {
		time.Sleep(t.delay)
	}
	return nil
}
func (t *stubTx) Query(context.Context, string, any, any) error {
	if t.delay > 0 {
		time.Sleep(t.delay)
	}
	return nil
}
func (t *stubTx) Commit() error   { return nil }
func (t *stubTx) Rollback() error { return nil }

func TestQueryRecorderCapturesQueriesTxAndDetectsBudgets(t *testing.T) {
	drv, rec := NewRecordingDriver(&stubDriver{})
	ctx := context.Background()

	if err := drv.Query(ctx, `SELECT * FROM project WHERE "organizationId" = $1`, []any{"org-1"}, nil); err != nil {
		t.Fatal(err)
	}
	tx, err := drv.Tx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		sqlText := "SELECT   id FROM asset WHERE \"projectId\" = $1\n  AND id IN ($2, $3)"
		if i%2 == 1 {
			sqlText = "SELECT id FROM asset WHERE \"projectId\" = $1 AND id in ($2, $3, $4)"
		}
		if err := tx.Query(ctx, sqlText, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Exec(ctx, `UPDATE project SET name = $1 WHERE id = $2`, nil, nil); err != nil {
		t.Fatal(err)
	}
	if rec.Count() != 6 {
		t.Fatalf("expected 6 recorded statements, got %d", rec.Count())
	}
	inNormalized := 0
	for _, r := range rec.Snapshot() {
		if strings.Contains(r.Normalized, "IN ($N...)") {
			inNormalized++
		}
	}
	if inNormalized != 4 {
		t.Fatalf("expected 4 normalized IN ($N...) statements, got %d", inNormalized)
	}

	// Negative control: violations are reported when budgets are exceeded.
	violations := rec.CheckBudget(QueryBudget{
		Name:          "ListProjects",
		MaxQueries:    5,
		MaxDuplicates: 2,
	})
	if len(violations) != 2 {
		t.Fatalf("expected 2 budget violations, got %d: %v", len(violations), violations)
	}

	// Within budget passes cleanly.
	if got := rec.CheckBudget(QueryBudget{Name: "ListProjects", MaxQueries: 6, MaxDuplicates: 4}); len(got) != 0 {
		t.Fatalf("expected no violations within budget, got %v", got)
	}

	rec.Reset()
	if rec.Count() != 0 {
		t.Fatalf("expected 0 records after Reset, got %d", rec.Count())
	}
}

func TestQueryRecorderBeginTxOptionsAndNonClosingClose(t *testing.T) {
	ctx := context.Background()

	// Driver without BeginTx rejects non-nil TxOptions instead of dropping them.
	plainDrv, _ := NewRecordingDriver(&stubDriver{})
	starter := plainDrv.(txOptionsStarter)
	if _, err := starter.BeginTx(ctx, &stdsql.TxOptions{ReadOnly: true}); err == nil {
		t.Fatal("expected error when underlying driver does not support BeginTx with non-nil options")
	}
	if tx, err := starter.BeginTx(ctx, nil); err != nil || tx == nil {
		t.Fatalf("expected nil options fallback to Tx, got tx=%v err=%v", tx, err)
	}

	// Driver with BeginTx forwards TxOptions and records tx queries.
	base := &stubBeginTxDriver{}
	wrapped, rec := NewRecordingDriver(nonClosingDriver{Driver: base})
	opts := &stdsql.TxOptions{ReadOnly: true, Isolation: stdsql.LevelRepeatableRead}
	tx, err := wrapped.(txOptionsStarter).BeginTx(ctx, opts)
	if err != nil {
		t.Fatalf("BeginTx failed: %v", err)
	}
	if base.lastOpts != opts {
		t.Fatalf("expected TxOptions forwarded, got %+v", base.lastOpts)
	}
	if err := tx.Query(ctx, `SELECT 1`, nil, nil); err != nil {
		t.Fatal(err)
	}
	snap := rec.Snapshot()
	if len(snap) != 1 || !snap[0].InTx {
		t.Fatalf("expected 1 in-tx record, got %+v", snap)
	}
	if err := wrapped.Close(); err != nil {
		t.Fatal(err)
	}
	if base.closed {
		t.Fatal("nonClosingDriver must not close shared underlying driver")
	}
}

func TestQueryRecorderConcurrentAccess(t *testing.T) {
	drv, rec := NewRecordingDriver(&stubBeginTxDriver{})
	ctx := context.Background()
	const goroutines = 8
	const perG = 25

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go func(id int) {
			defer wg.Done()
			for i := 0; i < perG; i++ {
				_ = drv.Query(ctx, `SELECT $1`, []any{id}, nil)
				if i%5 == 0 {
					_ = rec.Snapshot()
					_ = rec.Count()
					_ = rec.TotalDuration()
					_ = rec.MaxQueryDuration()
				}
			}
		}(g)
	}
	wg.Wait()
	if got := rec.Count(); got != goroutines*perG {
		t.Fatalf("expected %d recorded queries, got %d", goroutines*perG, got)
	}
}

func TestQueryRecorderDurationBudgets(t *testing.T) {
	drv, rec := NewRecordingDriver(&stubDriver{delay: 5 * time.Millisecond})
	if err := drv.Query(context.Background(), `SELECT 1`, nil, nil); err != nil {
		t.Fatal(err)
	}
	violations := rec.CheckBudget(QueryBudget{
		Name:             "SlowOp",
		MaxTotalDuration: time.Millisecond,
		MaxSingleQuery:   time.Millisecond,
	})
	if len(violations) != 2 {
		t.Fatalf("expected 2 duration violations, got %v", violations)
	}
}

func TestParseExplainJSONIdentifiesIndexSeqScansAndErrors(t *testing.T) {
	indexPlan := `[{"Plan":{"Node Type":"Limit","Plans":[{"Node Type":"Index Scan","Index Name":"release_organizationId_updatedAt_id_idx","Relation Name":"release"}]},"Execution Time":0.45}]`
	summary, err := ParseExplainJSON(indexPlan)
	if err != nil {
		t.Fatal(err)
	}
	if len(summary.IndexNames) != 1 || summary.IndexNames[0] != "release_organizationId_updatedAt_id_idx" {
		t.Fatalf("expected release index usage, got %+v", summary)
	}
	if len(summary.SeqScanTables) != 0 {
		t.Fatalf("expected no seq scans, got %v", summary.SeqScanTables)
	}
	if summary.ExecutionMS != 0.45 {
		t.Fatalf("expected execution time 0.45ms, got %v", summary.ExecutionMS)
	}

	seqPlan := `[{"Plan":{"Node Type":"Seq Scan","Relation Name":"audit_log"},"Execution Time":12.3}]`
	seqSummary, err := ParseExplainJSON(seqPlan)
	if err != nil {
		t.Fatal(err)
	}
	if len(seqSummary.IndexNames) != 0 {
		t.Fatalf("seq scan must not report index usage: %+v", seqSummary)
	}
	if len(seqSummary.SeqScanTables) != 1 || seqSummary.SeqScanTables[0] != "audit_log" {
		t.Fatalf("expected audit_log seq scan, got %v", seqSummary.SeqScanTables)
	}

	if _, err := ParseExplainJSON(`[]`); err == nil {
		t.Fatal("expected error for empty EXPLAIN JSON array")
	}
	if _, err := ParseExplainJSON(`{invalid`); err == nil {
		t.Fatal("expected error for malformed EXPLAIN JSON")
	}
}
