package dbtest

import (
	"context"
	stdsql "database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
)

// QueryRecord captures a single SQL statement executed through a recorded Ent driver.
type QueryRecord struct {
	Op         string
	Query      string
	Normalized string
	Duration   time.Duration
	InTx       bool
}

// QueryBudget defines hard upper bounds for SQL work in a single operation.
// Zero values disable that individual bound.
type QueryBudget struct {
	Name             string
	MaxQueries       int
	MaxDuplicates    int
	MaxTotalDuration time.Duration
	MaxSingleQuery   time.Duration
}

// QueryRecorder collects SQL statements executed through an Ent driver wrapper.
// It is safe for concurrent use across goroutines (e.g. runParallel queries).
type QueryRecorder struct {
	mu      sync.Mutex
	records []QueryRecord
}

// NewRecordedClient returns an Ent client sharing d.SQL whose queries,
// mutations, and transactions are recorded. It constructs the client via the
// canonical database.NewClient factory so tests run the same runtime hooks,
// interceptors, and privacy pipeline as production. Closing the returned client
// is a no-op so callers retain ownership of d.Close().
func NewRecordedClient(d *database.Database, opts ...database.ClientOption) (*ent.Client, *QueryRecorder) {
	base := entsql.OpenDB(dialect.Postgres, d.SQL)
	driver, recorder := NewRecordingDriver(nonClosingDriver{Driver: base})
	return database.NewClient(driver, opts...), recorder
}

// NewRecordingDriver wraps a dialect.Driver so every Query, Exec, and
// transaction operation is recorded without altering SQL behavior.
func NewRecordingDriver(base dialect.Driver) (dialect.Driver, *QueryRecorder) {
	recorder := &QueryRecorder{}
	return &recordingDriver{Driver: base, recorder: recorder}, recorder
}

func (r *QueryRecorder) record(op, query string, duration time.Duration, inTx bool) {
	r.mu.Lock()
	r.records = append(r.records, QueryRecord{
		Op:         op,
		Query:      query,
		Normalized: NormalizeSQL(query),
		Duration:   duration,
		InTx:       inTx,
	})
	r.mu.Unlock()
}

// Reset clears all recorded statements.
func (r *QueryRecorder) Reset() {
	r.mu.Lock()
	r.records = nil
	r.mu.Unlock()
}

// Snapshot returns a copy of all recorded statements in execution order.
func (r *QueryRecorder) Snapshot() []QueryRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]QueryRecord, len(r.records))
	copy(out, r.records)
	return out
}

// Count returns the number of recorded SQL statements.
func (r *QueryRecorder) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.records)
}

// TotalDuration returns the cumulative duration of all recorded statements.
func (r *QueryRecorder) TotalDuration() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	var total time.Duration
	for _, rec := range r.records {
		total += rec.Duration
	}
	return total
}

// MaxQueryDuration returns the longest single recorded statement duration.
func (r *QueryRecorder) MaxQueryDuration() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	var slowest time.Duration
	for _, rec := range r.records {
		if rec.Duration > slowest {
			slowest = rec.Duration
		}
	}
	return slowest
}

