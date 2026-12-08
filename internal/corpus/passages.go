package corpus

import (
	"strconv"
	"strings"
)

// Passage identifies a byte range; the read request supplies its entry revision.
func (s Span) Passage() string {
	return strconv.FormatInt(s.Start, 36) + "." + strconv.FormatInt(s.End, 36)
}

func ParsePassage(value string) (Span, error) {
	var span Span
	start, end, ok := strings.Cut(value, ".")
	if !ok || len(value) > 27 {
		return span, &ValidationError{Field: "passage", Problem: "invalid byte range"}
	}
	var err error
	span.Start, err = strconv.ParseInt(start, 36, 64)
	if err == nil {
		span.End, err = strconv.ParseInt(end, 36, 64)
	}
	if err != nil || span.Start < 0 || span.End < span.Start || span.Passage() != value {
		return Span{}, &ValidationError{Field: "passage", Problem: "invalid byte range"}
	}
	return span, nil
}
