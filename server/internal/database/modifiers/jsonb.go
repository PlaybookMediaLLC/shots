package modifiers

import (
	"fmt"

	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
)

// WhereJSONBContains appends a PostgreSQL JSONB containment predicate (`@>`)
// against col or an optional nested JSON path.
//
// All path segments are validated before delegating to sqljson so single-quote
// breakouts cannot occur.
func WhereJSONBContains(col string, value any, path ...string) func(*entsql.Selector) {
	copiedPath := append([]string(nil), path...)
	return func(s *entsql.Selector) {
		if !validColumnRef(col) {
			s.AddError(fmt.Errorf("%w: invalid JSONB column %q", ErrInvalidIdentifier, col))
			return
		}
		if !validJSONPath(copiedPath) {
			s.AddError(fmt.Errorf("%w: invalid JSONB path %v", ErrInvalidJSONPath, copiedPath))
			return
		}
		var opts []sqljson.Option
		if len(copiedPath) > 0 {
			opts = append(opts, sqljson.Path(copiedPath...))
		}
		s.Where(sqljson.ValueContains(qualifyColumn(s, col), value, opts...))
	}
}

// WhereJSONBHasKey appends a predicate asserting that the JSON path exists and
// is not SQL NULL.
func WhereJSONBHasKey(col string, path ...string) func(*entsql.Selector) {
	copiedPath := append([]string(nil), path...)
	return func(s *entsql.Selector) {
		if !validColumnRef(col) {
			s.AddError(fmt.Errorf("%w: invalid JSONB column %q", ErrInvalidIdentifier, col))
			return
		}
		if len(copiedPath) == 0 || !validJSONPath(copiedPath) {
			s.AddError(fmt.Errorf("%w: JSONB path is required and must be valid", ErrInvalidJSONPath))
			return
		}
		s.Where(sqljson.HasKey(qualifyColumn(s, col), sqljson.Path(copiedPath...)))
	}
}

// WhereJSONBPathEQ appends a predicate asserting that the JSON value at path
// equals value.
func WhereJSONBPathEQ(col string, value any, path ...string) func(*entsql.Selector) {
	copiedPath := append([]string(nil), path...)
	return func(s *entsql.Selector) {
		if !validColumnRef(col) {
			s.AddError(fmt.Errorf("%w: invalid JSONB column %q", ErrInvalidIdentifier, col))
			return
		}
		if len(copiedPath) == 0 || !validJSONPath(copiedPath) {
			s.AddError(fmt.Errorf("%w: JSONB path is required and must be valid", ErrInvalidJSONPath))
			return
		}
		s.Where(sqljson.ValueEQ(qualifyColumn(s, col), value, sqljson.Path(copiedPath...)))
	}
}

// WhereJSONBPathNEQ appends a predicate asserting that the JSON value at path
// does not equal value.
func WhereJSONBPathNEQ(col string, value any, path ...string) func(*entsql.Selector) {
	copiedPath := append([]string(nil), path...)
	return func(s *entsql.Selector) {
		if !validColumnRef(col) {
			s.AddError(fmt.Errorf("%w: invalid JSONB column %q", ErrInvalidIdentifier, col))
			return
		}
		if len(copiedPath) == 0 || !validJSONPath(copiedPath) {
			s.AddError(fmt.Errorf("%w: JSONB path is required and must be valid", ErrInvalidJSONPath))
			return
		}
		s.Where(sqljson.ValueNEQ(qualifyColumn(s, col), value, sqljson.Path(copiedPath...)))
	}
}

// WhereJSONBPathIn appends a predicate asserting that the JSON value at path is
// contained in values. An empty values slice emits a safe always-false predicate.
func WhereJSONBPathIn(col string, values []any, path ...string) func(*entsql.Selector) {
	copiedPath := append([]string(nil), path...)
	copiedVals := append([]any(nil), values...)
	return func(s *entsql.Selector) {
		if !validColumnRef(col) {
			s.AddError(fmt.Errorf("%w: invalid JSONB column %q", ErrInvalidIdentifier, col))
			return
		}
		if len(copiedPath) == 0 || !validJSONPath(copiedPath) {
			s.AddError(fmt.Errorf("%w: JSONB path is required and must be valid", ErrInvalidJSONPath))
			return
		}
		if len(copiedVals) == 0 {
			s.Where(entsql.False())
			return
		}
		s.Where(sqljson.ValueIn(qualifyColumn(s, col), copiedVals, sqljson.Path(copiedPath...)))
	}
}

// WhereJSONBStringContains appends a predicate asserting that the JSON string
// value at path contains substr.
func WhereJSONBStringContains(col string, substr string, path ...string) func(*entsql.Selector) {
	copiedPath := append([]string(nil), path...)
	return func(s *entsql.Selector) {
		if !validColumnRef(col) {
			s.AddError(fmt.Errorf("%w: invalid JSONB column %q", ErrInvalidIdentifier, col))
			return
		}
		if len(copiedPath) == 0 || !validJSONPath(copiedPath) {
			s.AddError(fmt.Errorf("%w: JSONB path is required and must be valid", ErrInvalidJSONPath))
			return
		}
		s.Where(sqljson.StringContains(qualifyColumn(s, col), substr, sqljson.Path(copiedPath...)))
	}
}
