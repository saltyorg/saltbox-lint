package lint

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// An alias inside the collection its anchor names is read as sb reads it:
// saphyr 0.3.3's loader records an anchor when its collection ends, so the
// alias names nothing yet and becomes a BadValue, which sb calls a scalar.
// Ansible's loader builds a collection holding itself instead, and accepts
// each of these files. Each row is the unverified sb build of 355a407d's
// answer, at its position where sb gives one; the conditions problems, for
// which sb gives none, are at the alias.
func TestAnnouncementsRecursiveAliases(t *testing.T) {
	entry := "announcements:\n  - &e\n    date: \"2027-01-10\"\n    title: T\n    message: m\n"
	for _, c := range []struct {
		name, text, code, message, span string
	}{
		{"a list holding itself", "x: &a [*a]\nannouncements: []\n", "", "", ""},
		{"a mapping holding itself", "x: &a {k: *a}\nannouncements: []\n", "", "", ""},
		{"block list", "x: &a\n  - *a\nannouncements: []\n", "", "", ""},
		{"block mapping", "x: &a\n  k: *a\nannouncements: []\n", "", "", ""},
		{"through an inner anchor", "x: &a [&b [*a]]\nannouncements: []\n", "", "", ""},
		{"to the inner anchor", "x: &a [&b [*b]]\nannouncements: []\n", "", "", ""},
		{"then aliased whole", "x: &a [1, *a, 2]\ny: *a\nannouncements: []\n", "", "", ""},
		{"as its own key", "x: &a {*a : 1}\nannouncements: []\n", "", "", ""},
		{"merged into itself", "x: &a {<<: *a}\nannouncements: []\n", "", "", ""},
		{"merged in a list", "x: &a [{<<: *a}]\nannouncements: []\n", "", "", ""},
		{"a root key holding the root", "root: &r\n  announcements: *r\n", "", "", ""},
		{"an entry in its conditions", "announcements:\n  - &e\n    date: \"2027-01-10\"\n    title: T\n    message: m\n    conditions:\n      - any: [*e]\n",
			announcementNotAMapping, "conditions[0].any[0]: must be a mapping with one kind, not a scalar", "*e"},
		{"conditions in themselves", "announcements:\n  - date: \"2027-01-10\"\n    title: T\n    message: m\n    conditions: &c\n      - any: *c\n",
			announcementNotAList, "conditions[0].any: must be a list, not a scalar", "*c"},
		{"an entry's conditions", entry + "    conditions: *e\n", announcementNotAList, "conditions: must be a list, not a scalar", "*e"},
		{"a folder", entry + "    conditions:\n      - folder: *e\n", announcementNotAString, "conditions[0].folder: must be a string, not a scalar", "*e"},
		{"a date", "announcements:\n  - &e\n    date: *e\n    title: T\n    message: m\n", announcementFieldType, "announcements[0].date: must be a string, not a scalar", "*e"},
		{"a title", "announcements:\n  - &e\n    date: \"2027-01-10\"\n    title: *e\n    message: m\n", announcementFieldType, "announcements[0].title: must be a string, not a scalar", "*e"},
		{"a message", "announcements:\n  - &e\n    date: \"2027-01-10\"\n    title: T\n    message: *e\n", announcementFieldType, "announcements[0].message: must be a string, not a scalar", "*e"},
		{"a legacy field", entry + "    required_folder: *e\n", announcementFieldType, "announcements[0].required_folder: must be a string, not a scalar", "*e"},
		{"a migration", entry + "    migration: *e\n", announcementFieldType, "announcements[0].migration: must be a mapping, not a scalar", "*e"},
		{"migration.required", entry + "    migration:\n      required: *e\n      tag: v1\n", announcementFieldType, "announcements[0].migration.required: must be a bool, not a scalar", "*e"},
		{"the entry list in itself", "announcements: &l\n  - *l\n", announcementFieldType, "announcements[0]: must be a mapping, not a scalar", "*l"},
		{"the root in an entry", "&r\nannouncements: [*r]\n", announcementFieldType, "announcements[0]: must be a mapping, not a scalar", "*r"},
		// sb's entry has no key for it; Ansible's loader refuses a
		// collection as a key ("found unhashable key"), sb doesn't.
		{"an entry key", entry + "    *e : 1\n", "", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.code == "" {
				if ds := announcementFindings(t, c.text); len(ds) != 0 {
					t.Errorf("%q: %+v, want no problem", c.text, ds)
				}
				return
			}
			d := assertAnnouncement(t, c.text, c.code, c.message, c.span)
			if want := strings.LastIndex(c.text, c.span); d.Span.Start != want {
				t.Errorf("%q: at %d, want the last %s at %d", c.text, d.Span.Start, c.span, want)
			}
		})
	}
}

// An alias inside its own anchor copies nothing and costs nothing; a later
// copy of the anchor holds it as one node. With [*b, "v0" .. "v97"], 100
// nodes, 1,000 aliases pass and 1,001 fail at the last, as in sb.
func TestAnnouncementsRecursiveAliasBudget(t *testing.T) {
	items := "*b"
	for i := range 98 {
		items += fmt.Sprintf(", \"v%d\"", i)
	}
	text := func(n int) string {
		return "base: &b [" + items + "]\nx: [" + strings.TrimSuffix(strings.Repeat("*b, ", n), ", ") + "]\nannouncements: []\n"
	}
	if ds := announcementFindings(t, text(1000)); len(ds) != 0 {
		t.Errorf("1,000 aliases: %+v", ds)
	}
	ds := announcementFindings(t, text(1001))
	if len(ds) != 1 || ds[0].Message != yamlAliasBudgetMessage+" [ANN-F001]" || ds[0].Span.Start != strings.LastIndex(text(1001), "*b") {
		t.Errorf("1,001 aliases: %+v, want the budget at the last alias", ds)
	}
	// The recursive alias alone costs nothing, however many there are.
	s, parse := Parse(announcementsPath, []byte("x: &a ["+strings.TrimSuffix(strings.Repeat("*a, ", 50), ", ")+"]\n"))
	if len(parse) != 0 {
		t.Fatal(parse)
	}
	copies, refusal := yamlConstructRefusal(s.Documents[0])
	if refusal != nil {
		t.Fatal(refusal)
	}
	if at := yamlAliasBudget(s.Documents[0], copies, 0); at != nil {
		t.Errorf("aliases inside their anchor spent the budget at %+v", at.Span)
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
			if _, aliasesInside, _ := yamlAnchors(s.Documents[0]); slices.Contains(slices.Collect(maps.Values(aliasesInside)), true) {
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
