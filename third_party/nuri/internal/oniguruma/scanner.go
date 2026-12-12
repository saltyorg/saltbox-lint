package oniguruma

import (
	"context"
	"encoding/binary"
	"fmt"
	"slices"
	"unsafe"
)

const maxResultSlots = 2 + 64*2

// searchCacheMinLength is the text length from which FindNextMatch searches
// each pattern on its own and reuses each pattern's earlier result, as
// vscode-oniguruma's findNextOnigScannerMatch does for strings of 1000 bytes
// or more. Searching every pattern from each position to the end of a long
// line costs time quadratic in its length; a pattern's leftmost match from an
// earlier position is still its leftmost match from a later one, so long as
// it starts there or after.
const searchCacheMinLength = 1000

type Scanner struct {
	inst *instance
	ptr  uint32

	// patterns are the scanner's pattern sources, for the per-pattern
	// searches of long text; cache holds each pattern's last such search.
	patterns [][]byte
	cache    []patternSearch
}

// patternSearch is one pattern's last search of long text, as
// vscode-oniguruma's OnigRegExp keeps it (lastSearchStrCacheId,
// lastSearchPosition, lastSearchOnigOption, lastSearchMatched and region).
type patternSearch struct {
	// scanner holds the one pattern; it is owned by the instance's scanner
	// cache, or is the Scanner itself when that has one pattern.
	scanner *Scanner
	// gAnchor marks a pattern with \G, which matches at the search's start
	// position, so its result is never reused.
	gAnchor bool

	valid   bool
	textGen uint64
	textLen int
	options SearchOptions
	from    int
	matched bool
	// captures are the match's, owned by the cache: FindNextMatch returns
	// a copy.
	captures []Capture
}

// reusable reports whether the last search answers a search of the same
// text from pos: it ran with the same options from pos or before, and found
// no match, or a match starting at pos or after.
func (c *patternSearch) reusable(textGen uint64, textLen, pos int, options SearchOptions) bool {
	return c.valid && !c.gAnchor && c.textGen == textGen && c.textLen == textLen && c.options == options &&
		c.from <= pos && (!c.matched || c.captures[0].Start >= pos)
}

// hasGAnchor is vscode-oniguruma's byte scan for `\G`. It doesn't parse the
// pattern, so an escaped backslash before G counts too, which only turns the
// reuse off.
func hasGAnchor(pattern []byte) bool {
	for i := 0; i+1 < len(pattern); i++ {
		if pattern[i] == '\\' && pattern[i+1] == 'G' {
			return true
		}
	}
	return false
}

// FindNextMatch searches text from pos and returns the leftmost match; of
// several starting there, the one of the lowest pattern index.
//
// Text upload is elided when text shares a backing array with (and is no
// longer than) the previously uploaded slice — callers must not mutate text
// contents between calls that pass the same backing array. The tokenizer
// guarantees this: a line is immutable while it is being scanned, and
// capture retokenization searches prefixes of the already-uploaded line.
// Text of searchCacheMinLength bytes or more is searched pattern by pattern
// with each pattern's earlier result reused under the same guarantee.
func (s *Scanner) FindNextMatch(ctx context.Context, text []byte, pos int, options SearchOptions) (*Match, error) {
	if len(text) == 0 {
		return nil, nil
	}
	if len(text) >= searchCacheMinLength && len(s.patterns) > 0 {
		return s.searchCached(ctx, text, pos, options)
	}
	return s.search(ctx, text, pos, options)
}

// upload makes text the instance's current text in WASM memory. A new upload
// starts a new text generation, which retires every cached search.
func (inst *instance) upload(ctx context.Context, text []byte) error {
	// Pin check: skip the upload when text is a prefix of the live
	// uploaded buffer. Searching a prefix of the uploaded bytes with
	// str_len = len(text) is byte-identical to uploading the prefix.
	pinned := len(inst.curText) > 0 &&
		unsafe.SliceData(text) == unsafe.SliceData(inst.curText) &&
		len(text) <= len(inst.curText)
	if pinned {
		return nil
	}
	inst.textGen++
	if uint32(len(text)) > inst.textCap {
		newCap := inst.textCap * 2
		if newCap < uint32(len(text)) {
			newCap = uint32(len(text))
		}
		if newCap < 4096 {
			newCap = 4096
		}
		if inst.textPtr != 0 {
			inst.wasmFree(ctx, inst.textPtr)
			inst.textPtr = 0
			inst.textCap = 0
		}
		ptr, err := inst.wasmAlloc(ctx, newCap)
		if err != nil {
			inst.curText = nil
			return fmt.Errorf("oniguruma: alloc text: %w", err)
		}
		inst.textPtr = ptr
		inst.textCap = newCap
	}
	inst.mem.Write(inst.textPtr, text)
	inst.curText = text
	return nil
}

