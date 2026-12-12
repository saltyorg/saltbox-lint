package lint

import (
	"strings"
	"testing"
)

// A mapping key that is an alias to a list or mapping, finished or still
// open around it, is refused as sb's reading pass refuses it, at the alias,
// in document order with the nesting limits; Ansible's loader refuses it
// too ("found unhashable key"). An alias to a scalar is a fine key.
func TestAnnouncementsCollectionKeys(t *testing.T) {
	for _, c := range []struct{ name, text string }{
		{"an explicit key aliasing a list", "a: &b [1]\nx:\n  ? *b\n  : 1\nannouncements: []\n"},
		{"a key aliasing a mapping", "a: &b {k: 1}\nx:\n  *b : 1\nannouncements: []\n"},
		{"in an entry", "a: &b [1]\nannouncements:\n  - date: \"2027-01-10\"\n    title: T\n    message: m\n    *b : 1\n"},
		{"in a condition", "a: &b [1]\nannouncements:\n  - date: \"2027-01-10\"\n    title: T\n    message: m\n    conditions:\n      - *b : x\n"},
		{"a key inside its own anchor", "x: &b\n  *b : 1\nannouncements: []\n"},
		// sb refuses it as an !!omap or !!pairs item's key too, which
		// Ansible's loader doesn't hash.
		{"an omap item's key", "a: &b [1]\no: !!omap [{*b : 1}]\nannouncements: []\n"},
		{"a pairs item's key", "a: &b [1]\no: !!pairs\n  - *b : 1\nannouncements: []\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := assertAnnouncement(t, c.text, announcementYAMLSyntax, yamlCollectionKeyMessage+" [ANN-F001]", "*")
			if want := strings.LastIndex(c.text, "*b"); d.Span.Start != want || d.Expected != yamlCollectionKeyHint {
				t.Errorf("at %d with hint %q, want %d", d.Span.Start, d.Expected, want)
			}
		})
	}
	for _, text := range []string{
		"a: &b x\ny:\n  *b : 1\nannouncements: []\n",
	} {
		if ds := announcementFindings(t, text); len(ds) != 0 {
			t.Errorf("%q: %+v, want no problem", text, ds)
		}
	}
	// sb's first pass refuses such a key in the first document before it
	// reaches a second document or content past the end marker.
	for _, text := range []string{
		"x: &b {? *b : v}\nannouncements: []\n---\ny: 1\n",
		"l: &b [1]\nx: {*b : v}\nannouncements: []\n---\ny: 1\n",
		"l: &b [1]\nx: {*b : v}\nannouncements: []\n---\n",
		"x: &b\n  *b : v\nannouncements: []\n---\ny: 1\n",
		"x: &b {? *b : v}\nannouncements: []\n...\ny: 1\n",
	} {
		d := assertAnnouncement(t, text, announcementYAMLSyntax, yamlCollectionKeyMessage+" [ANN-F001]", "*")
		if want := strings.Index(text, "*b"); d.Span.Start != want || d.Expected != yamlCollectionKeyHint {
			t.Errorf("%q: at %d with hint %q, want %d", text, d.Span.Start, d.Expected, want)
		}
	}
	// The marker comes first when the key is past it, and refusals sb's
	// first pass leaves for later don't precede it.
	for _, text := range []string{
		"announcements: []\n---\nl: &b [1]\nx: {*b : v}\n",
		"s: &b a\nx: {*b : v}\nannouncements: []\n---\ny: 1\n",
		"x: &b [*b]\nannouncements: []\n---\ny: 1\n",
		"x: !foo 1\nannouncements: []\n---\ny: 1\n",
	} {
		assertAnnouncement(t, text, announcementYAMLSyntax, "syntax error: a second document", "---")
	}
	// sb reports whichever comes first. The linter finds nesting past the
	// limits in the text before it parses, so the nesting wins even after
	// such a key: a known difference (the fixtures' README).
	deep := "d: " + strings.Repeat("[", 256) + strings.Repeat("]", 256) + "\n"
	key := "x:\n  *b : 1\n"
	assertAnnouncement(t, "a: &b [1]\n"+deep+key+"announcements: []\n", announcementYAMLSyntax, yamlFlowTooDeepMessage, "[")
	assertAnnouncement(t, "a: &b [1]\n"+key+deep+"announcements: []\n", announcementYAMLSyntax, yamlFlowTooDeepMessage, "[")
}

