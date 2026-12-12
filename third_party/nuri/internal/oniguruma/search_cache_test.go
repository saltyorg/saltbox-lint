package oniguruma

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func newTestInstance(t *testing.T) *instance {
	t.Helper()
	ctx := context.Background()
	engine, err := NewEngine(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close(ctx) })
	inst, err := engine.newInstance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return inst
}

// searchCacheSets are pattern sets of the kinds YAML and Jinja grammars
// scan with: punctuation, words, quoted scalars, lookarounds, anchors (\G,
// \A, ^, $), optional captures, a pattern that never matches and one that
// matches everywhere.
var searchCacheSets = [][]string{
	{`,`, `\]`, `\[`, `\{`, `\}`, `\s+`, `[A-Za-z_][A-Za-z0-9_]*`},
	{`"(?:[^"\\]|\\.)*"`, `'(?:[^']|'')*'`, `(?=\s*:)`, `(?<=,)\s*`, `\G\s*(x)`, `qqq`, `(t)(r)?(ue)`},
	{`$`, `^\s*-`, `\A#`, `(?<!a)b`, `\bend\b`, `é+`, `(?x) a \s+ b`, `[^,\]]+(?=\])`},
	{`qqq`, `\G`, `.`},
	{`\]`},
	{`(?<=a{3})a`, `(a)|(b)|(c)`, `\G(?:aaaa|, )`, `(?=true)`},
}

var searchCachePieces = []string{"aaaa", ", ", "true", "[", "]", "{", "}", `"s, \"q"`, "'a''b'", " ", "é", "x", "end", ":", "-", "#", "b", "ab", "\t", "c"}

func searchCacheText(rng *rand.Rand, size int) []byte {
	var b strings.Builder
	for b.Len() < size {
		b.WriteString(searchCachePieces[rng.IntN(len(searchCachePieces))])
	}
	return []byte(b.String())
}

// The per-pattern search of long text returns what one find_next_match over
// every pattern returns, at every step of a tokenizer-like walk: positions
// moving forward, sometimes back, with the four option sets, over the text,
// a prefix of it sharing its bytes, and another text in between, with two
// scanners sharing patterns on one instance.
func TestSearchCacheMatchesTheFullSearch(t *testing.T) {
	ctx := context.Background()
	inst := newTestInstance(t)
	var scanners []*Scanner
	for _, set := range searchCacheSets {
		patterns := make([][]byte, len(set))
		for i, p := range set {
			patterns[i] = []byte(p)
		}
		s, err := inst.getOrCreateScanner(ctx, patterns)
		if err != nil {
			t.Fatalf("%q: %v", set, err)
		}
		scanners = append(scanners, s)
	}
	options := []SearchOptions{SearchOptionNone, SearchOptionNotBeginString, SearchOptionNotBeginPosition, SearchOptionNotBeginString | SearchOptionNotBeginPosition}
	rng := rand.New(rand.NewPCG(20261212, 7))
	reused := 0
	for round := range 40 {
		text := searchCacheText(rng, searchCacheMinLength+rng.IntN(2000))
		other := searchCacheText(rng, searchCacheMinLength+rng.IntN(500))
		for step, pos := 0, 0; pos <= len(text) && step < 4000; step++ {
			s := scanners[rng.IntN(len(scanners))]
			if round%2 == 0 {
				s = scanners[round/2%len(scanners)]
			}
			subject := text
			switch r := rng.IntN(20); {
			case r == 0 && pos+searchCacheMinLength <= len(text):
				subject = text[:pos+searchCacheMinLength+rng.IntN(len(text)-pos-searchCacheMinLength+1)]
			case r == 1:
				if _, err := s.FindNextMatch(ctx, other, rng.IntN(len(other)), SearchOptionNone); err != nil {
					t.Fatal(err)
				}
			}
			option := options[rng.IntN(len(options))]
			before := 0
			for _, c := range s.cache {
				if c.reusable(inst.textGen, len(subject), pos, option) {
					before++
				}
			}
			got, err := s.FindNextMatch(ctx, subject, pos, option)
			if err != nil {
				t.Fatal(err)
			}
			want, err := s.search(ctx, subject, pos, option)
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("round %d step %d: %q from %d (options %x): cached %+v, full %+v", round, step, s.patterns, pos, option, got, want)
			}
			reused += before
			if got != nil {
				// The caller owns the captures it gets.
				clear(got.Captures)
			}
			switch {
			case rng.IntN(10) == 0:
				pos = rng.IntN(len(text) + 1)
			case want != nil && want.Captures[0].End > pos:
				pos = want.Captures[0].End
			default:
				pos++
			}
		}
	}
	if reused == 0 {
		t.Fatal("no search was answered from the cache")
	}
}

