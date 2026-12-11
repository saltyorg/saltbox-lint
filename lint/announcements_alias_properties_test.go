package lint

import (
	"strings"
	"testing"
)

// An alias has no properties of its own: a tag or an anchor on one is a
// syntax error in sb and in Ansible's loader, at the alias, in block and
// flow style, on its line or the next.
func TestAnnouncementsAliasProperties(t *testing.T) {
	entry := "a: &a m\nannouncements:\n  - date: \"2027-01-10\"\n    title: T\n"
	for _, text := range []string{
		entry + "    message: !!str *a\n",
		entry + "    message: !foo *a\n",
		entry + "    message: !unsafe *a\n",
		entry + "    message: ! *a\n",
		entry + "    message: !<tag:yaml.org,2002:str> *a\n",
		entry + "    message: &b !!str *a\n",
		"a: &a m\nannouncements: [{date: \"2027-01-10\", title: T, message: !!str *a}]\n",
		"a: &a m\nx: [!foo *a]\nannouncements: []\n",
		"a: &a m\nx:\n  - !!str *a\nannouncements: []\n",
		"a: &a m\nx:\n  !!str *a : 1\nannouncements: []\n",
		"a: &a m\nx: !!str\n  *a\nannouncements: []\n",
		"a: &a m\nx: !!str # a comment\n  *a\nannouncements: []\n",
		"a: &a m\nx: &b\n  *a\nannouncements: []\n",
	} {
		d := assertAnnouncement(t, text, announcementYAMLSyntax, "syntax error: "+aliasPropertyMessage+" [ANN-F001]", "*")
		if want := strings.LastIndex(text, "*a"); d.Span.Start != want {
			t.Errorf("%q: at %d, want the alias at %d", text, d.Span.Start, want)
		}
	}
	// A property on a node before an alias that is the next key is the
	// node's own.
	for _, text := range []string{
		"a: &a m\nx: &b\n*a : 1\nannouncements: []\n",
		"a: &a m\ny:\n  x: &b\n  *a : 1\nannouncements: []\n",
	} {
		if ds := announcementFindings(t, text); len(ds) != 0 {
			t.Errorf("%q: %+v, want no problem", text, ds)
		}
	}
}

// Other YAML is read the same way: Ansible's loader refuses a tagged alias
// in a role file too.
func TestAliasPropertiesAreSyntaxErrors(t *testing.T) {
	text := "x: &x 1\ny: !unsafe *x\n"
	_, ds := Parse("roles/demo/defaults/main.yml", []byte(text))
	if len(ds) != 1 || ds[0].RuleID != "yaml-syntax" || ds[0].Message != aliasPropertyMessage || ds[0].Span != (Span{strings.Index(text, "*x"), strings.Index(text, "*x") + 1}) {
		t.Fatalf("diagnostics %+v, want one yaml-syntax error at the alias", ds)
	}
}
