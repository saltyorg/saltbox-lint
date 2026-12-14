package lint

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const mountMeta = "schema: 1\ninstances:\n  single: \"app\"\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n"

func mountProject(t *testing.T, files map[string]string) *Project {
	t.Helper()
	files["roles/app/meta/saltbox_role.yml"] = mountMeta
	return ansibleProject(t, "saltbox", files)
}

func TestRoleMountAppdata(t *testing.T) {
	const id = "role-mount-appdata"
	const defaults = "roles/app/defaults/main.yml"
	for _, tc := range []struct{ name, path, data, span, message string }{
		{"direct volume", defaults, "app_role_docker_volumes_default:\n  - \"{{ server_appdata_path }}/app:/config\"\n", "\"{{ server_appdata_path }}/app:/config\"", "mount source \"{{ server_appdata_path }}/app\" reaches server_appdata_path without"},
		{"through a default", defaults, "app_role_data: \"{{ server_appdata_path }}/data\"\napp_role_docker_volumes_global:\n  - \"{{ lookup('role_var', '_data', role='app') }}:/data\"\n", "\"{{ lookup('role_var', '_data', role='app') }}:/data\"", "through app_role_data"},
		{"through a bare name", defaults, "app_data: \"{{ server_appdata_path }}\"\napp_role_docker_mounts_default:\n  - source: \"{{ app_data }}/x\"\n    target: /x\n", "\"{{ app_data }}/x\"", "through app_data"},
		{"docker_container task", "roles/app/tasks/main.yml", "- community.docker.docker_container:\n    name: app\n    volumes:\n      - \"{{ server_appdata_path }}/app:/config\"\n", "\"{{ server_appdata_path }}/app:/config\"", "reaches server_appdata_path"},
		{"allowance for another role", defaults, "app_role_docker_volumes_default:\n  - \"{{ server_appdata_path }}:/backup\"\n", "\"{{ server_appdata_path }}:/backup\"", "reaches server_appdata_path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := mountProject(t, map[string]string{tc.path: tc.data})
			p.configuration.mountAppdata = []mountAllowance{{source: "{{ server_appdata_path }}", roles: []string{"duplicati"}}}
			ds := Analyze(p, dockerRules(id))
			if len(ds) != 1 || ds[0].Path != tc.path || tc.data[ds[0].Span.Start:ds[0].Span.End] != tc.span || !strings.Contains(ds[0].Message, tc.message) {
				t.Fatalf("diagnostics=%+v", ds)
			}
		})
	}
	for _, tc := range []struct{ name, path, data string }{
		{"paths location", defaults, "app_role_docker_volumes_default:\n  - \"{{ lookup('role_var', '_paths_location', role='app') }}:/config\"\n"},
		{"included role's location", defaults, "app_role_docker_volumes_default:\n  - \"{{ lookup('role_var', '_postgres_paths_location', role='app') }}:/db\"\n"},
		{"location variable", defaults, "app_role_docker_volumes_default:\n  - \"{{ app_role_paths_location }}/x:/x\"\n"},
		{"allowed shared mount", defaults, "app_role_docker_volumes_default:\n  - \"{{server_appdata_path}}/scripts:/scripts\"\n"},
		{"other role's variable is not judged", defaults, "app_role_docker_volumes_default:\n  - \"{{ lookup('role_var', '_data', role='other') }}:/x\"\n"},
		{"literal path", defaults, "app_role_docker_volumes_default:\n  - \"/mnt:/mnt\"\n"},
		{"other keys", defaults, "app_role_paths_extra: \"{{ server_appdata_path }}\"\n"},
		{"role without metadata", "roles/plain/defaults/main.yml", "plain_role_docker_volumes_default:\n  - \"{{ server_appdata_path }}/plain:/config\"\n"},
		{"cyclic defaults", defaults, "app_a: \"{{ app_b }}\"\napp_b: \"{{ app_a }}\"\napp_role_docker_volumes_default:\n  - \"{{ app_a }}:/x\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := mountProject(t, map[string]string{tc.path: tc.data})
			p.configuration.mountAppdata = []mountAllowance{{source: "{{ server_appdata_path }}/scripts"}}
			if ds := Analyze(p, dockerRules(id)); len(ds) > 0 {
				t.Fatalf("unexpected %+v", ds)
			}
		})
	}
}

