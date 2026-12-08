package example

import (
	"strings"
	"testing"
)

// Page limits must stay positive and bounded to prevent unbounded reads.
func TestPage_Limits(t *testing.T) {
	for _, tc := range []struct {
		name    string
		limit   int
		refused bool
	}{
		{name: "zero", limit: 0, refused: true},
		{name: "minimum", limit: 1},
		{name: "maximum", limit: maxPage},
		{name: "above maximum", limit: maxPage + 1, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Page{Limit: tc.limit}.check()

			if !tc.refused {
				if err != nil {
					t.Fatalf("validating %s page limit: %v", tc.name, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("page validation accepted %s limit", tc.name)
			}
			if !strings.Contains(err.Error(), "field limit") {
				t.Errorf("%s limit error = %v, want field limit included", tc.name, err)
			}
		})
	}
}
