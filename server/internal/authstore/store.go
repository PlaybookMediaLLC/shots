// Package authstore serves the web's Better Auth adapter. Better Auth keeps
// its password, session, 2FA, SSO, and SCIM logic in the web tier, but its rows
// live in the backend database; the web reaches them only through this store.
package authstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ErrInvalid reports a request naming an unknown model, field, or operator.
var ErrInvalid = errors.New("invalid auth store request")

// tables are the Better Auth models; no product table is reachable here.
var tables = map[string]bool{
	"account": true, "apikey": true, "invitation": true, "member": true, "organization": true,
	"scimProvider": true, "session": true, "ssoProvider": true, "twoFactor": true, "user": true,
	"verification": true,
	"oauthClient":  true, "oauthRefreshToken": true, "oauthAccessToken": true, "oauthConsent": true, "jwks": true,
}

type Where struct {
	Connector string `json:"connector"`
	Field     string `json:"field"`
	Mode      string `json:"mode"`
	Operator  string `json:"operator"`
	Value     any    `json:"value"`
}

type Request struct {
	ActorSessionID string             `json:"actorSessionId,omitempty"`
	Data           map[string]any     `json:"data"`
	Increment      map[string]float64 `json:"increment"`
	Limit          int                `json:"limit"`
	Model          string             `json:"model"`
	Offset         int                `json:"offset"`
	Op             string             `json:"op"`
	Select         []string           `json:"select"`
	SortBy         *struct {
		Direction string `json:"direction"`
		Field     string `json:"field"`
	} `json:"sortBy"`
	Where []Where `json:"where"`
	// Join nests related rows into a read, as Better Auth's native joins do, so
	// a session and its user arrive in one call instead of two.
	Join map[string]Join `json:"join,omitempty"`
}

// Join reads a model's rows whose On.To equals the base row's On.From.
type Join struct {
	Limit    int    `json:"limit"`
	On       JoinOn `json:"on"`
	Relation string `json:"relation"`
}

// JoinOn names the base row's field and the joined model's matching field.
type JoinOn struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Result carries exactly one of a row, rows, or a count, by operation.
type Result struct {
	Count *int64           `json:"count,omitempty"`
	Row   map[string]any   `json:"row"`
	Rows  []map[string]any `json:"rows,omitempty"`
}

type executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type Store struct {
	executor   executor
	db         *sql.DB
	mu         sync.Mutex
	columnsPtr atomic.Pointer[map[string]map[string]string]
}

func New(db *sql.DB) *Store { return &Store{db: db} }

