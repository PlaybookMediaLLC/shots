package modifiers

import (
	"fmt"
	"strconv"
	"strings"

	entsql "entgo.io/ent/dialect/sql"
)

// CoalesceSum returns an Ent-compatible aggregate function (`func(*sql.Selector) string`)
// emitting `COALESCE(SUM(<col>), 0)`.
func CoalesceSum(col string) func(*entsql.Selector) string {
	return func(s *entsql.Selector) string {
		if !validColumnRef(col) {
			s.AddError(fmt.Errorf("%w: invalid CoalesceSum column %q", ErrInvalidIdentifier, col))
			return ""
		}
		return fmt.Sprintf("COALESCE(%s, 0)", entsql.Sum(qualifyColumn(s, col)))
	}
}

// CountDistinct returns an Ent-compatible aggregate function (`func(*sql.Selector) string`)
// emitting `COUNT(DISTINCT <col>)`.
func CountDistinct(col string) func(*entsql.Selector) string {
	return func(s *entsql.Selector) string {
		if !validColumnRef(col) {
			s.AddError(fmt.Errorf("%w: invalid CountDistinct column %q", ErrInvalidIdentifier, col))
			return ""
		}
		return entsql.Count(entsql.Distinct(qualifyColumn(s, col)))
	}
}

// ConditionalCount returns an Ent-compatible aggregate function emitting
// PostgreSQL `COUNT(*) FILTER (WHERE <predicateSQL>)`.
//
// Prefer ConditionalCountWhere (and its typed Filter* builders) whenever values
// are dynamic. ConditionalCount validates predicateSQL to reject empty strings,
// NUL bytes, statement separators (`;`), SQL comments (`--`, `/*`, `*/`), and
// unbalanced quotes or parentheses.
func ConditionalCount(predicateSQL string) func(*entsql.Selector) string {
	return func(s *entsql.Selector) string {
		trimmed := strings.TrimSpace(predicateSQL)
		if err := validateStaticPredicateSQL(trimmed); err != nil {
			s.AddError(err)
			return ""
		}
		return fmt.Sprintf("COUNT(*) FILTER (WHERE %s)", trimmed)
	}
}

// FilterCondition builds a safe, selector-qualified PostgreSQL boolean
// expression for use inside ConditionalCountWhere.
type FilterCondition func(s *entsql.Selector) (string, error)

// ConditionalCountWhere returns an Ent-compatible aggregate function emitting
// `COUNT(*) FILTER (WHERE <cond>)` constructed from safe, typed FilterCondition
// builders so raw untrusted SQL can never be interpolated.
func ConditionalCountWhere(cond FilterCondition) func(*entsql.Selector) string {
	return func(s *entsql.Selector) string {
		if cond == nil {
			s.AddError(fmt.Errorf("%w: filter condition is required", ErrInvalidPredicate))
			return ""
		}
		expr, err := cond(s)
		if err != nil {
			s.AddError(err)
			return ""
		}
		return fmt.Sprintf("COUNT(*) FILTER (WHERE %s)", expr)
	}
}

// ConditionalCountEQ is a shorthand for ConditionalCountWhere(FilterEQ(col, val)).
func ConditionalCountEQ(col, val string) func(*entsql.Selector) string {
	return ConditionalCountWhere(FilterEQ(col, val))
}

// ConditionalCountIn is a shorthand for ConditionalCountWhere(FilterIn(col, values...)).
func ConditionalCountIn(col string, values ...string) func(*entsql.Selector) string {
	return ConditionalCountWhere(FilterIn(col, values...))
}

// ConditionalCountBool is a shorthand for ConditionalCountWhere(FilterBool(col, val)).
func ConditionalCountBool(col string, val bool) func(*entsql.Selector) string {
	return ConditionalCountWhere(FilterBool(col, val))
}

// ConditionalCountIsNull is a shorthand for ConditionalCountWhere(FilterIsNull(col)).
func ConditionalCountIsNull(col string) func(*entsql.Selector) string {
	return ConditionalCountWhere(FilterIsNull(col))
}

