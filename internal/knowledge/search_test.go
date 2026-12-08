package knowledge

import (
	"math"
	"testing"

	"code.kilantis.com/ordos/internal/corpus"
)

func TestHybridRanking(t *testing.T) {
	vector := []Match{{ID: "a", Revision: 1}, {ID: "b", Revision: 1}}
	text := []Match{{ID: "b", Revision: 1}, {ID: "c", Revision: 1}}
	got := fuseMatches(vector, text)
	if len(got) != 3 || got[0].ID != "b" || got[1].ID != "a" || got[2].ID != "c" {
		t.Fatalf("shared match must outrank single-source matches: %+v", got)
	}
	if math.Abs(got[1].Score-1.0/61) > 1e-12 || math.Abs(got[2].Score-1.0/62) > 1e-12 {
		t.Fatalf("single-source match received an invented rank: %+v", got)
	}
	text[0].Revision = 2
	got = fuseMatches(vector, text)
	for _, match := range got {
		if match.ID == "b" && (match.Revision != 2 || math.Abs(match.Score-1.0/61) > 1e-12) {
			t.Fatalf("stale revision influenced current match: %+v", match)
		}
	}
}

func TestHybridExcerpts(t *testing.T) {
	excerpt := func(start int64) corpus.Excerpt {
		return corpus.Excerpt{Chunk: corpus.Chunk{Span: corpus.Span{Start: start, End: start + 10}}}
	}
	vector := []Match{{ID: "a", Revision: 1, Excerpts: []corpus.Excerpt{excerpt(0), excerpt(20)}}}
	text := []Match{{ID: "a", Revision: 1, Excerpts: []corpus.Excerpt{excerpt(0), excerpt(40), excerpt(60)}}}
	got := fuseMatches(vector, text)
	if len(got) != 1 || len(got[0].Excerpts) != 3 || got[0].Excerpts[2].Start != 40 {
		t.Fatalf("excerpts must be distinct and capped at three: %+v", got)
	}
}
