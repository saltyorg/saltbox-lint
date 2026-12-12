package lint

import (
	"runtime"
	"strings"
	"testing"
)

// The YAML 1.1 tables below are PyYAML 6.0's and ansible-core's answers, as
// sb's port of them records them (sb-rust construct.rs tests).

func TestYAML11ImplicitTypes(t *testing.T) {
	for text, want := range map[string]string{
		"yes": "bool", "OFF": "bool", "1.5": "float", "1:30.5": "float", ".inf": "float", "1._": "float",
		"0755": "int", "0b_": "int", "0x_": "int", "1:30": "int", "<<": "merge", "~": "null", "": "null",
		"2027-02-30": "timestamp", "2027-1-1 1:02:03": "timestamp", "=": "value", "=\n": "value", "5\n": "int",
		"y": "str", "1e3": "str", "0o17": "str", "08": "str", "2027-1-1": "str", "1:60": "str", "==": "str",
		"<<<": "str", "=\n\n": "str", "\n": "str", "\n\n": "str", " \n": "str", "x": "str",
	} {
		if got := yaml11ImplicitType(text); got != want {
			t.Errorf("%q resolves to %s, want %s", text, got, want)
		}
	}
}

func TestYAMLScalarConstruction(t *testing.T) {
	core := func(name string) string { return yamlCoreTag + name }
	for _, refused := range [][2]string{
		{"int", "abc"}, {"int", "08"}, {"int", ""}, {"int", "0x"}, {"int", "-"}, {"int", "1:x"}, {"int", "\u0663"},
		{"float", "x"}, {"float", ""}, {"float", "1:x"}, {"float", "\u0663"},
		{"bool", "maybe"}, {"bool", ""}, {"bool", "y"},
		{"timestamp", "x"}, {"timestamp", "2027-02-30"}, {"timestamp", "2027-04-31"}, {"timestamp", "2027-02-29"},
		{"timestamp", "1900-02-29"}, {"timestamp", "2027-13-01"}, {"timestamp", "0000-01-01"},
		{"timestamp", "2027-01-01 24:00:00"}, {"timestamp", "2027-01-01 23:60:00"}, {"timestamp", "2027-01-01 23:00:60"},
		{"timestamp", "2027-01-01 23:00"}, {"timestamp", "2027-01-01T01:02:03+24"}, {"timestamp", "2027-01-01T01:02:03+23:60"},
		{"binary", "a"}, {"binary", "aGk"}, {"binary", "aG=k"}, {"binary", "=aGk"}, {"binary", "aG="}, {"binary", "aG\u00e9="},
	} {
		if outcome, code, _ := yamlScalar(core(refused[0]), false, refused[1], false); outcome != yamlRefused || code != announcementFieldType {
			t.Errorf("!!%s %q is constructed", refused[0], refused[1])
		}
	}
	for _, taken := range [][2]string{
		{"int", "0"}, {"int", "-0"}, {"int", "0o17"}, {"int", " 5 "}, {"int", "1:30"}, {"int", "-0b101"}, {"int", "0b0b1"},
		{"int", "--5"}, {"int", "1_000"}, {"int", "0x_1F"}, {"int", "0x0X1f"}, {"int", "017"},
		{"float", "1e3"}, {"float", "inf"}, {"float", "-.INF"}, {"float", ".NaN"}, {"float", "1_0.5"}, {"float", "1:30.5"}, {"float", " 2 "},
		{"bool", "YeS"}, {"bool", "off"}, {"null", "x"}, {"str", "5"}, {"str", ""}, {"python/unicode", "x"},
		{"timestamp", "2028-02-29"}, {"timestamp", "2027-02-28"}, {"timestamp", "2000-02-29"}, {"timestamp", "2027-1-2 3:04:05"},
		{"timestamp", "2027-01-01 23:59:59.5 -05:30"}, {"timestamp", "2027-01-01T01:02:03Z"}, {"timestamp", "2027-01-01T01:02:03+23:59"},
		{"timestamp", "2027-01-01\n"},
		{"binary", "aGk="}, {"binary", "ab+/"}, {"binary", "aGk=x"}, {"binary", "@@@"}, {"binary", ""}, {"binary", "aG=k="},
		{"binary", "aG=\n="}, {"binary", "aG==aG=="},
	} {
		if outcome, _, message := yamlScalar(core(taken[0]), false, taken[1], false); outcome != yamlTaken {
			t.Errorf("!!%s %q is refused: %s", taken[0], taken[1], message)
		}
	}
	// A plain value is constructed as its YAML 1.1 type: an impossible date
	// or 0b_ don't fit it; = and << have no constructor, but a key of a
	// mapping construct_mapping builds reads them as text and a merge key.
	for _, text := range []string{"2027-02-30", "2027-02-29", "2027-04-31", "2027-13-01", "0000-01-01", "2027-01-01 24:00:00", "2027-01-01T01:02:03+24", "2027-2-30 1:02:03", "0b_", "0x_", "-0b_", "+0x__"} {
		if outcome, code, _ := yamlScalar("", true, text, false); outcome != yamlRefused || code != announcementFieldType {
			t.Errorf("plain %q is constructed", text)
		}
	}
	for _, text := range []string{"2028-02-29", "2027-01-01", "2027-01-01T01:02:03+23:59", "2027-01-01 01:02:03.5 Z", "2027-1-1", "0_", "0b1_", "1._", "1_.e+5", "0:0.", "08", "yes", "", "=x"} {
		if outcome, _, message := yamlScalar("", true, text, false); outcome != yamlTaken {
			t.Errorf("plain %q is refused: %s", text, message)
		}
	}
	for _, text := range []string{"=", "<<"} {
		if outcome, code, _ := yamlScalar("", true, text, false); outcome != yamlRefused || code != announcementYAMLSyntax {
			t.Errorf("plain %q value is not refused as syntax", text)
		}
		for _, tag := range []string{"!", "!unsafe", "!vault", "!vault-encrypted"} {
			if outcome, code, _ := yamlScalar(tag, false, text, false); outcome != yamlRefused || code != announcementYAMLSyntax {
				t.Errorf("%s %q is not refused as syntax", tag, text)
			}
		}
	}
	if outcome, _, _ := yamlScalar("", true, "<<", true); outcome != yamlMergeKey {
		t.Error("a plain << key is not a merge key")
	}
	if outcome, _, _ := yamlScalar("!", false, "<<", true); outcome != yamlMergeKey {
		t.Error("a ! tagged << key is not a merge key")
	}
	if outcome, _, _ := yamlScalar("!unsafe", false, "<<", true); outcome != yamlRefused {
		t.Error("an !unsafe << key is taken")
	}
	for _, text := range []string{"=", "<<", "2027-02-30", "0b_"} {
		if outcome, _, _ := yamlScalar("", false, text, false); outcome != yamlTaken {
			t.Errorf("quoted %q is refused", text)
		}
	}
	for _, text := range []string{"5", "yes", "2027-01-01", "", "~", "1.5", "5\n"} {
		for _, tag := range []string{"!unsafe", "!"} {
			if outcome, _, _ := yamlScalar(tag, false, text, false); outcome != yamlTaken {
				t.Errorf("%s %q is refused", tag, text)
			}
		}
		if outcome, code, _ := yamlScalar("!vault", false, text, false); outcome != yamlRefused || code != announcementFieldType {
			t.Errorf("!vault %q is taken", text)
		}
	}
	for _, text := range []string{"x", "x\n", "=x", "$ANSIBLE_VAULT;1.1;AES256\n6162\n", "\n", "\n\n", " \n"} {
		if outcome, _, _ := yamlScalar("!vault", false, text, false); outcome != yamlTaken {
			t.Errorf("!vault %q is refused", text)
		}
	}
}