// schema reads the live column types once, so the allowlist always matches the
// migrated tables instead of a hand-kept copy.
func (s *Store) schema(ctx context.Context) (map[string]map[string]string, error) {
	if cached := s.columnsPtr.Load(); cached != nil {
		return *cached, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cached := s.columnsPtr.Load(); cached != nil {
		return *cached, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT table_name, column_name, data_type FROM information_schema.columns
		WHERE table_schema = current_schema()`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := map[string]map[string]string{}
	for rows.Next() {
		var table, column, kind string
		if err := rows.Scan(&table, &column, &kind); err != nil {
			return nil, err
		}
		if tables[table] {
			if columns[table] == nil {
				columns[table] = map[string]string{}
			}
			columns[table][column] = kind
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.columnsPtr.Store(&columns)
	return columns, nil
}

func quote(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

type query struct {
	args    []any
	columns map[string]string
	table   string
	guard   string
}

func (q *query) param(column string, value any) (string, error) {
	coerced, err := coerce(q.columns[column], value)
	if err != nil {
		return "", err
	}
	q.args = append(q.args, coerced)
	return fmt.Sprintf("$%d", len(q.args)), nil
}

func (q *query) field(name string) (string, error) {
	if _, ok := q.columns[name]; !ok {
		return "", fmt.Errorf("%w: field %q", ErrInvalid, name)
	}
	return quote(name), nil
}

// coerce converts a JSON value into the column's Go type. Better Auth sends
// dates as ISO strings because the adapter declares no native date support.
func coerce(kind string, value any) (any, error) {
	if value == nil {
		return nil, nil
	}
	switch {
	case strings.HasPrefix(kind, "timestamp"):
		text, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("%w: date value", ErrInvalid)
		}
		parsed, err := time.Parse(time.RFC3339Nano, text)
		if err != nil {
			return nil, fmt.Errorf("%w: date value", ErrInvalid)
		}
		return parsed.UTC(), nil
	case kind == "integer" || kind == "bigint" || kind == "smallint":
		number, ok := value.(float64)
		if !ok || number != math.Trunc(number) {
			return nil, fmt.Errorf("%w: integer value", ErrInvalid)
		}
		return int64(number), nil
	case kind == "boolean":
		flag, ok := value.(bool)
		if !ok {
			return nil, fmt.Errorf("%w: boolean value", ErrInvalid)
		}
		return flag, nil
	}
	text, ok := value.(string)
	if !ok {
		return nil, fmt.Errorf("%w: text value", ErrInvalid)
	}
	return text, nil
}

func escapeLike(value string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value)
}

func (q *query) clause(where Where) (string, error) {
	column, err := q.field(where.Field)
	if err != nil {
		return "", err
	}
	insensitive := where.Mode == "insensitive" && q.columns[where.Field] == "text"
	if insensitive {
		column = "lower(" + column + ")"
	}
	compare := func(operator string) (string, error) {
		value := where.Value
		if text, ok := value.(string); ok && insensitive {
			value = strings.ToLower(text)
		}
		placeholder, err := q.param(where.Field, value)
		return column + " " + operator + " " + placeholder, err
	}
	like := func(prefix, suffix string) (string, error) {
		text, ok := where.Value.(string)
		if !ok {
			return "", fmt.Errorf("%w: pattern value", ErrInvalid)
		}
		if insensitive {
			text = strings.ToLower(text)
		}
		q.args = append(q.args, prefix+escapeLike(text)+suffix)
		return fmt.Sprintf(`%s LIKE $%d ESCAPE '\'`, column, len(q.args)), nil
	}
	switch where.Operator {
	case "", "eq":
		if where.Value == nil {
			return column + " IS NULL", nil
		}
		return compare("=")
	case "ne":
		if where.Value == nil {
			return column + " IS NOT NULL", nil
		}
		return compare("<>")
	case "lt":
		return compare("<")
	case "lte":
		return compare("<=")
	case "gt":
		return compare(">")
	case "gte":
		return compare(">=")
	case "contains":
		return like("%", "%")
	case "starts_with":
		return like("", "%")
	case "ends_with":
		return like("%", "")
	case "in", "not_in":
		values, ok := where.Value.([]any)
		if !ok {
			return "", fmt.Errorf("%w: list value", ErrInvalid)
		}
		if len(values) == 0 {
			if where.Operator == "in" {
				return "FALSE", nil
			}
			return "TRUE", nil
		}
		placeholders := make([]string, len(values))
		for index, value := range values {
			if text, ok := value.(string); ok && insensitive {
				value = strings.ToLower(text)
			}
			placeholder, err := q.param(where.Field, value)
			if err != nil {
				return "", err
			}
			placeholders[index] = placeholder
		}
		operator := "IN"
		if where.Operator == "not_in" {
			operator = "NOT IN"
		}
		return column + " " + operator + " (" + strings.Join(placeholders, ", ") + ")", nil
	}
	return "", fmt.Errorf("%w: operator %q", ErrInvalid, where.Operator)
}

// filter matches the Prisma adapter: every AND clause holds, and at least one
// OR clause holds when any are given.
func (q *query) filter(where []Where) (string, error) {
	var and, or []string
	if q.guard != "" {
		and = append(and, q.guard)
	}
	for _, item := range where {
		clause, err := q.clause(item)
		if err != nil {
			return "", err
		}
		if item.Connector == "OR" {
			or = append(or, clause)
		} else {
			and = append(and, clause)
		}
	}
	if len(or) > 0 {
		and = append(and, "("+strings.Join(or, " OR ")+")")
	}
	if len(and) == 0 {
		return "TRUE", nil
	}
	return strings.Join(and, " AND "), nil
}

func (q *query) assignments(data map[string]any) ([]string, error) {
	sets := make([]string, 0, len(data))
	for name, value := range data {
		column, err := q.field(name)
		if err != nil {
			return nil, err
		}
		placeholder, err := q.param(name, value)
		if err != nil {
			return nil, err
		}
		sets = append(sets, column+" = "+placeholder)
	}
	return sets, nil
}

func (q *query) selection(fields []string) (string, error) {
	if len(fields) == 0 {
		return "*", nil
	}
	columns := make([]string, len(fields))
	for index, name := range fields {
		column, err := q.field(name)
		if err != nil {
			return "", err
		}
		columns[index] = column
	}
	return strings.Join(columns, ", "), nil
}

// Execute runs one adapter operation. Single-row writes lock exactly one
// matching row, so a non-unique filter never changes more than one record.
func (s *Store) Execute(ctx context.Context, request Request) (*Result, error) {
	request, err := scopeSCIMRequest(request)
	if err != nil {
		return nil, err
	}
	if !tables[request.Model] {
		return nil, fmt.Errorf("%w: model %q", ErrInvalid, request.Model)
	}
	schema, err := s.schema(ctx)
	if err != nil {
		return nil, err
	}
	if request.Model == "member" && request.Op != "findOne" && request.Op != "findMany" && request.Op != "count" && s.executor == nil {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		actor := ""
		if request.ActorSessionID != "" {
			if err = tx.QueryRowContext(ctx, `SELECT s."userId" FROM session s JOIN "user" u ON u.id=s."userId" WHERE s.id=$1 AND s."expiresAt">now() AND NOT coalesce(u.banned,false) FOR SHARE OF s,u`, request.ActorSessionID).Scan(&actor); err != nil {
				return nil, fmt.Errorf("%w: actor session is no longer active", ErrInvalid)
			}
		}
		if _, err = tx.ExecContext(ctx, `SELECT set_config('platform.activity_actor',$1,true)`, actor); err != nil {
			return nil, err
		}
		scoped := &Store{db: s.db, executor: tx}
		scoped.columnsPtr.Store(&schema)
		result, err := scoped.Execute(ctx, request)
		if err != nil {
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return result, nil
	}
	q := &query{columns: schema[request.Model], table: quote(request.Model)}
	if (request.Model == "oauthRefreshToken" || request.Model == "oauthAccessToken") &&
		(request.Op == "findOne" || request.Op == "findMany" || request.Op == "count") {
		q.guard = oauthTokenGuard(q.table)
	}
	switch request.Op {
	case "create":
		names, values := []string{}, []string{}
		for name, value := range request.Data {
			column, err := q.field(name)
			if err != nil {
				return nil, err
			}
			placeholder, err := q.param(name, value)
			if err != nil {
				return nil, err
			}
			names, values = append(names, column), append(values, placeholder)
		}
		if len(names) == 0 {
			return nil, fmt.Errorf("%w: empty create", ErrInvalid)
		}
		return s.one(ctx, fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) RETURNING *", q.table,
			strings.Join(names, ", "), strings.Join(values, ", ")), q.args)
	case "findOne", "findMany":
		columns, err := q.selection(request.Select)
		if err != nil {
			return nil, err
		}
		filter, err := q.filter(request.Where)
		if err != nil {
			return nil, err
		}
		statement := fmt.Sprintf("SELECT %s FROM %s WHERE %s", columns, q.table, filter)
		if request.SortBy != nil {
			column, err := q.field(request.SortBy.Field)
			if err != nil {
				return nil, err
			}
			direction := "ASC"
			if strings.EqualFold(request.SortBy.Direction, "desc") {
				direction = "DESC"
			}
			statement += " ORDER BY " + column + " " + direction
		}
		if request.Op == "findOne" {
			result, err := s.one(ctx, statement+" LIMIT 1", q.args)
			if err != nil {
				return nil, err
			}
			return s.joined(ctx, request, result)
		}
		limit := request.Limit
		if limit <= 0 {
			limit = defaultFindManyLimit
		}
		statement += fmt.Sprintf(" LIMIT %d", limit)
		if request.Offset > 0 {
			statement += fmt.Sprintf(" OFFSET %d", request.Offset)
		}
		rows, err := s.rows(ctx, statement, q.args)
		if err != nil {
			return nil, err
		}
		if rows == nil {
			rows = []map[string]any{}
		}
		return s.joined(ctx, request, &Result{Rows: rows})
	case "count":
		filter, err := q.filter(request.Where)
		if err != nil {
			return nil, err
		}
		var count int64
		if err := s.runner().QueryRowContext(ctx, fmt.Sprintf("SELECT count(*) FROM %s WHERE %s", q.table, filter), q.args...).Scan(&count); err != nil {
			return nil, err
		}
		return &Result{Count: &count}, nil
	case "update", "incrementOne":
		sets, err := q.assignments(request.Data)
		if err != nil {
			return nil, err
		}
		for name, delta := range request.Increment {
			column, err := q.field(name)
			if err != nil {
				return nil, err
			}
			if delta != math.Trunc(delta) {
				return nil, fmt.Errorf("%w: increment", ErrInvalid)
			}
			q.args = append(q.args, int64(delta))
			sets = append(sets, fmt.Sprintf("%s = %s + $%d", column, column, len(q.args)))
		}
		if len(sets) == 0 {
			return nil, fmt.Errorf("%w: empty update", ErrInvalid)
		}
		filter, err := q.filter(request.Where)
		if err != nil {
			return nil, err
		}
		return s.one(ctx, fmt.Sprintf(`WITH target AS (SELECT ctid FROM %[1]s WHERE %[2]s LIMIT 1 FOR UPDATE)
			UPDATE %[1]s AS x SET %[3]s FROM target WHERE x.ctid = target.ctid RETURNING x.*`,
			q.table, filter, strings.Join(sets, ", ")), q.args)
	case "updateMany":
		sets, err := q.assignments(request.Data)
		if err != nil {
			return nil, err
		}
		if len(sets) == 0 {
			return nil, fmt.Errorf("%w: empty update", ErrInvalid)
		}
		filter, err := q.filter(request.Where)
		if err != nil {
			return nil, err
		}
		return s.affected(ctx, fmt.Sprintf("UPDATE %s SET %s WHERE %s", q.table, strings.Join(sets, ", "), filter), q.args)
	case "delete", "consumeOne":
		filter, err := q.filter(request.Where)
		if err != nil {
			return nil, err
		}
		return s.one(ctx, fmt.Sprintf(`DELETE FROM %[1]s WHERE ctid = (SELECT ctid FROM %[1]s WHERE %[2]s LIMIT 1 FOR UPDATE) RETURNING *`,
			q.table, filter), q.args)
	case "deleteMany":
		filter, err := q.filter(request.Where)
		if err != nil {
			return nil, err
		}
		return s.affected(ctx, fmt.Sprintf("DELETE FROM %s WHERE %s", q.table, filter), q.args)
	}
	return nil, fmt.Errorf("%w: operation %q", ErrInvalid, request.Op)
}

