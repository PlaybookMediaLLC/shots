package paging

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	entsql "entgo.io/ent/dialect/sql"
)

const (
	// DefaultPageLimit is applied when PageRequest.Limit is omitted (0) and no
	// custom DefaultLimit is provided.
	DefaultPageLimit = 25

	// MaxPageLimit is the upper bound enforced when PageRequest.MaxLimit is omitted (0).
	MaxPageLimit = 100

	// MaxPageOffset is the default upper bound for bounded offset queries.
	MaxPageOffset = 10000
)

var (
	// ErrInvalidCursor indicates a malformed, tampered, unsupported-version, or
	// sort-mismatched pagination cursor token.
	ErrInvalidCursor = errors.New("paging: invalid cursor")

	// ErrInvalidPageRequest indicates invalid pagination bounds or conflicting
	// cursor/offset parameters.
	ErrInvalidPageRequest = errors.New("paging: invalid page request")
)

// Direction represents a deterministic sort ordering direction.
type Direction string

const (
	// Asc sorts ascending (smallest values first).
	Asc Direction = "asc"
	// Desc sorts descending (largest values first).
	Desc Direction = "desc"
)

// Valid reports whether d is a recognized sort direction.
func (d Direction) Valid() bool {
	return d == Asc || d == Desc
}

// Inverted returns the opposite sort direction for backward keyset scans.
func (d Direction) Inverted() Direction {
	if d == Asc {
		return Desc
	}
	return Asc
}

// Page is the canonical generic paginated response envelope.
type Page[T any] struct {
	Items       []T     `json:"items"`
	NextCursor  *string `json:"nextCursor,omitempty"`
	PrevCursor  *string `json:"prevCursor,omitempty"`
	HasNextPage bool    `json:"hasNextPage"`
	HasPrevPage bool    `json:"hasPrevPage"`
	TotalCount  *int    `json:"totalCount,omitempty"`
}

// PageRequest captures caller pagination parameters and endpoint bounds.
type PageRequest struct {
	Limit        int       `json:"limit"`
	DefaultLimit int       `json:"-"`
	MaxLimit     int       `json:"-"`
	After        string    `json:"after,omitempty"`
	Before       string    `json:"before,omitempty"`
	Offset       int       `json:"offset,omitempty"`
	IncludeTotal bool      `json:"includeTotal,omitempty"`
	SortField    string    `json:"sortField,omitempty"`
	SortDir      Direction `json:"sortDir,omitempty"`
}

// Normalize validates the request bounds and returns a normalized copy with
// effective DefaultLimit, MaxLimit, Limit, and SortDir populated.
func (r PageRequest) Normalize() (PageRequest, error) {
	out := r

	if out.MaxLimit < 0 {
		return PageRequest{}, fmt.Errorf("%w: max limit must be positive", ErrInvalidPageRequest)
	}
	if out.MaxLimit == 0 {
		out.MaxLimit = MaxPageLimit
	}

	if out.DefaultLimit < 0 {
		return PageRequest{}, fmt.Errorf("%w: default limit must be positive", ErrInvalidPageRequest)
	}
	if out.DefaultLimit == 0 {
		out.DefaultLimit = min(DefaultPageLimit, out.MaxLimit)
	}
	if out.DefaultLimit > out.MaxLimit {
		return PageRequest{}, fmt.Errorf("%w: default limit %d exceeds max limit %d", ErrInvalidPageRequest, out.DefaultLimit, out.MaxLimit)
	}

	if out.Limit < 0 {
		return PageRequest{}, fmt.Errorf("%w: limit must be non-negative", ErrInvalidPageRequest)
	}
	if out.Limit == 0 {
		out.Limit = out.DefaultLimit
	}
	if out.Limit > out.MaxLimit {
		return PageRequest{}, fmt.Errorf("%w: limit %d exceeds max limit %d", ErrInvalidPageRequest, out.Limit, out.MaxLimit)
	}

	if out.After != "" && strings.TrimSpace(out.After) == "" {
		return PageRequest{}, fmt.Errorf("%w: after cursor is blank", ErrInvalidCursor)
	}
	if out.Before != "" && strings.TrimSpace(out.Before) == "" {
		return PageRequest{}, fmt.Errorf("%w: before cursor is blank", ErrInvalidCursor)
	}
	if out.After != "" && out.Before != "" {
		return PageRequest{}, fmt.Errorf("%w: after and before cursors cannot both be set", ErrInvalidPageRequest)
	}

	if out.Offset < 0 {
		return PageRequest{}, fmt.Errorf("%w: offset must be non-negative", ErrInvalidPageRequest)
	}
	if out.Offset > 0 && (out.After != "" || out.Before != "") {
		return PageRequest{}, fmt.Errorf("%w: offset cannot be combined with cursor pagination", ErrInvalidPageRequest)
	}

	if out.SortDir == "" {
		out.SortDir = Desc
	} else if !out.SortDir.Valid() {
		return PageRequest{}, fmt.Errorf("%w: unsupported sort direction %q", ErrInvalidPageRequest, out.SortDir)
	}

	return out, nil
}