func announcementFindings(t *testing.T, text string) []Diagnostic {
	t.Helper()
	s, ds := Parse(announcementsPath, []byte(text))
	// Not a checkout: announcements-role, which reads role metadata, has its
	// own tests.
	p := &Project{Sources: map[string]*Source{announcementsPath: s}, Selected: map[string]bool{announcementsPath: true}}
	ds = append(ds[:0:0], Analyze(p, Rules())...)
	for _, d := range ds {
		if d.Code == "" || d.Expected == "" || !strings.HasSuffix(d.Message, " ["+d.Code+"]") {
			t.Errorf("an announcements problem without its code or a hint: %+v", d)
		}
	}
	return ds
}

// assertAnnouncement checks that a file has exactly one problem, its code,
// the text it starts with and the source it points at.
func assertAnnouncement(t *testing.T, text, code, message, span string) Diagnostic {
	t.Helper()
	ds := announcementFindings(t, text)
	if len(ds) != 1 {
		t.Fatalf("%q: %d problems, want one %s: %+v", text, len(ds), code, ds)
	}
	d := ds[0]
	if d.Code != code || !strings.Contains(d.Message, message) {
		t.Errorf("%q: %s %q, want %s with %q", text, d.Code, d.Message, code, message)
	}
	if got := text[d.Span.Start:d.Span.End]; got != span {
		t.Errorf("%q: span %q, want %q", text, got, span)
	}
	return d
}

const validAnnouncement = "  - date: \"2027-01-10\"\n    title: \"Example\"\n    message: \"Text.\"\n"

