package lint

import (
	"os"
	"strings"
	"testing"
)

const metadataSchemaPath = "schema/saltbox_role.v1.schema.json"

func metadataSchemaFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/role-metadata/saltbox_role.v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func metadataProject(t *testing.T, files map[string]string) *Project {
	t.Helper()
	p := ansibleProject(t, "saltbox", files)
	p.roleSchemas = map[string][]byte{metadataSchemaPath: metadataSchemaFixture(t)}
	return p
}

const (
	validImmich   = "schema: 1\ninstances:\n  multi: [\"immich\"]\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\nsidecars:\n  postgres:\n    name: \"{parent.name}-postgres\"\n    folder: \"{parent.name}\"\n    location: \"{appdata}/{folder}/postgres\"\n    shape: \"existing\"\n  redis:\n    data: false\n"
	validPostgres = "schema: 1\ninstances:\n  multi: [\"postgres\"]\npaths:\n  folder: \"{name}\"\n"
	validRedis    = "schema: 1\ninstances:\n  single: \"redis\"\n"
	immichPath    = "roles/immich/meta/saltbox_role.yml"
)

func metadataFindings(t *testing.T, p *Project) []Diagnostic {
	t.Helper()
	ds := Analyze(p, dockerRules("role-metadata-schema"))
	for _, d := range ds {
		if d.RuleID != "role-metadata-schema" || d.Expected == "" {
			t.Errorf("unhelpful diagnostic %+v", d)
		}
	}
	return ds
}

func TestRoleMetadataSchemaValid(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
	}{
		{"sidecars", map[string]string{immichPath: validImmich}},
		{"shared paths", map[string]string{"roles/plex_extra/meta/saltbox_role.yml": "schema: 1\ninstances:\n  single: \"plex_extra\"\npaths:\n  shared_with: \"plex\"\n", "roles/plex/meta/saltbox_role.yml": "schema: 1\ninstances:\n  single: \"plex\"\npaths: {}\n"}},
		{"standard sidecar", map[string]string{immichPath: "schema: 1\ninstances:\n  multi: []\npaths: {}\nsidecars:\n  redis:\n    location: \"{parent.location}/{folder}\"\n"}},
		{"sidecar of a retired role", map[string]string{immichPath: "schema: 1\ninstances:\n  multi: []\nsidecars:\n  redis: {}\n", "roles_retired/redis.yml": "schema: 1\ninstances:\n  single: \"redis\"\nretired: \"2026-11-30\"\n"}},
		{"renamed owned and derived keys", map[string]string{immichPath: "schema: 1\ninstances:\n  multi: []\npaths: {}\nrenamed_from:\n  immich_role_paths_location:\n    - {name: \"immich_paths_location\"}\n  immich_role_paths_config_location:\n    - {name: \"immich_paths_config_location\", instance: \"immich\"}\n", "roles/immich/defaults/main.yml": "immich_role_paths_config_location: x\n"}},
		{"retired", map[string]string{"roles_retired/gone.yml": "schema: 1\ninstances:\n  single: \"gone\"\nretired: \"2026-11-30\"\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"roles/postgres/meta/saltbox_role.yml": validPostgres, "roles/redis/meta/saltbox_role.yml": validRedis}
			for name, data := range tc.files {
				files[name] = data
			}
			if tc.name == "sidecar of a retired role" {
				delete(files, "roles/redis/meta/saltbox_role.yml")
			}
			if ds := metadataFindings(t, metadataProject(t, files)); len(ds) > 0 {
				t.Fatalf("unexpected %+v", ds)
			}
		})
	}
}

