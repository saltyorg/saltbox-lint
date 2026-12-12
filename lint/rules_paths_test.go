package lint

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const pathsBanner = "################################\n# Paths\n################################\n\n"

func pathsRules() []Rule {
	return slices.DeleteFunc(Rules(), func(rule Rule) bool { return rule.ID != "paths-role-var" })
}

func pathsFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "paths-lookups", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func pathsDiagnostics(t *testing.T, path, input string) (*Project, []Diagnostic) {
	t.Helper()
	source, parseDiagnostics := Parse(path, []byte(input))
	if len(parseDiagnostics) != 0 {
		t.Fatalf("invalid fixture: %+v", parseDiagnostics)
	}
	project := &Project{Root: "/project", Sources: map[string]*Source{path: source}, Selected: map[string]bool{path: true}}
	return project, Analyze(project, pathsRules())
}

func assertPathsDiagnostics(t *testing.T, path, input string, calls ...string) {
	t.Helper()
	project, diagnostics := pathsDiagnostics(t, path, input)
	if len(diagnostics) != len(calls) {
		t.Fatalf("paths-role-var diagnostics = %+v, want calls %q", diagnostics, calls)
	}
	for index, diagnostic := range diagnostics {
		if diagnostic.Path != path || diagnostic.RuleID != "paths-role-var" || diagnostic.Severity != "error" {
			t.Fatalf("unexpected Paths diagnostic: %+v", diagnostic)
		}
		if diagnostic.Span.Start < 0 || diagnostic.Span.End > len(input) || diagnostic.Span.End <= diagnostic.Span.Start {
			t.Fatalf("invalid Paths call span: %+v", diagnostic)
		}
		if got := input[diagnostic.Span.Start:diagnostic.Span.End]; got != calls[index] {
			t.Errorf("primary span = %q, want call %q", got, calls[index])
		}
		if diagnostic.Message == "" || diagnostic.Expected == "" || !strings.Contains(diagnostic.Expected, "direct") {
			t.Errorf("missing direct-reference guidance: %+v", diagnostic)
		}
		if diagnostic.Fix != nil || diagnostic.Preview != nil {
			t.Errorf("Paths lookup prohibition offers a semantic replacement: %+v", diagnostic)
		}
	}
	changes, err := PlanFixes(project, diagnostics)
	if err != nil || len(changes) != 0 {
		t.Errorf("semantic Paths diagnostics generated changes: %+v, %v", changes, err)
	}
	if !bytes.Equal(project.Sources[path].Data, []byte(input)) {
		t.Error("Paths analysis changed source bytes")
	}
}

func TestPathsRoleVarRejectsLookup(t *testing.T) {
	const path = "roles/example/defaults/main.yml"
	input := pathsBanner + "example_role_paths_location: \"{{ lookup('role_var', '_paths_folder', role='example') }}\"\n"
	project := defaultsProject(t, path, input)
	diagnostics := Analyze(project, pathsRules())
	if len(diagnostics) != 1 {
		t.Fatalf("paths-role-var diagnostics = %+v, want one lookup violation", diagnostics)
	}
}

func TestPathsRoleVarFixtures(t *testing.T) {
	assertPathsDiagnostics(t, "roles/example/defaults/main.yml", pathsFixture(t, "canonical.good.yml"))
	assertPathsDiagnostics(t, "roles/example/defaults/main.yml", pathsFixture(t, "lookups.bad.yml"),
		"lookup('role_var', '_paths_folder', role='example')",
		"query('role_var', '_paths_location', role='example')",
		"q('role_var', '_paths_location', role='example')",
		"lookup(\n       'role_var', '_paths_location', role='other')",
	)
}