func TestAnnouncementsFileValid(t *testing.T) {
	for name, text := range map[string]string{
		"empty":                    "",
		"comments only":            "# No announcements yet.\n",
		"null root":                "~\n",
		"explicit document":        "---\nannouncements:\n" + validAnnouncement + "...\n",
		"no announcements":         "schema: 1\n",
		"null announcements":       "announcements:\n",
		"version one":              "schema: 1\nannouncements:\n" + validAnnouncement,
		"octal one":                "schema: 01\nannouncements: []\n",
		"tagged one":               "schema: !!int \"1\"\nannouncements: []\n",
		"anchors and aliases":      "shared: &text \"Text.\"\nannouncements:\n  - date: \"2027-01-10\"\n    title: \"Example\"\n    message: *text\n",
		"merge outside an entry":   "base: &base {a: 1}\nother:\n  <<: [*base, {b: 2}]\nannouncements: []\n",
		"merge aliased list":       "base: &base {a: 1}\nl: &l [*base, {b: 2}]\nother:\n  <<: *l\nannouncements: []\n",
		"merge aliased empty list": "l: &l []\nother:\n  <<: *l\nannouncements: []\n",
		"ordered map":              "extra: !!omap\n  - a: 1\n  - b: 2\nannouncements: []\n",
		"unsafe and vault text":    "extra: !unsafe \"{{ x }}\"\nsecret: !vault |\n  $ANSIBLE_VAULT;1.1;AES256\n  6162\nannouncements: []\n",
		"required words":           "announcements:\n" + validAnnouncement + "    migration:\n      required: yes\n      tag: \"x\"\n",
		"required null":            "announcements:\n" + validAnnouncement + "    migration:\n      required:\n",
		"quoted timestamp":         "announcements:\n" + strings.Replace(validAnnouncement, "\"2027-01-10\"", "2027-01-10", 1),
		"merge item own tag":       "base: &base {a: 1}\nother:\n  <<: !custom {b: 2}\nannouncements: []\n",
		"crlf":                     strings.ReplaceAll("announcements:\n"+validAnnouncement, "\n", "\r\n"),
		"unknown top-level keys":   "generator: \"example\"\nannouncements: []\n",
		"null schema":              "schema: ~\nannouncements: []\n",
		"null announcement entry":  "announcements:\n  - ~\n",
	} {
		t.Run(name, func(t *testing.T) {
			for _, d := range announcementFindings(t, text) {
				if d.RuleID == announcementsFileRule {
					t.Errorf("unexpected %s", d.Message)
				}
			}
		})
	}
}

// The file is one document as Ansible's loader (get_single_data) and sb read
// it: an empty document after the first counts, so does a `...` before any
// document, and content after the `...` that ends it. The problem is at the
// marker or the content, where sb puts it.
func TestAnnouncementsDocumentMarkers(t *testing.T) {
	const (
		second  = "syntax error: a second document (Ansible reads one document per file)"
		noStart = "syntax error: a document end marker (`...`) with no document before it"
		after   = "syntax error: content after the document's end marker (`...`)"
	)
	for _, tc := range []struct {
		text, message string
		at            int
	}{
		{"announcements: []\n---\n", second, 18},
		{"...\n---\n# c\n", noStart, 0},
		{"---\n---\nannouncements: []", second, 4},
		{"announcements: []\n---\nx: 1\n", second, 18},
		{"announcements: []\n--- # c\n", second, 18},
		{"announcements: []\n---\n...\n", second, 18},
		{"announcements: []\n...\n---\n", second, 22},
		{"--- a\n--- b\n", second, 6},
		{"# c\n...\n", noStart, 4},
		{"...\n", noStart, 0},
		{"...\nb: [\n", noStart, 0},
		{"a: 1\n...\nb: 2\n", after, 9},
		{"a: 1\n...\n%YAML 1.1\n---\nb: 1\n", second, 19},
		{"%YAML 1.1\n---\n...\n---\n", second, 18},
		// The loader stops at the marker before a later syntax error.
		{"a: 1\n---\nb: [\n", second, 5},
	} {
		ds := announcementFindings(t, tc.text)
		if len(ds) != 1 || ds[0].Code != announcementYAMLSyntax || ds[0].Message != tc.message+" [ANN-F001]" || ds[0].Span.Start != tc.at {
			t.Errorf("%q: %+v, want %q at %d", tc.text, ds, tc.message, tc.at)
		}
	}
	for _, text := range []string{
		"announcements: []\n...\n",
		"announcements: []\n...\n...\n",
		"---\nannouncements: []\n...\n",
		"--- \nannouncements: []\n",
		"# c\n---\nannouncements: []\n",
		"%YAML 1.1\n---\nannouncements: []\n",
		"--- # c\n...\n",
		"---\n",
		"x: a\n...\n# c\n",
		"x: |\n  ---\n  ...\n",
	} {
		if ds := announcementFindings(t, text); len(ds) != 0 {
			t.Errorf("%q: %+v", text, ds)
		}
	}
	// sb's first pass refuses an anchor defined twice and an alias to no
	// anchor before the marker it reaches later.
	for _, tc := range []struct{ text, message, span string }{
		{"x: &a 1\ny: &a 2\nannouncements: []\n---\ny: 1\n", "the anchor `&a` is defined twice", "&a 2"},
		{"x: &a [1]\ny: &a [2]\nannouncements: []\n---\ny: 1\n", "the anchor `&a` is defined twice", "&a [2]"},
		{"l: &l [1]\nm: &l s\nx: {*l : v}\nannouncements: []\n---\ny: 1\n", "the anchor `&l` is defined twice", "&l s"},
		{"x: *nope\nannouncements: []\n---\ny: 1\n", "the alias `*nope` names no anchor", "*nope"},
		{"x: &a 1\ny: &a 2\nannouncements: []\n...\ny: 1\n", "the anchor `&a` is defined twice", "&a 2"},
	} {
		assertAnnouncement(t, tc.text, announcementYAMLSyntax, tc.message, tc.span)
	}
	// Past the marker, the marker comes first.
	assertAnnouncement(t, "announcements: []\n---\nx: &a 1\ny: &a 2\n", announcementYAMLSyntax, second, "---")
	assertAnnouncement(t, "announcements: []\n---\nx: *nope\n", announcementYAMLSyntax, second, "---")
	// A syntax error before the marker is the parser's.
	if ds := announcementFindings(t, "a: [\n---\n"); len(ds) != 1 || strings.Contains(ds[0].Message, "document") {
		t.Errorf("a syntax error before a second document: %+v", ds)
	}
}

