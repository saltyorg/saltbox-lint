package report

import (
	"bytes"
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/saltyorg/saltbox-lint/lint"
)

// The index gives the position lint.Source.Position gives, and the UTF-16
// column counting from the line's start gives, at every offset: in
// characters cut by a stride's start or by the offset, in invalid UTF-8,
// at line ends, in lines longer than a stride, and in a parsed source (with
// line starts) and one built by hand (without).
func TestSourceIndexMatchesCountingFromTheLineStart(t *testing.T) {
	counted := func(data []byte, offset int) int {
		start := bytes.LastIndexByte(data[:offset], '\n') + 1
		return 1 + len(utf16.Encode([]rune(string(data[start:offset]))))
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
		parsed, _ := lint.Parse("a.yml", data)
		for _, s := range []*lint.Source{parsed, {Path: "a.yml", Data: data}} {
			index := sourceIndex{}
			for offset := -1; offset <= len(data)+1; offset++ {
				if got, want := index.position(s, offset), s.Position(offset); got != want {
					t.Fatalf("round %d: position at %d = %+v, want %+v", round, offset, got, want)
				}
				want := counted(data, min(max(offset, 0), len(data)))
				if got := index.utf16Column(s, offset); got != want {
					t.Fatalf("round %d: UTF-16 column at %d = %d, want %d", round, offset, got, want)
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