func TestPathsRoleVarLookupForms(t *testing.T) {
	const path = "resources/roles/example/defaults/nested/options.yaml"
	for _, test := range []struct {
		name, value, call string
	}{
		{"lookup", "\"{{ lookup('role_var', '_paths_folder', role='example') }}\"", "lookup('role_var', '_paths_folder', role='example')"},
		{"query", "\"{{ query('role_var', suffix, role=target) }}\"", "query('role_var', suffix, role=target)"},
		{"q", "\"{{ q('role_var') }}\"", "q('role_var')"},
		{"cross-role", "\"{{ lookup('role_var', '_paths_location', role='postgres') }}\"", "lookup('role_var', '_paths_location', role='postgres')"},
		{"no target", "\"{{ lookup('role_var', '_paths_location') }}\"", "lookup('role_var', '_paths_location')"},
		{"namespaced lookup plugin", "\"{{ lookup('saltbox.role_var', suffix, role=target) }}\"", "lookup('saltbox.role_var', suffix, role=target)"},
		{"namespaced query plugin", "\"{{ query('saltbox.lookups.role_var', '_paths_folder', role='example') }}\"", "query('saltbox.lookups.role_var', '_paths_folder', role='example')"},
		{"single quoted YAML", "'{{ lookup(''role_var'', ''_paths_folder'', role=''example'') }}'", "lookup(''role_var'', ''_paths_folder'', role=''example'')"},
		{"escaped YAML quotes", `"{{ lookup(\"role_var\", \"_paths_folder\", role=\"example\") }}"`, `lookup(\"role_var\", \"_paths_folder\", role=\"example\")`},
		{"nested call", "\"{{ value | default(lookup('role_var', '_paths_folder', role='example')) }}\"", "lookup('role_var', '_paths_folder', role='example')"},
		{"statement", `'{% set path = lookup("role_var", "_paths_folder", role="example") %}{{ path }}'`, `lookup("role_var", "_paths_folder", role="example")`},
		{"literal block", "|-\n  {{ lookup('role_var', '_paths_folder', role='example') }}", "lookup('role_var', '_paths_folder', role='example')"},
		{"folded block", ">-\n  {{ lookup(\n       'role_var', '_paths_folder', role='example') }}", "lookup(\n       'role_var', '_paths_folder', role='example')"},
		{"anchored value", "&path \"{{ lookup('role_var', '_paths_folder', role='example') }}\"\nexample_role_paths_alias: *path", "lookup('role_var', '_paths_folder', role='example')"},
	} {
		t.Run(test.name, func(t *testing.T) {
			assertPathsDiagnostics(t, path, pathsBanner+"example_role_paths_location: "+test.value+"\n", test.call)
		})
	}
}