// A list or mapping written as a mapping key is sb's syntax error at the
// key's start, with its tag or anchor, in sb's words: the parser stops
// later, at the `:` after a flow key or at a block collection after `?`.
// Ansible's loader refuses each key too ("found unhashable key").
func TestAnnouncementsLiteralCollectionKeys(t *testing.T) {
	for _, c := range []struct{ name, text, at string }{
		{"a flow list at the top", "[1]: x\nannouncements: []\n", "[1]"},
		{"a flow mapping at the top", "{a: 1}: x\nannouncements: []\n", "{a: 1}"},
		{"a flow list in a block mapping", "x:\n  [1]: y\nannouncements: []\n", "[1]"},
		{"in a list item", "x:\n  - [1]: y\nannouncements: []\n", "[1]"},
		{"in a flow mapping", "x: {{a: 1}: y}\nannouncements: []\n", "{a: 1}"},
		{"nested brackets", "x: {[1, [2]]: y}\nannouncements: []\n", "[1, [2]]"},
		{"a flow pair in a flow list", "x: [1, [2]: y]\nannouncements: []\n", "[2]"},
		{"an explicit flow key in a flow mapping", "x: {? [1] : y}\nannouncements: []\n", "[1]"},
		{"an explicit flow key", "x:\n  ? [1]\n  : y\nannouncements: []\n", "[1]"},
		{"an explicit block list key", "x:\n  ? - 1\n  : y\nannouncements: []\n", "- 1"},
		{"an explicit block mapping key", "x:\n  ? a: 1\n  : y\nannouncements: []\n", "a: 1"},
		{"an explicit quoted block mapping key", "x:\n  ? \"a\": 1\n  : y\nannouncements: []\n", "\"a\": 1"},
		{"with an anchor", "x:\n  &k [1]: y\nannouncements: []\n", "&k [1]"},
		{"with a tag", "x: {!!seq [1]: y}\nannouncements: []\n", "!!seq [1]"},
		{"an explicit block mapping key with an anchor", "x:\n  ? &k a: 1\n  : y\nannouncements: []\n", "&k a: 1"},
		{"an explicit block mapping key with a tag", "x:\n  ? !!str a: 1\n  : y\nannouncements: []\n", "!!str a: 1"},
		{"a compact key after `?`", "x:\n  ? [1]: y\nannouncements: []\n", "[1]: y"},
		{"a compact key after an explicit value's `:`", "x:\n  ? a\n  : [1]: y\nannouncements: []\n", "[1]: y"},
		{"a tagged compact key after an explicit value's `:`", "x:\n  ? a\n  : !!str [1]: y\nannouncements: []\n", "!!str [1]: y"},
		{"with a comment before the explicit value", "x:\n  ? [1]\n  # c\n  : y\nannouncements: []\n", "[1]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ds := announcementFindings(t, c.text)
			if len(ds) != 1 {
				t.Fatalf("%d problems, want one: %+v", len(ds), ds)
			}
			d := ds[0]
			if d.Code != announcementYAMLSyntax || d.Message != yamlCollectionKeyMessage+" [ANN-F001]" || d.Expected != yamlCollectionKeyHint {
				t.Errorf("%s %q with hint %q, want sb's", d.Code, d.Message, d.Expected)
			}
			if want := strings.Index(c.text, c.at); d.Span.Start != want {
				t.Errorf("at %d, want %d", d.Span.Start, want)
			}
		})
	}
	// A collection that is a key's value, followed by a `:`, keeps the
	// parser's words: sb refuses the second `:`.
	for _, text := range []string{
		"x: [1]: y\nannouncements: []\n",
		"x: &v [1]: y\nannouncements: []\n",
		"x: {k: [1]: y}\nannouncements: []\n",
		"x: !!seq [1]: y\nannouncements: []\n",
	} {
		ds := announcementFindings(t, text)
		if len(ds) != 1 || ds[0].Code != announcementYAMLSyntax || strings.Contains(ds[0].Message, yamlCollectionKeyMessage) {
			t.Errorf("%q: %+v, want the parser's syntax error", text, ds)
		}
	}
	// An implicit key is on one line with its `:`. A collection that starts
	// on an earlier line than the `:`, or ends on one, isn't a key: the
	// parser's error stays at the `:`, where sb refuses it too.
	for _, c := range []struct{ text, at string }{
		{"[1]\n: x\nannouncements: []\n", ": x"},
		{"y:\n  [1] # c\n  : 2\nannouncements: []\n", ": 2"},
		{"y:\n  [1,\n   2]: x\nannouncements: []\n", ": x"},
		{"y:\n  - [1]\n  : 2\nannouncements: []\n", ": 2"},
		{"y:\n  {a: 1}\n  : 2\nannouncements: []\n", ": 2"},
	} {
		ds := announcementFindings(t, c.text)
		if len(ds) != 1 || ds[0].Code != announcementYAMLSyntax || strings.Contains(ds[0].Message, yamlCollectionKeyMessage) || ds[0].Span.Start != strings.Index(c.text, c.at) {
			t.Errorf("%q: %+v, want the parser's syntax error at %q", c.text, ds, c.at)
		}
	}
	// An explicit key's collection may span lines.
	text := "y:\n  ? [1,\n     2]\n  : 2\nannouncements: []\n"
	if ds := announcementFindings(t, text); len(ds) != 1 || ds[0].Message != yamlCollectionKeyMessage+" [ANN-F001]" || ds[0].Span.Start != strings.Index(text, "[") {
		t.Errorf("%q: %+v, want sb's collection key at the `[`", text, ds)
	}
}
