package modifiers

import (
	"fmt"

	entsql "entgo.io/ent/dialect/sql"
)

// DistinctOn prepends PostgreSQL `DISTINCT ON (col1, col2, ...)` to the
// selector's projection list while preserving all existing selected columns.
//
// Callers must ensure the query's ORDER BY clause begins with the same columns
// in matching order per PostgreSQL requirements.
func DistinctOn(cols ...string) func(*entsql.Selector) {
	copied := append([]string(nil), cols...)
	return func(s *entsql.Selector) {
		if len(copied) == 0 {
			s.AddError(fmt.Errorf("%w: DistinctOn requires at least one column", ErrInvalidIdentifier))
			return
		}
		for _, col := range copied {
			if !validColumnRef(col) {
				s.AddError(fmt.Errorf("%w: invalid DistinctOn column %q", ErrInvalidIdentifier, col))
				return
			}
		}

		s.SetDistinct(false)
		selected := s.SelectedColumns()

		expr := entsql.ExprFunc(func(b *entsql.Builder) {
			b.WriteString("DISTINCT ON (")
			for i, col := range copied {
				if i > 0 {
					b.Comma()
				}
				b.Ident(qualifyColumn(s, col))
			}
			b.WriteByte(')')
			if len(selected) > 0 {
				b.WriteByte(' ').Ident(selected[0])
			} else {
				b.WriteString(" *")
			}
		})

		s.SelectExpr(expr)
		if len(selected) > 1 {
			s.AppendSelect(selected[1:]...)
		}
	}
}

// OrderNullsLast appends `ORDER BY <col> ASC|DESC NULLS LAST`.
func OrderNullsLast(col string, desc bool) func(*entsql.Selector) {
	return orderWithNulls(col, desc, "NULLS LAST")
}

// OrderNullsFirst appends `ORDER BY <col> ASC|DESC NULLS FIRST`.
func OrderNullsFirst(col string, desc bool) func(*entsql.Selector) {
	return orderWithNulls(col, desc, "NULLS FIRST")
}

func orderWithNulls(col string, desc bool, nullsClause string) func(*entsql.Selector) {
	return func(s *entsql.Selector) {
		if !validColumnRef(col) {
			s.AddError(fmt.Errorf("%w: invalid order column %q", ErrInvalidIdentifier, col))
			return
		}
		dir := " ASC "
		if desc {
			dir = " DESC "
		}
		expr := qualifyColumn(s, col)
		s.OrderExprFunc(func(b *entsql.Builder) {
			b.Ident(expr).WriteString(dir).WriteString(nullsClause)
		})
	}
}

// WhereTextArrayAny appends `WHERE <col> = ANY($1)` binding a non-nil []string
// copy for PostgreSQL array parameter encoding (avoiding large IN (...) plans).
func WhereTextArrayAny(col string, values []string) func(*entsql.Selector) {
	vals := make([]string, len(values))
	copy(vals, values)
	return func(s *entsql.Selector) {
		if !validColumnRef(col) {
			s.AddError(fmt.Errorf("%w: invalid array column %q", ErrInvalidIdentifier, col))
			return
		}
		expr := qualifyColumn(s, col)
		s.Where(entsql.P(func(b *entsql.Builder) {
			b.Ident(expr).WriteString(" = ANY(").Arg(vals).WriteByte(')')
		}))
	}
}