// A Paths section may read the role's own per-instance location, written
// exactly as lookup('role_var', '_paths_location', role='<role>'), so that
// derived paths follow the instance. Quote style and spacing are free;
// every other role_var call stays refused, with the allowed form as hint.
func TestPathsRoleVarOwnLocation(t *testing.T) {
	for _, path := range []string{"roles/example/defaults/main.yml", "resources/roles/example/defaults/nested/options.yaml"} {
		assertPathsDiagnostics(t, path, pathsFixture(t, "own-location.good.yml"))
	}
	assertPathsDiagnostics(t, "roles/example/defaults/main.yml", pathsFixture(t, "own-location.bad.yml"),
		"lookup('role_var', '_paths_location', role='other')",
		"lookup('role_var', '_paths_folder', role='example')",
		"lookup('role_var', '_paths_location')",
		"lookup('role_var', '_paths_location', 'example')",
		"lookup('role_var', '_paths_location', role='example', default='')",
		"lookup('role_var', '_paths_location', role='example', instance='example')",
		"query('role_var', '_paths_location', role='example')",
		"lookup('saltbox.role_var', '_paths_location', role='example')",
		"lookup('role_var', '_paths_' ~ 'location', role='example')",
		"lookup('role_var', '_paths_location', role=example_name)",
		"lookup('role_var', '_paths_location', role='Example')",
		"lookup('role_var', '_paths_location', role='example')",
		"lookup('role_var', '_paths_location', role='example')",
		"lookup('role_var', '_paths_location', role='example')",
		"lookup('role_var', '_paths_location', role='example')",
	)
	// The hint says why the own location is refused there.
	_, bad := pathsDiagnostics(t, "roles/example/defaults/main.yml", pathsFixture(t, "own-location.bad.yml"))
	for i, want := range map[int]string{
		11: "Derive example_role_paths_location from direct role-default references: role_var resolves the role's own location through example_paths_location, then example_role_paths_location",
		12: "Derive example_role_paths_folder from",
		13: "Derive example_paths_location from",
		14: "Derive example_paths_folder from",
	} {
		if len(bad) != 15 || !strings.Contains(bad[i].Expected, want) {
			t.Fatalf("diagnostic %d doesn't say %q: %+v", i, want, bad)
		}
	}
	// An alias in those keys brings the anchored call along: it is reported
	// at the alias, related to the call. The same anchor aliased only into
	// a derived path, or never aliased, is in the good fixture.
	const call = "lookup('role_var', '_paths_location', role='example')"
	input := pathsFixture(t, "own-location-alias.bad.yml")
	assertPathsDiagnostics(t, "roles/example/defaults/main.yml", input, "*location", "*location", "*wrapped")
	_, aliased := pathsDiagnostics(t, "roles/example/defaults/main.yml", input)
	for i, key := range []string{"example_role_paths_location", "example_paths_folder", "example_paths_location"} {
		d := aliased[i]
		if d.Message != "alias brings the role's own location lookup into "+key || !strings.Contains(d.Expected, "Derive "+key+" from") || len(d.Related) != 2 || input[d.Related[0].Span.Start:d.Related[0].Span.End] != call || d.Related[1].Message != "Paths section starts here" {
			t.Errorf("alias %d: %+v", i, d)
		}
	}
	// The own role is the file's: another role's defaults may not read it.
	for _, path := range []string{"roles/other/defaults/main.yml", "resources/roles/other/defaults/main.yml"} {
		assertPathsDiagnostics(t, path, pathsBanner+"other_role_paths_config: \"{{ "+call+" }}/config\"\n", call)
	}
	_, diagnostics := pathsDiagnostics(t, "roles/other/defaults/main.yml", pathsBanner+"other_role_paths_config: \"{{ "+call+" }}\"\n")
	if len(diagnostics) != 1 || !strings.Contains(diagnostics[0].Expected, "lookup('role_var', '_paths_location', role='other')") {
		t.Fatalf("hint doesn't give the allowed form: %+v", diagnostics)
	}
}

// pathsAliasChain is a Paths section with an own-location call in a derived
// path, n anchored values each holding an alias to the one before, and an
// instance location of aliases to the last of them. hit puts the call in
// the first anchored value too.
func pathsAliasChain(n, aliases int, hit bool) string {
	const own = "\"{{ lookup('role_var', '_paths_location', role='example') }}\""
	var b strings.Builder
	b.WriteString(pathsBanner + "example_role_paths_config: " + strings.TrimSuffix(own, "\"") + "/c\"\n")
	first := "x"
	if hit {
		first = own
	}
	fmt.Fprintf(&b, "example_role_paths_c0: &c0 [%s]\n", first)
	for i := 1; i < n; i++ {
		fmt.Fprintf(&b, "example_role_paths_c%d: &c%d [*c%d]\n", i, i, i-1)
	}
	b.WriteString("example_paths_location: [")
	for i := range aliases {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "*c%d", n-1)
	}
	b.WriteString("]\n")
	return b.String()
}