func TestAnnouncementsFileInvalid(t *testing.T) {
	for _, tc := range []struct{ name, text, code, message, span string }{
		{"syntax", "announcements: [\n", announcementYAMLSyntax, "syntax error: ", "["},
		{"second document", "announcements: []\n---\nx: 1\n", announcementYAMLSyntax, "a second document", "---"},
		{"forbidden character", "announcements: []\n# \x01\n", announcementYAMLSyntax, "forbidden literal YAML character U+0001", "\x01"},
		{"invalid UTF-8", "announcements: []\n# \xff\n", announcementUnreadable, "not valid UTF-8", "\xff"},
		{"unknown tag", "x: !example \"a\"\n", announcementYAMLSyntax, "has no constructor", "!example \"a\""},
		{"plain merge value", "x: <<\n", announcementYAMLSyntax, "merge tag", "<<"},
		{"unsafe equals", "x: !unsafe '='\n", announcementYAMLSyntax, "value tag", "!unsafe '='"},
		{"merge in an omap item", "x: !!omap\n  - <<: {a: 1}\n", announcementYAMLSyntax, "merge tag", "<<"},
		{"anchor twice", "a: &x 1\nb: &x 2\n", announcementYAMLSyntax, "defined twice", "&x 2"},
		{"tag mismatch", "x: !!int abc\n", announcementFieldType, "doesn't fit its tag `!!int`", "!!int abc"},
		{"impossible date", "x: 2027-02-30\n", announcementFieldType, "`!!timestamp`", "2027-02-30"},
		{"vault number", "x: !vault 5\n", announcementFieldType, "not a string", "!vault 5"},
		{"vault mapping", "x: !vault {a: 1}\n", announcementFieldType, "a mapping tagged `!vault`", "!vault {a: 1}"},
		{"unsafe sequence", "x: !unsafe [a]\ny: !vault [a]\n", announcementFieldType, "a sequence tagged `!vault`", "!vault [a]"},
		{"merge scalar", "x:\n  <<: \"shared\"\n", announcementFieldType, "takes a mapping or a list of mappings, not a scalar", "\"shared\""},
		{"merge list of scalars", "x:\n  <<: [a]\n", announcementFieldType, "holds only mappings", "a"},
		{"merge alias to a scalar", "s: &s a\nx:\n  <<: *s\n", announcementFieldType, "not a scalar", "*s"},
		// An aliased list is read by what it held when it ended, at the alias.
		{"merge alias to a list of scalars", "s: &s [a]\nx:\n  <<: *s\n", announcementFieldType, "not a list of other nodes", "*s"},
		{"merge alias to a list with an aliased scalar", "a: &a 1\ns: &s [{k: 1}, *a]\nx:\n  <<: *s\n", announcementFieldType, "not a list of other nodes", "*s"},
		{"merge alias to a list with an aliased list", "a: &a [{k: 1}]\ns: &s [*a]\nx:\n  <<: *s\n", announcementFieldType, "not a list of other nodes", "*s"},
		{"omap item of two keys", "x: !!omap\n  - {a: 1, b: 2}\n", announcementFieldType, "a mapping of one key, not a mapping of 2 keys", "{a: 1, b: 2}"},
		{"pairs scalar item", "x: !!pairs\n  - a\n", announcementFieldType, "an item of `!!pairs`", "a"},
		{"root list", "- a\n", announcementRootNotMapping, "not a sequence", "- a"},
		{"root scalar", "text\n", announcementRootNotMapping, "not a scalar", "text"},
		{"announcements mapping", "announcements: {a: 1}\n", announcementFieldType, "announcements: must be a sequence, not a mapping", "{a: 1}"},
		{"entry scalar", "announcements:\n  - text\n", announcementFieldType, "announcements[0]: must be a mapping, not a scalar", "text"},
		{"title list", "announcements:\n  - title: [a]\n", announcementFieldType, "announcements[0].title: must be a string, not a sequence", "[a]"},
		{"migration text", "announcements:\n  - migration: \"x\"\n", announcementFieldType, "announcements[0].migration: must be a mapping", "\"x\""},
		{"required text", "announcements:\n  - migration: {required: \"sometimes\"}\n", announcementFieldType, "announcements[0].migration.required: `sometimes` must be a bool", "\"sometimes\""},
		{"required quoted true", "announcements:\n  - migration: {required: \"true\"}\n", announcementFieldType, "`true` must be a bool", "\"true\""},
		{"tag list", "announcements:\n  - migration: {tag: [a]}\n", announcementFieldType, "announcements[0].migration.tag: must be a string", "[a]"},
		{"unsupported version", "schema: 2\n", announcementSchemaUnsupported, "the file's `schema: 2` isn't a version", "2"},
		{"float version", "schema: 1.0\n", announcementSchemaNotANumber, "'1.0' isn't a version number", "1.0"},
		{"quoted version", "schema: \"1\"\n", announcementSchemaNotANumber, "'1' isn't a version number", "\"1\""},
		{"version list", "schema: [1]\n", announcementSchemaNotANumber, "is a sequence, not a version number", "[1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertAnnouncement(t, tc.text, tc.code, tc.message, tc.span)
		})
	}
}

