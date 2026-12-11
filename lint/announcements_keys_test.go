package lint

import (
	"strings"
	"testing"
)

// A mapping key that is an alias to a finished list or mapping is refused as
// sb's reading pass refuses it, at the alias, in document order with the
// nesting limits; Ansible's loader refuses it too ("found unhashable key").
// An alias to a scalar, or one inside its own anchor, is a fine key.
func TestAnnouncementsCollectionKeys(t *testing.T) {
	for _, c := range []struct{ name, text string }{
		{"an explicit key aliasing a list", "a: &b [1]\nx:\n  ? *b\n  : 1\nannouncements: []\n"},
		{"a key aliasing a mapping", "a: &b {k: 1}\nx:\n  *b : 1\nannouncements: []\n"},
		{"in an entry", "a: &b [1]\nannouncements:\n  - date: \"2027-01-10\"\n    title: T\n    message: m\n    *b : 1\n"},
		{"in a condition", "a: &b [1]\nannouncements:\n  - date: \"2027-01-10\"\n    title: T\n    message: m\n    conditions:\n      - *b : x\n"},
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
		"x: &a\n  *a : 1\nannouncements: []\n",
	} {
		if ds := announcementFindings(t, text); len(ds) != 0 {
			t.Errorf("%q: %+v, want no problem", text, ds)
		}
	}
	// sb reports whichever comes first. The linter finds nesting past the
	// limits in the text before it parses, so the nesting wins even after
	// such a key: a known difference (the fixtures' README).
	deep := "d: " + strings.Repeat("[", 256) + strings.Repeat("]", 256) + "\n"
	key := "x:\n  *b : 1\n"
	assertAnnouncement(t, "a: &b [1]\n"+deep+key+"announcements: []\n", announcementYAMLSyntax, yamlFlowTooDeepMessage, "[")
	assertAnnouncement(t, "a: &b [1]\n"+key+deep+"announcements: []\n", announcementYAMLSyntax, yamlFlowTooDeepMessage, "[")
}
