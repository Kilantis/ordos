package hooks

import "fmt"

// maxPage is the application limit for one call page.
const maxPage = 200

// Page contains results and the cursor for the next page.
type Page[T any] struct {
	Items []T
	// Next is an opaque continuation cursor. A full final page may return a
	// cursor leading to an empty page. Pass it back unchanged.
	Next string
}

// ReceivedQuery filters calls by endpoint and selects a bounded page.
// An empty Endpoint includes all endpoints; an empty Cursor starts at the newest.
type ReceivedQuery struct {
	Search   string
	Endpoint string
	// Result selects started, none, or fault; empty includes every call.
	Result string
	Limit  int
	Cursor string
}

// checkLimit requires an explicit page size so a zero value cannot request an
// unbounded history read.
func checkLimit(limit int) error {
	if limit < 1 || limit > maxPage {
		return &Refusal{Faults: []Fault{{
			Field: "limit",
			Want:  fmt.Sprintf("a page size from 1 to %d", maxPage),
			Got:   fmt.Sprint(limit),
		}}}
	}
	return nil
}
