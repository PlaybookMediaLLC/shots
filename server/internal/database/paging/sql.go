package paging

import (
	"fmt"
	"regexp"
	"strings"

	entsql "entgo.io/ent/dialect/sql"
)

var validIdentPartRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// KeysetPredicate returns an Ent SQL selector modifier that applies a
// deterministic composite keyset comparison `(sortCol, idCol) < ($1, $2)` or
// `(sortCol, idCol) > ($1, $2)` aligned with PostgreSQL composite B-tree indexes.
//
// When idCol is empty or equals sortCol, a single-column comparison is emitted.
// Invalid arguments attach an error to the selector rather than emitting broken SQL.
func KeysetPredicate(sortCol, idCol string, dir Direction, key CursorKey, backward bool) func(*entsql.Selector) {
	return func(s *entsql.Selector) {
		if !validColumnRef(sortCol) {
			s.AddError(fmt.Errorf("%w: invalid sort column %q", ErrInvalidPageRequest, sortCol))
			return
		}
		if idCol != "" && !validColumnRef(idCol) {
			s.AddError(fmt.Errorf("%w: invalid id column %q", ErrInvalidPageRequest, idCol))
			return
		}
		if !dir.Valid() {
			s.AddError(fmt.Errorf("%w: invalid sort direction %q", ErrInvalidPageRequest, dir))
			return
		}
		val, err := key.Value()
		if err != nil {
			s.AddError(err)
			return
		}

		effective := dir
		if backward {
			effective = dir.Inverted()
		}

		op := entsql.OpLT
		if effective == Asc {
			op = entsql.OpGT
		}

		sortExpr := qualifyColumn(s, sortCol)
		if idCol == "" || idCol == sortCol {
			s.Where(entsql.P(func(b *entsql.Builder) {
				b.Ident(sortExpr).WriteOp(op).Arg(val)
			}))
			return
		}

		idExpr := qualifyColumn(s, idCol)
		s.Where(entsql.P(func(b *entsql.Builder) {
			b.WriteByte('(').Ident(sortExpr).Comma().Ident(idExpr).WriteByte(')')
			b.WriteOp(op)
			b.WriteByte('(').Arg(val).Comma().Arg(key.ID).WriteByte(')')
		}))
	}
}

// OrderBy returns an Ent SQL selector modifier that applies deterministic
// composite ordering `(sortCol <dir>, idCol <dir>)`, automatically inverting the
// SQL direction when backward is true so Limit+1 fetches rows adjacent to the
// Before cursor.
func OrderBy(sortCol, idCol string, dir Direction, backward bool) func(*entsql.Selector) {
	return func(s *entsql.Selector) {
		if !validColumnRef(sortCol) {
			s.AddError(fmt.Errorf("%w: invalid sort column %q", ErrInvalidPageRequest, sortCol))
			return
		}
		if idCol != "" && !validColumnRef(idCol) {
			s.AddError(fmt.Errorf("%w: invalid id column %q", ErrInvalidPageRequest, idCol))
			return
		}
		if !dir.Valid() {
			s.AddError(fmt.Errorf("%w: invalid sort direction %q", ErrInvalidPageRequest, dir))
			return
		}

		effective := dir
		if backward {
			effective = dir.Inverted()
		}

		suffix := " DESC"
		if effective == Asc {
			suffix = " ASC"
		}

		sortExpr := qualifyColumn(s, sortCol)
		s.OrderExprFunc(func(b *entsql.Builder) {
			b.Ident(sortExpr).WriteString(suffix)
		})

		if idCol != "" && idCol != sortCol {
			idExpr := qualifyColumn(s, idCol)
			s.OrderExprFunc(func(b *entsql.Builder) {
				b.Ident(idExpr).WriteString(suffix)
			})
		}
	}
}

func qualifyColumn(s *entsql.Selector, col string) string {
	if s != nil && s.Table() != nil {
		return s.C(col)
	}
	return col
}

// validColumnRef accepts simple identifiers ("createdAt") or single-qualified
// table.column references ("campaigns.createdAt" or "\"campaigns\".\"createdAt\"").
func validColumnRef(col string) bool {
	if col == "" || strings.ContainsRune(col, '\x00') {
		return false
	}
	parts := strings.Split(col, ".")
	if len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		unquoted := p
		if len(p) >= 2 && p[0] == '"' && p[len(p)-1] == '"' {
			unquoted = p[1 : len(p)-1]
		}
		if !validIdentPartRe.MatchString(unquoted) {
			return false
		}
	}
	return true
}