// schema: is typed as sb types it, as yaml.v3 does, after the loader (YAML
// 1.1) has taken the file: 0o1 is the integer 1 and 1:00 a string, and a
// quoted value tagged ! stays a string.
func TestAnnouncementsSchemaTypedAsYAMLv3(t *testing.T) {
	for _, text := range []string{
		"schema: 1\n",
		"schema: 0o1\n",
		"schema: 0O1\n",
		"schema: 01\n",
		"schema: 0x1\n",
		"schema: 0x_1\n",
		"schema: 0b1\n",
		"schema: +1\n",
		"schema: 1_\n",
		"schema: ! 1\n",
		"schema: !!int 1\n",
		"schema: !!int \"1\"\n",
		"schema: !<tag:yaml.org,2002:int> '1'\n",
		"schema: &v 1\nother: *v\n",
		"schema:\n",
		"schema: ~\n",
		"schema: NULL\n",
		"schema: !!null ''\n",
		"schema: !!null ~\n",
	} {
		if ds := announcementFindings(t, text+"announcements: []\n"); len(ds) != 0 {
			t.Errorf("%q: %+v, want no problem", text, ds)
		}
	}
	for _, tc := range []struct{ text, code, span string }{
		{"schema: 1:00\n", announcementSchemaNotANumber, "1:00"},
		{"schema: 0o8\n", announcementSchemaNotANumber, "0o8"},
		{"schema: 0b2\n", announcementSchemaNotANumber, "0b2"},
		{"schema: 1.0\n", announcementSchemaNotANumber, "1.0"},
		{"schema: 1e0\n", announcementSchemaNotANumber, "1e0"},
		{"schema: \"1\"\n", announcementSchemaNotANumber, "\"1\""},
		{"schema: ! \"1\"\n", announcementSchemaNotANumber, "! \"1\""},
		{"schema: ! '~'\n", announcementSchemaNotANumber, "! '~'"},
		{"schema: !!str 1\n", announcementSchemaNotANumber, "!!str 1"},
		{"schema: !!float 1\n", announcementSchemaNotANumber, "!!float 1"},
		{"schema: !!null x\n", announcementSchemaNotANumber, "!!null x"},
		{"schema: !unsafe 1\n", announcementSchemaNotANumber, "!unsafe 1"},
		{"schema: yes\n", announcementSchemaNotANumber, "yes"},
		{"schema: 18446744073709551616\n", announcementSchemaNotANumber, "18446744073709551616"},
		{"schema: 2\n", announcementSchemaUnsupported, "2"},
		{"schema: -0\n", announcementSchemaUnsupported, "-0"},
		{"schema: 0o2\n", announcementSchemaUnsupported, "0o2"},
		{"schema: 18446744073709551615\n", announcementSchemaUnsupported, "18446744073709551615"},
	} {
		value := strings.TrimSuffix(strings.TrimPrefix(tc.text, "schema: "), "\n")
		message := "`schema: " + value + "` isn't a version"
		if tc.code == announcementSchemaNotANumber {
			message = "isn't a version number"
		}
		assertAnnouncement(t, tc.text+"announcements: []\n", tc.code, message, tc.span)
	}
}

