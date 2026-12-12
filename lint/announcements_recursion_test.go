package lint

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// An alias inside its own anchor's collection, at any depth, is ANN-F001
// wherever it is, at its `*` (sb's decision D35): Ansible's loader builds a
// structure that holds itself, saphyr a bad value, and sb refuses the file.
// As a mapping key it is a collection key, which sb's pre-pass refuses in
// document order with the nesting limits. Only the first is reported.
func TestAnnouncementsRecursiveAliases(t *testing.T) {
	entry := "announcements:\n  - &e\n    date: \"2027-01-10\"\n    title: T\n    message: m\n"
	for _, c := range []struct{ name, text, at string }{
		{"a list holding itself", "x: &a [*a]\nannouncements: []\n", "*a]"},
		{"a mapping holding itself", "x: &a {k: *a}\nannouncements: []\n", "*a}"},
		{"block list", "x: &a\n  - *a\nannouncements: []\n", "*a\n"},
		{"block mapping", "x: &a\n  k: *a\nannouncements: []\n", "*a\n"},
		{"through an inner anchor", "x: &a [&b [*a]]\nannouncements: []\n", "*a]"},
		{"to the inner anchor", "x: &a [&b [*b], *a]\nannouncements: []\n", "*b]"},
		{"deep inside", "x: &a {k: [{j: [*a]}]}\nannouncements: []\n", "*a]"},
		{"then aliased whole", "x: &a [1, *a, 2]\ny: *a\nannouncements: []\n", "*a, 2"},
		{"the first of two", "x: &a [*a]\ny: &b [*b]\nannouncements: []\n", "*a]"},
		{"on a later line", "x: &a [\n*a]\nannouncements: []\n", "*a]"},
		{"merged into itself", "x: &a {b: 1, <<: *a}\nannouncements: []\n", "*a}"},
		{"merged in a list", "x: &a [1, {<<: *a}]\nannouncements: []\n", "*a}"},
		{"merged as a list item", "x: &a [{<<: [*a]}]\nannouncements: []\n", "*a]"},
		{"an omap item", "x: &a !!omap [*a]\nannouncements: []\n", "*a]"},
		{"in an omap item", "x: &a !!omap [{k: *a}]\nannouncements: []\n", "*a}"},
		{"a pairs item", "x: &a !!pairs [{k: 1}, *a]\nannouncements: []\n", "*a]"},
		{"a root key holding the root", "root: &r\n  announcements: *r\n", "*r"},
		{"the root in an entry", "&r\nannouncements: [*r]\n", "*r"},
		{"the entry list in itself", "announcements: &l\n  - *l\n", "*l"},
		{"an entry in its conditions", entry + "    conditions:\n      - any: [*e]\n", "*e"},
		{"a condition in itself", "announcements:\n  - date: \"2027-01-10\"\n    title: T\n    message: m\n    conditions:\n      - &c {any: [*c]}\n", "*c"},
		{"conditions in themselves", "announcements:\n  - date: \"2027-01-10\"\n    title: T\n    message: m\n    conditions: &c\n      - any: *c\n", "*c"},
		{"a field", "announcements:\n  - &e\n    date: \"2027-01-10\"\n    title: T\n    message: *e\n", "*e"},
		{"a migration", entry + "    migration: *e\n", "*e"},
		// sb's pre-pass refuses neither before it; its loader's problems
		// come after.
		{"before a duplicate key", "x: &a [*a]\nx: 1\nannouncements: []\n", "*a]"},
		{"after a duplicate key", "x: 1\nx: &a [*a]\nannouncements: []\n", "*a]"},
		{"before an entry's problem", "announcements:\n  - date: 5\n    title: T\n    message: m\nx: &a [*a]\n", "*a]"},
		{"in a root list", "&a [*a]\n", "*a]"},
		{"before the alias budget", "a: &a [x, x, x, x, x, x, x, x, x, x]\nb: &b [*a, *a, *a, *a, *a, *a, *a, *a, *a, *a]\nc: &c [*b, *b, *b, *b, *b, *b, *b, *b, *b, *b]\nd: &d [*c, *c, *c, *c, *c, *c, *c, *c, *c, *c]\ne: &e [*d, *d, *d, *d, *d, *d, *d, *d, *d, *d]\nf: &f [*e, *e, *e, *e, *e, *e, *e, *e, *e, *e]\nx: &s [*s]\nannouncements: []\n", "*s]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := assertAnnouncement(t, c.text, announcementYAMLSyntax, yamlSelfAliasMessage+" [ANN-F001]", c.at[:2])
			if want := strings.Index(c.text, c.at); d.Span.Start != want || d.Expected != yamlSelfAliasHint {
				t.Errorf("at %d with hint %q, want %d", d.Span.Start, d.Expected, want)
			}
		})
	}
	// As a mapping key it is a collection key, which comes first in
	// document order with the other pre-pass refusals.
	for _, c := range []struct{ name, text, at string }{
		{"a flow key", "x: &k {? *k : v}\nannouncements: []\n", "*k"},
		{"a block key", "x: &k\n  *k : v\nannouncements: []\n", "*k"},
		{"a key inside", "x: &k [{? *k : v}]\nannouncements: []\n", "*k"},
		{"a set item", "x: &a !!set {? *a}\nannouncements: []\n", "*a"},
		{"an entry key", entry + "    *e : 1\n", "*e"},
		{"after a self-alias value", "x: &a [*a]\ny: &k {? *k : v}\nannouncements: []\n", "*k"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := assertAnnouncement(t, c.text, announcementYAMLSyntax, yamlCollectionKeyMessage+" [ANN-F001]", "*")
			if want := strings.LastIndex(c.text, c.at); d.Span.Start != want {
				t.Errorf("at %d, want %d", d.Span.Start, want)
			}
		})
	}
	// What sb's pre-pass refuses comes first: its constructor's refusals,
	// a later collection key, a second document, an anchor defined twice.
	for _, c := range []struct{ name, text, code, message, span string }{
		{"an unknown tag after", "x: &a [*a]\ny: !foo 1\nannouncements: []\n", announcementYAMLSyntax, "no constructor", "!foo 1"},
		{"a merge of the list after", "x: &a [*a]\ny: {<<: *a}\nannouncements: []\n", announcementFieldType, "not a list of other nodes", "*a"},
		{"a merge scalar after", "x: &a [*a]\ny: {<<: 1}\nannouncements: []\n", announcementFieldType, "not a scalar", "1"},
		{"a collection key after", "x: &a [*a]\ny: {[1]: 2}\nannouncements: []\n", announcementYAMLSyntax, yamlCollectionKeyMessage, "["},
		{"a second document", "x: &a [*a]\nannouncements: []\n---\nb: 1\n", announcementYAMLSyntax, "a second document", "---"},
		{"an anchor defined twice after", "x: &a [*a]\ny: &a 1\nannouncements: []\n", announcementYAMLSyntax, "defined twice", "&a 1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			assertAnnouncement(t, c.text, c.code, c.message, c.span)
		})
	}
	// An alias to a collection that has ended, or to a scalar, isn't one.
	for _, text := range []string{
		"x: &a [1]\ny: [*a]\nz: {k: *a}\nannouncements: []\n",
		"x: &a [1, &b [2]]\ny: *b\nz: *a\nannouncements: []\n",
		"x: [&a 1, *a]\nannouncements: []\n",
		"x: &a\ny: *a\nannouncements: []\n",
		"x: &a [1, &b 2, *b]\nannouncements: []\n",
	} {
		if ds := announcementFindings(t, text); len(ds) != 0 {
			t.Errorf("%q: %+v, want no problem", text, ds)
		}
	}
}

