package lint

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/goccy/go-yaml/token"
	"gopkg.in/yaml.v3"
)

func TestParseRejectsInvalidLiteralYAMLCharacters(t *testing.T) {
	for _, invalid := range []string{"\x00", "\x01", "\x1f", "\x7f", "\u0080", "\u0084", "\u0086", "\u009f", "\ufffe", "\uffff", "\xff", "\xc0\xaf"} {
		input := []byte("v: 1 # 😀" + invalid + "\n")
		var independent yaml.Node
		if err := yaml.Unmarshal(input, &independent); err == nil {
			t.Fatalf("invalid fixture accepted independently: %q", invalid)
		}
		source, ds := Parse("vars.yml", input)
		if len(ds) != 1 || ds[0].RuleID != "yaml-syntax" || len(source.Documents) != 0 {
			t.Fatalf("invalid literal %q accepted: %+v", invalid, ds)
		}
		start := len("v: 1 # 😀")
		if ds[0].Span.Start != start || ds[0].Span.End <= start || ds[0].Span.End > len(input) {
			t.Fatalf("invalid character position lost: %+v", ds[0])
		}
		if got := source.Position(start); got != (Position{1, 9}) {
			t.Fatalf("invalid character column lost: %+v", got)
		}
		if !bytes.Equal(source.Data, input) {
			t.Fatal("invalid source bytes changed")
		}
		template, td := Parse("raw.j2", input)
		if len(td) != 0 || !bytes.Equal(template.Data, input) {
			t.Fatal("raw template bytes were rejected or changed")
		}
	}
	// Escaped controls are valid scalar values; permitted literal whitespace,
	// NEL, astral Unicode and replacement characters remain supported.
	for _, input := range []string{"v: \"\\0\\x1f\"\n", "v: 1 #\tallowed\r\n", "v: '😀�'\n", "v: 1 # allowed\u0085\n", "v: '\u007e\u00a0\ud7ff\ue000\ufffd\U00010000\U0010ffff'\n"} {
		var independent yaml.Node
		if err := yaml.Unmarshal([]byte(input), &independent); err != nil {
			t.Fatalf("valid fixture rejected independently: %q: %v", input, err)
		}
		if _, ds := Parse("vars.yml", []byte(input)); len(ds) != 0 {
			t.Fatalf("valid source rejected: %q: %v", input, ds)
		}
	}
	for _, newline := range []string{"\n", "\r\n"} {
		prefix := "v: 1" + newline + "# 😀"
		source, ds := Parse("vars.yml", []byte(prefix+"\x00\n"))
		if len(ds) != 1 || ds[0].Span != (Span{len(prefix), len(prefix) + 1}) || source.Position(ds[0].Span.Start) != (Position{2, 4}) {
			t.Fatalf("invalid character line/column lost for %q: %v", newline, ds)
		}
	}
}