// CheckBudget evaluates recorded queries against budget and returns all
// violations. Returning violations makes budget enforcement testable directly.
func (r *QueryRecorder) CheckBudget(budget QueryBudget) []string {
	records := r.Snapshot()
	label := budget.Name
	if label == "" {
		label = "operation"
	}
	var violations []string
	if budget.MaxQueries > 0 && len(records) > budget.MaxQueries {
		violations = append(violations, fmt.Sprintf("%s executed %d SQL queries (budget: <= %d)", label, len(records), budget.MaxQueries))
	}
	if budget.MaxDuplicates > 0 {
		counts := make(map[string]int, len(records))
		for _, rec := range records {
			counts[rec.Normalized]++
		}
		var dupSQLs []string
		for sqlText, n := range counts {
			if n > budget.MaxDuplicates {
				dupSQLs = append(dupSQLs, fmt.Sprintf("%dx %s", n, truncateSQL(sqlText, 160)))
			}
		}
		sort.Strings(dupSQLs)
		for _, detail := range dupSQLs {
			violations = append(violations, fmt.Sprintf("%s repeated identical SQL query > %d times (possible N+1): %s", label, budget.MaxDuplicates, detail))
		}
	}
	var total, slowest time.Duration
	var slowestSQL string
	for _, rec := range records {
		total += rec.Duration
		if rec.Duration > slowest {
			slowest = rec.Duration
			slowestSQL = rec.Normalized
		}
	}
	if budget.MaxTotalDuration > 0 && total > budget.MaxTotalDuration {
		violations = append(violations, fmt.Sprintf("%s total SQL duration %s exceeded budget %s", label, total.Round(time.Millisecond), budget.MaxTotalDuration))
	}
	if budget.MaxSingleQuery > 0 && slowest > budget.MaxSingleQuery {
		violations = append(violations, fmt.Sprintf("%s slowest SQL query %s exceeded budget %s: %s", label, slowest.Round(time.Millisecond), budget.MaxSingleQuery, truncateSQL(slowestSQL, 160)))
	}
	return violations
}

// AssertBudget fails the test with a detailed SQL trace if any bound in budget
// is exceeded.
func (r *QueryRecorder) AssertBudget(t testing.TB, budget QueryBudget) {
	t.Helper()
	violations := r.CheckBudget(budget)
	if len(violations) == 0 {
		return
	}
	var b strings.Builder
	for _, v := range violations {
		b.WriteString("  - ")
		b.WriteString(v)
		b.WriteByte('\n')
	}
	b.WriteString("Recorded SQL statements:\n")
	for i, rec := range r.Snapshot() {
		fmt.Fprintf(&b, "  %2d. [%s tx=%t %s] %s\n", i+1, rec.Op, rec.InTx, rec.Duration.Round(time.Microsecond), truncateSQL(rec.Normalized, 200))
	}
	t.Fatalf("query budget exceeded:\n%s", b.String())
}

var (
	whitespacePattern  = regexp.MustCompile(`\s+`)
	placeholderPattern = regexp.MustCompile(`\$\d+`)
	inListPattern      = regexp.MustCompile(`(?i)\bIN\s*\(\s*(\$N(?:\s*,\s*\$N)*)\s*\)`)
)

// NormalizeSQL canonicalizes whitespace, positional parameters ($1 -> $N), and
// IN ($N, $N, ...) lists so repeated query templates group together reliably.
func NormalizeSQL(query string) string {
	s := strings.TrimSpace(whitespacePattern.ReplaceAllString(query, " "))
	s = placeholderPattern.ReplaceAllLiteralString(s, "$N")
	s = inListPattern.ReplaceAllLiteralString(s, "IN ($N...)")
	return s
}

func truncateSQL(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}

type txOptionsStarter interface {
	BeginTx(context.Context, *stdsql.TxOptions) (dialect.Tx, error)
}

type nonClosingDriver struct {
	dialect.Driver
}

func (nonClosingDriver) Close() error { return nil }

func (d nonClosingDriver) BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error) {
	starter, ok := d.Driver.(txOptionsStarter)
	if !ok {
		if opts != nil {
			return nil, errors.New("dbtest: underlying driver does not support BeginTx options")
		}
		return d.Driver.Tx(ctx)
	}
	return starter.BeginTx(ctx, opts)
}

type recordingDriver struct {
	dialect.Driver
	recorder *QueryRecorder
}

func (d *recordingDriver) Exec(ctx context.Context, query string, args, v any) error {
	start := time.Now()
	err := d.Driver.Exec(ctx, query, args, v)
	d.recorder.record("EXEC", query, time.Since(start), false)
	return err
}

func (d *recordingDriver) Query(ctx context.Context, query string, args, v any) error {
	start := time.Now()
	err := d.Driver.Query(ctx, query, args, v)
	d.recorder.record("QUERY", query, time.Since(start), false)
	return err
}

func (d *recordingDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	tx, err := d.Driver.Tx(ctx)
	if err != nil {
		return nil, err
	}
	return &recordingTx{Tx: tx, recorder: d.recorder}, nil
}

