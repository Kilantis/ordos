package corpus

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

var ErrModelInput = errors.New("text exceeds embedding model limits")

// EmbeddingText is what the model reads for a passage.
func EmbeddingText(summary, text string) string { return summary + "\n\n" + text }

// ChunkText keeps offsets in the original body and measures the same input
// that Embed receives, including the trained prefix and the summary.
func ChunkText(ctx context.Context, model Embedder, limits ModelLimits, summary, mediaType, text string) ([]Chunk, error) {
	if limits.Tokens < 1 || limits.InputBytes < 1 || limits.Overlap < 0 {
		return nil, errors.New("invalid model limits")
	}
	prefix := limits.PassagePrefix + EmbeddingText(summary, "")
	if len(prefix) > limits.InputBytes {
		return nil, ErrModelInput
	}
	tokens, err := model.Tokenize(ctx, prefix)
	if err != nil {
		return nil, err
	}
	if tokens.Count > limits.Tokens || len(text) > 0 && tokens.Count >= limits.Tokens {
		return nil, ErrModelInput
	}
	if text == "" {
		return []Chunk{{Span: Span{}}}, nil
	}
	var chunks []Chunk
	for _, section := range entrySections(text, mediaType == "text/markdown") {
		for start := section.Start; start < section.End; {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			windowEnd := start + min(section.End-start, int64(limits.InputBytes-len(prefix)))
			for windowEnd > start && windowEnd < int64(len(text)) && !utf8.RuneStart(text[windowEnd]) {
				windowEnd--
			}
			end, encoded, err := fittingSpan(ctx, model, limits.Tokens, prefix, text, start, windowEnd)
			if err != nil {
				return nil, err
			}
			if end == start {
				return nil, ErrModelInput
			}
			chunks = append(chunks, Chunk{Span: Span{Start: start, End: end}, Section: section.Section})
			next := end
			if end < section.End && limits.Overlap > 0 {
				remaining := limits.Overlap
				for n := len(encoded.Offsets) - 1; n >= 0 && remaining > 0; n-- {
					span := encoded.Offsets[n]
					if span[0] < len(prefix) || span[1] <= span[0] || span[1] > len(prefix)+int(end-start) {
						continue
					}
					candidate := start + int64(span[0]-len(prefix))
					if candidate > start && candidate < end && utf8.RuneStart(text[candidate]) {
						next = candidate
					}
					remaining--
				}
			}
			start = next
		}
	}
	return chunks, nil
}

func fittingSpan(ctx context.Context, model Embedder, maxTokens int, prefix, body string, start, end int64) (int64, Tokens, error) {
	if end <= start {
		return start, Tokens{}, nil
	}
	encoded, err := model.Tokenize(ctx, prefix+body[start:end])
	if err != nil || encoded.Count <= maxTokens {
		return end, encoded, err
	}
	boundaries := []int64{start}
	for pos := range body[start:end] {
		if pos > 0 {
			boundaries = append(boundaries, start+int64(pos))
		}
	}
	boundaries = append(boundaries, end)
	low, high := 0, len(boundaries)-1
	var best Tokens
	for low+1 < high {
		mid := low + (high-low)/2
		candidate, err := model.Tokenize(ctx, prefix+body[start:boundaries[mid]])
		if err != nil {
			return start, Tokens{}, err
		}
		if candidate.Count <= maxTokens {
			low, best = mid, candidate
		} else {
			high = mid
		}
	}
	return boundaries[low], best, nil
}

func entrySections(body string, markdown bool) []Chunk {
	if !markdown {
		return []Chunk{{Span: Span{End: int64(len(body))}}}
	}
	sections := []Chunk{}
	current := Chunk{}
	var fence byte
	fenceLength := 0
	for offset := 0; offset < len(body); {
		length := strings.IndexByte(body[offset:], '\n')
		if length < 0 {
			length = len(body) - offset
		} else {
			length++
		}
		line := strings.TrimSuffix(strings.TrimSuffix(body[offset:offset+length], "\n"), "\r")
		trimmed := strings.TrimLeft(line, " ")
		if len(line)-len(trimmed) <= 3 && len(trimmed) > 0 {
			mark := trimmed[0]
			count := 0
			for count < len(trimmed) && trimmed[count] == mark {
				count++
			}
			if fence != 0 {
				if mark == fence && count >= fenceLength && strings.TrimSpace(trimmed[count:]) == "" {
					fence = 0
				}
			} else if (mark == '`' || mark == '~') && count >= 3 {
				fence, fenceLength = mark, count
			} else if mark == '#' && count <= 6 && (count == len(trimmed) || trimmed[count] == ' ' || trimmed[count] == '\t') {
				if offset > int(current.Start) {
					current.End = int64(offset)
					sections = append(sections, current)
				}
				label := strings.TrimSpace(trimmed[count:])
				if len(label) > 1024 {
					end := 1024
					for !utf8.RuneStart(label[end]) {
						end--
					}
					label = label[:end]
				}
				current = Chunk{Span: Span{Start: int64(offset)}, Section: label}
			}
		}
		offset += length
	}
	current.End = int64(len(body))
	if current.End > current.Start {
		sections = append(sections, current)
	}
	return sections
}
