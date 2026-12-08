package lint

import (
	"slices"
	"strings"
	"testing"
)

func TestRoleMetadataClassification(t *testing.T) {
	for _, tc := range []struct {
		path       string
		kind       Kind
		role, base string
	}{
		{"roles/plex/meta/saltbox_role.yml", RoleMetadata, "plex", "roles/plex"},
		{"resources/roles/plex/meta/saltbox_role.yml", RoleMetadata, "plex", "resources/roles/plex"},
		{"roles_retired/plex.yml", RetiredRole, "", ""},
		{"roles/plex/meta/main.yml", Generic, "plex", "roles/plex"},
		{"roles/plex/meta/nested/saltbox_role.yml", Generic, "plex", "roles/plex"},
		{"roles_retired/plex.yaml", Generic, "", ""},
		{"roles_retired/nested/plex.yml", Generic, "", ""},
	} {
		kind, role, base := classify(tc.path)
		if kind != tc.kind || role != tc.role || base != tc.base {
			t.Errorf("classify(%s)=%s,%s,%s want %s,%s,%s", tc.path, kind, role, base, tc.kind, tc.role, tc.base)
		}
		if want := tc.kind != Generic; variableDeclarationPath(tc.path) != want || roleMetadataPath(tc.path) != want {
			t.Errorf("%s: metadata path=%v declaration path=%v want %v", tc.path, roleMetadataPath(tc.path), variableDeclarationPath(tc.path), want)
		}
	}
}

func parsedMeta(t *testing.T, path, data string) *roleMeta {
	t.Helper()
	s, ds := Parse(path, []byte(data))
	if len(ds) > 0 {
		t.Fatalf("parse %s: %+v", path, ds)
	}
	m := parseRoleMeta(s)
	if m == nil {
		t.Fatalf("%s: no metadata", path)
	}
	return m
}

func ownedNames(m *roleMeta) []string {
	var names []string
	for _, key := range m.ownedKeys() {
		names = append(names, key.name)
	}
	return names
}

func TestRoleMetadataOwnedKeys(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		want       []string
	}{
		{"multi with paths", "schema: 1\ninstances:\n  multi: [\"immich\"]\npaths:\n  folder: \"{name}\"\n", []string{"immich_instances", "immich_role_paths_folder", "immich_role_paths_location"}},
		{"single without paths", "schema: 1\ninstances:\n  single: \"immich\"\n", []string{"immich_name"}},
		{"shared paths", "schema: 1\ninstances:\n  single: \"immich\"\npaths:\n  shared_with: \"other\"\n", []string{"immich_name", "immich_role_paths_folder", "immich_role_paths_location"}},
		{"standard sidecar", "schema: 1\ninstances:\n  multi: []\nsidecars:\n  redis: {}\n", []string{"immich_instances", "immich_role_redis_name", "immich_role_redis_paths_folder", "immich_role_redis_paths_location"}},
		{"existing sidecar with location only", "schema: 1\ninstances:\n  multi: []\nsidecars:\n  postgres:\n    location: \"{appdata}/x\"\n    shape: \"existing\"\n", []string{"immich_instances", "immich_role_postgres_name", "immich_role_postgres_paths_location"}},
		{"sidecar without data", "schema: 1\ninstances:\n  multi: []\nsidecars:\n  redis:\n    data: false\n", []string{"immich_instances", "immich_role_redis_name"}},
		{"renamed", "schema: 1\ninstances:\n  multi: []\nrenamed_from:\n  immich_role_paths_folder:\n    - {name: \"immich_paths_folder\"}\n    - {name: \"immich_paths_location\", instance: \"immich\"}\n", []string{"immich_instances", "immich_paths_folder", "immich_paths_location"}},
		{"unsupported version", "schema: 2\ninstances:\n  multi: []\n", nil},
		{"quoted version", "schema: \"1\"\ninstances:\n  multi: []\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := parsedMeta(t, "roles/immich/meta/saltbox_role.yml", tc.data)
			if got := ownedNames(m); !slices.Equal(got, tc.want) {
				t.Errorf("owned=%v want %v", got, tc.want)
			}
		})
	}
	retired := parsedMeta(t, "roles_retired/immich.yml", "schema: 1\ninstances:\n  multi: []\nretired: \"2026-12-01\"\n")
	if retired.role != "immich" || !retired.retired || len(retired.ownedKeys()) != 0 {
		t.Errorf("retired metadata=%+v owned=%v", retired, ownedNames(retired))
	}
	renamed := parsedMeta(t, "roles/immich/meta/saltbox_role.yml", "schema: 1\ninstances:\n  multi: []\nrenamed_from:\n  immich_role_paths_folder:\n    - {name: \"immich_paths_location\", instance: \"immich\"}\n")
	if len(renamed.renamed) != 1 || renamed.renamed[0].instance != "immich" || renamed.renamed[0].key != "immich_role_paths_folder" {
		t.Errorf("renamed=%+v", renamed.renamed)
	}
}