// These cases catch normalized source replacing original bytes, wrong rune/byte
// coordinates, and extracting comments as expression-bearing scalar nodes.
func TestTrailingWhitespaceBeforeLineBreaksIsValidYAML(t *testing.T) {
	// Plain scalar origins once dropped spaces before CR/CRLF and before any
	// line break followed by more content, failing as an internal yaml-syntax
	// error. The equivalent file without trailing whitespace is the oracle.
	for _, tt := range []struct{ name, input string }{
		{"crlf integer", "---\r\nfoo_a: 1 \r\n"},
		{"crlf string", "---\r\nfoo_a: abc  \r\n"},
		{"crlf siblings", "---\r\nfoo_a: 1 \r\nfoo_b: abc\t\r\n"},
		{"lf siblings", "---\nfoo_a: 1 \nfoo_b: abc  \n"},
		{"cr only", "---\rfoo_a: 1 \rfoo_b: abc \r"},
		{"blank indented line", "---\nfoo_a:\n  \n  b: c\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, "roles", "foo", "defaults", "main.yml")
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(tt.input), 0o644); err != nil {
				t.Fatal(err)
			}
			p, err := Load(context.Background(), Options{Root: root, Paths: []string{file}})
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range Analyze(p, Rules()) {
				if d.RuleID == "yaml-syntax" {
					t.Fatalf("yaml-syntax diagnostic: %+v", d)
				}
			}
			source := p.Sources["roles/foo/defaults/main.yml"]
			if source == nil || len(source.Documents) != 1 {
				t.Fatalf("source=%+v", source)
			}
			normalized := strings.NewReplacer(" \r\n", "\n", "  \r\n", "\n", "\t\r\n", "\n", "\r\n", "\n", " \r", "\n", "\r", "\n", "  \n", "\n", " \n", "\n").Replace(tt.input)
			want, ds := Parse("roles/foo/defaults/main.yml", []byte(normalized))
			if len(ds) != 0 {
				t.Fatalf("oracle %q diagnostics: %+v", normalized, ds)
			}
			for _, key := range []string{"foo_a", "foo_b"} {
				got, expected := source.Documents[0].Get(key), want.Documents[0].Get(key)
				if (got == nil) != (expected == nil) || got != nil && (got.Kind != expected.Kind || got.Value != expected.Value) {
					t.Fatalf("%s=%+v, want %+v", key, got, expected)
				}
				if got != nil && got.Kind == "scalar" && string(source.Data[got.Span.Start:got.Span.End]) != got.Value {
					t.Fatalf("%s span %v does not cover %q", key, got.Span, got.Value)
				}
			}
		})
	}
}

func TestParsePreservesScalars(t *testing.T) {
	cases := []struct{ name, data, key, value, raw, style string }{
		{"quoted multiline", "value: \"{{ foo\n  | default('bar') }}\"\n", "value", "{{ foo | default('bar') }}", "\"{{ foo\n  | default('bar') }}\"", "double-quoted"},
		{"crlf unicode", "😀: before\r\nvalue: 'hé😀' # comment\r\n", "value", "hé😀", "'hé😀'", "single-quoted"},
		{"unicode same line", "{😀: x, value: token}\r\n", "value", "token", "token", "plain"},
		{"literal", "# {{ not_a_scalar }}\nvalue: |\n  # literal content\n  {{ foo }}\nnext: yes\n", "value", "# literal content\n{{ foo }}\n", "|\n  # literal content\n  {{ foo }}\n", "literal"},
		{"folded", "value: >-\n  hello\n  world\nnext: yes\n", "value", "hello world", ">-\n  hello\n  world\n", "folded"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			s, ds := Parse("roles/example/defaults/sub/main.yaml", []byte(tt.data))
			if len(ds) != 0 {
				t.Fatalf("parse: %v", ds)
			}
			if !bytes.Equal(s.Data, []byte(tt.data)) {
				t.Fatal("original bytes changed")
			}
			if s.Kind != Defaults || s.Role != "example" || s.RolePath != "roles/example" {
				t.Fatalf("classification: %#v", s)
			}
			if len(s.Documents) != 1 {
				t.Fatalf("documents: %d", len(s.Documents))
			}
			n := s.Documents[0].Get(tt.key)
			if n == nil {
				t.Fatal("missing scalar")
			}
			if n.Kind != "string" || n.Value != tt.value || n.Style != tt.style {
				t.Errorf("scalar = %#v", n)
			}
			if got := string(s.Data[n.Span.Start:n.Span.End]); got != tt.raw {
				t.Errorf("span text = %q, want %q (%+v)", got, tt.raw, n.Span)
			}
			if n.Span.Start != strings.Index(tt.data, tt.raw) {
				t.Errorf("start = %d", n.Span.Start)
			}
		})
	}
}

func TestYAMLCommentsReportsOnlyLexerRecognizedComments(t *testing.T) {
	input := `# Title: Example
flow: ['# quoted', {value: "# flow quoted"}] # inline
quoted: "start
################################
# Docker
################################
end"
block: |- # scalar header
  # block content
  text
# Footer
value: true
`
	source, diagnostics := Parse("roles/example/defaults/main.yml", []byte(input))
	if len(diagnostics) != 0 {
		t.Fatalf("parse diagnostics: %+v", diagnostics)
	}
	var got []string
	comments := source.YAMLComments()
	for _, span := range comments {
		got = append(got, string(source.Data[span.Start:span.End]))
	}
	want := []string{"# Title: Example", "# inline", "# scalar header", "# Footer"}
	if !slices.Equal(got, want) {
		t.Fatalf("comments=%q want %q", got, want)
	}
	comments[0] = Span{}
	if source.YAMLComments()[0] == (Span{}) {
		t.Fatal("YAMLComments returned mutable source storage")
	}
}

