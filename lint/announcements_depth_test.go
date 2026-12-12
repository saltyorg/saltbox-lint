package lint

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sb refuses a file nested past 23,000 levels (cli-core's MAX_DEPTH) in its
// words, at the collection that goes past; the linter's pre-scan does so
// before the parser sees the file.
func TestAnnouncementsDepthLimit(t *testing.T) {
	// The root mapping and levels-1 block sequences, as sb's own test.
	block := func(levels int) string {
		return "a:\n " + strings.Repeat("- ", levels-1) + "x\n"
	}
	// The root mapping, block sequences and 200 flow sequences.
	mixed := func(levels int) string {
		return "a:\n " + strings.Repeat("- ", levels-201) + strings.Repeat("[", 200) + "x" + strings.Repeat("]", 200) + "\n"
	}
	for _, text := range []string{block(yamlMaxDepth), mixed(yamlMaxDepth)} {
		if ds := announcementFindings(t, text); len(ds) != 1 || ds[0].Code != announcementFieldType {
			// Only announcements: missing's type: a: isn't read.
			for _, d := range ds {
				if d.Code == announcementYAMLSyntax {
					t.Errorf("%d levels refused: %s", yamlMaxDepth, d.Message)
				}
			}
		}
	}
	for _, c := range []struct {
		text string
		at   int
	}{
		// The 23,000th -, and the last [: the root mapping is the first level.
		{block(yamlMaxDepth + 1), len("a:\n ") + len("- ")*(yamlMaxDepth-1)},
		{mixed(yamlMaxDepth + 1), len("a:\n ") + len("- ")*(yamlMaxDepth-200) + 199},
	} {
		assertTooDeep(t, c.text, yamlTooDeepMessage, c.at)
	}
}

// sb's YAML parser takes at most 255 levels of brackets, whatever the depth.
func TestAnnouncementsFlowLevelLimit(t *testing.T) {
	flow := func(levels int) string {
		return "y: " + strings.Repeat("{a: [", levels/2) + strings.Repeat("{a: ", levels%2) + "1" + strings.Repeat("}", levels%2) + strings.Repeat("]}", levels/2) + "\n"
	}
	if _, parse := Parse(announcementsPath, []byte(flow(yamlMaxFlowLevel))); len(parse) != 0 {
		t.Fatalf("%d brackets refused: %+v", yamlMaxFlowLevel, parse)
	}
	// The 256th bracket, the [ of the 128th "{a: [".
	assertTooDeep(t, flow(yamlMaxFlowLevel+1), yamlFlowTooDeepMessage, len("y: ")+len("{a: [")*(yamlMaxFlowLevel/2)+len("{a: "))
	// A sequence's pair isn't in brackets: 255 brackets, 382 levels.
	pairs := "y: " + strings.Repeat("[k: ", yamlMaxFlowLevel) + "1" + strings.Repeat("]", yamlMaxFlowLevel) + "\n"
	if _, parse := Parse(announcementsPath, []byte(pairs)); len(parse) != 0 {
		t.Fatalf("255 brackets with pairs refused: %+v", parse)
	}
}

// assertTooDeep checks that a file is refused for its nesting before it is
// parsed, in sb's words, at an offset.
func assertTooDeep(t *testing.T, text, message string, at int) {
	t.Helper()
	s, parse := Parse(announcementsPath, []byte(text))
	if len(parse) != 1 || parse[0].Message != message+" [ANN-F001]" || parse[0].Expected != yamlTooDeepHint {
		t.Fatalf("got %+v, want %q", parse, message)
	}
	if parse[0].Span.Start != at {
		t.Errorf("refused at offset %d, want %d", parse[0].Span.Start, at)
	}
	if s.Documents != nil {
		t.Error("a file refused for its nesting was parsed")
	}
}

// The loader limits as the contract states them (ANN-F001), each pinned at
// its edge with the contract's own examples, checked against sb:
//   - aliases copy at most 100,000 nodes in the file, a value costing 1 per
//     scalar, list and mapping and 1 per mapping key: a 100-node anchored list
//     aliased 1,000 times passes, 1,001 times fails at the 1,001st alias;
//   - nesting is at most 23,000 collections, the root included: the root and
//     22,999 compact block lists pass, one more fails at it;
//   - flow brackets nest at most 255 deep; the 256th fails.
func TestAnnouncementsLoaderLimitsAsTheContractStates(t *testing.T) {
	aliases := func(count int) string {
		return "l: &l [" + strings.TrimSuffix(strings.Repeat("0, ", 99), ", ") + "]\nx: [" + strings.TrimSuffix(strings.Repeat("*l, ", count), ", ") + "]\nannouncements: []\n"
	}
	if ds := announcementFindings(t, aliases(1000)); len(ds) != 0 {
		t.Errorf("1,000 aliases of a 100-node list: %+v", ds)
	}
	text := aliases(1001)
	ds := announcementFindings(t, text)
	if len(ds) != 1 || ds[0].Message != yamlAliasBudgetMessage+" [ANN-F001]" || ds[0].Span.Start != strings.LastIndex(text, "*l") {
		t.Errorf("1,001 aliases of a 100-node list: %+v, want the budget at the last alias", ds)
	}
	for _, root := range []struct{ name, text string }{{"a list root", ""}, {"a mapping root", "a:\n"}} {
		lists := yamlMaxDepth
		if root.text != "" {
			lists--
		}
		if ds := announcementFindings(t, root.text+strings.Repeat("- ", lists)+"x\n"); len(ds) != 0 && (root.text != "" || ds[0].Code != announcementRootNotMapping) {
			t.Errorf("%s and %d compact block lists: %+v", root.name, lists, ds)
		}
		assertTooDeep(t, root.text+strings.Repeat("- ", lists+1)+"x\n", yamlTooDeepMessage, len(root.text)+2*lists)
	}
	if ds := announcementFindings(t, "a: "+strings.Repeat("[", 255)+strings.Repeat("]", 255)+"\n"); len(ds) != 0 {
		t.Errorf("255 brackets: %+v", ds)
	}
	assertTooDeep(t, "a: "+strings.Repeat("[", 256)+strings.Repeat("]", 256)+"\n", yamlFlowTooDeepMessage, 3+255)
}

// An alias counts as the collections it copies: the alias that takes the
// depth past the limit is refused there.
func TestAnnouncementsDepthLimitAlias(t *testing.T) {
	// &a is a block sequence 1,000 high; under the root mapping and k block
	// sequences, *a reaches 1 + k + 1,000.
	text := func(k int) string {
		return "a: &a\n " + strings.Repeat("- ", 1000) + "x\nc:\n " + strings.Repeat("- ", k) + "*a\n"
	}
	if _, parse := Parse(announcementsPath, []byte(text(yamlMaxDepth-1001))); len(parse) != 0 {
		t.Fatalf("%d levels through an alias refused: %+v", yamlMaxDepth, parse)
	}
	over := text(yamlMaxDepth - 1000)
	assertTooDeep(t, over, yamlTooDeepMessage, strings.LastIndex(over, "*a"))
}

// The parsed tree is counted as the pre-scan counts it, so what the scan
// could miss is still refused, before what the constructor refuses.
func TestAnnouncementsDepthOfTheTree(t *testing.T) {
	text := "a: &a [[x]]\nb: [{c: *a}]\nd: |\n  [[[[\n"
	s, parse := Parse(announcementsPath, []byte(text))
	if len(parse) != 0 {
		t.Fatal(parse)
	}
	anchors, _, _ := yamlConstructRefusal(s.Documents[0])
	// The root, b's sequence and mapping, and *a's two sequences: 5.
	if at := treeStop(s, anchors, 5); at != nil {
		t.Errorf("refused at %q within 5", text[at.Span.Start:at.Span.End])
	}
	if at := treeStop(s, anchors, 4); at == nil || text[at.Span.Start:at.Span.End] != "*a" {
		t.Errorf("within 4: %+v, want *a", at)
	}
	// Three brackets deep: b's and its mapping's, then *a copies none.
	if at, message := yamlTreeTooDeep(s.Documents[0], anchors, s.Data, 100, 1); at == nil || message != yamlFlowTooDeepMessage || text[at.Span.Start:at.Span.End] != "{c: *a}" {
		t.Errorf("within one bracket: %+v %q, want b's mapping", at, message)
	}
	// A deep file that skipped the pre-scan (parsed as another kind) is
	// refused by the tree's count, before its tag.
	deep := "a: !!int x\nb:\n " + strings.Repeat("- ", yamlMaxDepth) + "x\n"
	s, parse = Parse("other.yml", []byte(deep))
	if len(parse) != 0 {
		t.Fatal(parse)
	}
	s.Kind = Announcements
	f := loadAnnouncements(s)
	if len(f.problems) != 1 || f.problems[0].text != yamlTooDeepMessage || f.problems[0].span.Start != strings.LastIndex(deep, "- ") {
		t.Errorf("problems %+v, want the depth at the last -", f.problems)
	}
}

// treeStop is where a parsed source nests deeper than limit, or nil.
func treeStop(s *Source, anchors map[*Node]*Node, limit int) *Node {
	at, _ := yamlTreeTooDeep(s.Documents[0], anchors, s.Data, limit, yamlMaxFlowLevel)
	return at
}

// scanStop is where the pre-scan finds data nested deeper than limit, or -1.
func scanStop(data []byte, limit int) int {
	at, _ := yamlTooDeepOffset(data, limit, yamlMaxFlowLevel)
	return at
}

// depthBy is the least limit a check passes at: a file's depth.
func depthBy(passes func(limit int) bool) int {
	low, high := 0, 1
	for !passes(high) {
		low, high = high, high*2
	}
	for low+1 < high {
		middle := (low + high) / 2
		if passes(middle) {
			high = middle
		} else {
			low = middle
		}
	}
	return high
}

// The pre-scan counts every file the parser reads as deep as the parsed
// tree is: the YAML in the repository's test data and the forms it must
// follow.
func TestAnnouncementsDepthScanMatchesTheTree(t *testing.T) {
	texts := map[string]string{
		"block scalars":   "a: |\n  - [ {\n  b: c\nd: >-\n    { [\n    more\ne:\n  - |\n    - - -\n  - x\n",
		"quoted":          "a: \"[{\\\" #\n  - b\"\nc: '[ '' {'\nd: [\"]\", '}', \"a, b\"]\n",
		"comments":        "# [ {\na: x # [ {\nb: [1, # ]\n  2]\n",
		"explicit keys":   "? x\n: y\n? z\n: [w, {v: u}]\n",
		"compact":         "- - a: 1\n    b: [x, {y: z}]\n  - - c\n- d\n",
		"anchors":         "a: &a {b: [1, {c: 2}]}\nd: [*a, {e: *a}]\n&k f: *a\ng: &s\n  - *a\nh: [*s]\n",
		"plain":           "a: b c\" [x\nd: e#f [\ng: h {i\n",
		"document":        "%YAML 1.1\n---\n- a\n- [b]\n...\n",
		"sequence in map": "a:\n- b\n- - c\nd: e\n",
		"indented":        "a:\n    b:\n        - c:\n            - [d]\n",
		"multiline plain": "a: b\n  c\n  d\ne: [f,\n  g]\n",
		"multiline flow":  "a: {\n  b: [\n    1,\n    {c: d}\n  ]\n}\n",
		"crlf":            "a:\r\n  - [b]\r\n  - c\r\n",
		"continued plain": "- a: b {c\n    d] [\n  e: f\n- g\n  - [h\n",
		"flow pairs":      "a: [k: v, {x: [y: z]}, ? q : r]\n",
	}
	root := filepath.Join("testdata")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || (!strings.HasSuffix(path, ".yml") && !strings.HasSuffix(path, ".yaml")) {
			return err
		}
		data, err := os.ReadFile(path)
		texts[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for name, text := range texts {
		s, parse := Parse(announcementsPath, []byte(text))
		if len(parse) != 0 || len(s.Documents) != 1 {
			if !strings.HasPrefix(name, "testdata") {
				t.Errorf("%s doesn't parse as one document: %+v", name, parse)
			}
			continue
		}
		checked++
		anchors, _, _ := yamlConstructRefusal(s.Documents[0])
		tree := depthBy(func(limit int) bool { return treeStop(s, anchors, limit) == nil })
		scan := depthBy(func(limit int) bool { return scanStop([]byte(text), limit) < 0 })
		if scan != tree {
			t.Errorf("%s: the scan counts %d levels, the tree %d", name, scan, tree)
		}
	}
	t.Logf("%d files counted alike", checked)
	if checked < 100 {
		t.Errorf("only %d files checked", checked)
	}
}