// joined nests each join's rows under its model name. Every join is an
// ordinary read of that model through Execute (or a SQL-bounded chunked read
// with the exact same scoping and guards), batched per joined model via IN (...)
// instead of N+1 sequential queries.
func (s *Store) joined(ctx context.Context, request Request, result *Result) (*Result, error) {
	rows := result.Rows
	if request.Op == "findOne" {
		if result.Row == nil {
			return result, nil
		}
		rows = []map[string]any{result.Row}
	}
	const joinChunkSize = 1000
	for model, join := range request.Join {
		one := join.Relation == "one-to-one"
		if !one && join.Relation != "one-to-many" {
			return nil, fmt.Errorf("%w: join relation %q", ErrInvalid, join.Relation)
		}
		if len(rows) == 0 {
			continue
		}
		seen := make(map[string]struct{}, len(rows))
		values := make([]any, 0, len(rows))
		for _, row := range rows {
			value, selected := row[join.On.From]
			if !selected {
				return nil, fmt.Errorf("%w: join %q needs %q selected", ErrInvalid, model, join.On.From)
			}
			if value == nil {
				continue
			}
			key := fmt.Sprint(value)
			if _, ok := seen[key]; !ok {
				seen[key] = struct{}{}
				values = append(values, value)
			}
		}
		grouped := make(map[string][]map[string]any, len(values))
		if len(values) == 1 {
			read := Request{Model: model, Op: "findMany", Limit: join.Limit, Where: []Where{{Field: join.On.To, Value: values[0]}}}
			if one {
				read.Op = "findOne"
			}
			found, err := s.Execute(ctx, read)
			if err != nil {
				return nil, err
			}
			key := fmt.Sprint(values[0])
			if one {
				if found.Row != nil {
					grouped[key] = []map[string]any{found.Row}
				}
			} else {
				grouped[key] = found.Rows
			}
		} else if len(values) > 1 {
			perParentLimit := join.Limit
			if one {
				perParentLimit = 1
			}
			for start := 0; start < len(values); start += joinChunkSize {
				chunk := values[start:min(start+joinChunkSize, len(values))]
				foundRows, err := s.joinedChunk(ctx, model, join.On.To, chunk, perParentLimit)
				if err != nil {
					return nil, err
				}
				for _, item := range foundRows {
					key := fmt.Sprint(item[join.On.To])
					if one {
						if len(grouped[key]) == 0 {
							grouped[key] = []map[string]any{item}
						}
						continue
					}
					if perParentLimit > 0 && len(grouped[key]) >= perParentLimit {
						continue
					}
					grouped[key] = append(grouped[key], item)
				}
			}
		}
		for _, row := range rows {
			value := row[join.On.From]
			if value == nil {
				if one {
					row[model] = nil
				} else {
					row[model] = []map[string]any{}
				}
				continue
			}
			matched := grouped[fmt.Sprint(value)]
			if one {
				if len(matched) > 0 {
					row[model] = matched[0]
				} else {
					row[model] = nil
				}
			} else if matched == nil {
				row[model] = []map[string]any{}
			} else {
				row[model] = matched
			}
		}
	}
	return result, nil
}