// Unused entries are reported in .saltbox-lint only on whole-project checks
// without analysis records.
func TestRoleMountAppdataUnusedAllowances(t *testing.T) {
	root := t.TempDir()
	config := "mount_appdata:\n  - source: \"{{ server_appdata_path }}/scripts\"\n    reason: \"shared scripts\"\n  - source: \"{{ server_appdata_path }}\"\n    roles: [\"duplicati\"]\n    reason: \"backs up appdata\"\n"
	writeTestSource(t, filepath.Join(root, ".saltbox-lint"), config)
	writeTestSource(t, filepath.Join(root, "roles/app/meta/saltbox_role.yml"), mountMeta)
	defaults := filepath.Join(root, "roles/app/defaults/main.yml")
	writeTestSource(t, defaults, "app_role_docker_volumes_default:\n  - \"{{ server_appdata_path }}/scripts:/scripts\"\n")
	run := func(opts Options) []Diagnostic {
		t.Helper()
		opts.Root = root
		p, err := Load(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		var ds []Diagnostic
		for _, d := range Analyze(p, dockerRules("role-mount-appdata")) {
			ds = append(ds, d)
			if d.Path == configurationPath && p.ReportSource(d.Path) == nil {
				t.Fatal("configuration finding has no report source")
			}
		}
		return ds
	}
	ds := run(Options{Paths: []string{root}})
	if len(ds) != 1 || ds[0].Path != configurationPath || config[ds[0].Span.Start:ds[0].Span.End] != "\"{{ server_appdata_path }}\"" || !strings.Contains(ds[0].Message, "(duplicati) matches no mount") {
		t.Fatalf("whole project: %+v", ds)
	}
	for _, opts := range []Options{{Paths: []string{defaults}}, {Paths: []string{root}, IncludeAnalysis: true}} {
		if ds := run(opts); len(ds) != 0 {
			t.Fatalf("%+v reported %+v", opts, ds)
		}
	}
}

// An entry isn't reported as unused while a role it applies to has a file the
// rule can't read: the mount it allows may be in that file. Entries for other
// roles are still judged.
func TestRoleMountAppdataUnusedAllowancesUnreadRoles(t *testing.T) {
	config := "mount_appdata:\n  - source: \"{{ server_appdata_path }}/scripts\"\n    reason: \"shared scripts\"\n  - source: \"{{ server_appdata_path }}\"\n    roles: [\"duplicati\"]\n    reason: \"backs up appdata\"\n  - source: \"{{ server_appdata_path }}/app\"\n    roles: [\"app\"]\n    reason: \"app's legacy folder\"\n"
	mount := "- community.docker.docker_container:\n    name: app\n    volumes:\n      - \"{{ server_appdata_path }}/scripts:/scripts\"\n      - \"{{ server_appdata_path }}/app:/app\"\n"
	unused := func(t *testing.T, files map[string]string) []string {
		t.Helper()
		root := t.TempDir()
		writeTestSource(t, filepath.Join(root, ".saltbox-lint"), config)
		writeTestSource(t, filepath.Join(root, "roles/app/meta/saltbox_role.yml"), mountMeta)
		for name, data := range files {
			writeTestSource(t, filepath.Join(root, filepath.FromSlash(name)), data)
		}
		p, err := Load(t.Context(), Options{Root: root, Paths: []string{root}})
		if err != nil {
			t.Fatal(err)
		}
		var entries []string
		for _, d := range Analyze(p, dockerRules("role-mount-appdata")) {
			if d.Path == configurationPath {
				entries = append(entries, config[d.Span.Start:d.Span.End])
			}
		}
		return entries
	}
	for _, tc := range []struct {
		name  string
		files map[string]string
	}{
		{"tasks with a YAML error", map[string]string{"roles/app/tasks/main.yml": mount + "- [\n"}},
		{"defaults with a YAML error", map[string]string{"roles/app/tasks/main.yml": mount, "roles/app/defaults/main.yml": "app_x: [\n"}},
		{"metadata with a YAML error", map[string]string{"roles/app/tasks/main.yml": mount, "roles/app/meta/saltbox_role.yml": "schema: [\n"}},
		{"metadata of another schema", map[string]string{"roles/app/tasks/main.yml": mount, "roles/app/meta/saltbox_role.yml": "schema: 2\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if entries := unused(t, tc.files); len(entries) != 1 || entries[0] != "\"{{ server_appdata_path }}\"" {
				t.Fatalf("unused entries %q, want only duplicati's", entries)
			}
		})
	}
	// With the files readable, the mount uses both of app's entries.
	if entries := unused(t, map[string]string{"roles/app/tasks/main.yml": mount}); len(entries) != 1 || entries[0] != "\"{{ server_appdata_path }}\"" {
		t.Fatalf("readable role: unused entries %q, want only duplicati's", entries)
	}
	// A role without metadata is never checked, so its YAML error hides
	// nothing: an unscoped entry and one scoped to that role are still unused.
	root := t.TempDir()
	legacyConfig := "mount_appdata:\n  - source: \"{{ server_appdata_path }}/scripts\"\n    reason: \"shared\"\n  - source: \"{{ server_appdata_path }}/never\"\n    reason: \"unused, any role\"\n  - source: \"{{ server_appdata_path }}/legacy\"\n    roles: [\"legacy\"]\n    reason: \"unused, role without metadata\"\n"
	writeTestSource(t, filepath.Join(root, ".saltbox-lint"), legacyConfig)
	writeTestSource(t, filepath.Join(root, "roles/app/meta/saltbox_role.yml"), mountMeta)
	writeTestSource(t, filepath.Join(root, "roles/app/tasks/main.yml"), "- name: Run\n  community.docker.docker_container:\n    name: app\n    volumes:\n      - \"{{ server_appdata_path }}/scripts:/scripts\"\n")
	writeTestSource(t, filepath.Join(root, "roles/legacy/tasks/main.yml"), "- name: Fine\n  ansible.builtin.debug:\n    msg: hi\n- [\n")
	p, err := Load(t.Context(), Options{Root: root, Paths: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	var entries []string
	for _, d := range Analyze(p, dockerRules("role-mount-appdata")) {
		if d.Path == configurationPath {
			entries = append(entries, legacyConfig[d.Span.Start:d.Span.End])
		}
	}
	if want := []string{"\"{{ server_appdata_path }}/never\"", "\"{{ server_appdata_path }}/legacy\""}; !slices.Equal(entries, want) {
		t.Fatalf("broken role without metadata: unused entries %q, want %q", entries, want)
	}
}
