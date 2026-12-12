package report

import (
	"bytes"
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/saltyorg/saltbox-lint/lint"
)

// countedPositions is, for every offset from 0 to len(data), the position
// lint.Source.Position gives and the UTF-16 column counting from the line's
// start gives, computed in one pass. Each count of a line's start to an
// offset is the count to the start of the last character that ends at or
// before the offset, plus the count of the at most three bytes after it,
// which the offset may cut: utf8.RuneCount and []rune read bytes from the
// start one character at a time, so a character the offset doesn't cut is
// read the same in the prefix and in the whole data.
func countedPositions(data []byte) ([]lint.Position, []int) {
	positions, columns := make([]lint.Position, len(data)+1), make([]int, len(data)+1)
	line, runes, units, next := 1, 0, 0, 0
	for offset := 0; offset <= len(data); offset++ {
		for next < offset {
			r, width := utf8.DecodeRune(data[next:])
			if next+width > offset {
				break
			}
			next += width
			if r == '\n' {
				line, runes, units = line+1, 0, 0
				continue
			}
			runes++
			units += len(utf16.Encode([]rune{r}))
		}
		tail := data[next:offset]
		positions[offset] = lint.Position{Line: line, Column: runes + utf8.RuneCount(tail) + 1}
		columns[offset] = units + len(utf16.Encode([]rune(string(tail)))) + 1
	}
	return positions, columns
}

// The index gives the position lint.Source.Position gives, and the UTF-16
// column counting from the line's start gives, at every offset: in
// characters cut by a stride's start or by the offset, in invalid UTF-8,
// at line ends, in lines longer than a stride, and in a parsed source (with
// line starts) and one built by hand (without). Every offset is checked
// against countedPositions, and offsets near stride starts and line breaks,
// and every 61st, also against Position and a count from the line's start.
func TestSourceIndexMatchesCountingFromTheLineStart(t *testing.T) {
	counted := func(data []byte, offset int) int {
		start := bytes.LastIndexByte(data[:offset], '\n') + 1
		return 1 + len(utf16.Encode([]rune(string(data[start:offset]))))
	}
	sampled := func(data []byte, offset int) bool {
		near := func(at int) bool { return offset >= at-4 && offset <= at+4 }
		if offset%61 == 0 || near(0) || near(len(data)) || near(offset/sourceStride*sourceStride) || near((offset/sourceStride+1)*sourceStride) {
			return true
		}
		inside := data[max(offset-4, 0):min(max(offset+5, 0), len(data))]
		return bytes.IndexByte(inside, '\n') >= 0
	}
	pieces := []string{"a", "é", "€", "😀", "\n", "\r\n", "\xff", "\xe2\x82", "\xf0\x9f\x98", "\xed\xa0\x80", strings.Repeat("x", 1000)}
	rng := rand.New(rand.NewPCG(20261211, 5))
	for round := range 20 {
		var b strings.Builder
		// Some rounds have no line break for several strides.
		for b.Len() < 3*sourceStride+100 {
			piece := pieces[rng.IntN(len(pieces))]
			if round%4 == 0 && strings.Contains(piece, "\n") {
				continue
			}
			b.WriteString(piece)
		}
		data := []byte(b.String())
		positions, columns := countedPositions(data)
		parsed, _ := lint.Parse("a.yml", data)
		for _, s := range []*lint.Source{parsed, {Path: "a.yml", Data: data}} {
			index := sourceIndex{}
			for offset := -1; offset <= len(data)+1; offset++ {
				clamped := min(max(offset, 0), len(data))
				want, wantColumn := positions[clamped], columns[clamped]
				if sampled(data, offset) {
					if position, column := s.Position(offset), counted(data, clamped); position != want || column != wantColumn {
						t.Fatalf("round %d: at %d Position %+v and counted column %d, countedPositions %+v and %d", round, offset, position, column, want, wantColumn)
					}
				}
				if got := index.position(s, offset); got != want {
					t.Fatalf("round %d: position at %d = %+v, want %+v", round, offset, got, want)
				}
				if got := index.utf16Column(s, offset); got != wantColumn {
					t.Fatalf("round %d: UTF-16 column at %d = %d, want %d", round, offset, got, wantColumn)
				}
			}
		}
	}
	index := sourceIndex{}
	if got, column := index.position(nil, 5), index.utf16Column(nil, 5); got != (lint.Position{Line: 1, Column: 1}) || column != 1 {
		t.Fatalf("no source: %+v, column %d", got, column)
	}
	empty := &lint.Source{Path: "e.yml"}
	if got, column := index.position(empty, 3), index.utf16Column(empty, 3); got != (lint.Position{Line: 1, Column: 1}) || column != 1 {
		t.Fatalf("empty source: %+v, column %d", got, column)
	}
}