func (d *recordingDriver) BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error) {
	starter, ok := d.Driver.(txOptionsStarter)
	if !ok {
		if opts != nil {
			return nil, errors.New("dbtest: underlying driver does not support BeginTx options")
		}
		return d.Tx(ctx)
	}
	tx, err := starter.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &recordingTx{Tx: tx, recorder: d.recorder}, nil
}

type recordingTx struct {
	dialect.Tx
	recorder *QueryRecorder
}

func (t *recordingTx) Exec(ctx context.Context, query string, args, v any) error {
	start := time.Now()
	err := t.Tx.Exec(ctx, query, args, v)
	t.recorder.record("EXEC", query, time.Since(start), true)
	return err
}

func (t *recordingTx) Query(ctx context.Context, query string, args, v any) error {
	start := time.Now()
	err := t.Tx.Query(ctx, query, args, v)
	t.recorder.record("QUERY", query, time.Since(start), true)
	return err
}

// ExplainSummary describes the parsed PostgreSQL EXPLAIN JSON output for a query.
type ExplainSummary struct {
	NodeTypes     []string
	IndexNames    []string
	SeqScanTables []string
	ExecutionMS   float64
	RawJSON       string
}

type explainPlanNode struct {
	NodeType     string            `json:"Node Type"`
	IndexName    string            `json:"Index Name"`
	RelationName string            `json:"Relation Name"`
	Plans        []explainPlanNode `json:"Plans"`
}

type explainDocument struct {
	Plan          explainPlanNode `json:"Plan"`
	ExecutionTime float64         `json:"Execution Time"`
}

// ParseExplainJSON extracts plan node types, index names, sequential scan
// tables, and execution timing from PostgreSQL EXPLAIN (FORMAT JSON) output.
func ParseExplainJSON(raw string) (*ExplainSummary, error) {
	var docs []explainDocument
	if err := json.Unmarshal([]byte(raw), &docs); err != nil {
		return nil, fmt.Errorf("parse EXPLAIN JSON: %w", err)
	}
	if len(docs) == 0 {
		return nil, fmt.Errorf("parse EXPLAIN JSON: empty plan array")
	}
	summary := &ExplainSummary{
		ExecutionMS: docs[0].ExecutionTime,
		RawJSON:     raw,
	}
	var walk func(node explainPlanNode)
	walk = func(node explainPlanNode) {
		if node.NodeType != "" {
			summary.NodeTypes = append(summary.NodeTypes, node.NodeType)
		}
		if node.IndexName != "" {
			summary.IndexNames = append(summary.IndexNames, node.IndexName)
		}
		if node.NodeType == "Seq Scan" && node.RelationName != "" {
			summary.SeqScanTables = append(summary.SeqScanTables, node.RelationName)
		}
		for _, child := range node.Plans {
			walk(child)
		}
	}
	walk(docs[0].Plan)
	return summary, nil
}

// ExplainIndexPlan runs EXPLAIN (ANALYZE, FORMAT JSON) inside a rolled-back
// read-only transaction with `SET LOCAL enable_seqscan = off` and
// `enable_sort = off`, proving that PostgreSQL can satisfy the query's predicate
// and ORDER BY with a matching index even when test tables contain only a few
// rows. Without enable_sort = off, a probe that matches no rows makes "scan any
// index on the leading column, then sort nothing" cost the same as the ordered
// index scan, and table statistics left by other tests decide between them.
func ExplainIndexPlan(ctx context.Context, db *stdsql.DB, query string, args ...any) (*ExplainSummary, error) {
	tx, err := db.BeginTx(ctx, &stdsql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin explain tx: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		return nil, fmt.Errorf("disable seqscan for index viability check: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL enable_sort = off`); err != nil {
		return nil, fmt.Errorf("disable explicit sort for index viability check: %w", err)
	}
	var raw string
	if err := tx.QueryRowContext(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+query, args...).Scan(&raw); err != nil {
		return nil, fmt.Errorf("run explain: %w", err)
	}
	return ParseExplainJSON(raw)
}
