package lint

import (
	"slices"
	"strings"
	"testing"
)

const (
	multiMeta    = "schema: 1\ninstances:\n  multi: [\"app\"]\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\nrenamed_from:\n  app_role_postgres_docker_image_tag:\n    - {name: \"app_postgres_role_docker_image_tag\"}\n"
	postgresMeta = "schema: 1\ninstances:\n  multi: [\"postgres\"]\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n"
	elasticMeta  = "schema: 1\ninstances:\n  single: \"elasticsearch\"\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n"
)

// roleTaskProject places one task file beside the app role's metadata and
// the metadata of the roles it includes.
func roleTaskProject(t *testing.T, path, data string) *Project {
	t.Helper()
	return ansibleProject(t, "saltbox", map[string]string{
		path:                                   data,
		"roles/app/meta/saltbox_role.yml":      multiMeta,
		"roles/postgres/meta/saltbox_role.yml": postgresMeta,
		"roles/elasticsearch/meta/saltbox_role.yml": elasticMeta,
		"roles/plain/tasks/placeholder.yml":         "[]\n",
	})
}

type roleTaskCase struct{ name, path, data, span, message string }

type roleTaskGood struct{ name, path, data string }

func runRoleTaskCases(t *testing.T, id string, bad []roleTaskCase, good []roleTaskGood) {
	t.Helper()
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			ds := Analyze(roleTaskProject(t, tc.path, tc.data), dockerRules(id))
			if len(ds) != 1 || ds[0].Path != tc.path || tc.data[ds[0].Span.Start:ds[0].Span.End] != tc.span || !strings.Contains(ds[0].Message, tc.message) || ds[0].Expected == "" {
				t.Fatalf("diagnostics=%+v", ds)
			}
		})
	}
	for _, tc := range good {
		t.Run(tc.name, func(t *testing.T) {
			if ds := Analyze(roleTaskProject(t, tc.path, tc.data), dockerRules(id)); len(ds) > 0 {
				t.Fatalf("unexpected %+v", ds)
			}
		})
	}
}

const appTasks = "roles/app/tasks/main.yml"

const instanceLoop = "- ansible.builtin.include_tasks: main2.yml\n  vars:\n    app_name: \"{{ instance }}\"\n  with_items: \"{{ app_instances }}\"\n  loop_control:\n    loop_var: instance\n"

func TestRolePathsNotInTasks(t *testing.T) {
	runRoleTaskCases(t, "role-paths-not-in-tasks", []roleTaskCase{
		{"set_fact path", appTasks, "- ansible.builtin.set_fact:\n    app_role_paths_location: /opt/app\n", "app_role_paths_location", "set_fact sets \"app_role_paths_location\""},
		{"task vars path", appTasks, "- ansible.builtin.include_tasks: sub.yml\n  vars:\n    app_role_paths_folder: x\n", "app_role_paths_folder", "task vars set"},
		{"handler sets folder", "roles/app/handlers/main.yml", "- name: restart\n  ansible.builtin.set_fact:\n    app_role_paths_folder: x\n", "app_role_paths_folder", "set_fact sets"},
		{"name outside the instance loop", appTasks, "- ansible.builtin.include_tasks: sub.yml\n  vars:\n    app_name: x\n", "app_name", "task vars set"},
		{"set_fact instances", appTasks, "- ansible.builtin.set_fact:\n    app_instances: [a]\n", "app_instances", "set_fact sets"},
		{"appdata anywhere", "resources/tasks/x.yml", "- ansible.builtin.set_fact:\n    server_appdata_path: /srv\n", "server_appdata_path", "server_appdata_path"},
		{"appdata in a role without metadata", "roles/plain/tasks/main.yml", "- ansible.builtin.include_tasks: x.yml\n  vars:\n    server_appdata_path: /srv\n", "server_appdata_path", "task vars set server_appdata_path"},
	}, []roleTaskGood{
		{"instance loop", appTasks, instanceLoop},
		{"set_fact loop over instances", appTasks, "- ansible.builtin.set_fact:\n    app_modes: \"{{ app_modes + [x] }}\"\n  vars:\n    app_name: \"{{ item }}\"\n  loop: \"{{ app_instances }}\"\n"},
		{"other keys", appTasks, "- ansible.builtin.set_fact:\n    app_role_docker_image_tag: x\n"},
		{"keys of the included role", appTasks, "- ansible.builtin.include_role:\n    name: postgres\n  vars:\n    postgres_role_paths_location: x\n"},
		{"role without metadata", "roles/plain/tasks/main.yml", "- ansible.builtin.set_fact:\n    plain_role_paths_location: x\n"},
		{"foreign role", "roles/plain/tasks/main.yml", "- ansible.builtin.set_fact:\n    app_name: x\n"},
	})
}

