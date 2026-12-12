package lint

import (
	"strings"
	"testing"
)

// aliasBudgetText is a file whose aliases, all outside announcements:, copy
// 99,000 + m nodes as sb's loader counts them: a list of 999 scalars (1,000
// nodes) copied 99 times, then a list of m-1 scalars (m nodes) copied once.
func aliasBudgetText(m int) string {
	list := func(n int) string { return "[" + strings.TrimSuffix(strings.Repeat("x, ", n), ", ") + "]" }
	return "a: &a " + list(999) + "\n" +
		"b: [" + strings.TrimSuffix(strings.Repeat("*a, ", 99), ", ") + "]\n" +
		"c: &c " + list(m-1) + "\n" +
		"d: *c\n" +
		"announcements:\n" + validAnnouncement
}

// sb's loader (saphyr 0.3.3) copies at most 100,000 nodes through aliases;
// the alias that would take it past is ANN-F001, in sb's words, there.
func TestAnnouncementsAliasBudget(t *testing.T) {
	for _, copied := range []int{99_999, 100_000} {
		if ds := announcementFindings(t, aliasBudgetText(copied-99_000)); len(ds) != 0 {
			t.Errorf("%d nodes copied: %+v, want no problem", copied, ds)
		}
	}
	text := aliasBudgetText(100_001 - 99_000)
	d := assertAnnouncement(t, text, announcementYAMLSyntax, "syntax error: alias expansion exceeded the maximum node budget (possible billion-laughs attack) [ANN-F001]", "*c")
	if d.Expected != yamlAliasBudgetHint || d.Message != "syntax error: alias expansion exceeded the maximum node budget (possible billion-laughs attack) [ANN-F001]" {
		t.Errorf("got %q with hint %q", d.Message, d.Expected)
	}
	// Inside announcements:, the alias that crosses is in an entry.
	text = "a: &a [" + strings.TrimSuffix(strings.Repeat("x, ", 99_999), ", ") + "]\n" +
		"announcements:\n  - date: \"2027-01-10\"\n    title: \"T\"\n    message: \"m\"\n    conditions: [{any: *a}]\n  - &e {date: \"2027-01-11\", title: \"U\", message: \"m\"}\n  - *e\n"
	assertAnnouncement(t, text, announcementYAMLSyntax, "alias expansion exceeded", "*e")
}

// What a copy costs, pinned with small budgets: the node, each sequence item,
// each mapping pair as one plus its value, a key not at all, and a collection
// tagged outside the core schema as one node. A copy that exactly fits
// passes; one more node stops at the alias.
func TestAnnouncementsAliasBudgetCounting(t *testing.T) {
	for _, c := range []struct {
		name, text string
		copied     int
	}{
		{"scalar", "a: &a x\nb: *a\n", 1},
		{"sequence", "a: &a [x, y]\nb: *a\n", 3},
		{"mapping", "a: &a {k: 1, l: [x, y]}\nb: *a\n", 7},
		{"empty value", "a: &a {k: }\nb: *a\n", 3},
		{"core tag", "a: &a !!seq [x, y]\nb: *a\n", 3},
		{"unsafe tag", "a: &a !unsafe [x, y, z]\nb: *a\n", 1},
		{"non-specific tag", "a: &a ! {k: x}\nb: *a\n", 1},
		{"copies of copies", "a: &a [x, y]\nb: &b [*a, *a]\nc: *b\n", 3 + 3 + 7},
		{"an alias key", "a: &a x\nb: {*a : 1}\n", 1},
		{"key not counted", "a: &a {x: 1}\nb: &b {*a : [y]}\nc: *b\n", 3 + 4},
	} {
		s, parse := Parse(announcementsPath, []byte(c.text))
		if len(parse) != 0 {
			t.Fatalf("%s: %v", c.name, parse)
		}
		anchors, _, refusal := yamlConstructRefusal(s.Documents[0])
		if refusal != nil {
			t.Fatalf("%s: %+v", c.name, refusal)
		}
		if at := yamlAliasBudget(s.Documents[0], anchors, c.copied); at != nil {
			t.Errorf("%s: stops at %q within %d", c.name, c.text[at.Span.Start:at.Span.End], c.copied)
		}
		if at := yamlAliasBudget(s.Documents[0], anchors, c.copied-1); at == nil {
			t.Errorf("%s: no stop within %d", c.name, c.copied-1)
		}
	}
}

// The budget is checked once per node: a file whose aliases would copy
// billions of nodes stops at its first alias past the budget, at once.
func TestAnnouncementsAliasBudgetExponential(t *testing.T) {
	text := "l0: &l0 [x, x, x, x, x, x, x, x, x, x]\n"
	for level := 1; level < 10; level++ {
		prev := "*l" + string(rune('0'+level-1))
		text += "l" + string(rune('0'+level)) + ": &l" + string(rune('0'+level)) + " [" + strings.TrimSuffix(strings.Repeat(prev+", ", 10), ", ") + "]\n"
	}
	text += "announcements:\n" + validAnnouncement
	d := assertAnnouncement(t, text, announcementYAMLSyntax, "alias expansion exceeded", "*l3")
	// l1 to l3 copy 10*11 + 10*111 + 10*1,111 = 12,330 nodes; l4's items
	// copy 11,111 each, and the eighth would pass 100,000.
	if line := strings.Count(text[:d.Span.Start], "\n"); line != 4 {
		t.Errorf("stops on line %d, want 5", line+1)
	}
	if col := d.Span.Start - strings.LastIndex(text[:d.Span.Start], "\n") - 1; col != len("l4: &l4 [")+7*len("*l3, ") {
		t.Errorf("stops at column %d, want the eighth alias", col+1)
	}
}
