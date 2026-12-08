package lint

import (
	"strings"
	"testing"
)

const (
	multiMeta    = "schema: 1\ninstances:\n  multi: [\"app\"]\npaths:\n  folder: \"{name}\"\nsidecars:\n  postgres: {}\n  cache:\n    role: \"redis\"\n    data: false\n  mongo:\n    role: \"mongodb\"\n    location: \"{parent.location}/mongo\"\n    shape: \"existing\"\n"
	postgresMeta = "schema: 1\ninstances:\n  multi: [\"postgres\"]\npaths:\n  folder: \"{name}\"\n"
	redisMeta    = "schema: 1\ninstances:\n  multi: [\"redis\"]\npaths:\n  folder: \"{name}\"\n"
	mongoMeta    = "schema: 1\ninstances:\n  multi: [\"mongodb\"]\npaths:\n  folder: \"{name}\"\n"
	elasticMeta  = "schema: 1\ninstances:\n  single: \"elasticsearch\"\npaths:\n  folder: \"{name}\"\n"
)

// roleTaskProject places one task file beside the app role's metadata and
// the metadata of the roles it includes.
func roleTaskProject(t *testing.T, path, data string) *Project {
	t.Helper()
	return ansibleProject(t, "saltbox", map[string]string{
		path:                                        data,
		"roles/app/meta/saltbox_role.yml":           multiMeta,
		"roles/postgres/meta/saltbox_role.yml":      postgresMeta,
		"roles/redis/meta/saltbox_role.yml":         redisMeta,
		"roles/mongodb/meta/saltbox_role.yml":       mongoMeta,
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
		{"handler sets sidecar name", "roles/app/handlers/main.yml", "- name: restart\n  ansible.builtin.set_fact:\n    app_role_postgres_name: x\n", "app_role_postgres_name", "set_fact sets"},
		{"name outside the instance loop", appTasks, "- ansible.builtin.include_tasks: sub.yml\n  vars:\n    app_name: x\n", "app_name", "task vars set"},
		{"set_fact instances", appTasks, "- ansible.builtin.set_fact:\n    app_instances: [a]\n", "app_instances", "set_fact sets"},
		{"appdata anywhere", "resources/tasks/x.yml", "- ansible.builtin.set_fact:\n    server_appdata_path: /srv\n", "server_appdata_path", "server_appdata_path"},
		{"appdata in a role without metadata", "roles/plain/tasks/main.yml", "- ansible.builtin.include_tasks: x.yml\n  vars:\n    server_appdata_path: /srv\n", "server_appdata_path", "task vars set server_appdata_path"},
	}, []roleTaskGood{
		{"instance loop", appTasks, instanceLoop},
		{"set_fact loop over instances", appTasks, "- ansible.builtin.set_fact:\n    app_modes: \"{{ app_modes + [x] }}\"\n  vars:\n    app_name: \"{{ item }}\"\n  loop: \"{{ app_instances }}\"\n"},
		{"other keys", appTasks, "- ansible.builtin.set_fact:\n    app_role_docker_image_tag: x\n"},
		{"sidecar keys of the included role", appTasks, "- ansible.builtin.include_role:\n    name: postgres\n  vars:\n    postgres_role_paths_location: x\n"},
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

func TestRoleSidecarInclude(t *testing.T) {
	runRoleTaskCases(t, "role-sidecar-include", []roleTaskCase{
		{"no sidecar", appTasks, "- ansible.builtin.include_role:\n    name: elasticsearch\n  vars:\n    elasticsearch_name: x\n", "elasticsearch", "declares no sidecar for elasticsearch"},
		{"data false has no paths", appTasks, "- ansible.builtin.include_role:\n    name: redis\n  vars:\n    redis_instances: [x]\n    redis_role_paths_location: y\n", "redis_role_paths_location", "the cache sidecar"},
		{"existing without folder", appTasks, "- ansible.builtin.include_role:\n    name: mongodb\n  vars:\n    mongodb_instances: [x]\n    mongodb_role_paths_folder: y\n", "mongodb_role_paths_folder", "has no paths_folder"},
	}, []roleTaskGood{
		{"declared sidecar", appTasks, "- ansible.builtin.include_role:\n    name: postgres\n  vars:\n    postgres_instances: [\"{{ lookup('role_var', '_postgres_name', role='app') }}\"]\n    postgres_role_paths_folder: x\n    postgres_role_paths_location: y\n    postgres_role_docker_image_tag: \"16\"\n"},
		{"role field", appTasks, "- ansible.builtin.include_role:\n    name: redis\n  vars:\n    redis_instances: [x]\n"},
		{"existing location", appTasks, "- ansible.builtin.import_role:\n    name: mongodb\n  vars:\n    mongodb_role_paths_location: y\n"},
		{"only other variables", appTasks, "- ansible.builtin.include_role:\n    name: elasticsearch\n  vars:\n    elasticsearch_role_docker_image_tag: x\n"},
		{"role without metadata", "roles/plain/tasks/main.yml", "- ansible.builtin.include_role:\n    name: elasticsearch\n  vars:\n    elasticsearch_name: x\n"},
		{"own role", appTasks, "- ansible.builtin.include_role:\n    name: app\n  vars:\n    app_instances: [x]\n"},
		{"target without metadata", appTasks, "- ansible.builtin.include_role:\n    name: plain\n  vars:\n    plain_name: x\n"},
	})
}

func TestRoleSidecarShape(t *testing.T) {
	const id = "role-sidecar-shape"
	const path = "roles/app/meta/saltbox_role.yml"
	base := "schema: 1\ninstances:\n  single: \"app\"\npaths:\n  folder: \"{name}\"\nsidecars:\n"
	for _, tc := range []struct{ name, sidecars, span, message string }{
		{"location", "  postgres:\n    location: \"{appdata}/{folder}/db\"\n", "\"{appdata}/{folder}/db\"", "sets location outside"},
		{"folder", "  postgres:\n    folder: \"{parent.name}\"\n", "\"{parent.name}\"", "sets folder outside"},
		{"role id differs", "  db:\n    role: \"postgres\"\n    location: \"{parent.location}/postgres\"\n", "\"{parent.location}/postgres\"", "\"{parent.location}/db\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := base + tc.sidecars
			ds := Analyze(ansibleProject(t, "saltbox", map[string]string{path: data}), dockerRules(id))
			if len(ds) != 1 || data[ds[0].Span.Start:ds[0].Span.End] != tc.span || !strings.Contains(ds[0].Message, tc.message) {
				t.Fatalf("diagnostics=%+v", ds)
			}
		})
	}
	for _, sidecars := range []string{
		"  postgres: {}\n",
		"  postgres:\n    folder: \"{parent.folder}/postgres\"\n    location: \"{parent.location}/postgres\"\n",
		"  postgres:\n    location: \"{appdata}/{folder}/db\"\n    shape: \"existing\"\n",
		"  nginx:\n    data: false\n",
	} {
		if ds := Analyze(ansibleProject(t, "saltbox", map[string]string{path: base + sidecars}), dockerRules(id)); len(ds) > 0 {
			t.Errorf("%q: unexpected %+v", sidecars, ds)
		}
	}
}