func TestParseAnchorsTagsAndCollections(t *testing.T) {
	data := "base: &base {enabled: true, count: 42, absent: null}\ncopy: *base\nunsafe: !unsafe '{{ value }}'\nvault: !vault |\n  $ANSIBLE_VAULT;1.1;AES256\n  abcdef\nitems: [one, two]\n"
	s, ds := Parse("vars.yml", []byte(data))
	if len(ds) != 0 {
		t.Fatalf("parse: %v", ds)
	}
	root := s.Documents[0]
	base := root.Get("base")
	if base.Kind != "mapping" || base.Anchor != "base" || base.Style != "flow" {
		t.Fatalf("base: %#v", base)
	}
	if base.Get("enabled").Kind != "bool" || base.Get("count").Kind != "number" || base.Get("absent").Kind != "null" {
		t.Fatal("lost scalar types")
	}
	alias := root.Get("copy")
	if alias.Kind != "alias" || alias.Value != "base" || string(s.Data[alias.Span.Start:alias.Span.End]) != "*base" {
		t.Fatalf("alias: %#v", alias)
	}
	if n := root.Get("unsafe"); n.Tag != "!unsafe" || n.Value != "{{ value }}" {
		t.Errorf("unsafe: %#v", n)
	}
	if n := root.Get("vault"); n.Tag != "!vault" || n.Style != "literal" || !strings.HasPrefix(n.Value, "$ANSIBLE_VAULT;") {
		t.Errorf("vault: %#v", n)
	}
	if n := root.Get("items"); n.Kind != "sequence" || len(n.Items) != 2 || n.Style != "flow" {
		t.Errorf("items: %#v", n)
	}
}

func TestParseErrorsAreLocated(t *testing.T) {
	for _, data := range []string{"first: ok\nvalue: one\nvalue: two\n", "first: ok\nvalue: \"unfinished\n"} {
		s, ds := Parse("bad.yaml", []byte(data))
		if len(ds) != 1 {
			t.Fatalf("diagnostics: %#v", ds)
		}
		d := ds[0]
		if d.Path != "bad.yaml" || d.RuleID == "" || d.Severity != "error" || d.Message == "" || d.Span.Start <= 0 || d.Span.End > len(data) {
			t.Errorf("diagnostic: %#v", d)
		}
		if len(s.Documents) != 0 {
			t.Fatal("invalid input exposed as parsed documents")
		}
	}
}