// Validate checks whether r is valid without returning the normalized copy.
func (r PageRequest) Validate() error {
	_, err := r.Normalize()
	return err
}

// IsBackward reports whether the request paginates backward using Before.
func (r PageRequest) IsBackward() bool {
	return r.Before != ""
}

// HasCursor reports whether either After or Before is set.
func (r PageRequest) HasCursor() bool {
	return r.After != "" || r.Before != ""
}

// CursorToken returns the active cursor token (Before if backward, otherwise After).
func (r PageRequest) CursorToken() string {
	if r.Before != "" {
		return r.Before
	}
	return r.After
}

// FetchLimit returns Limit + 1 for fetch-ahead page-boundary detection.
// Call Normalize first to ensure Limit is populated.
func (r PageRequest) FetchLimit() int {
	if r.Limit <= 0 {
		return DefaultPageLimit + 1
	}
	return r.Limit + 1
}

// BuildPage slices a Limit+1 query result into a Page[T], reversing backward
// keyset pages back into logical sort order and signing NextCursor/PrevCursor
// tokens using codec.
//
// If codec is nil, DefaultCodecFromEnv() is used when encoding cursors.
func BuildPage[T any](
	codec *Codec,
	req PageRequest,
	fetched []T,
	keyFn func(T) CursorKey,
	total *int,
) (Page[T], error) {
	norm, err := req.Normalize()
	if err != nil {
		return Page[T]{}, err
	}

	hasExtra := len(fetched) > norm.Limit
	limit := norm.Limit
	if len(fetched) < limit {
		limit = len(fetched)
	}

	items := make([]T, limit)
	copy(items, fetched[:limit])

	backward := norm.IsBackward()
	if backward && len(items) > 1 {
		slices.Reverse(items)
	}

	page := Page[T]{
		Items:      items,
		TotalCount: total,
	}

	if len(items) == 0 {
		return page, nil
	}

	if backward {
		page.HasPrevPage = hasExtra
		page.HasNextPage = true
	} else {
		page.HasNextPage = hasExtra
		page.HasPrevPage = norm.After != ""
	}

	if !page.HasNextPage && !page.HasPrevPage {
		return page, nil
	}

	if keyFn == nil {
		return Page[T]{}, fmt.Errorf("%w: cursor key extractor is required", ErrInvalidPageRequest)
	}
	if codec == nil {
		codec = DefaultCodecFromEnv()
	}

	if page.HasNextPage {
		next, err := codec.Encode(norm.SortField, norm.SortDir, keyFn(items[len(items)-1]))
		if err != nil {
			return Page[T]{}, err
		}
		page.NextCursor = &next
	}
	if page.HasPrevPage {
		prev, err := codec.Encode(norm.SortField, norm.SortDir, keyFn(items[0]))
		if err != nil {
			return Page[T]{}, err
		}
		page.PrevCursor = &prev
	}

	return page, nil
}

// ValidateOffset validates an offset against maxOffset (defaulting to MaxPageOffset
// when maxOffset <= 0).
func ValidateOffset(offset, maxOffset int) (int, error) {
	if maxOffset <= 0 {
		maxOffset = MaxPageOffset
	}
	if offset < 0 {
		return 0, fmt.Errorf("%w: offset must be non-negative", ErrInvalidPageRequest)
	}
	if offset > maxOffset {
		return 0, fmt.Errorf("%w: offset %d exceeds max offset %d", ErrInvalidPageRequest, offset, maxOffset)
	}
	return offset, nil
}

// ApplyOffset returns a selector modifier applying bounded LIMIT and OFFSET for
// non-keyset maintenance/retention slicing. Invalid bounds attach an error to s.
func ApplyOffset(limit, offset, maxOffset int) func(*entsql.Selector) {
	return func(s *entsql.Selector) {
		if limit <= 0 {
			s.AddError(fmt.Errorf("%w: limit must be positive", ErrInvalidPageRequest))
			return
		}
		bounded, err := ValidateOffset(offset, maxOffset)
		if err != nil {
			s.AddError(err)
			return
		}
		s.Limit(limit)
		if bounded > 0 {
			s.Offset(bounded)
		}
	}
}