// Aliases are resolved in one pass and each anchored value is visited once,
// so more aliases to a long chain cost nothing more, and a longer chain
// costs in proportion. Resolving each alias by scanning every anchor took
// 52 s for 10,000 anchors and 100 aliases.
func TestPathsRoleVarAliasScale(t *testing.T) {
	const path = "roles/example/defaults/main.yml"
	allocations := func(n, aliases int) float64 {
		project, _ := pathsDiagnostics(t, path, pathsAliasChain(n, aliases, false))
		source := project.Sources[path]
		return testing.AllocsPerRun(1, func() {
			if ds := checkPathsRoleVar(project, source); len(ds) != 0 {
				t.Fatalf("unexpected %+v", ds)
			}
		})
	}
	// The 99 added aliases cost 7 allocations (map entries and the holder
	// list growing) with the collector off. Otherwise each count can be 2
	// higher when a collection runs during the call, and under the race
	// detector 3 higher when sync.Pool has dropped fmt's printer on
	// purpose, so over 200 race runs the difference went from 2 to 12. A
	// bound of one allocation per added alias leaves room for that;
	// rescanning the anchors for each alias costs thousands per alias. A
	// ten times longer chain costs ten times as much, not a hundred.
	one, hundred, short := allocations(10000, 1), allocations(10000, 100), allocations(1000, 100)
	if perAlias := (hundred - one) / 99; perAlias > 1 || hundred > 12*short {
		t.Fatalf("allocations: 10,000 anchors with 1 alias %.0f, with 100 aliases %.0f (%.2f for each added alias, at most 1); 1,000 anchors with 100 aliases %.0f (more than a twelfth of 10,000's: %t)", one, hundred, perAlias, short, hundred > 12*short)
	}
	// Every alias to the chain still brings the call in its first value along.
	input := pathsAliasChain(10000, 100, true)
	_, ds := pathsDiagnostics(t, path, input)
	if len(ds) != 100 {
		t.Fatalf("got %d findings, want 100", len(ds))
	}
	for _, d := range ds {
		if input[d.Span.Start:d.Span.End] != "*c9999" || len(d.Related) != 2 || input[d.Related[0].Span.Start:d.Related[0].Span.End] != "lookup('role_var', '_paths_location', role='example')" || d.Related[0].Span.Start < strings.Index(input, "&c0 [") || d.Related[0].Span.Start > strings.Index(input, "&c1 [") {
			t.Fatalf("unexpected %+v", d)
		}
	}
}

// cancelAfter is a context whose Err reports cancellation after left calls,
// counting the calls after that.
type cancelAfter struct {
	context.Context
	left, after int
}

func (c *cancelAfter) Err() error {
	if c.left > 0 {
		c.left--
		return nil
	}
	c.after++
	return context.Canceled
}

// The check stops at the first sign of cancellation, wherever it is: before
// the reads, while resolving aliases, or between keys.
func TestPathsRoleVarAliasCancellation(t *testing.T) {
	const path = "roles/example/defaults/main.yml"
	project, ds := pathsDiagnostics(t, path, pathsAliasChain(10000, 100, true))
	if len(ds) != 100 {
		t.Fatalf("got %d findings, want 100", len(ds))
	}
	source := project.Sources[path]
	project.analysis = newAnalysis(project, sortedKeys(project.Sources))
	count := &cancelAfter{Context: context.Background(), left: math.MaxInt}
	project.analysis.ctx = count
	if got := checkPathsRoleVar(project, source); len(got) != 100 {
		t.Fatalf("uncancelled check found %d, want 100", len(got))
	}
	checks := math.MaxInt - count.left
	if checks < 100 {
		t.Fatalf("only %d cancellation checks", checks)
	}
	for _, left := range []int{0, 1, 2, 5, 20, checks / 2, checks - 1} {
		ctx := &cancelAfter{Context: context.Background(), left: left}
		project.analysis.ctx = ctx
		if got := checkPathsRoleVar(project, source); got != nil || ctx.after != 1 {
			t.Errorf("cancelled after %d of %d checks: %d findings, %d checks after cancellation", left, checks, len(got), ctx.after)
		}
	}
}