func TestRoleInstanceLoop(t *testing.T) {
	runRoleTaskCases(t, "role-instance-loop", []roleTaskCase{
		{"extra var", appTasks, strings.Replace(instanceLoop, "    app_name", "    app_port: 1\n    app_name", 1), "app_port", "also sets app_port"},
		{"filtered list", appTasks, strings.Replace(instanceLoop, "\"{{ app_instances }}\"", "\"{{ app_instances | default([]) }}\"", 1), "\"{{ app_instances | default([]) }}\"", "changes app_instances"},
		{"other loop keyword", appTasks, strings.Replace(instanceLoop, "with_items", "with_list", 1), "with_list", "uses with_list"},
		{"name from another value", appTasks, strings.Replace(instanceLoop, "\"{{ instance }}\"", "\"{{ instance }}-x\"", 1), "\"{{ instance }}-x\"", "other than its loop variable instance"},
		{"no name", appTasks, "- ansible.builtin.include_tasks: main2.yml\n  loop: \"{{ app_instances }}\"\n  loop_control:\n    loop_var: instance\n", "ansible.builtin.include_tasks", "does not set app_name"},
	}, []roleTaskGood{
		{"with_items", appTasks, instanceLoop},
		{"loop keyword", appTasks, strings.Replace(instanceLoop, "with_items", "loop", 1)},
		{"default item", appTasks, "- ansible.builtin.include_tasks: main2.yml\n  vars:\n    app_name: \"{{item}}\"\n  loop: \"{{ app_instances }}\"\n"},
		{"set_fact loop is not the instance loop", appTasks, "- ansible.builtin.set_fact:\n    app_modes: []\n  vars:\n    app_name: \"{{ item }}\"\n    app_lookup: x\n  loop: \"{{ app_instances }}\"\n"},
		{"foreign role loop", "roles/plain/tasks/main.yml", "- ansible.builtin.include_tasks: x.yml\n  vars:\n    app_name: \"{{ instance }}\"\n    plain_type: x\n  with_items: \"{{ app_instances }}\"\n  loop_control:\n    loop_var: instance\n"},
	})
}

// The include_role tasks that role-sidecar-include once required sidecars
// for: an included role's keys are its own, and the including role keeps
// the values it passes in its defaults. Only the remaining variable rules
// judge such an include.
func TestRoleIncludePassesKeys(t *testing.T) {
	var rules []Rule
	for _, r := range Rules() {
		if strings.HasPrefix(r.ID, "role-") {
			rules = append(rules, r)
		}
	}
	defaults := "roles/app/defaults/main.yml"
	defaultsData := "app_role_postgres_name: \"{{ app_name }}-postgres\"\napp_role_postgres_paths_folder: \"{{ app_name }}/postgres\"\napp_role_postgres_paths_location: \"{{ server_appdata_path }}/{{ app_role_postgres_paths_folder }}\"\napp_role_postgres_docker_image_tag: \"16\"\n"
	analyze := func(tasks string) []Diagnostic {
		t.Helper()
		// The metadata is selected too, so role-metadata-schema proves it
		// valid against the schema 1 fixture.
		p := metadataProject(t, map[string]string{
			appTasks:                               tasks,
			defaults:                               defaultsData,
			"roles/app/meta/saltbox_role.yml":      multiMeta,
			"roles/postgres/meta/saltbox_role.yml": postgresMeta,
			"roles/elasticsearch/meta/saltbox_role.yml": elasticMeta,
		})
		return Analyze(p, rules)
	}
	for _, tc := range []roleTaskGood{
		{"instances and paths", appTasks, "- name: Import Postgres Role\n  ansible.builtin.include_role:\n    name: postgres\n  vars:\n    postgres_instances: [\"{{ lookup('role_var', '_postgres_name', role='app') }}\"]\n    postgres_role_paths_folder: \"{{ lookup('role_var', '_postgres_paths_folder', role='app') }}\"\n    postgres_role_paths_location: \"{{ lookup('role_var', '_postgres_paths_location', role='app') }}\"\n    postgres_role_docker_image_tag: \"{{ lookup('role_var', '_postgres_docker_image_tag', role='app') }}\"\n"},
		{"single-instance name", appTasks, "- ansible.builtin.import_role:\n    name: elasticsearch\n  vars:\n    elasticsearch_name: \"{{ app_name }}-elasticsearch\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if ds := analyze(tc.data); len(ds) > 0 {
				t.Fatalf("unexpected %+v", ds)
			}
		})
	}
	for _, tc := range []struct{ name, data, rule, span, message string }{
		{"own location", "- ansible.builtin.include_role:\n    name: postgres\n  vars:\n    postgres_instances: [x]\n    app_role_paths_location: /x\n", "role-paths-not-in-tasks", "app_role_paths_location", "which roles/app/meta/saltbox_role.yml defines"},
		{"own name outside the loop", "- ansible.builtin.include_role:\n    name: postgres\n  vars:\n    app_name: x\n", "role-paths-not-in-tasks", "app_name", "outside a loop over app_instances"},
		{"old name", "- ansible.builtin.include_role:\n    name: postgres\n  vars:\n    app_postgres_role_docker_image_tag: \"16\"\n", "role-renamed-reference", "app_postgres_role_docker_image_tag", "sets old name"},
		{"appdata", "- ansible.builtin.include_role:\n    name: postgres\n  vars:\n    server_appdata_path: /srv\n", "role-paths-not-in-tasks", "server_appdata_path", "task vars set server_appdata_path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := analyze(tc.data)
			if len(ds) != 1 || ds[0].RuleID != tc.rule || ds[0].Path != appTasks || tc.data[ds[0].Span.Start:ds[0].Span.End] != tc.span || !strings.Contains(ds[0].Message, tc.message) || ds[0].Expected == "" {
				t.Fatalf("diagnostics=%+v", ds)
			}
		})
	}
	for _, id := range []string{"role-sidecar-include", "role-sidecar-shape"} {
		if slices.ContainsFunc(Registry().Rules, func(r RuleMetadata) bool { return r.ID == id }) {
			t.Errorf("removed rule %s is still registered", id)
		}
	}
}
