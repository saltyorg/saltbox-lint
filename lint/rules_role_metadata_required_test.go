package lint

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const requiredFixtureDir = "testdata/role-metadata-required"

// requiredMetadataFiles are the fixture's role metadata files, live and
// retired: without them the rule is off.
var requiredMetadataFiles = []string{"roles/quiet_web/meta/saltbox_role.yml", "roles/sonarr/meta/saltbox_role.yml", "roles_retired/gone.yml", "roles_retired/revived.yml"}

// requiredFixture copies the fixture project to a temporary root without
// the listed files.
func requiredFixture(t *testing.T, without ...string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(requiredFixtureDir)); err != nil {
		t.Fatal(err)
	}
	for _, name := range without {
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func loadRequired(t *testing.T, opts Options) (*Project, []Diagnostic) {
	t.Helper()
	p, err := Load(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return p, Analyze(p, dockerRules(roleMetadataRequiredRule))
}

// requiredFinding is one expected finding: where it is, the text its span
// covers and part of its message.
type requiredFinding struct{ path, span, message string }

// requiredGateOn is what a whole-project check of the fixture reports.
var requiredGateOn = []requiredFinding{
	{configurationPath, "sonarr", "entry for `sonarr` exempts nothing: role `sonarr` has its metadata file"},
	{configurationPath, "plain", "entry for `plain` exempts nothing: role `plain` doesn't loop over `plain_instances`"},
	{configurationPath, "missing", "entry for `missing` exempts nothing: the project has no role `missing`"},
	{"roles/located/defaults/main.yml", "located_role_paths_location", "role `located` reads `located_role_paths_location`, but has no roles/located/meta/saltbox_role.yml"},
	{"roles/lookedup/tasks/main.yml", "lookup('role_var', '_paths_location', role='lookedup')", "role `lookedup` looks up `lookedup_role_paths_location`"},
	{"roles/looped/tasks/main.yml", "\"{{ looped_instances }}\"", "role `looped` loops over `looped_instances`"},
	{"roles/named/handlers/main.yml", "named_name", "role `named` reads `named_name`"},
	{"roles/revived/tasks/main.yml", "\"{{ revived_instances }}\"", "role `revived` loops over `revived_instances`"},
	{"roles/templated/templates/config.j2", "templated_name", "role `templated` reads `templated_name`"},
	{"roles/twice/defaults/main.yml", "twice_name", "role `twice` reads `twice_name`"},
}

func assertRequired(t *testing.T, root string, ds []Diagnostic, want []requiredFinding) {
	t.Helper()
	if len(ds) != len(want) {
		t.Fatalf("got %d findings, want %d: %+v", len(ds), len(want), ds)
	}
	for i, d := range ds {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(d.Path)))
		if err != nil {
			t.Fatal(err)
		}
		if d.Path != want[i].path || string(data[d.Span.Start:d.Span.End]) != want[i].span || !strings.Contains(d.Message, want[i].message) || d.RuleID != roleMetadataRequiredRule || d.Expected == "" || d.Fix != nil {
			t.Errorf("finding %d: %+v (span %q), want %+v", i, d, data[d.Span.Start:d.Span.End], want[i])
		}
	}
}

// Each trigger reports its role once, at the role's first use; exempt roles,
// roles with metadata, roles that use nothing and retired files don't; and
// entries that exempt nothing are reported in .saltbox-lint.
func TestRoleMetadataRequired(t *testing.T) {
	root := requiredFixture(t)
	_, ds := loadRequired(t, Options{Root: root, Paths: []string{root}})
	assertRequired(t, root, ds, requiredGateOn)
	for _, d := range ds {
		if d.Path == "roles/revived/tasks/main.yml" && !strings.Contains(d.Expected, "roles_retired/revived.yml is a removed role's metadata") {
			t.Errorf("revived role's hint doesn't name its retired file: %q", d.Expected)
		}
		if d.Path == "roles/looped/tasks/main.yml" && !strings.Contains(d.Expected, "nonstandard_roles") {
			t.Errorf("hint doesn't offer the exemption: %q", d.Expected)
		}
	}
}