func TestRoleMetadataSchemaInvalid(t *testing.T) {
	base := "schema: 1\ninstances:\n  multi: [\"immich\"]\n"
	for _, tc := range []struct {
		name, path, data, want, span string
		extra                        map[string]string
	}{
		{"unsupported version", immichPath, "schema: 2\ninstances:\n  multi: []\n", "unsupported role metadata schema", "2", nil},
		{"quoted version", immichPath, "schema: \"1\"\ninstances:\n  multi: []\n", "unsupported role metadata schema", "\"1\"", nil},
		{"unknown field", immichPath, base + "extra: \"x\"\n", "additional", "extra", nil},
		{"both instance models", immichPath, "schema: 1\ninstances:\n  multi: []\n  single: \"x\"\n", "maxProperties", "", nil},
		{"bad instance name", immichPath, "schema: 1\ninstances:\n  single: \"-x\"\n", "does not match pattern", "\"-x\"", nil},
		{"plain string", immichPath, "schema: 1\ninstances:\n  single: immich\n", "double-quoted", "immich", nil},
		{"single-quoted string", immichPath, "schema: 1\ninstances:\n  single: 'immich'\n", "double-quoted", "'immich'", nil},
		{"anchor", immichPath, "schema: 1\ninstances: &i\n  single: \"immich\"\n", "anchors", "", nil},
		{"tag", immichPath, "schema: 1\ninstances:\n  single: !!str \"immich\"\n", "tags", "", nil},
		{"absolute folder", immichPath, base + "paths:\n  folder: \"/abs\"\n", "folder must be relative", "\"/abs\"", nil},
		{"location without root", immichPath, base + "paths:\n  location: \"{name}/x\"\n", "a location must be", "\"{name}/x\"", nil},
		{"bare appdata location", immichPath, base + "paths:\n  location: \"{appdata}\"\n", "a location must be", "\"{appdata}\"", nil},
		{"appdata later", immichPath, base + "paths:\n  location: \"{appdata}/{appdata}\"\n", "can only start a location", "", nil},
		{"parent outside sidecar", immichPath, base + "paths:\n  folder: \"{parent.name}\"\n", "only allowed in sidecars", "\"{parent.name}\"", nil},
		{"folder placeholder", immichPath, base + "paths:\n  folder: \"{appdata}\"\n", "a folder uses only", "", nil},
		{"existing sidecar without folder", immichPath, base + "sidecars:\n  postgres:\n    location: \"{appdata}/{folder}\"\n    shape: \"existing\"\n", "{folder} needs a declared folder", "", nil},
		{"sidecar name placeholder", immichPath, base + "sidecars:\n  postgres:\n    name: \"{name}-x\"\n", "a sidecar name uses only", "\"{name}-x\"", nil},
		{"empty component", immichPath, base + "paths:\n  folder: \"{name}//x\"\n", "empty, . or ..", "", nil},
		{"dot-dot component", immichPath, base + "paths:\n  location: \"{appdata}/../x\"\n", "empty, . or ..", "", nil},
		{"shared with unknown", immichPath, base + "paths:\n  shared_with: \"nope\"\n", "has no metadata", "\"nope\"", nil},
		{"shared with multi", immichPath, base + "paths:\n  shared_with: \"postgres\"\n", "must be single-instance", "\"postgres\"", nil},
		{"unknown sidecar role", immichPath, base + "sidecars:\n  db:\n    role: \"nope\"\n", "sidecar role \"nope\" has no metadata", "\"nope\"", nil},
		{"unknown sidecar id", immichPath, base + "sidecars:\n  nope: {}\n", "sidecar role \"nope\" has no metadata", "nope", nil},
		{"renamed foreign key", immichPath, base + "renamed_from:\n  other_role_x:\n    - {name: \"other_x\"}\n", "does not start with", "other_role_x", nil},
		{"renamed unknown key", immichPath, base + "renamed_from:\n  immich_role_x:\n    - {name: \"immich_x\"}\n", "neither owned", "immich_role_x", nil},
		{"retired without date", "roles_retired/gone.yml", "schema: 1\ninstances:\n  single: \"gone\"\n", "needs retired", "", nil},
		{"retired in live role", immichPath, base + "retired: \"2026-01-01\"\n", "only allowed in roles_retired", "\"2026-01-01\"", nil},
		{"live and retired", "roles_retired/immich.yml", "schema: 1\ninstances:\n  single: \"immich\"\nretired: \"2026-01-01\"\n", "both live and retired", "", map[string]string{immichPath: base}},
		{"renamed bare string", immichPath, base + "renamed_from:\n  immich_role_x:\n    - \"immich_x\"\n", "want object", "\"immich_x\"", nil},
		{"renamed empty mapping", immichPath, base + "renamed_from:\n  immich_role_x:\n    - {}\n", "missing property 'name'", "{}", nil},
		{"empty renamed_from", immichPath, base + "renamed_from: {}\n", "minProperties", "{}", nil},
		{"empty sidecars", immichPath, base + "sidecars: {}\n", "minProperties", "{}", nil},
		{"repeated multi names", immichPath, "schema: 1\ninstances:\n  multi: [\"a\", \"a\"]\n", "items at 0 and 1 are equal", "", nil},
		{"data true", immichPath, base + "sidecars:\n  postgres:\n    data: true\n", "value must be false", "true", nil},
		{"float schema", immichPath, "schema: 1.0\ninstances:\n  single: \"immich\"\n", "unsupported role metadata schema", "1.0", nil},
		{"boolean schema", immichPath, "schema: true\ninstances:\n  single: \"immich\"\n", "unsupported role metadata schema", "true", nil},
		{"bad retired date", "roles_retired/gone.yml", "schema: 1\ninstances:\n  single: \"gone\"\nretired: \"2026-13-01\"\n", "does not match pattern", "\"2026-13-01\"", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"roles/postgres/meta/saltbox_role.yml": validPostgres, tc.path: tc.data}
			for name, data := range tc.extra {
				files[name] = data
			}
			ds := metadataFindings(t, metadataProject(t, files))
			found := false
			for _, d := range ds {
				if d.Path == tc.path && strings.Contains(d.Message, tc.want) && (tc.span == "" || tc.data[d.Span.Start:d.Span.End] == tc.span) {
					found = true
				}
			}
			if !found {
				t.Fatalf("want %q at %q in %+v", tc.want, tc.span, ds)
			}
		})
	}
}