// No file of anchors and aliases, recursive ones included, makes the
// announcements checks panic or recurse without end: a bounded generator of
// files under 4 KB, in flow and block style, with aliases to open and closed
// anchors anywhere, keys included, run through every rule. A cycle would
// exhaust the stack, which fails the whole test binary.
func TestAnnouncementsGeneratedAliasFiles(t *testing.T) {
	rng := rand.New(rand.NewPCG(20261211, 1))
	keys := []string{"date", "title", "message", "conditions", "migration", "required", "tag", "any", "all", "not", "folder", "folder_match", "role", "x"}
	files, parsed, recursive := 0, 0, 0
	defer func() {
		// Most files are YAML the parser reads, many with an alias inside
		// its own anchor: the generator reaches the paths it is for.
		t.Logf("%d files: %d parsed, %d recursive", files, parsed, recursive)
		if !t.Failed() && (parsed < files/2 || recursive < files/10) {
			t.Errorf("%d files: %d parsed, %d with an alias inside its anchor", files, parsed, recursive)
		}
	}()
	for files < 3000 {
		g := &aliasFileGenerator{rng: rng, keys: keys}
		var text string
		if rng.IntN(2) == 0 {
			text = "x: " + g.flow(0) + "\nannouncements: " + g.flow(0) + "\n"
		} else {
			text = "x:" + g.block(1) + "announcements:" + g.block(1)
		}
		if len(text) > 4096 {
			continue
		}
		files++
		s, parse := Parse(announcementsPath, []byte(text))
		if len(parse) == 0 && len(s.Documents) > 0 {
			parsed++
			if _, _, first, _ := yamlAnchors(s.Documents[0]); first != nil {
				recursive++
			}
		}
		p := &Project{Sources: map[string]*Source{announcementsPath: s}, Selected: map[string]bool{announcementsPath: true}}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("%q: panic %v", text, r)
				}
			}()
			if _, err := AnalyzeChecked(p, Rules()); err != nil {
				t.Fatalf("%q: %v", text, err)
			}
		}()
	}
}