const defaultFindManyLimit = 10000

func oauthTokenGuard(table string) string {
	return fmt.Sprintf(`EXISTS (SELECT 1 FROM "session" s JOIN "user" u ON u.id=s."userId"
			WHERE s.id=%[1]s."sessionId" AND s."userId"=%[1]s."userId" AND s."expiresAt">now()
			AND (NOT coalesce(u.banned,false) OR u."banExpires"<now()))`, table)
}

// joinedChunk loads joined child rows for a chunk of parent keys, enforcing the
// same table allowlist, SCIM scoping, and OAuth token session guards as Execute
// while pushing per-parent limits into SQL via ROW_NUMBER() windowing.
func (s *Store) joinedChunk(ctx context.Context, model, toField string, chunk []any, perParentLimit int) ([]map[string]any, error) {
	req, err := scopeSCIMRequest(Request{
		Model: model,
		Op:    "findMany",
		Where: []Where{{Field: toField, Operator: "in", Value: chunk}},
	})
	if err != nil {
		return nil, err
	}
	if !tables[req.Model] {
		return nil, fmt.Errorf("%w: model %q", ErrInvalid, req.Model)
	}
	schema, err := s.schema(ctx)
	if err != nil {
		return nil, err
	}
	q := &query{columns: schema[req.Model], table: quote(req.Model)}
	if req.Model == "oauthRefreshToken" || req.Model == "oauthAccessToken" {
		q.guard = oauthTokenGuard(q.table)
	}
	filter, err := q.filter(req.Where)
	if err != nil {
		return nil, err
	}
	effectiveLimit := perParentLimit
	if effectiveLimit <= 0 {
		effectiveLimit = defaultFindManyLimit
	}
	partitionCol, err := q.field(toField)
	if err != nil {
		return nil, err
	}
	colNames := make([]string, 0, len(q.columns))
	for name := range q.columns {
		colNames = append(colNames, name)
	}
	sort.Strings(colNames)
	quotedCols := make([]string, len(colNames))
	for i, name := range colNames {
		quotedCols[i] = quote(name)
	}
	colList := strings.Join(quotedCols, ", ")
	q.args = append(q.args, effectiveLimit)
	statement := fmt.Sprintf(
		"SELECT %[1]s FROM (SELECT %[1]s, ROW_NUMBER() OVER (PARTITION BY %[2]s) AS _authstore_rn FROM %[3]s WHERE %[4]s) AS _authstore_j WHERE _authstore_rn <= $%[5]d",
		colList, partitionCol, q.table, filter, len(q.args),
	)
	return s.rows(ctx, statement, q.args)
}

func (s *Store) affected(ctx context.Context, statement string, args []any) (*Result, error) {
	result, err := s.runner().ExecContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	return &Result{Count: &count}, nil
}

func (s *Store) one(ctx context.Context, statement string, args []any) (*Result, error) {
	rows, err := s.rows(ctx, statement, args)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return &Result{}, nil
	}
	return &Result{Row: rows[0]}, nil
}

func (s *Store) rows(ctx context.Context, statement string, args []any) ([]map[string]any, error) {
	rows, err := s.runner().QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var result []map[string]any
	for rows.Next() {
		values := make([]any, len(names))
		pointers := make([]any, len(names))
		for index := range values {
			pointers[index] = &values[index]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(names))
		for index, name := range names {
			switch value := values[index].(type) {
			case time.Time:
				row[name] = value.UTC().Format("2006-01-02T15:04:05.000Z07:00")
			case []byte:
				row[name] = string(value)
			default:
				row[name] = value
			}
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (s *Store) runner() executor {
	if s.executor != nil {
		return s.executor
	}
	return s.db
}