// search runs find_next_match over every pattern of the scanner.
func (s *Scanner) search(ctx context.Context, text []byte, pos int, options SearchOptions) (*Match, error) {
	inst := s.inst

	if inst.resultPtr == 0 {
		ptr, err := inst.wasmAlloc(ctx, maxResultSlots*4)
		if err != nil {
			return nil, fmt.Errorf("oniguruma: alloc result buf: %w", err)
		}
		inst.resultPtr = ptr
	}

	if err := inst.upload(ctx, text); err != nil {
		return nil, err
	}

	stack := inst.callStack[:]
	stack[0] = uint64(s.ptr)
	stack[1] = uint64(inst.textPtr)
	stack[2] = uint64(len(text))
	stack[3] = uint64(pos)
	stack[4] = uint64(inst.resultPtr)
	stack[5] = uint64(maxResultSlots)
	stack[6] = uint64(uint32(options))
	if err := inst.fnFindNextMatch.CallWithStack(ctx, stack); err != nil {
		return nil, fmt.Errorf("oniguruma: find_next_match call: %w", err)
	}

	numCaptures := int32(uint32(stack[0]))
	if numCaptures < 0 {
		if numCaptures == -1 {
			return nil, nil
		}
		return nil, fmt.Errorf("oniguruma: find_next_match error code %d", numCaptures)
	}

	slotsToRead := uint32(2+numCaptures*2) * 4
	raw, ok := inst.mem.Read(inst.resultPtr, slotsToRead)
	if !ok {
		return nil, fmt.Errorf("oniguruma: cannot read result buffer")
	}

	// raw is a view into WASM memory — decode immediately, never retain it
	// across a call that can malloc.
	patternIndex := int(int32(binary.LittleEndian.Uint32(raw[0:])))

	captures := make([]Capture, numCaptures)
	for i := int32(0); i < numCaptures; i++ {
		off := (2 + i*2) * 4
		captures[i] = Capture{
			Start: int(int32(binary.LittleEndian.Uint32(raw[off:]))),
			End:   int(int32(binary.LittleEndian.Uint32(raw[off+4:]))),
		}
	}

	return &Match{
		Index:    patternIndex,
		Captures: captures,
	}, nil
}

// searchCached is vscode-oniguruma's search of long text: each pattern is
// searched on its own, unless its last search answers this one, and the
// leftmost match wins, the lowest index among equals. A match at pos ends
// the loop, since no later pattern can start before it. find_next_match
// reads no match and a search error alike as no match, and that result is
// reused as vscode-oniguruma reuses a failed search.
func (s *Scanner) searchCached(ctx context.Context, text []byte, pos int, options SearchOptions) (*Match, error) {
	inst := s.inst
	if err := inst.upload(ctx, text); err != nil {
		return nil, err
	}
	if s.cache == nil {
		s.cache = make([]patternSearch, len(s.patterns))
		for i, pattern := range s.patterns {
			s.cache[i].gAnchor = hasGAnchor(pattern)
		}
	}
	best, bestStart := -1, 0
	for i := range s.cache {
		c := &s.cache[i]
		if !c.reusable(inst.textGen, len(text), pos, options) {
			c.valid = false
			if c.scanner == nil {
				if len(s.patterns) == 1 {
					c.scanner = s
				} else {
					single, err := inst.getOrCreateScanner(ctx, s.patterns[i:i+1])
					if err != nil {
						return nil, err
					}
					c.scanner = single
				}
			}
			found, err := c.scanner.search(ctx, text, pos, options)
			if err != nil {
				return nil, err
			}
			if found != nil && len(found.Captures) == 0 {
				// No region to place the match: leave it to the full search.
				return s.search(ctx, text, pos, options)
			}
			c.valid, c.textGen, c.textLen, c.options, c.from = true, inst.textGen, len(text), options, pos
			c.matched, c.captures = found != nil, nil
			if found != nil {
				c.captures = found.Captures
			}
		}
		if !c.matched {
			continue
		}
		if start := c.captures[0].Start; best < 0 || start < bestStart {
			best, bestStart = i, start
		}
		if bestStart == pos {
			break
		}
	}
	if best < 0 {
		return nil, nil
	}
	return &Match{Index: best, Captures: slices.Clone(s.cache[best].captures)}, nil
}

func (s *Scanner) Free(ctx context.Context) {
	if s.ptr != 0 {
		s.inst.fnFreeScanner.Call(ctx, uint64(s.ptr))
		s.ptr = 0
	}
}

func (s *Scanner) FindNextMatchCtx(ctx context.Context, text []byte, startPos int, options SearchOptions) (*Match, error) {
	return s.FindNextMatch(ctx, text, startPos, options)
}

func (s *Scanner) Close() error {
	s.Free(context.Background())
	return nil
}