// The loader takes exactly the tags sb takes (sb-rust's
// cli-core/src/config/yaml.rs CONSTRUCTED and yaml/construct.rs): untagged
// and !, read as if plain; !unsafe; !vault and !vault-encrypted on a scalar
// YAML 1.1 reads as a string; the core scalar tags on a value that fits
// them; the core sequence and mapping tags on their own kind. A value that
// doesn't fit its tag, and a tag on the wrong kind of node, is ANN-F004; any
// other tag, !!merge and !!value included, is ANN-F001. The wrong-kind tags
// the source parser refuses itself are in
// TestAnnouncementsKnownParserDifferences.
func TestAnnouncementsLoaderTagSet(t *testing.T) {
	for _, value := range []string{
		"5", "! 5", "! \"5\"", "!unsafe 5", "!unsafe \"{{ x }}\"", "!unsafe [a]", "!unsafe {a: 1}",
		"!vault x", "!vault \"x\"", "!vault-encrypted x", "!vault-encrypted 'x'",
		"!!binary aGk=", "!!bool yes", "!!float 1.5", "!!int 0x1f", "!!null abc", "!!null",
		"!!str 5", "!!timestamp 2027-01-10", "!!python/unicode 5", "!<tag:yaml.org,2002:str> a",
		"!!omap [{a: 1}]", "!!pairs [{a: 1}]", "!!seq [a]", "!!seq\n  - a",
		"!!map {a: 1}", "!!map\n  a: 1", "!!python/dict {a: 1}", "!!set {a: ~}",
	} {
		text := "x: " + value + "\n"
		if ds := announcementFindings(t, text); len(ds) != 0 {
			t.Errorf("%q: %+v, want no problem", text, ds)
		}
	}
	for _, tc := range []struct{ value, code, message string }{
		{"!vault 5", announcementFieldType, "a `!vault` value YAML 1.1 reads as `!!int`, not a string"},
		// !vault and !unsafe resolve a quoted value too.
		{"!vault \"5\"", announcementFieldType, "a `!vault` value YAML 1.1 reads as `!!int`, not a string"},
		{"!vault-encrypted yes", announcementFieldType, "a `!vault-encrypted` value YAML 1.1 reads as `!!bool`, not a string"},
		{"!vault [a]", announcementFieldType, "a sequence tagged `!vault`, which Ansible's YAML loader reads only on a scalar"},
		{"!vault-encrypted {a: 1}", announcementFieldType, "a mapping tagged `!vault-encrypted`, which"},
		{"!!binary a", announcementFieldType, "doesn't fit its tag `!!binary`"},
		{"!!bool 1", announcementFieldType, "doesn't fit its tag `!!bool`"},
		{"!!float abc", announcementFieldType, "doesn't fit its tag `!!float`"},
		{"!!int abc", announcementFieldType, "doesn't fit its tag `!!int`"},
		{"!!timestamp 2027-02-30", announcementFieldType, "doesn't fit its tag `!!timestamp`"},
		{"!!python/unicode [a]", announcementFieldType, "a sequence tagged `!!python/unicode`, which Ansible's YAML loader reads only on a scalar"},
		{"!!pairs {a: 1}", announcementFieldType, "a mapping tagged `!!pairs`, which Ansible's YAML loader reads only on a sequence"},
		{"!!pairs abc", announcementFieldType, "a scalar tagged `!!pairs`"},
		{"!!python/dict [a]", announcementFieldType, "a sequence tagged `!!python/dict`, which Ansible's YAML loader reads only on a mapping"},
		{"!!python/dict abc", announcementFieldType, "a scalar tagged `!!python/dict`"},
		{"!!value a", announcementYAMLSyntax, "a tag Ansible's YAML loader has no constructor for"},
		{"!<tag:yaml.org,2002:merge> a", announcementYAMLSyntax, "a tag Ansible's YAML loader has no constructor for"},
		{"!<tag:yaml.org,2002:value> a", announcementYAMLSyntax, "a tag Ansible's YAML loader has no constructor for"},
		{"!!python/str a", announcementYAMLSyntax, "a tag Ansible's YAML loader has no constructor for"},
		{"!!python/none ''", announcementYAMLSyntax, "a tag Ansible's YAML loader has no constructor for"},
		{"!custom [a]", announcementYAMLSyntax, "a tag Ansible's YAML loader has no constructor for"},
	} {
		assertAnnouncement(t, "x: "+tc.value+"\n", tc.code, tc.message, tc.value)
	}
}