// ConditionalCountIsNotNull is a shorthand for ConditionalCountWhere(FilterIsNotNull(col)).
func ConditionalCountIsNotNull(col string) func(*entsql.Selector) string {
	return ConditionalCountWhere(FilterIsNotNull(col))
}

// FilterEQ matches `<col> = '<escaped>'`.
func FilterEQ(col, val string) FilterCondition {
	return filterStringCmp(col, "=", val)
}

// FilterNEQ matches `<col> <> '<escaped>'`.
func FilterNEQ(col, val string) FilterCondition {
	return filterStringCmp(col, "<>", val)
}

func filterStringCmp(col, op, val string) FilterCondition {
	return func(s *entsql.Selector) (string, error) {
		if !validColumnRef(col) {
			return "", fmt.Errorf("%w: invalid filter column %q", ErrInvalidIdentifier, col)
		}
		lit, err := quotePGStringLiteral(val)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s %s %s", qualifyColumn(s, col), op, lit), nil
	}
}

// FilterIn matches `<col> IN ('v1', 'v2', ...)`. An empty slice emits `FALSE`.
func FilterIn(col string, values ...string) FilterCondition {
	copied := append([]string(nil), values...)
	return func(s *entsql.Selector) (string, error) {
		if !validColumnRef(col) {
			return "", fmt.Errorf("%w: invalid filter column %q", ErrInvalidIdentifier, col)
		}
		if len(copied) == 0 {
			return "FALSE", nil
		}
		parts := make([]string, len(copied))
		for i, v := range copied {
			lit, err := quotePGStringLiteral(v)
			if err != nil {
				return "", err
			}
			parts[i] = lit
		}
		return fmt.Sprintf("%s IN (%s)", qualifyColumn(s, col), strings.Join(parts, ", ")), nil
	}
}

// FilterBool matches `<col> IS TRUE` or `<col> IS FALSE`.
func FilterBool(col string, val bool) FilterCondition {
	return func(s *entsql.Selector) (string, error) {
		if !validColumnRef(col) {
			return "", fmt.Errorf("%w: invalid filter column %q", ErrInvalidIdentifier, col)
		}
		if val {
			return fmt.Sprintf("%s IS TRUE", qualifyColumn(s, col)), nil
		}
		return fmt.Sprintf("%s IS FALSE", qualifyColumn(s, col)), nil
	}
}

// FilterIsNull matches `<col> IS NULL`.
func FilterIsNull(col string) FilterCondition {
	return func(s *entsql.Selector) (string, error) {
		if !validColumnRef(col) {
			return "", fmt.Errorf("%w: invalid filter column %q", ErrInvalidIdentifier, col)
		}
		return fmt.Sprintf("%s IS NULL", qualifyColumn(s, col)), nil
	}
}

// FilterIsNotNull matches `<col> IS NOT NULL`.
func FilterIsNotNull(col string) FilterCondition {
	return func(s *entsql.Selector) (string, error) {
		if !validColumnRef(col) {
			return "", fmt.Errorf("%w: invalid filter column %q", ErrInvalidIdentifier, col)
		}
		return fmt.Sprintf("%s IS NOT NULL", qualifyColumn(s, col)), nil
	}
}

// FilterIntEQ matches `<col> = <n>`.
func FilterIntEQ(col string, n int64) FilterCondition { return filterIntCmp(col, "=", n) }

// FilterIntGT matches `<col> > <n>`.
func FilterIntGT(col string, n int64) FilterCondition { return filterIntCmp(col, ">", n) }

// FilterIntGTE matches `<col> >= <n>`.
func FilterIntGTE(col string, n int64) FilterCondition { return filterIntCmp(col, ">=", n) }

// FilterIntLT matches `<col> < <n>`.
func FilterIntLT(col string, n int64) FilterCondition { return filterIntCmp(col, "<", n) }

// FilterIntLTE matches `<col> <= <n>`.
func FilterIntLTE(col string, n int64) FilterCondition { return filterIntCmp(col, "<=", n) }