func TestPathsRoleVarSectionBoundaries(t *testing.T) {
	const call = "lookup('role_var', '_paths_folder', role='example')"
	value := "example_role_value: \"{{ " + call + " }}\"\n"
	customBanner := "################################\n# Application settings\n################################\n\n"
	dockerBanner := "################################\n# Docker\n################################\n\n"
	for _, test := range []struct {
		name, input string
		calls       []string
	}{
		{"file end", pathsBanner + value, []string{call}},
		{"custom next section", pathsBanner + "example_role_paths_location: /data\n\n" + customBanner + value, nil},
		{"canonical next section", pathsBanner + "example_role_paths_location: /data\n\n" + dockerBanner + value, nil},
		{"Paths after another section", customBanner + "example_role_setting: enabled\n\n" + pathsBanner + value, []string{call}},
		{"duplicate Paths sections", pathsBanner + value + customBanner + "other: value\n\n" + pathsBanner + strings.Replace(value, "example_role_value:", "example_role_other:", 1), []string{call, call}},
		{"shared section border", strings.TrimSuffix(pathsBanner, "################################\n\n") + "################################\n# Docker\n################################\n\n" + value, nil},
		{"ordinary comment within Paths", pathsBanner + "# Application settings\n" + value, []string{call}},
		{"ordinary Paths comment", "# Paths\n" + value, nil},
		{"header mention", "# Title: Example Paths\n# Paths are defined below\n" + value, nil},
		{"misnamed section", "################################\n# paths\n################################\n\n" + value, nil},
		{"quoted banner", "example_role_note: \"start\n" + pathsBanner + "end\"\n" + value, nil},
		{"literal banner", "example_role_note: |-\n  ################################\n  # Paths\n  ################################\n  documentation\n" + value, nil},
		{"literal cannot end Paths", pathsBanner + "example_role_note: |-\n  ################################\n  # Docker\n  ################################\n  documentation\n" + value, []string{call}},
		{"quoted cannot end Paths", pathsBanner + "example_role_note: \"start\n" + dockerBanner + "end\"\n" + value, []string{call}},
		{"next document resets Paths", pathsBanner + "example_role_paths_location: /data\n---\n" + value, nil},
		{"next document declares Paths", pathsBanner + "example_role_paths_location: /data\n---\n" + pathsBanner + value, []string{call}},
	} {
		t.Run(test.name, func(t *testing.T) {
			assertPathsDiagnostics(t, "roles/example/defaults/main.yml", test.input, test.calls...)
		})
	}
}

func TestPathsRoleVarIgnoresNonCalls(t *testing.T) {
	for _, value := range []string{
		`"{{ example_role_paths_location }}/config.xml"`,
		`"{{ lookup('vars', 'example_role_paths_location') }}"`,
		`"{{ lookup('role_web', role='example') }}"`,
		`"{{ lookup('saltbox.role_variable', '_paths_folder', role='example') }}"`,
		`"lookup('role_var', '_paths_folder', role='example')"`,
		`'{{ "lookup(role_var)" }}'`,
		`"{{ config.lookup('role_var', '_paths_location') }}"`,
		`"{{ values | lookup('role_var') }}"`,
		`"{{ value is lookup('role_var') }}"`,
		`"{% set lookup = other %}{{ example_role_paths_location }}"`,
		`"{% set lookup = other %}{{ lookup('role_var', '_paths_folder', role='example') }}"`,
		`"{{ lookup('role_var', '_paths_folder', role='example') }}{% set lookup = other %}"`,
		`"{% set query = other %}{{ query('role_var', '_paths_folder', role='example') }}"`,
		`"{% set q = other %}{{ q('role_var', '_paths_folder', role='example') }}"`,
		`"{% raw %}{{ lookup('role_var', '_paths_folder') }}{% endraw %}"`,
		`"{# lookup('role_var', '_paths_folder') #}{{ example_role_paths_location }}"`,
		`!unsafe "{{ lookup('role_var', '_paths_folder', role='example') }}"`,
		`"{{ lookup(plugin_name, '_paths_folder', role='example') }}"`,
	} {
		t.Run(value, func(t *testing.T) {
			assertPathsDiagnostics(t, "roles/example/defaults/main.yml", pathsBanner+"example_role_paths_location: "+value+"\n")
		})
	}
	assertPathsDiagnostics(t, "roles/example/defaults/main.yml", pathsBanner+"# {{ lookup('role_var', '_paths_folder') }}\nexample_role_paths_location: /data\n")
	assertPathsDiagnostics(t, "roles/example/defaults/main.yml", pathsBanner+"example_role_paths_options: !unsafe\n  location: \"{{ lookup('role_var', '_paths_folder', role='example') }}\"\n")
	assertPathsDiagnostics(t, "roles/example/defaults/main.yml", "example_role_option: &shared \"{{ lookup('role_var', '_paths_folder', role='example') }}\"\n"+pathsBanner+"example_role_paths_location: *shared\n")
}