// aliasFileGenerator writes random YAML values: scalars, lists and mappings,
// some anchored, and aliases to any anchor begun before them.
type aliasFileGenerator struct {
	rng     *rand.Rand
	keys    []string
	anchors []string
}

func (g *aliasFileGenerator) anchor() string {
	if g.rng.IntN(3) != 0 {
		return ""
	}
	name := fmt.Sprintf("a%d", len(g.anchors))
	g.anchors = append(g.anchors, name)
	return "&" + name + " "
}

func (g *aliasFileGenerator) alias() (string, bool) {
	if len(g.anchors) == 0 || g.rng.IntN(3) != 0 {
		return "", false
	}
	return "*" + g.anchors[g.rng.IntN(len(g.anchors))], true
}

func (g *aliasFileGenerator) scalar() string {
	return []string{"m", "\"2027-01-10\"", "/srv/a+", "{appdata}/x", "true", "1", "\"\"", "~"}[g.rng.IntN(8)]
}

func (g *aliasFileGenerator) key() string {
	if alias, ok := g.alias(); ok {
		return alias + " "
	}
	return g.keys[g.rng.IntN(len(g.keys))]
}

// flow is a value in flow style, depth levels in.
func (g *aliasFileGenerator) flow(depth int) string {
	if alias, ok := g.alias(); ok {
		return alias
	}
	if depth > 4 {
		return g.scalar()
	}
	switch g.rng.IntN(3) {
	case 0:
		return g.scalar()
	case 1:
		anchor := g.anchor()
		var items []string
		for range g.rng.IntN(4) {
			items = append(items, g.flow(depth+1))
		}
		return anchor + "[" + strings.Join(items, ", ") + "]"
	}
	anchor := g.anchor()
	var pairs []string
	for range g.rng.IntN(4) {
		pairs = append(pairs, g.key()+": "+g.flow(depth+1))
	}
	return anchor + "{" + strings.Join(pairs, ", ") + "}"
}

// block is a value after a key's colon, in block style at indent; it ends
// with a line break.
func (g *aliasFileGenerator) block(indent int) string {
	if depth := indent / 2; depth > 3 || g.rng.IntN(3) == 0 {
		return " " + g.flow(depth+2) + "\n"
	}
	pad := strings.Repeat("  ", indent)
	anchor := g.anchor()
	var b strings.Builder
	if anchor != "" {
		b.WriteString(" " + strings.TrimSpace(anchor))
	}
	b.WriteString("\n")
	count := 1 + g.rng.IntN(3)
	if g.rng.IntN(2) == 0 {
		for range count {
			b.WriteString(pad + "- " + g.flow(indent) + "\n")
		}
		return b.String()
	}
	for range count {
		b.WriteString(pad + g.key() + ":" + g.block(indent+1))
	}
	return b.String()
}