func TestRoleMetadataSchemaSources(t *testing.T) {
	files := map[string]string{immichPath: "schema: 1\ninstances:\n  single: \"immich\"\n"}
	p := ansibleProject(t, "saltbox", files)
	if ds := metadataFindings(t, p); len(ds) != 1 || !strings.Contains(ds[0].Message, "has no schema file schema/saltbox_role.v1.schema.json") {
		t.Fatalf("missing schema: %+v", ds)
	}
	p.roleSchemas = map[string][]byte{metadataSchemaPath: []byte("{\"$ref\": \"file:///etc/passwd\"}")}
	if ds := metadataFindings(t, p); len(ds) != 1 || !strings.Contains(ds[0].Message, "does not compile") {
		t.Fatalf("external reference: %+v", ds)
	}
	// Sandbox without a Saltbox checkout skips what needs Saltbox, but
	// still checks the file's own representation.
	p = ansibleProject(t, "sandbox", map[string]string{immichPath: "schema: 1\ninstances:\n  single: immich\nsidecars:\n  nope: {}\n"})
	if ds := metadataFindings(t, p); len(ds) != 1 || !strings.Contains(ds[0].Message, "double-quoted") {
		t.Fatalf("Sandbox without Saltbox: %+v", ds)
	}
	p.saltbox = &externalSaltbox{files: map[string][]byte{metadataSchemaPath: metadataSchemaFixture(t)}}
	ds := metadataFindings(t, p)
	messages := ""
	for _, d := range ds {
		messages += d.Message + "\n"
	}
	if len(ds) != 2 || !strings.Contains(messages, "double-quoted") || !strings.Contains(messages, "sidecar role \"nope\" has no metadata") {
		t.Fatalf("Sandbox with Saltbox: %+v", ds)
	}
}

func TestRoleRenamedReference(t *testing.T) {
	const id = "role-renamed-reference"
	metadata := map[string]string{
		"roles/whisparr/meta/saltbox_role.yml":   "schema: 1\ninstances:\n  multi: [\"whisparr\"]\npaths: {}\nrenamed_from:\n  whisparr_role_paths_location:\n    - {name: \"whisparr_paths_location\", instance: \"whisparr\"}\n",
		"roles/rocketchat/meta/saltbox_role.yml": "schema: 1\ninstances:\n  single: \"rocketchat\"\nrenamed_from:\n  rocketchat_role_mongodb_docker_image:\n    - {name: \"rocketchat_mongodb_role_docker_image\"}\n",
	}
	project := func(path, data string) *Project {
		files := map[string]string{path: data}
		for name, text := range metadata {
			files[name] = text
		}
		return ansibleProject(t, "saltbox", files)
	}
	for _, tc := range []struct{ name, path, data, span, message string }{
		{"task read", "roles/other/tasks/main.yml", "- debug:\n    msg: \"{{ whisparr_paths_location }}\"\n", "whisparr_paths_location", "reads old name"},
		{"template read", "roles/other/templates/config.j2", "path={{ whisparr_paths_location }}\n", "whisparr_paths_location", "reads old name"},
		{"defaults read", "roles/other/defaults/main.yml", "other_role_x: \"{{ rocketchat_mongodb_role_docker_image }}\"\n", "rocketchat_mongodb_role_docker_image", "renamed to \"rocketchat_role_mongodb_docker_image\""},
		{"role-level lookup", "roles/other/tasks/main.yml", "- debug:\n    msg: \"{{ lookup('role_var', '_docker_image', role='rocketchat_mongodb') }}\"\n", "lookup('role_var', '_docker_image', role='rocketchat_mongodb')", "looks up old name"},
		{"task vars", "roles/other/tasks/main.yml", "- include_role: {name: whisparr}\n  vars:\n    whisparr_paths_location: /x\n", "whisparr_paths_location", "sets old name"},
		{"set_fact", "roles/other/tasks/main.yml", "- set_fact:\n    whisparr_paths_location: /x\n", "whisparr_paths_location", "sets old name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := Analyze(project(tc.path, tc.data), dockerRules(id))
			if len(ds) != 1 || ds[0].Path != tc.path || tc.data[ds[0].Span.Start:ds[0].Span.End] != tc.span || !strings.Contains(ds[0].Message, tc.message) || len(ds[0].Related) != 1 {
				t.Fatalf("diagnostics=%+v", ds)
			}
		})
	}
	for _, tc := range []struct{ name, path, data string }{
		{"new name", "roles/other/tasks/main.yml", "- debug:\n    msg: \"{{ whisparr_role_paths_location }}\"\n"},
		{"instance alias lookup", "roles/whisparr/tasks/main.yml", "- debug:\n    msg: \"{{ lookup('role_var', '_paths_location', role='whisparr') }}\"\n"},
		{"literal text", "roles/other/tasks/main.yml", "- debug:\n    msg: whisparr_paths_location\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if ds := Analyze(project(tc.path, tc.data), dockerRules(id)); len(ds) > 0 {
				t.Fatalf("unexpected %+v", ds)
			}
		})
	}
}