// A mapping key that is an alias to a list or a mapping, ended or still
// open around it, is refused in any YAML, as Ansible's loader refuses it
// ("found unhashable key") and sb's reader of every config file: at the
// alias, the first in document order.
// The !!omap and !!pairs nodes being built are kept once, not copied at each
// level: 20,000 nested !!omap once took 1.7 GB to check.
func TestCollectionAliasKeyNestedOmapAllocation(t *testing.T) {
	const depth = 20_000
	data := "l: &l [1]\no: " + strings.Repeat("!!omap [{k: ", depth) + "!!omap [{*l : 1}]" + strings.Repeat("}]", depth) + "\n"
	s, ds := Parse("roles/demo/vars/main.yml", []byte(data))
	if len(ds) != 0 || len(s.Documents) != 1 {
		t.Fatalf("%d problems, %d documents, want none and one: %+v", len(ds), len(s.Documents), ds)
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	key := yamlCollectionAliasKey(s.Documents, false)
	runtime.ReadMemStats(&after)
	if key != nil {
		t.Fatalf("key at %d, want none: Ansible's loader keeps it in a pair", key.Span.Start)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 32<<20 {
		t.Errorf("checking alias keys allocated %d bytes, want at most 32 MiB", allocated)
	}
	// The same nesting with the alias to the outermost !!omap, which the
	// loader is still building.
	data = "o: &o " + strings.Repeat("!!omap [{k: ", depth) + "!!omap [{*o : 1}]" + strings.Repeat("}]", depth) + "\n"
	if _, ds = Parse("roles/demo/vars/main.yml", []byte(data)); len(ds) != 1 || ds[0].Span.Start != strings.Index(data, "*") {
		t.Errorf("%d problems, want one at the alias: %+v", len(ds), ds)
	}
}

func TestParseRefusesCollectionAliasKeys(t *testing.T) {
	for _, data := range []string{
		"x: &k {? *k : v}\n",
		"x: &k\n  *k : v\n",
		"x: &k [{? *k : v}]\n",
		"l: &l [1]\nx:\n  ? *l\n  : v\n",
		"m: &m {a: 1}\nx: {*m : v}\n",
		"- &k {a: 1}\n- {*k : 1}\n",
		"a: 1\n---\nl: &l []\nx: {*l : v}\n",
		"l: &l [1]\nx: &k\n  *k : v\ny:\n  ? *l\n  : v\n",
		// Ansible's loader (ansible-core 2.22.0) refuses these in an
		// !!omap or !!pairs item too.
		"o: &o !!omap [{*o : 1}]\n",
		"o: &o !!pairs [{*o : 1}]\n",
		"o: &o !!omap [{k: 1}, {*o : 1}]\n",
		"x: &x !!pairs [{k: !!omap [{*x : 1}]}]\n",
		"o: !!omap [&i {*i : 1}]\n",
		"o: !!omap\n  - &i\n    *i : 1\n",
		"l: &l [1]\no: !!omap [{k: {*l : 1}}]\n",
		"l: &l [1]\no: [{*l : 1}]\n",
		// The loader is still building the !!omap or !!pairs: the path
		// passes only items, their keys and values, and nested ones.
		"o: &o !!omap [{k: !!omap [{j: !!pairs [{*o : 1}]}]}]\n",
		"o: !!omap [{k: &p !!pairs [{*p : 1}]}]\n",
		"o: &o !!omap [!!map {k: !!omap [{*o : 1}]}]\n",
		"o: &o !!omap [{k: [{j: 1}]}, {*o : 2}]\n",
		"o: &o !!omap [&i {*o : 1}]\n",
	} {
		s, ds := Parse("roles/demo/defaults/main.yml", []byte(data))
		at := strings.Index(data, "*")
		if len(ds) != 1 || ds[0].RuleID != "yaml-syntax" || ds[0].Message != "a mapping key must be a scalar, not a collection" || ds[0].Span != (Span{at, at + 1}) {
			t.Errorf("%q: %+v, want one yaml-syntax error at %d", data, ds, at)
		}
		if len(s.Documents) != 0 {
			t.Errorf("%q: invalid input exposed as parsed documents", data)
		}
	}
	for _, data := range []string{
		"s: &s a\nx: {*s : v}\n",
		"x: &a [*a]\n",
		"x: &a {k: *a}\n",
		"l: &l [1]\nx: {k: *l}\n",
		"n: &n\nx: {*n : v}\n",
		"l: &l [1]\n---\nl: &l a\nx: {*l : v}\n",
		// Ansible's loader keeps an !!omap or !!pairs item's key in a pair
		// without hashing it.
		"l: &l [1]\no: !!omap [{*l : 1}]\n",
		"l: &l [1]\no: !!pairs [{*l : 1}]\n",
		"l: &l [1]\no: !!omap\n  - *l : 1\n",
		"l: &l [1]\no: !!pairs\n  - *l : 1\n",
		"m: &m {a: 1}\no: !!omap [{*m : 1}]\n",
		"l: &l [1]\no: !<tag:yaml.org,2002:omap> [{*l : 1}]\n",
		"l: &l [1]\no: !!pairs [{*l : 1}, {*l : 2}]\n",
		"o: !!omap [&i {k: 1}, {*i : 1}]\n",
		"o: &o !!omap [{a: 1}]\np: !!omap [{*o : 1}]\n",
		"x: &x {o: !!omap [{*x : 1}]}\n",
		"x: &x [!!pairs [{*x : 1}]]\n",
		"o: !!omap [&i {k: !!omap [{*i : 1}]}]\n",
		"o: !!omap [{k: &v [!!omap [{*v : 1}]]}]\n",
		// A plain mapping or list on the path is filled after the !!omap
		// or !!pairs around it is built.
		"o: &o !!omap [{k: {j: !!omap [{*o : 1}]}}]\n",
		"o: &o !!omap [{k: [!!pairs [{*o : 1}]]}]\n",
		"o: &o !!omap\n  - k:\n      - !!omap\n        - *o : 1\n",
		"o: !!omap [{k: [&p !!omap [{j: [!!omap [{*p : 1}]]}]]}]\n",
		"o: &o !!pairs [{k: [!!omap [{*o : 1}]]}]\n",
	} {
		if _, ds := Parse("roles/demo/defaults/main.yml", []byte(data)); len(ds) != 0 {
			t.Errorf("%q: %+v, want no problem", data, ds)
		}
	}
}

func TestSourceClassification(t *testing.T) {
	for _, tt := range []struct {
		path string
		kind Kind
		role string
	}{
		{"roles/demo/tasks/sub/main.yml", Tasks, "demo"}, {"roles/demo/handlers/main.yml", Handlers, "demo"},
		{"roles/demo/vars/main.yml", Vars, "demo"}, {"roles/demo/templates/config.ini.j2", Template, "demo"},
		{"group_vars/all.yml", Inventory, ""}, {"host_vars/server/main.yaml", Inventory, ""},
		{"saltbox.yml", Playbook, ""}, {"sandbox.yml", Playbook, ""}, {"random.yml", Generic, ""},
	} {
		t.Run(tt.path, func(t *testing.T) {
			s, ds := Parse(tt.path, []byte("value: ok\n"))
			if len(ds) != 0 || s.Kind != tt.kind || s.Role != tt.role {
				t.Errorf("source=%#v diagnostics=%v", s, ds)
			}
		})
	}
	s, ds := Parse("roles/demo/templates/config.j2", []byte("{% if enabled %}\n[config]\n{% endif %}"))
	if len(ds) != 0 || len(s.Documents) != 0 {
		t.Fatalf("template parsed as YAML: %#v %v", s, ds)
	}
}

// Position by line starts gives what counting the bytes gives, at every
// offset, for parsed sources and for sources without line starts.
func TestPositionMatchesCounting(t *testing.T) {
	counted := func(data []byte, offset int) Position {
		offset = min(max(offset, 0), len(data))
		start := bytes.LastIndexByte(data[:offset], '\n') + 1
		return Position{bytes.Count(data[:offset], []byte{'\n'}) + 1, utf8.RuneCount(data[start:offset]) + 1}
	}
	texts := []string{"", "\n", "\n\n", "a", "a\n", "😀: x\r\ny: z\n", "a: 1\nb: é\n\nc: [x,\n  y]", "x: \" \"\n# éé\n"}
	for _, text := range texts {
		parsed, _ := Parse("x.yml", []byte(text))
		excluded := &Source{Data: []byte(text), lineStarts: []int{0}}
		bare := &Source{Data: []byte(text)}
		for _, s := range []*Source{parsed, excluded, bare} {
			for offset := -2; offset <= len(text)+2; offset++ {
				if got, want := s.Position(offset), counted(s.Data, offset); got != want {
					t.Errorf("%q, %d line starts: Position(%d) = %+v, want %+v", text, len(s.lineStarts), offset, got, want)
				}
			}
		}
	}
	// Many findings in a large file are positioned in time linear in their
	// count: 20,000 lines, each positioned at its end.
	var text strings.Builder
	for range 20_000 {
		text.WriteString("key: " + strings.Repeat("v", 40) + "\n")
	}
	s, _ := Parse("x.yml", []byte(text.String()))
	for line := range 20_000 {
		if got := s.Position((line+1)*46 - 1); got != (Position{line + 1, 46}) {
			t.Fatalf("line %d: %+v", line+1, got)
		}
	}
}

func TestPositionAndGetBounds(t *testing.T) {
	s, _ := Parse("x.yml", []byte("😀: x\r\ny: z\n"))
	for _, tt := range []struct {
		offset int
		want   Position
	}{{-1, Position{1, 1}}, {4, Position{1, 2}}, {9, Position{2, 1}}, {100, Position{3, 1}}} {
		if got := s.Position(tt.offset); got != tt.want {
			t.Errorf("Position(%d)=%+v want %+v", tt.offset, got, tt.want)
		}
	}
	var n *Node
	if n.Get("x") != nil || s.Documents[0].Get("missing") != nil {
		t.Fatal("missing lookup should be nil")
	}
	var empty *Source
	if empty.Position(7) != (Position{1, 1}) {
		t.Fatal("nil source position")
	}
}

func TestConventionalResourcesAndInventory(t *testing.T) {
	for _, tt := range []struct {
		path string
		kind Kind
	}{
		{"resources/tasks/docker/create.yml", Tasks},
		{"resources/templates/config.conf", Template},
		{"inventory.yml", Inventory}, {"inventory.yaml", Inventory},
	} {
		s, _ := Parse(tt.path, []byte("value: ok\n"))
		if s.Kind != tt.kind {
			t.Errorf("%s kind=%s want %s", tt.path, s.Kind, tt.kind)
		}
	}
}

func TestBlockScalarDoesNotShiftFollowingToken(t *testing.T) {
	for _, data := range []string{
		"value: >-\n  hello\n  world\nnext: '😀'\n",
		"value: |\r\n  # literal content\r\n  😀\r\nnext: '😀'\r\n",
	} {
		s, ds := Parse("input.yml", []byte(data))
		if len(ds) > 0 {
			t.Fatal(ds)
		}
		next := s.Documents[0].Get("next")
		if next.Span.Start != strings.Index(data, "'😀'") || string(s.Data[next.Span.Start:next.Span.End]) != "'😀'" {
			t.Fatalf("following span=%+v", next.Span)
		}
		literal := s.Documents[0].Get("value")
		if literal.Span.End != strings.Index(data, "next:") {
			t.Errorf("block end=%d", literal.Span.End)
		}
	}
}

func TestTaggedSpanAndEmptyValues(t *testing.T) {
	data := "tagged: !unsafe &label 'value'\nempty:\nflow: {}\nlist: []\n"
	s, ds := Parse("input.yml", []byte(data))
	if len(ds) > 0 {
		t.Fatal(ds)
	}
	tagged := s.Documents[0].Get("tagged")
	if tagged.Tag != "!unsafe" || tagged.Anchor != "label" || string(s.Data[tagged.Span.Start:tagged.Span.End]) != "!unsafe &label 'value'" {
		t.Errorf("tagged=%#v", tagged)
	}
	empty := s.Documents[0].Get("empty")
	if empty.Kind != "null" || empty.Span.Start != empty.Span.End {
		t.Errorf("implicit null=%#v", empty)
	}
	for key, raw := range map[string]string{"flow": "{}", "list": "[]"} {
		n := s.Documents[0].Get(key)
		if string(s.Data[n.Span.Start:n.Span.End]) != raw {
			t.Errorf("%s span=%+v", key, n.Span)
		}
	}
}

func TestRootConventionalSources(t *testing.T) {
	for _, tt := range []struct {
		path string
		kind Kind
	}{
		{"inventories/production/group_vars/all.yml", Inventory},
		{"inventories/production/host_vars/server.yml", Inventory},
		{"tasks/main.yml", Tasks}, {"handlers/main.yml", Handlers}, {"playbooks/maintenance.yml", Playbook},
	} {
		s, _ := Parse(tt.path, []byte("value: ok\n"))
		if s.Kind != tt.kind {
			t.Errorf("%s kind=%s want %s", tt.path, s.Kind, tt.kind)
		}
	}
}

func TestRepeatedScalarSpansAcrossTagsAndBlocks(t *testing.T) {
	data := "before: 'same'\ntagged: !unsafe &name 'same'\nblock: |\n  same\nafter: 'same'\n"
	s, ds := Parse("input.yml", []byte(data))
	if len(ds) > 0 {
		t.Fatal(ds)
	}
	for _, tt := range []struct {
		key, raw   string
		start, end int
	}{
		{"before", "'same'", 8, 14},
		{"tagged", "!unsafe &name 'same'", 23, 43},
		{"block", "|\n  same\n", 51, 60},
		{"after", "'same'", 67, 73},
	} {
		n := s.Documents[0].Get(tt.key)
		if n.Span != (Span{tt.start, tt.end}) {
			t.Errorf("%s span=%+v want %d:%d", tt.key, n.Span, tt.start, tt.end)
		}
		if string(s.Data[n.Span.Start:n.Span.End]) != tt.raw {
			t.Errorf("%s span text=%q", tt.key, s.Data[n.Span.Start:n.Span.End])
		}
	}
}

func TestDocumentHeadersAreNotScalarDocuments(t *testing.T) {
	data := "# Title\n# {{ comment_only }}\n---\nvalue: ok\n...\n# between documents\n---\nother: fine\n"
	s, ds := Parse("input.yml", []byte(data))
	if len(ds) > 0 {
		t.Fatal(ds)
	}
	if len(s.Documents) != 2 || s.Documents[0].Get("value").Value != "ok" || s.Documents[1].Get("other").Value != "fine" {
		t.Fatalf("documents=%#v", s.Documents)
	}
	comments, ds := Parse("comments.yml", []byte("# comments only\n"))
	if len(ds) > 0 || len(comments.Documents) > 0 {
		t.Fatalf("comment documents=%#v diagnostics=%v", comments.Documents, ds)
	}
}

func TestYAMLDirectivesPreserveRealDocument(t *testing.T) {
	for _, data := range []string{
		"%YAML 1.2\n---\nvalue: 'kept'\n",
		"%TAG !e! tag:example.com,2000:app/\n---\nvalue: !e!name 'kept'\n",
	} {
		s, ds := Parse("input.yml", []byte(data))
		if len(ds) != 0 {
			t.Fatalf("valid directive: %v", ds)
		}
		if len(s.Documents) != 1 || s.Documents[0].Get("value").Value != "kept" {
			t.Fatalf("documents=%#v", s.Documents)
		}
		if string(s.Data) != data {
			t.Fatal("directive bytes changed")
		}
		n := s.Documents[0].Get("value")
		if !strings.HasSuffix(string(s.Data[n.Span.Start:n.Span.End]), "'kept'") {
			t.Fatalf("scalar span=%+v", n.Span)
		}
	}
}

func TestInventoryClassificationUsesConventionalVariablePaths(t *testing.T) {
	for _, tt := range []struct {
		path string
		kind Kind
	}{
		{"inventory", Generic},
		{"inventory/group_vars/all.yml", Inventory},
		{"inventories/production/group_vars/all.yml", Inventory},
		{"inventories/production/host_vars/server/main.yml", Inventory},
		{"inventory/production/group_vars/all/nested.yml", Inventory},
		{"inventories/production/requirements.yml", Generic},
		{"inventories/notes/config.yml", Generic},
		{"inventory/production/hosts.yml", Generic},
	} {
		s, _ := Parse(tt.path, []byte("value: ok\n"))
		if s.Kind != tt.kind {
			t.Errorf("%s kind=%s want %s", tt.path, s.Kind, tt.kind)
		}
	}
}

func TestDoubleQuotedUnicodeEscapesPreserveRawSpans(t *testing.T) {
	cases := []struct{ name, raw, value string }{
		{"hex", `"\x61"`, "a"},
		{"unicode", `"\u0061"`, "a"},
		{"long unicode", `"\U0001F600"`, "😀"},
		{"unicode before escapes", `"é😀 \x61\u0062\U0001F600"`, "é😀 ab😀"},
		{"escaped quote", `"\u0061\"tail"`, "a\"tail"},
		{"escaped backslash", `"\u0061\\tail"`, "a\\tail"},
		{"encoded quote", `"\x22"`, "\""},
		{"line continuation", "\"\\u0061\\\n  b\"", "ab"},
		{"folded newline", "\"\\u0061\n  b\"", "a b"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			data := "value: " + tt.raw + "\nafter: 'kept'\n"
			s, ds := Parse("input.yml", []byte(data))
			if len(ds) != 0 {
				t.Fatalf("valid escape rejected: %v", ds)
			}
			n := s.Documents[0].Get("value")
			if n.Kind != "string" || n.Style != "double-quoted" || n.Value != tt.value {
				t.Fatalf("scalar=%#v", n)
			}
			if n.Span.Start != 7 || n.Span.End != 7+len(tt.raw) || string(s.Data[n.Span.Start:n.Span.End]) != tt.raw {
				t.Fatalf("span=%+v raw=%q", n.Span, s.Data[n.Span.Start:n.Span.End])
			}
			after := s.Documents[0].Get("after")
			if string(s.Data[after.Span.Start:after.Span.End]) != "'kept'" || after.Span.Start != len(tt.raw)+15 {
				t.Errorf("following token=%#v", after)
			}
			if string(s.Data) != data {
				t.Fatal("original bytes changed")
			}
		})
	}
}

func TestRepeatedEscapedAndDecodedQuotedValuesKeepDistinctSpans(t *testing.T) {
	data := "values: [\"\\x61\", \"a\", \"\\u0061\", \"\\U00000061\", \"a\"]\n"
	s, ds := Parse("input.yml", []byte(data))
	if len(ds) != 0 {
		t.Fatalf("valid repeated values rejected: %v", ds)
	}
	items := s.Documents[0].Get("values").Items
	if len(items) != 5 {
		t.Fatalf("items=%d", len(items))
	}
	for i, tt := range []struct {
		span Span
		raw  string
	}{
		{Span{9, 15}, `"\x61"`}, {Span{17, 20}, `"a"`}, {Span{22, 30}, `"\u0061"`}, {Span{32, 44}, `"\U00000061"`}, {Span{46, 49}, `"a"`},
	} {
		n := items[i]
		if n.Value != "a" || n.Span != tt.span || string(s.Data[n.Span.Start:n.Span.End]) != tt.raw {
			t.Errorf("item %d=%#v raw=%q", i, n, s.Data[n.Span.Start:n.Span.End])
		}
	}
}

func TestParseRetainsCompleteBlockOriginsAndEmptyFallback(t *testing.T) {
	for _, tt := range []struct {
		data  string
		key   string
		want  Span
		value string
	}{
		{"x: >-\r\n  same\r\n  same\r\ny: |\n  hi\n\n", "x", Span{3, 23}, "same same"},
		{"x: >-\r\n  same\r\n  same\r\ny: |\n  hi\n\n", "y", Span{26, 34}, "hi\n"},
		{"x: |\n\ny:\n", "x", Span{3, 4}, ""},
	} {
		source, ds := Parse("input.yml", []byte(tt.data))
		if len(ds) != 0 {
			t.Fatal(ds)
		}
		n := source.Documents[0].Get(tt.key)
		if n.Span != tt.want || n.Value != tt.value {
			t.Errorf("%q: span=%+v value=%q, want %+v %q", tt.key, n.Span, n.Value, tt.want, tt.value)
		}
		if string(source.Data) != tt.data {
			t.Fatal("source bytes changed")
		}
	}
}

// Parser-inserted nulls bypass the lexical span map. A whole-source conversion
// here would allocate once per empty mapping value and copy quadratic bytes.
func TestImplicitNullFallbackDoesNotAllocatePerToken(t *testing.T) {
	text := strings.Repeat("# padding\n", 8192) + "é😀:\r\n"
	starts := []int{0}
	for i, b := range text {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	adapter := sourceAdapter{Source: &Source{Data: []byte(text), lineStarts: starts}, text: text}
	null := &token.Token{Type: token.ImplicitNullType, Position: &token.Position{Line: 8193, Column: 4}}
	var got Span
	allocs := testing.AllocsPerRun(100, func() { got = adapter.tokenSpan(null) })
	if got != (Span{81927, 81927}) {
		t.Fatalf("null span=%+v, want 81927:81927", got)
	}
	if allocs != 0 {
		t.Fatalf("implicit-null fallback allocated %.0f times per token, want zero", allocs)
	}
}