// TestAnnouncementsKnownParserDifferences documents, without endorsing it,
// where the source parser (third_party/go-yaml) makes the linter answer
// differently from sb. They are known differences (the fixtures' README),
// not the contract: each case gives what sb reports and what the linter
// reports today. A parser fix that brings a case in line with sb should move
// it to the tests above.
func TestAnnouncementsKnownParserDifferences(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		sb         string // sb's code, "" for no problem
		code       string // the linter's code today, "" for no problem
		message    string
	}{
		// A plain key starting << is read as a merge key.
		{"plain <<< key", "<<<: x\n", "", announcementFieldType, "a merge key (`<<`) takes a mapping"},
		{"nested plain <<< key", "k:\n  <<<: x\n", "", announcementFieldType, "a merge key (`<<`) takes a mapping"},
		// A tag before an implicit block key is put on the mapping.
		{"python/unicode key", "!!python/unicode x: x\n", "", announcementFieldType, "a mapping tagged `!!python/unicode`"},
		{"nested python/unicode key", "k:\n  !!python/unicode x: x\n", "", announcementFieldType, "a mapping tagged `!!python/unicode`"},
		{"map key", "!!map abc: x\n", announcementFieldType, "", ""},
		{"nested map key", "k:\n  !!map abc: x\n", announcementFieldType, "", ""},
		// A tag the parser itself resolves, on the wrong kind of node, is
		// a syntax error.
		{"seq on a mapping", "x: !!seq {a: 1}\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"seq on a block mapping", "x: !!seq\n  a: 1\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"seq on a scalar", "x: !!seq abc\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"omap on a mapping", "x: !!omap {a: 1}\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"omap on a block mapping", "x: !!omap\n  a: 1\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"omap on a scalar", "x: !!omap abc\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"map on a sequence", "x: !!map [a]\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"map on a block sequence", "x: !!map\n  - a\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"map on a scalar", "x: !!map abc\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"set on a sequence", "x: !!set [a]\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"set on a block sequence", "x: !!set\n  - a\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"set on a scalar", "x: !!set abc\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"str on a sequence", "x: !!str [a]\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"str on a block sequence", "x: !!str\n  - a\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"int on a sequence", "x: !!int [1]\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"float on a sequence", "x: !!float [a]\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"bool on a mapping", "x: !!bool {a: 1}\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"bool on a block mapping", "x: !!bool\n  a: 1\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"binary on a sequence", "x: !!binary [a]\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"null on a mapping", "x: !!null {}\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		{"timestamp on a mapping", "x: !!timestamp {}\n", announcementFieldType, announcementYAMLSyntax, "syntax error: "},
		// !!merge is refused either way, but as the parser's syntax error.
		{"merge tag", "x: !!merge a\n", announcementYAMLSyntax, announcementYAMLSyntax, "syntax error: could not find merge key"},
		// An empty scalar with a core scalar tag, followed by a sibling.
		{"empty str before a key", "x: !!str\ny: 1\n", "", announcementYAMLSyntax, "syntax error: "},
		{"empty null before a key", "schema: !!null\nannouncements: []\n", "", announcementYAMLSyntax, "syntax error: "},
		{"empty str before an item", "x:\n  - !!str\n  - a\n", "", announcementYAMLSyntax, "syntax error: "},
		// An anchor on an empty value in flow style, or on an empty
		// explicit key.
		{"empty anchored flow item", "s: [&a , *a]\nannouncements: []\n", "", announcementYAMLSyntax, "syntax error: unexpected scalar value type"},
		{"empty anchored flow value", "m: {a: &x , b: *x}\nannouncements: []\n", "", announcementYAMLSyntax, "syntax error: unexpected scalar value type"},
		{"empty anchored explicit key", "z: &z 1\n? &k\n: *z\nannouncements: []\n", "", announcementYAMLSyntax, "syntax error: could not find anchor value"},
		// A byte order mark is read as text before a document marker.
		{"byte order mark before ---", "\ufeff---\nannouncements: []\n", "", announcementYAMLSyntax, "syntax error: unexpected key name"},
		{"byte order mark before ...", "\ufeff...\n", announcementYAMLSyntax, announcementRootNotMapping, "not a scalar"},
		// An alias as a block mapping's first key, with a key after it.
		{"alias as the first block key", "y: &s v\nx:\n  *s : 1\n  b: 2\nannouncements: []\n", "", announcementYAMLSyntax, "syntax error: mapping value is not allowed in this context"},
		// A verbatim tag holding a comma, in flow style.
		{"verbatim tag in a flow list", "x: [!<tag:yaml.org,2002:str> a]\nannouncements: []\n", "", announcementYAMLSyntax, "syntax error: unexpected scalar value type"},
		{"verbatim tag in a flow mapping", "x: {k: !<tag:yaml.org,2002:str> a}\nannouncements: []\n", "", announcementYAMLSyntax, "syntax error: unexpected scalar value type"},
		// A tab in a double-quoted scalar, or as a separator in flow style.
		{"tab in a double-quoted value before a key", "x: \"a\tb\"\nannouncements: []\n", "", announcementYAMLSyntax, "syntax error: value is not allowed in this context. map key-value is pre-defined"},
		{"tab in a double-quoted title", "announcements:\n  - date: \"2027-01-10\"\n    title: \"a\tb\"\n    message: m\n", "", announcementYAMLSyntax, "syntax error: value is not allowed in this context. map key-value is pre-defined"},
		{"tab in a double-quoted flow item", "x: [\"a\tb\"]\nannouncements: []\n", "", announcementYAMLSyntax, "syntax error: cannot locate original YAML token"},
		{"tab after a comma in a flow mapping", "x: {a: 1,\tb: 2}\nannouncements: []\n", "", announcementYAMLSyntax, "syntax error: cannot locate original YAML token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := announcementFindings(t, tc.text)
			if tc.code == "" {
				if len(ds) != 0 {
					t.Fatalf("%q: %+v, want no problem today (sb: %s)", tc.text, ds, tc.sb)
				}
				return
			}
			if len(ds) != 1 || ds[0].Code != tc.code || !strings.Contains(ds[0].Message, tc.message) {
				t.Fatalf("%q: %+v, want %s with %q today (sb: %q)", tc.text, ds, tc.code, tc.message, tc.sb)
			}
		})
	}
	// The tab problem is the parser's, so role files have it too, though
	// Ansible's loader takes them.
	for _, text := range []string{"x: \"a\tb\"\ny: 1\n", "x: {a: 1,\tb: 2}\n"} {
		if _, ds := Parse("roles/demo/defaults/main.yml", []byte(text)); len(ds) != 1 || ds[0].RuleID != "yaml-syntax" {
			t.Errorf("%q: %+v, want the parser's yaml-syntax error today", text, ds)
		}
	}
}

