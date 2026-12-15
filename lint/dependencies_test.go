package lint

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestDependencyRecordsCoverCleanAndInvalidSources(t *testing.T) {
	root := t.TempDir()
	clean := putFile(t, root, "clean.yml", "value: 1\n")
	broken := putFile(t, root, "broken.yml", "value: [\n")
	p, err := Load(t.Context(), Options{Root: root, Paths: []string{clean, broken}, IncludeAnalysis: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Dependencies.Sources) != 2 || !p.Dependencies.Complete {
		t.Fatalf("records: %+v", p.Dependencies)
	}
	for _, record := range p.Dependencies.Sources {
		if record.SourceSHA256 != fmt.Sprintf("%x", sha256.Sum256(p.Sources[record.Path].Data)) {
			t.Fatal("hash differs from original bytes")
		}
	}
	if len(Analyze(p, Rules())) != 1 {
		t.Fatal("clean and parse findings changed")
	}
}

func TestDependencyContextAndNegativeObservations(t *testing.T) {
	root := t.TempDir()
	gitTest(t, root, "init", "-q")
	putFile(t, root, ".gitignore", "roles/demo/templates/ignored.conf\n")
	source := putFile(t, root, "roles/demo/tasks/main.yml", "- template: {src: missing.conf, dest: /tmp/out}\n- template: {src: ignored.conf, dest: /tmp/out}\n- template: {src: '{{ dynamic }}', dest: /tmp/out}\n")
	putFile(t, root, "roles/demo/defaults/main.yml", "demo_role_enabled: true\n")
	putFile(t, root, "roles/demo/templates/ignored.conf", "ignored\n")
	putFile(t, root, "roles/other/defaults/main.yml", "other_role_enabled: true\n")
	load := func() *Project {
		p, err := Load(t.Context(), Options{Root: root, Paths: []string{source}, IncludeAnalysis: true})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := load()
	record := p.Dependencies.Sources[0]
	states := map[string]string{}
	for _, file := range append(record.Files, record.Identity...) {
		states[file.Path] = file.State
		if strings.Contains(file.Path, "dynamic") {
			t.Fatal("dynamic template became dependency")
		}
	}
	if states["roles/demo/templates/missing.conf"] != "missing" || states["roles/demo/templates/ignored.conf"] != "unavailable" || states["saltbox.yml"] != "missing" {
		t.Fatalf("states: %v", states)
	}
	// Five owning-role directories plus the metadata catalog, which observes
	// only metadata files.
	if len(record.Directories) != 8 || len(metadataOnlyDirectories(record.Directories)) != 3 {
		t.Fatalf("directories: %v", record.Directories)
	}
	if p.Sources["roles/other/defaults/main.yml"] != nil {
		t.Fatal("unrelated role read")
	}
	before := p.Dependencies.Generation
	template := putFile(t, root, "roles/demo/templates/missing.conf", "{{ demo_role_traefik_api_enabled }}\n")
	p = load()
	if before == p.Dependencies.Generation || p.Sources["roles/demo/templates/missing.conf"] == nil {
		t.Fatal("non-j2 template creation not observed")
	}
	bytes, err := os.ReadFile(template)
	if err != nil {
		t.Fatal(err)
	}
	if string(bytes) != "{{ demo_role_traefik_api_enabled }}\n" {
		t.Fatal("template changed")
	}
	before = p.Dependencies.Generation
	putFile(t, root, "saltbox.yml", "[]\n")
	if load().Dependencies.Generation == before {
		t.Fatal("project marker creation not observed")
	}
}

func TestDependencySharedDockerAndSelectedParity(t *testing.T) {
	root := t.TempDir()
	source := putFile(t, root, "resources/tasks/docker/main.yml", "- debug: {msg: '{{ _docker_vars._docker_memory | default(0) }}'}\n")
	putFile(t, root, "resources/tasks/docker/policy.yml", "value: [\n")
	selected, err := Load(t.Context(), Options{Root: root, Paths: []string{source}, IncludeAnalysis: true})
	if err != nil {
		t.Fatal(err)
	}
	full, err := Load(t.Context(), Options{Root: root, Paths: []string{root}, IncludeAnalysis: true})
	if err != nil {
		t.Fatal(err)
	}
	got := Analyze(selected, Rules())
	all := Analyze(full, Rules())
	var want []Diagnostic
	for _, d := range all {
		if d.Path == "resources/tasks/docker/main.yml" {
			want = append(want, d)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("selected/full mismatch: %v %v", got, want)
	}
	dirs := selected.Dependencies.Sources[0].Directories
	catalog := metadataOnlyDirectories(dirs)
	dirs = slices.DeleteFunc(slices.Clone(dirs), func(d DependencyDirectory) bool { return d.MetadataOnly })
	if len(catalog) != 3 || len(dirs) != 1 || dirs[0].Path != "resources/tasks/docker" || len(dirs[0].Members) != 2 {
		t.Fatalf("shared: %+v", selected.Dependencies.Sources[0].Directories)
	}
	before := selected.Dependencies.Generation
	if err := os.Rename(filepath.Join(root, "resources/tasks/docker/policy.yml"), filepath.Join(root, "resources/tasks/docker/replaced.yaml")); err != nil {
		t.Fatal(err)
	}
	next, err := Load(t.Context(), Options{Root: root, Paths: []string{source}, IncludeAnalysis: true})
	if err != nil {
		t.Fatal(err)
	}
	if before == next.Dependencies.Generation {
		t.Fatal("rename not observed")
	}
}

func TestGitStatusMetadataDoesNotInvalidatePolicyGeneration(t *testing.T) {
	root := t.TempDir()
	gitTest(t, root, "init", "-q")
	source := putFile(t, root, "roles/demo/tasks/main.yml", "[]\n")
	gitTest(t, root, "add", ".")
	load := func() *Project {
		p, err := Load(t.Context(), Options{Root: root, Paths: []string{source}, IncludeAnalysis: true})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	before := load().Dependencies.Generation
	gitTest(t, root, "status", "--short")
	if after := load().Dependencies.Generation; after != before {
		t.Fatalf("status metadata changed generation: %s %s", before, after)
	}
	for _, source := range load().Dependencies.Sources {
		for _, file := range source.Discovery {
			if file.Path == ".git/index" {
				t.Fatal("index cache bytes became policy input")
			}
		}
	}
}

func TestEscapedNegativeDependencyIsUnavailable(t *testing.T) {
	root := t.TempDir()
	gitTest(t, root, "init", "-q")
	putFile(t, root, ".gitignore", "roles/demo/templates/nested\n")
	source := putFile(t, root, "roles/demo/tasks/main.yml", "- template: {src: nested/missing.conf, dest: /tmp/out}\n")
	putFile(t, root, "roles/demo/templates/owned.conf", "owned\n")
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "roles/demo/templates/nested")); err != nil {
		t.Fatal(err)
	}
	p, err := Load(t.Context(), Options{Root: root, Paths: []string{source}, IncludeAnalysis: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range p.Dependencies.Sources[0].Files {
		if file.Path == "roles/demo/templates/nested/missing.conf" {
			if file.State != "unavailable" || file.SHA256 != "" {
				t.Fatalf("escaped negative lookup: %#v", file)
			}
			return
		}
	}
	t.Fatal("missing negative dependency")
}

func TestTemplateAliasDependencyPreservesConflictingCanonicalOverlay(t *testing.T) {
	root := t.TempDir()
	gitTest(t, root, "init", "-q")
	owner := "roles/demo/defaults/main.yml"
	alias := "roles/demo/templates/main.yml"
	saved := "demo_role_value: old\n"
	overlay := []byte("demo_role_value: new\n")
	filename := putFile(t, root, owner, saved)
	putFile(t, root, alias, saved)
	gitTest(t, root, "add", ".")
	directory := filepath.Dir(filepath.Join(root, alias))
	if err := os.RemoveAll(directory); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(filename), directory); err != nil {
		t.Fatal(err)
	}
	project, err := Load(t.Context(), Options{Root: root, Paths: []string{filename}, StdinFilename: filename, Stdin: overlay, IncludeAnalysis: true})
	if err != nil {
		t.Fatal(err)
	}
	observations := map[string]DependencyFile{}
	for _, file := range project.Dependencies.Sources[0].Files {
		observations[file.Path] = file
	}
	if observations[owner].SHA256 != fmt.Sprintf("%x", sha256.Sum256(overlay)) || observations[alias].SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(saved))) {
		t.Fatal("alias replaced conflicting canonical overlay observation")
	}
	if observations[owner].State != "read" || observations[alias].State != "read" {
		t.Fatal("exact source reads disappeared")
	}
	if got, err := os.ReadFile(filename); err != nil || string(got) != saved {
		t.Fatal("dependency capture changed saved source")
	}
}

// metadataOnlyDirectories returns the paths of the metadata catalog's
// directory observations, which must match exactly.
func metadataOnlyDirectories(dirs []DependencyDirectory) []string {
	var paths []string
	for _, d := range dirs {
		if d.MetadataOnly && !d.VariablesOnly {
			paths = append(paths, d.Path)
		}
	}
	if !slices.Equal(paths, []string{"resources/roles", "roles", retiredRolesDirectory}) {
		return nil
	}
	return paths
}

func TestDependencyMetadataCatalogObservesOnlyMetadata(t *testing.T) {
	root := t.TempDir()
	source := putFile(t, root, "roles/demo/tasks/main.yml", "- debug:\n    msg: \"{{ demo_role_x }}\"\n")
	putFile(t, root, "roles/other/defaults/main.yml", "other_role_enabled: true\n")
	putFile(t, root, "roles/other/tasks/main.yml", "- debug: {msg: x}\n")
	putFile(t, root, "roles/other/meta/saltbox_role.yml", "schema: 1\ninstances:\n  single: \"other\"\n")
	putFile(t, root, "roles_retired/gone.yml", "schema: 1\nretired: true\n")
	p, err := Load(t.Context(), Options{Root: root, Paths: []string{source}, IncludeAnalysis: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"roles/other/defaults/main.yml", "roles/other/tasks/main.yml"} {
		if p.Sources[name] != nil {
			t.Errorf("metadata catalog read %s", name)
		}
	}
	var roles *DependencyDirectory
	for i, d := range p.Dependencies.Sources[0].Directories {
		if d.Path == "roles" {
			roles = &p.Dependencies.Sources[0].Directories[i]
		}
	}
	if roles == nil || !roles.MetadataOnly || roles.VariablesOnly || !slices.Equal(roles.Members, []string{"roles/other/meta/saltbox_role.yml"}) || p.Sources["roles_retired/gone.yml"] == nil {
		t.Fatalf("catalog observation: %+v", roles)
	}
	source2 := SourceDependencies{Directories: []DependencyDirectory{*roles}}
	for name, want := range map[string]string{"roles/other/meta/saltbox_role.yml": "dependency-scope", "roles/new/meta/saltbox_role.yml": "dependency-scope", "roles/other/defaults/main.yml": "", "roles/other/tasks/main.yml": ""} {
		if got := dependencyReason(source2, name); got != want {
			t.Errorf("%s: reason %q, want %q", name, got, want)
		}
	}
	// A defaults file needs every declaration; the wider mode wins.
	defaults := filepath.Join(root, "roles/demo/defaults/main.yml")
	putFile(t, root, "roles/demo/defaults/main.yml", "demo_role_x: 1\n")
	p, err = Load(t.Context(), Options{Root: root, Paths: []string{source, defaults}, IncludeAnalysis: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.Sources["roles/other/defaults/main.yml"] == nil || p.Sources["roles/other/tasks/main.yml"] != nil {
		t.Fatal("variables mode did not widen the shared directory read")
	}
}

// assertDirectoryMembership checks the directory rules editors enforce
// (extension/src/protocol.ts): each member is below its directory, unique,
// a recorded read and admitted by the directory's mode, and each admitted
// read below a recorded directory is one of its members.
func assertDirectoryMembership(t *testing.T, record *AnalysisRecord) {
	t.Helper()
	for _, source := range record.Sources {
		states := map[string]string{}
		for _, file := range source.Files {
			states[file.Path] = file.State
		}
		for _, directory := range source.Directories {
			mode := directoryMode(directory)
			seen := map[string]bool{}
			for _, member := range directory.Members {
				switch {
				case !strings.HasPrefix(member, directory.Path+"/"):
					t.Errorf("source %s: member %s is outside directory %s", source.Path, member, directory.Path)
				case seen[member]:
					t.Errorf("source %s: member %s is repeated in directory %s", source.Path, member, directory.Path)
				case states[member] != "read":
					t.Errorf("source %s: member %s of directory %s is not a recorded read (%q)", source.Path, member, directory.Path, states[member])
				case !mode.admits(member):
					t.Errorf("source %s: member %s is not admitted by directory %s", source.Path, member, directory.Path)
				}
				seen[member] = true
			}
			for _, file := range source.Files {
				if file.State == "read" && strings.HasPrefix(file.Path, directory.Path+"/") && mode.admits(file.Path) && !seen[file.Path] {
					t.Errorf("source %s: read %s is missing from directory %s members %v", source.Path, file.Path, directory.Path, directory.Members)
				}
			}
		}
	}
}

// A template alias takes its target's template context, but directory
// observations are lexical: the alias is a member only of the directory
// where it is spelled, whether either end is inside roles/ or not.
func TestTemplateAliasesAreMembersOfTheirSpelledDirectory(t *testing.T) {
	for _, shape := range []struct {
		name, tasks, alias, target, targetText string
		// The alias's lexical directory, when the alias is in a role.
		directory string
	}{
		{
			name:       "cross-role",
			tasks:      "roles/origin/tasks/main.yml",
			alias:      "roles/origin/templates/alias.j2",
			target:     "roles/readonly/templates/cross-role-config",
			targetText: "literal {{ unfinished",
			directory:  "roles/origin/templates",
		},
		{
			name:       "role alias into a template directory outside roles",
			tasks:      "roles/origin/tasks/main.yml",
			alias:      "roles/origin/templates/alias.j2",
			target:     "templates/shared-config",
			targetText: "shared {{ value }}\n",
			directory:  "roles/origin/templates",
		},
		{
			name:       "alias outside roles into a role",
			tasks:      "roles/target/tasks/main.yml",
			alias:      "templates/alias.j2",
			target:     "roles/target/templates/config.j2",
			targetText: "target {{ value }}\n",
		},
	} {
		t.Run(shape.name, func(t *testing.T) {
			root := t.TempDir()
			gitTest(t, root, "init", "-q")
			tasks := putFile(t, root, shape.tasks, "- template: {src: alias.j2, dest: /config}\n")
			owner := putFile(t, root, shape.target, shape.targetText)
			alias := filepath.Join(root, filepath.FromSlash(shape.alias))
			if err := os.MkdirAll(filepath.Dir(alias), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(owner, alias); err != nil {
				t.Fatal(err)
			}
			for _, paths := range [][]string{{root}, {tasks}, {alias}} {
				p, err := Load(t.Context(), Options{Root: root, Paths: paths, IncludeAnalysis: true})
				if err != nil {
					t.Fatal(err)
				}
				assertDirectoryMembership(t, p.Dependencies)
				if shape.directory == "" {
					continue
				}
				found := false
				for _, source := range p.Dependencies.Sources {
					for _, directory := range source.Directories {
						if directory.Path != shape.directory {
							continue
						}
						found = true
						if !slices.Contains(directory.Members, shape.alias) {
							t.Errorf("%v: source %s: alias missing from its directory: %v", paths, source.Path, directory.Members)
						}
					}
				}
				if !found {
					t.Fatalf("%v: no source records the alias's directory", paths)
				}
			}
		})
	}
}