// Below the threshold, and for an empty text, nothing is cached.
func TestSearchCacheLeavesShortTextToTheFullSearch(t *testing.T) {
	ctx := context.Background()
	inst := newTestInstance(t)
	s, err := inst.getOrCreateScanner(ctx, [][]byte{[]byte(`,`), []byte(`\]`)})
	if err != nil {
		t.Fatal(err)
	}
	short := []byte(strings.Repeat("a, ", (searchCacheMinLength-2)/3) + "]")
	if len(short) >= searchCacheMinLength {
		t.Fatalf("short text of %d bytes", len(short))
	}
	m, err := s.FindNextMatch(ctx, short, 0, SearchOptionNone)
	if err != nil || m == nil || m.Index != 0 || m.Captures[0].Start != 1 {
		t.Fatalf("short: %+v, %v", m, err)
	}
	if m, err := s.FindNextMatch(ctx, nil, 0, SearchOptionNone); m != nil || err != nil {
		t.Fatalf("empty: %+v, %v", m, err)
	}
	if s.cache != nil {
		t.Fatal("short text was cached")
	}
	long := []byte(strings.Repeat("a, ", searchCacheMinLength/3) + "]")
	if m, err := s.FindNextMatch(ctx, long, 0, SearchOptionNone); err != nil || m == nil || m.Index != 0 {
		t.Fatalf("long: %+v, %v", m, err)
	}
	if s.cache == nil || !s.cache[1].valid || !s.cache[1].matched || s.cache[1].captures[0].Start != len(long)-1 {
		t.Fatalf("long text's ] search isn't cached: %+v", s.cache)
	}
}

// A \G pattern is searched every time, and the scan for it counts only an
// unescaped-looking backslash before G.
func TestSearchCacheGAnchor(t *testing.T) {
	for pattern, want := range map[string]bool{`\G`: true, `a\Gb`: true, `\\G`: true, `G`: false, `\g<1>`: false, `\`: false, ``: false} {
		if got := hasGAnchor([]byte(pattern)); got != want {
			t.Errorf("hasGAnchor(%q) = %v, want %v", pattern, got, want)
		}
	}
	ctx := context.Background()
	inst := newTestInstance(t)
	s, err := inst.getOrCreateScanner(ctx, [][]byte{[]byte(`\Ga`), []byte(`b`)})
	if err != nil {
		t.Fatal(err)
	}
	text := []byte(strings.Repeat("a", searchCacheMinLength) + "b")
	for _, pos := range []int{0, 1, 5, 0} {
		m, err := s.FindNextMatch(ctx, text, pos, SearchOptionNone)
		if err != nil || m == nil || m.Index != 0 || m.Captures[0].Start != pos {
			t.Fatalf("from %d: %+v, %v", pos, m, err)
		}
	}
	m, err := s.FindNextMatch(ctx, text, 3, SearchOptionNotBeginPosition)
	if err != nil || m == nil || m.Index != 1 || m.Captures[0].Start != len(text)-1 {
		t.Fatalf("\\G off: %+v, %v", m, err)
	}
	if !slices.ContainsFunc(s.cache, func(c patternSearch) bool { return c.gAnchor }) {
		t.Fatal("\\G pattern not marked")
	}
}

// A cached search answers only the same text, length and options: \A under
// ONIG_OPTION_NOT_BEGIN_STRING, $ in a prefix sharing the text's bytes, and
// another text of the same length each get their own search.
func TestSearchCacheKeys(t *testing.T) {
	ctx := context.Background()
	inst := newTestInstance(t)
	find := func(patterns []string, text []byte, pos int, options SearchOptions) *Match {
		t.Helper()
		sources := make([][]byte, len(patterns))
		for i, p := range patterns {
			sources[i] = []byte(p)
		}
		s, err := inst.getOrCreateScanner(ctx, sources)
		if err != nil {
			t.Fatal(err)
		}
		m, err := s.FindNextMatch(ctx, text, pos, options)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	start := func(m *Match) int {
		if m == nil {
			return -1
		}
		return m.Captures[0].Start
	}
	long := strings.Repeat("a", searchCacheMinLength)

	hash := []byte("#" + long)
	if got := start(find([]string{`\A#`, `qqq`}, hash, 0, SearchOptionNone)); got != 0 {
		t.Fatalf(`\A#: %d, want 0`, got)
	}
	if got := start(find([]string{`\A#`, `qqq`}, hash, 0, SearchOptionNotBeginString)); got != -1 {
		t.Fatalf(`\A# with \A off: %d, want no match`, got)
	}

	text := []byte(long + "bbbbbbbbbb")
	if got := start(find([]string{`$`, `qqq`}, text, 0, SearchOptionNone)); got != len(text) {
		t.Fatalf("$: %d, want %d", got, len(text))
	}
	if got := start(find([]string{`$`, `qqq`}, text[:len(long)], 0, SearchOptionNone)); got != len(long) {
		t.Fatalf("$ in the prefix: %d, want %d", got, len(long))
	}

	first, second := []byte(long+"]"), []byte("]"+long)
	if got := start(find([]string{`\]`, `qqq`}, first, 0, SearchOptionNone)); got != len(long) {
		t.Fatalf("] in the first text: %d, want %d", got, len(long))
	}
	if got := start(find([]string{`\]`, `qqq`}, second, 0, SearchOptionNone)); got != 0 {
		t.Fatalf("] in the second text: %d, want 0", got)
	}
}