func TestAnnouncementsFileTooLarge(t *testing.T) {
	text := "announcements: []\n#" + strings.Repeat("x", announcementsMaxBytes) + "\n"
	ds := announcementFindings(t, text)
	if len(ds) != 1 || ds[0].Code != announcementUnreadable || !strings.Contains(ds[0].Message, "larger than 1 MiB") {
		t.Fatalf("problems %+v, want one ANN-F005", ds)
	}
}

func TestAnnouncementsDuplicateKeys(t *testing.T) {
	text := "announcements:\n  - date: \"2027-01-10\"\n    \"date\": \"2027-01-11\"\n    title: \"x\"\n    message: \"x\"\n    date: \"2027-01-12\"\n  - {conditions: [{folder: \"/a\", folder: \"/b\"}]}\nannouncements: []\n\"\": 1\n'': 2\n"
	ds := announcementFindings(t, text)
	var got []string
	for _, d := range ds {
		if d.Code != announcementDuplicateKey || len(d.Related) != 1 || d.Related[0].Message == "" {
			t.Errorf("not a duplicate key with its first key: %+v", d)
		}
		got = append(got, d.Message+" @ "+text[d.Span.Start:d.Span.End]+" first "+text[d.Related[0].Span.Start:d.Related[0].Span.End])
	}
	want := []string{
		"announcements[0].date: duplicate key [ANN-F002] @ \"date\" first date",
		"announcements[0].date: duplicate key [ANN-F002] @ date first date",
		"announcements[1].conditions[0].folder: duplicate key [ANN-F002] @ folder first folder",
		"announcements: duplicate key [ANN-F002] @ announcements first announcements",
		"\"\": duplicate key [ANN-F002] @ '' first \"\"",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A duplicate's path is joined only when it is found: a deep file costs its
// depth, not its depth squared (20,000 levels once built 600 MB of paths).
func TestAnnouncementsDuplicateKeysDeep(t *testing.T) {
	const depth = 20_000
	// Block sequences: sb takes at most 255 levels of brackets.
	text := "y:\n " + strings.Repeat("- ", depth) + "{k: 1, k: 2}\n"
	s, parse := Parse(announcementsPath, []byte(text))
	if len(parse) != 0 {
		t.Fatal(parse)
	}
	f := &announcementsFile{source: s}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f.duplicateKeys(s.Documents[0])
	runtime.ReadMemStats(&after)
	if len(f.problems) != 1 || f.problems[0].text != "y"+strings.Repeat("[0]", depth)+".k: duplicate key" {
		t.Fatalf("got %d problems, want the deep duplicate", len(f.problems))
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 32<<20 {
		t.Errorf("checking duplicate keys allocated %d bytes, want at most 32 MiB", allocated)
	}
	assertAnnouncement(t, "- {a: 1, a: 2}\n", announcementDuplicateKey, "[0].a: duplicate key [ANN-F002]", "a")
}

// A refusal of the loader stops the file there: duplicate keys, the root and
// the fields are not read, and the version is not reported.
func TestAnnouncementsLoaderStopsAtTheFirstRefusal(t *testing.T) {
	assertAnnouncement(t, "schema: 2\na: 1\na: 2\nx: !!int abc\ny: !!int def\n", announcementFieldType, "`!!int`", "!!int abc")
	ds := announcementFindings(t, "schema: 2\nannouncements:\n  - title: [a]\n  - date: {}\n")
	if len(ds) != 2 || ds[0].Code != announcementFieldType || ds[1].Code != announcementFieldType {
		t.Fatalf("problems %+v, want both field types and no version", ds)
	}
}