func TestRoleCatalogLookupOrder(t *testing.T) {
	meta := func(path string, external bool) *roleMeta {
		data := "schema: 1\ninstances:\n  single: \"x\"\n"
		if path == "roles_retired/plex.yml" {
			data += "retired: \"2026-01-01\"\n"
		}
		m := parsedMeta(t, path, data)
		m.external = external
		return m
	}
	sandboxLive := meta("roles/plex/meta/saltbox_role.yml", false)
	saltboxLive := meta("roles/plex/meta/saltbox_role.yml", true)
	saltboxResources := meta("resources/roles/plex/meta/saltbox_role.yml", true)
	sandboxRetired := meta("roles_retired/plex.yml", false)
	saltboxRetired := meta("roles_retired/plex.yml", true)
	all := []*roleMeta{saltboxRetired, sandboxRetired, saltboxResources, saltboxLive, sandboxLive}
	for _, want := range []*roleMeta{sandboxLive, saltboxLive, saltboxResources, sandboxRetired, saltboxRetired} {
		c := newRoleCatalog(slices.Clone(all))
		if got := c.lookup("plex"); got != want {
			t.Fatalf("lookup=%s external=%v want %s external=%v", got.source.Path, got.external, want.source.Path, want.external)
		}
		all = slices.DeleteFunc(all, func(m *roleMeta) bool { return m == want })
	}
	c := newRoleCatalog([]*roleMeta{saltboxLive, sandboxLive})
	if owners := c.owned["plex_name"]; len(owners) != 1 || owners[0].meta != sandboxLive {
		t.Errorf("shadowed Saltbox role still owns keys: %+v", owners)
	}
	if c.lookup("missing") != nil {
		t.Error("unknown role resolved")
	}
}

func TestRoleMetadataOwnedKeysRule(t *testing.T) {
	const id = "role-metadata-owned-keys"
	metadata := "schema: 1\ninstances:\n  multi: [\"immich\"]\npaths:\n  folder: \"{name}\"\nsidecars:\n  postgres:\n    location: \"{appdata}/{folder}/postgres\"\n    shape: \"existing\"\nrenamed_from:\n  immich_role_paths_location:\n    - {name: \"immich_paths_location\"}\n"
	for _, tc := range []struct{ name, path, data, key, message string }{
		{"instances in defaults", "roles/immich/defaults/main.yml", "immich_instances: [\"immich\"]\n", "immich_instances", "is defined by roles/immich/meta/saltbox_role.yml"},
		{"paths in role vars", "roles/immich/vars/main.yml", "immich_role_paths_location: /opt/immich\n", "immich_role_paths_location", "is defined by"},
		{"sidecar in group_vars", "group_vars/all.yml", "immich_role_postgres_paths_location: x\n", "immich_role_postgres_paths_location", "is defined by"},
		{"sidecar name in another role", "roles/other/defaults/main.yml", "immich_role_postgres_name: x\n", "immich_role_postgres_name", "is defined by"},
		{"old name", "inventories/prod/group_vars/all.yml", "immich_paths_location: x\n", "immich_paths_location", "old name listed in renamed_from"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := Analyze(ansibleProject(t, "saltbox", map[string]string{"roles/immich/meta/saltbox_role.yml": metadata, tc.path: tc.data}), dockerRules(id))
			if len(ds) != 1 || ds[0].Path != tc.path || tc.data[ds[0].Span.Start:ds[0].Span.End] != tc.key || !strings.Contains(ds[0].Message, tc.message) {
				t.Fatalf("diagnostics=%+v", ds)
			}
			if len(ds[0].Related) != 1 || ds[0].Related[0].Path != "roles/immich/meta/saltbox_role.yml" {
				t.Errorf("related=%+v", ds[0].Related)
			}
		})
	}
	for _, tc := range []struct{ name, path, data string }{
		{"derived key", "roles/immich/defaults/main.yml", "immich_role_paths_folders_list: []\n"},
		{"existing sidecar folder not owned", "roles/immich/defaults/main.yml", "immich_role_postgres_paths_folder: x\n"},
		{"user override", "localhost.yml", "immich_role_paths_location: /mnt/immich\n"},
		{"host override", "host_vars/localhost/main.yml", "immich_instances: [a, b]\n"},
		{"task vars", "roles/immich/tasks/main.yml", "- debug: {msg: x}\n  vars: {immich_role_paths_location: x}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if ds := Analyze(ansibleProject(t, "saltbox", map[string]string{"roles/immich/meta/saltbox_role.yml": metadata, tc.path: tc.data}), dockerRules(id)); len(ds) > 0 {
				t.Fatalf("unexpected %+v", ds)
			}
		})
	}
	unknown := "schema: 2\ninstances:\n  multi: [\"immich\"]\n"
	if ds := Analyze(ansibleProject(t, "saltbox", map[string]string{"roles/immich/meta/saltbox_role.yml": unknown, "roles/immich/defaults/main.yml": "immich_instances: []\n"}), dockerRules(id)); len(ds) > 0 {
		t.Errorf("unsupported schema version owns keys: %+v", ds)
	}
}