func filterIntCmp(col, op string, n int64) FilterCondition {
	return func(s *entsql.Selector) (string, error) {
		if !validColumnRef(col) {
			return "", fmt.Errorf("%w: invalid filter column %q", ErrInvalidIdentifier, col)
		}
		return fmt.Sprintf("%s %s %s", qualifyColumn(s, col), op, strconv.FormatInt(n, 10)), nil
	}
}

// FilterAnd combines conditions with `AND`.
func FilterAnd(conds ...FilterCondition) FilterCondition {
	return filterCombine(" AND ", conds...)
}

// FilterOr combines conditions with `OR`.
func FilterOr(conds ...FilterCondition) FilterCondition {
	return filterCombine(" OR ", conds...)
}

// FilterNot negates a condition with `NOT (...)`.
func FilterNot(cond FilterCondition) FilterCondition {
	return func(s *entsql.Selector) (string, error) {
		if cond == nil {
			return "", fmt.Errorf("%w: nil filter condition", ErrInvalidPredicate)
		}
		expr, err := cond(s)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("NOT (%s)", expr), nil
	}
}

func filterCombine(op string, conds ...FilterCondition) FilterCondition {
	copied := append([]FilterCondition(nil), conds...)
	return func(s *entsql.Selector) (string, error) {
		if len(copied) == 0 {
			return "", fmt.Errorf("%w: at least one filter condition is required", ErrInvalidPredicate)
		}
		parts := make([]string, 0, len(copied))
		for _, c := range copied {
			if c == nil {
				return "", fmt.Errorf("%w: nil filter condition", ErrInvalidPredicate)
			}
			expr, err := c(s)
			if err != nil {
				return "", err
			}
			parts = append(parts, "("+expr+")")
		}
		return strings.Join(parts, op), nil
	}
}

func quotePGStringLiteral(val string) (string, error) {
	if strings.ContainsRune(val, '\x00') {
		return "", fmt.Errorf("%w: filter literal contains NUL byte", ErrInvalidPredicate)
	}
	return "'" + strings.ReplaceAll(val, "'", "''") + "'", nil
}

// validateStaticPredicateSQL performs structural defense-in-depth validation on
// static predicate SQL strings passed to ConditionalCount.
func validateStaticPredicateSQL(sqlStr string) error {
	if sqlStr == "" {
		return fmt.Errorf("%w: predicate SQL must not be empty", ErrInvalidPredicate)
	}
	if strings.ContainsRune(sqlStr, '\x00') {
		return fmt.Errorf("%w: predicate SQL contains NUL byte", ErrInvalidPredicate)
	}

	var inSingle, inDouble bool
	depth := 0
	for i := 0; i < len(sqlStr); i++ {
		ch := sqlStr[i]
		if inSingle {
			if ch == '\'' {
				if i+1 < len(sqlStr) && sqlStr[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			if ch == '"' {
				if i+1 < len(sqlStr) && sqlStr[i+1] == '"' {
					i++
					continue
				}
				inDouble = false
			}
			continue
		}

		switch ch {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case ';':
			return fmt.Errorf("%w: predicate SQL must not contain ';'", ErrInvalidPredicate)
		case '-':
			if i+1 < len(sqlStr) && sqlStr[i+1] == '-' {
				return fmt.Errorf("%w: predicate SQL must not contain SQL comments", ErrInvalidPredicate)
			}
		case '/':
			if i+1 < len(sqlStr) && sqlStr[i+1] == '*' {
				return fmt.Errorf("%w: predicate SQL must not contain SQL comments", ErrInvalidPredicate)
			}
		case '*':
			if i+1 < len(sqlStr) && sqlStr[i+1] == '/' {
				return fmt.Errorf("%w: predicate SQL must not contain SQL comments", ErrInvalidPredicate)
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return fmt.Errorf("%w: unbalanced parentheses in predicate SQL", ErrInvalidPredicate)
			}
		}
	}
	if inSingle || inDouble {
		return fmt.Errorf("%w: unterminated quote in predicate SQL", ErrInvalidPredicate)
	}
	if depth != 0 {
		return fmt.Errorf("%w: unbalanced parentheses in predicate SQL", ErrInvalidPredicate)
	}
	return nil
}