// Names that only look like a role's own stay quiet: another role's name with
// the role's name as its prefix, a longer or different name, comments, and
// another role's role_var lookups. The quiet role's files are read, so its
// silence isn't from a file the rule skipped.
func TestRoleMetadataRequiredLookalikes(t *testing.T) {
	root := requiredFixture(t)
	p, err := Load(t.Context(), Options{Root: root, Paths: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	evaluation := analysisOf(p)
	for name, reads := range map[string][]string{
		"roles/quiet/tasks/main.yml":     {"quiet2_name", "quiet_names", "quiet_web_name", "quiet_web_role_paths_location", "quiet_instances_old"},
		"roles/quiet/templates/notes.j2": {"quiet_web_name", "quiet2_role_paths_location"},
	} {
		s := evaluation.Sources[name]
		if s == nil || len(s.parseDiagnostics) > 0 || roleUnread(evaluation, s) {
			t.Fatalf("%s isn't a readable source", name)
		}
		var seen []string
		for _, expression := range analysisRuntimeExpressions(evaluation, s) {
			for _, token := range VariableReads(expression) {
				seen = append(seen, token.Text)
			}
		}
		for _, read := range reads {
			if !slices.Contains(seen, read) {
				t.Errorf("%s: %s isn't read; reads %q", name, read, seen)
			}
		}
		if slices.Contains(seen, "quiet_name") {
			t.Errorf("%s: a comment's quiet_name is read", name)
		}
		if use := sourceMetadataUse(evaluation, s); use != nil {
			t.Errorf("%s: %s", name, use.message)
		}
	}
	lookups := 0
	for _, read := range namespaceSourceReads(evaluation, evaluation.Sources["roles/quiet/tasks/main.yml"]) {
		if read.LookupKind == "role_var" && read.Target == "quiet_web" {
			lookups++
		}
	}
	if lookups != 2 {
		t.Fatalf("quiet's lookups of quiet_web: %d, want 2", lookups)
	}
}

// An entry for a role with a file the rule can't read, YAML with an error or
// a template with a syntax error, isn't judged: the use may be in that file.
// A readable role with no use still makes its entry unused.
func TestRoleMetadataRequiredUnreadRoles(t *testing.T) {
	root := t.TempDir()
	putFile(t, root, "saltbox.yml", "- hosts: localhost\n")
	putFile(t, root, "roles/sonarr/meta/saltbox_role.yml", "schema: 1\ninstances:\n  single: \"sonarr\"\n")
	putFile(t, root, ".saltbox-lint", "nonstandard_roles:\n  broken: \"r\"\n  brokentemplate: \"r\"\n  idle: \"r\"\n")
	putFile(t, root, "roles/broken/tasks/main.yml", "- name: Show\n  ansible.builtin.debug:\n    msg: \"{{ broken_name }}\"\n- [\n")
	putFile(t, root, "roles/brokentemplate/tasks/main.yml", "- name: Show\n  ansible.builtin.debug:\n    msg: hi\n")
	putFile(t, root, "roles/brokentemplate/templates/x.j2", "{{ brokentemplate_name }}\n{% if x %}\n")
	putFile(t, root, "roles/idle/tasks/main.yml", "- name: Show\n  ansible.builtin.debug:\n    msg: hi\n")
	p, ds := loadRequired(t, Options{Root: root, Paths: []string{root}})
	if scan := scanTemplate(p.Sources["roles/brokentemplate/templates/x.j2"]); len(scan.diagnostics) == 0 {
		t.Fatal("the template has no syntax error")
	}
	var entries []string
	for _, d := range ds {
		if d.RuleID == roleMetadataRequiredRule {
			entries = append(entries, d.Message)
		}
	}
	if len(entries) != 1 || !strings.Contains(entries[0], "entry for `idle` exempts nothing") {
		t.Fatalf("findings %q, want only idle's entry", entries)
	}
}

// A cancellation that arrives once every source is checked, while the
// unused entries are judged, stops that pass and fails the evaluation with
// no findings, instead of returning them as complete.
func TestRoleMetadataRequiredCancelledEntries(t *testing.T) {
	root := requiredFixture(t)
	p, err := Load(t.Context(), Options{Root: root, Paths: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	names := sortedKeys(p.Sources)
	ctx := &cancelAfterChecks{Context: t.Context()}
	hook := Rule{ID: "zz-last-check", Check: func(_ *Project, s *Source) []Diagnostic {
		if s.Path == names[len(names)-1] {
			ctx.checked = true
		}
		return nil
	}}
	ds, err := AnalyzeContext(ctx, p, append(dockerRules(roleMetadataRequiredRule), hook))
	if !errors.Is(err, context.Canceled) || ds != nil || !ctx.checked || ctx.calls < 2 {
		t.Fatalf("cancelled while judging entries: err %v, %d findings, last source checked %v, %d checks after it", err, len(ds), ctx.checked, ctx.calls)
	}
	// The pass looks at the evaluation before each entry, and stops before
	// working out any role's uses.
	evaluation := analysisOf(p)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	evaluation.analysis.ctx = cancelled
	if ds := unusedNonstandardRoles(evaluation); ds != nil || len(evaluation.analysis.metadataUses) != 0 {
		t.Fatalf("a cancelled pass returned %+v and found %d roles' uses", ds, len(evaluation.analysis.metadataUses))
	}
}

// cancelAfterChecks is cancelled just after the first look at it that
// follows the last source's checks: the cancellation arrives while the
// unused-entry passes run.
type cancelAfterChecks struct {
	context.Context
	checked bool
	calls   int
}

func (c *cancelAfterChecks) Err() error {
	if !c.checked {
		return nil
	}
	c.calls++
	if c.calls > 1 {
		return context.Canceled
	}
	return nil
}

// The rule waits for the project's own role metadata: without any file, a
// project that hasn't migrated gets no findings, entries included. A
// retired file alone is metadata too.
func TestRoleMetadataRequiredGate(t *testing.T) {
	root := requiredFixture(t, requiredMetadataFiles...)
	if _, ds := loadRequired(t, Options{Root: root, Paths: []string{root}}); len(ds) != 0 {
		t.Fatalf("gate off reported %+v", ds)
	}
	root = requiredFixture(t, "roles/sonarr/meta/saltbox_role.yml", "roles/quiet_web/meta/saltbox_role.yml")
	_, ds := loadRequired(t, Options{Root: root, Paths: []string{root}})
	// sonarr now lacks its file: its entry exempts it, so the entry is used.
	// quiet_web lacks its file too and isn't exempt.
	want := slices.DeleteFunc(slices.Clone(requiredGateOn), func(f requiredFinding) bool { return f.span == "sonarr" })
	at := slices.IndexFunc(want, func(f requiredFinding) bool { return f.path == "roles/revived/tasks/main.yml" })
	want = slices.Insert(want, at, requiredFinding{"roles/quiet_web/tasks/main.yml", "\"{{ quiet_web_instances }}\"", "role `quiet_web` loops over `quiet_web_instances`"})
	assertRequired(t, root, ds, want)
}

// A Sandbox project gates on its own metadata, not on the Saltbox checkout
// it reads: Saltbox migrates first, and Sandbox must stay quiet until it has
// migrated too.
func TestRoleMetadataRequiredSandboxGate(t *testing.T) {
	saltbox := t.TempDir()
	putFile(t, saltbox, "saltbox.yml", "- hosts: localhost\n")
	putFile(t, saltbox, "roles/sonarr/meta/saltbox_role.yml", "schema: 1\ninstances:\n  multi: [\"sonarr\"]\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n")
	root := t.TempDir()
	putFile(t, root, "sandbox.yml", "- hosts: localhost\n")
	putFile(t, root, "roles/looped/tasks/main.yml", "- ansible.builtin.include_tasks: main2.yml\n  vars:\n    looped_name: \"{{ instance }}\"\n  with_items: \"{{ looped_instances }}\"\n  loop_control:\n    loop_var: instance\n")
	p, ds := loadRequired(t, Options{Root: root, Paths: []string{root}, SaltboxRoot: saltbox})
	if p.Name != "sandbox" || len(p.externalRoleMetadata()) != 1 || len(ds) != 0 {
		t.Fatalf("sandbox without metadata: name %q, Saltbox metadata %d, findings %+v", p.Name, len(p.externalRoleMetadata()), ds)
	}
	putFile(t, root, "roles/other/meta/saltbox_role.yml", "schema: 1\ninstances:\n  single: \"other\"\n")
	if _, ds := loadRequired(t, Options{Root: root, Paths: []string{root}, SaltboxRoot: saltbox}); len(ds) != 1 || ds[0].Path != "roles/looped/tasks/main.yml" {
		t.Fatalf("sandbox with metadata: %+v", ds)
	}
}

// A check of selected files, as the editor runs it, reports exactly what a
// whole-project check reports in those files: the role's other files and
// the project's metadata are read as context, so each role keeps its one
// anchor. Entries in .saltbox-lint need a whole-project check.
func TestRoleMetadataRequiredSelectedFiles(t *testing.T) {
	root := requiredFixture(t)
	full, all := loadRequired(t, Options{Root: root, Paths: []string{root}})
	if !full.Selected["roles/templated/templates/config.j2"] {
		t.Fatal("directory check doesn't select the role's template")
	}
	for _, name := range []string{
		"roles/twice/defaults/main.yml",
		"roles/twice/tasks/main.yml",
		"roles/looped/tasks/main.yml",
		"roles/templated/tasks/main.yml",
		"roles/templated/templates/config.j2",
		"roles/sonarr/tasks/main.yml",
		"roles/quiet/tasks/main.yml",
		"roles/quiet/templates/notes.j2",
		"roles/legacy/tasks/main.yml",
		"roles/revived/tasks/main.yml",
	} {
		t.Run(name, func(t *testing.T) {
			want := []Diagnostic{}
			for _, d := range all {
				if d.Path == name {
					want = append(want, d)
				}
			}
			for _, analysis := range []bool{false, true} {
				p, got := loadRequired(t, Options{Root: root, Paths: []string{filepath.Join(root, filepath.FromSlash(name))}, IncludeAnalysis: analysis})
				if got == nil {
					got = []Diagnostic{}
				}
				gotJSON, _ := json.Marshal(got)
				wantJSON, _ := json.Marshal(want)
				if string(gotJSON) != string(wantJSON) {
					t.Fatalf("analysis %v: selected %s\nwant %s", analysis, gotJSON, wantJSON)
				}
				if !analysis {
					continue
				}
				// The record observes every metadata file, in whatever mode
				// each folder is read, the role's own folders and the
				// configuration.
				record := p.Dependencies.Sources[0]
				for _, sample := range []string{"roles/x/meta/saltbox_role.yml", "resources/roles/x/meta/saltbox_role.yml", "roles_retired/x.yml"} {
					if !slices.ContainsFunc(record.Directories, func(dir DependencyDirectory) bool {
						return strings.HasPrefix(sample, dir.Path+"/") && directoryMode(dir).admits(sample)
					}) {
						t.Fatalf("dependency record doesn't observe %s: %+v", sample, record.Directories)
					}
				}
				role := strings.Join(strings.SplitN(name, "/", 3)[:2], "/")
				for _, kind := range []string{"defaults", "tasks", "handlers", "vars", "templates"} {
					if !slices.ContainsFunc(record.Directories, func(dir DependencyDirectory) bool { return dir.Path == role+"/"+kind }) {
						t.Fatalf("dependency record doesn't observe %s/%s: %+v", role, kind, record.Directories)
					}
				}
				if !slices.ContainsFunc(record.Files, func(f DependencyFile) bool { return f.Path == configurationPath && f.State == "read" }) {
					t.Fatalf("dependency record doesn't read the configuration: %+v", record.Files)
				}
			}
		})
	}
	if _, ds := loadRequired(t, Options{Root: root, Paths: []string{root}, IncludeAnalysis: true}); slices.ContainsFunc(ds, func(d Diagnostic) bool { return d.Path == configurationPath }) {
		t.Fatalf("a check with analysis records reports entries: %+v", ds)
	}
}

// The rule declares the context its decision reads, whatever other rules
// happen to need: each of its sources reads the whole owning role, where its
// uses and the anchor are found, and every metadata folder, for the gate.
func TestRoleMetadataRequiredContext(t *testing.T) {
	rules := dockerRules(roleMetadataRequiredRule)
	for _, s := range []*Source{
		{Path: "roles/x/defaults/main.yml", Kind: Defaults, Role: "x", RolePath: "roles/x"},
		{Path: "roles/x/tasks/main.yml", Kind: Tasks, Role: "x", RolePath: "roles/x"},
		{Path: "roles/x/handlers/main.yml", Kind: Handlers, Role: "x", RolePath: "roles/x"},
		{Path: "roles/x/vars/main.yml", Kind: Vars, Role: "x", RolePath: "roles/x"},
		{Path: "roles/x/templates/a.j2", Kind: Template, Role: "x", RolePath: "roles/x"},
	} {
		modes := contextDirectoryModes(s, rules)
		for _, dir := range []string{"roles/x/defaults", "roles/x/tasks", "roles/x/handlers", "roles/x/vars", "roles/x/templates"} {
			if modes[dir] != fullContext {
				t.Errorf("%s: %s read in mode %d, want the whole folder", s.Path, dir, modes[dir])
			}
		}
		for _, dir := range []string{"roles", "resources/roles", retiredRolesDirectory} {
			if modes[dir] != metadataContext {
				t.Errorf("%s: %s read in mode %d, want its metadata", s.Path, dir, modes[dir])
			}
		}
	}
}

// --changed-since selects again every source whose decision a change can
// alter, and reports on them as a whole-project check does: the first
// metadata file turns the rule on for every role, and a role's first use
// moving to another of its files moves the finding there.
func TestChangedRoleMetadataRequired(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(requiredFixtureDir)); err != nil {
		t.Fatal(err)
	}
	meta, err := os.ReadFile(filepath.Join(root, "roles/sonarr/meta/saltbox_role.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range requiredMetadataFiles {
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	gitTest(t, root, "init", "-q")
	gitTest(t, root, "config", "user.name", "fixture")
	gitTest(t, root, "config", "user.email", "fixture@example.invalid")
	commitChangedFixture(t, root)
	putFile(t, root, "roles/sonarr/meta/saltbox_role.yml", string(meta))
	p := loadChangedTest(t, root, "HEAD")
	for _, name := range []string{"roles/looped/tasks/main.yml", "roles/twice/defaults/main.yml", "roles/twice/tasks/main.yml", "roles/templated/templates/config.j2"} {
		if !p.Selected[name] {
			t.Fatalf("adding metadata doesn't select %s: %+v", name, p.Selection)
		}
	}
	assertChangedDiagnostic(t, p, "roles/looped/tasks/main.yml", roleMetadataRequiredRule)
	commitChangedFixture(t, root)
	putFile(t, root, "roles/twice/defaults/main.yml", "twice_role_web_subdomain: \"twice\"\n")
	p = loadChangedTest(t, root, "HEAD")
	if !p.Selected["roles/twice/tasks/main.yml"] {
		t.Fatalf("a change in the role's defaults doesn't select its tasks: %+v", p.Selection)
	}
	assertChangedDiagnostic(t, p, "roles/twice/tasks/main.yml", roleMetadataRequiredRule)
}
