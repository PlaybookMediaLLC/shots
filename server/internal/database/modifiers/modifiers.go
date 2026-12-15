package modifiers

import (
	"errors"
	"regexp"
	"strings"

	entsql "entgo.io/ent/dialect/sql"
)

var (
	// ErrInvalidIdentifier indicates an empty or unsafe SQL column/table identifier.
	ErrInvalidIdentifier = errors.New("modifiers: invalid SQL identifier")

	// ErrInvalidJSONPath indicates an empty or unsafe JSONB path segment.
	ErrInvalidJSONPath = errors.New("modifiers: invalid JSONB path")

	// ErrInvalidPredicate indicates an empty or unsafe SQL filter predicate.
	ErrInvalidPredicate = errors.New("modifiers: invalid SQL predicate")
)

var (
	validIdentPartRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	validJSONSegRe   = regexp.MustCompile(`^([A-Za-z0-9_.:-]+|\[[0-9]+\])$`)
)

// qualifyColumn returns a selector-qualified column reference when s has a
// table, or a safely quoted column identifier otherwise.
func qualifyColumn(s *entsql.Selector, col string) string {
	if s != nil && s.Table() != nil {
		return s.C(col)
	}
	if s != nil {
		return s.Quote(col)
	}
	return col
}

// validColumnRef accepts simple identifiers ("createdAt") or single-qualified
// table.column references ("campaigns.createdAt" or `"campaigns"."createdAt"`).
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

func validJSONPath(path []string) bool {
	for _, seg := range path {
		if seg == "" || strings.ContainsRune(seg, '\x00') || !validJSONSegRe.MatchString(seg) {
			return false
		}
	}
	return true
}
