package acquisition

import (
	"encoding/base64"
	"errors"
	"strconv"
)

// ErrBadCursor is returned for a cursor that was not made by a list of this package.
var ErrBadCursor = errors.New("invalid cursor")

// maxPage is the most items a list returns at once.
const maxPage = 500

// Paged is one page of a list. Next is the cursor of the following page and
// empty on the last one; Total is the number of items in the whole list.
type Paged[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next,omitempty"`
	Total int    `json:"total"`
}

// pageSpec is a decoded limit and cursor. The lists change while somebody
// browses them (a download finishes, a wish is removed), so the cursor is
// simply the position after the last item of the previous page.
type pageSpec struct {
	limit  int // 0 = everything
	offset int
}

// newPageSpec reads limit and cursor. A limit of zero or less means def
// (0 for def = no limit); larger limits are cut to max.
func newPageSpec(limit int, cursor string, def, maxLimit int) (pageSpec, error) {
	p := pageSpec{limit: limit}
	if p.limit <= 0 {
		p.limit = def
	}
	if maxLimit > 0 && p.limit > maxLimit {
		p.limit = maxLimit
	}
	if cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return p, ErrBadCursor
		}
		n, err := strconv.Atoi(string(b))
		if err != nil || n < 0 {
			return p, ErrBadCursor
		}
		p.offset = n
	}
	return p, nil
}

// sqlLimit is the LIMIT for a query that looks one item ahead to know if
// there is a next page; -1 stands for no limit (NULL does not work with a
// parameter of unknown type, so queries use `LIMIT $n` with a big number).
func (p pageSpec) sqlLimit() int {
	if p.limit <= 0 {
		return 1 << 30
	}
	return p.limit + 1
}

// cut drops the look-ahead item and returns the cursor of the next page.
func cut[T any](p pageSpec, items []T) ([]T, string) {
	if p.limit > 0 && len(items) > p.limit {
		return items[:p.limit], encodeOffset(p.offset + p.limit)
	}
	return items, ""
}

func encodeOffset(n int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(n)))
}

// slice pages a list that is already in memory.
func slice[T any](p pageSpec, all []T) Paged[T] {
	total := len(all)
	if p.offset >= total {
		return Paged[T]{Items: []T{}, Total: total}
	}
	rest := all[p.offset:]
	items, next := cut(p, rest)
	return Paged[T]{Items: items, Next: next, Total: total}
}