func TestPathsRoleVarSourceKinds(t *testing.T) {
	const call = "lookup('role_var', '_paths_folder', role='example')"
	input := pathsBanner + "example_role_paths_location: \"{{ " + call + " }}\"\n"
	for _, path := range []string{"inventory.yml", "group_vars/all.yml", "host_vars/server.yml", "roles/example/vars/main.yml", "resources/roles/example/vars/main.yml", "examples.yaml", "defaults/main.yml"} {
		t.Run(path, func(t *testing.T) { assertPathsDiagnostics(t, path, input) })
	}
	for _, path := range []string{"roles/example/defaults/main.yml", "resources/roles/example/defaults/nested/options.yaml"} {
		t.Run(path, func(t *testing.T) { assertPathsDiagnostics(t, path, input, call) })
	}
	for _, path := range []string{"roles/example/tasks/main.yml", "roles/example/handlers/main.yml", "playbook.yml"} {
		t.Run(path, func(t *testing.T) {
			input := pathsBanner + "- name: Example\n  ansible.builtin.debug:\n    msg: \"{{ " + call + " }}\"\n"
			assertPathsDiagnostics(t, path, input)
		})
	}
}

func TestPathsRoleVarOriginalSpansWithUnicodeAndCRLF(t *testing.T) {
	const call = "lookup('role_var', '_paths_folder', role='example')"
	input := pathsBanner + "example_role_paths_location: \"/é/日本語/{{ " + call + " }}\"\n"
	assertPathsDiagnostics(t, "roles/example/defaults/main.yml", strings.ReplaceAll(input, "\n", "\r\n"), call)
}

func TestPathsRoleVarSelectedFile(t *testing.T) {
	root := t.TempDir()
	const selected = "roles/example/defaults/main.yml"
	const unselected = "roles/other/defaults/main.yml"
	const call = "lookup('role_var', '_paths_folder', role='example')"
	input := pathsBanner + "example_role_paths_location: \"{{ " + call + " }}\"\n"
	writeTestSource(t, filepath.Join(root, selected), input)
	writeTestSource(t, filepath.Join(root, unselected), strings.ReplaceAll(input, "example", "other"))
	project, err := Load(t.Context(), Options{Root: root, Paths: []string{filepath.Join(root, selected)}})
	if err != nil {
		t.Fatal(err)
	}
	diagnostics := Analyze(project, pathsRules())
	if len(diagnostics) != 1 || diagnostics[0].Path != selected {
		t.Fatalf("selected-file Paths diagnostics = %+v", diagnostics)
	}
	if project.Selected[unselected] || !project.Selected[selected] {
		t.Fatalf("Paths policy widened selected files: %+v", project.Selected)
	}
	if got := string(project.Sources[selected].Data[diagnostics[0].Span.Start:diagnostics[0].Span.End]); got != call {
		t.Fatalf("selected-file call span = %q, want %q", got, call)
	}
	full, err := Load(t.Context(), Options{Root: root, Paths: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	fullDiagnostics := Analyze(full, pathsRules())
	if len(fullDiagnostics) != 2 {
		t.Fatalf("full-source Paths diagnostics = %+v, want both defaults files", fullDiagnostics)
	}
	match := slices.IndexFunc(fullDiagnostics, func(diagnostic Diagnostic) bool { return diagnostic.Path == selected })
	if match < 0 || fullDiagnostics[match].Span != diagnostics[0].Span || fullDiagnostics[match].Message != diagnostics[0].Message || fullDiagnostics[match].Expected != diagnostics[0].Expected {
		t.Errorf("selected-file diagnostic differs from full analysis: selected=%+v full=%+v", diagnostics, fullDiagnostics)
	}
	before, err := os.ReadFile(filepath.Join(root, selected))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, []byte(input)) {
		t.Error("selected-file analysis modified its input")
	}
}
