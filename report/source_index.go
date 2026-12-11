package report

import (
	"bytes"
	"unicode/utf8"

	"github.com/saltyorg/saltbox-lint/lint"
)

// sourceIndex positions offsets in time that doesn't grow with the line's
// length, so many findings on one long line stay linear in their count. For
// each source it keeps, about every sourceStride bytes, the line and the
// columns at a character boundary, and counts only from the nearest such
// mark before the offset, or from the line's start when that is nearer.
//
// It counts as lint.Source.Position does from the line's start: a code
// point is one column, and each byte of invalid UTF-8, or of a character
// cut by the offset, is one. UTF-16 columns (SARIF's columnKind, and
// concise output's) count as utf16.Encode([]rune(text)) would: a character
// outside the Basic Multilingual Plane is two units.
type sourceIndex map[*lint.Source][]sourceMark

// sourceMark is a character boundary's offset, its 1-based line, and its
// 1-based code-point and UTF-16 columns.
type sourceMark struct{ offset, line, column, units int }

const sourceStride = 4096

// position is the line and code-point column of offset, which is clamped to
// the source, as lint.Source.Position gives them.
func (known sourceIndex) position(s *lint.Source, offset int) lint.Position {
	if s == nil {
		return lint.Position{Line: 1, Column: 1}
	}
	mark, rest := known.from(s, offset)
	return lint.Position{Line: mark.line, Column: mark.column + utf8.RuneCount(rest)}
}

// utf16Column is the 1-based UTF-16 column of offset, which is clamped to
// the source. A nil source is column 1.
func (known sourceIndex) utf16Column(s *lint.Source, offset int) int {
	if s == nil {
		return 1
	}
	mark, rest := known.from(s, offset)
	return mark.units + utf16Length(rest)
}

// utf16Span adapts a half-open byte span for UTF-16 consumers; the lines
// are the report's.
func (known sourceIndex) utf16Span(s *lint.Source, span Span, lines Range) Range {
	return Range{Position{lines.Start.Line, known.utf16Column(s, span.Start)}, Position{lines.End.Line, known.utf16Column(s, span.End)}}
}

// from is the last mark on offset's line at or before it, or the line's
// start, and the text from there to offset.
func (known sourceIndex) from(s *lint.Source, offset int) (sourceMark, []byte) {
	offset = min(max(offset, 0), len(s.Data))
	marks, ok := known[s]
	if !ok {
		marks = sourceMarks(s.Data)
		known[s] = marks
	}
	// The mark for a stride is at or a character after its start, so the
	// one before it is the last at or before offset when offset is in a
	// character the stride's start cut.
	i := min(offset/sourceStride, len(marks)-1)
	if marks[i].offset > offset {
		i--
	}
	mark := marks[i]
	rest := s.Data[mark.offset:offset]
	if newline := bytes.LastIndexByte(rest, '\n'); newline >= 0 {
		mark = sourceMark{mark.offset + newline + 1, mark.line + bytes.Count(rest, []byte{'\n'}), 1, 1}
		rest = rest[newline+1:]
	}
	return mark, rest
}

// sourceMarks reads data once, from the start of each line as the columns
// count, and marks the first character boundary at or after each multiple
// of sourceStride.
func sourceMarks(data []byte) []sourceMark {
	marks := make([]sourceMark, 0, len(data)/sourceStride+1)
	current := sourceMark{0, 1, 1, 1}
	for {
		if current.offset >= len(marks)*sourceStride {
			marks = append(marks, current)
		}
		if current.offset == len(data) {
			return marks
		}
		r, size := utf8.DecodeRune(data[current.offset:])
		current.offset += size
		switch {
		case r == '\n':
			current.line, current.column, current.units = current.line+1, 1, 1
		case r >= 0x10000:
			current.column, current.units = current.column+1, current.units+2
		default:
			current.column, current.units = current.column+1, current.units+1
		}
	}
}

// utf16Length is the UTF-16 units utf16.Encode([]rune(string(text))) gives.
func utf16Length(text []byte) int {
	units := 0
	for at := 0; at < len(text); {
		r, size := utf8.DecodeRune(text[at:])
		units++
		if r >= 0x10000 {
			units++
		}
		at += size
	}
	return units
}
