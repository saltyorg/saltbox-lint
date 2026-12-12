package lint

import (
	"fmt"
	"os"
	"slices"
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
	validImmich   = "schema: 1\ninstances:\n  multi: [\"immich\"]\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n"
	validPostgres = "schema: 1\ninstances:\n  multi: [\"postgres\"]\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n"
	validPlex     = "schema: 1\ninstances:\n  single: \"plex\"\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n"
	immichPath    = "roles/immich/meta/saltbox_role.yml"
)

// The complete example files of Saltbox's schema/saltbox_role.v1.md at
// ad1921cc, byte for byte.
const (
	specExample       = "---\nschema: 1\ninstances:\n  multi: [\"immich\"]\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n"
	specLumenLive     = "# Before: roles/lumen/meta/saltbox_role.yml\n---\nschema: 1\ninstances:\n  multi:\n    - \"lumen\"\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n"
	specLumenRetired  = "# After: roles_retired/lumen.yml, and roles/lumen/ is deleted\n---\nschema: 1\nretired: \"2027-03-01\"\ninstances:\n  multi:\n    - \"lumen\"\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n"
	specRenamedSuffix = "renamed_from:\n  whisparr_role_paths_folder:\n    - {name: \"whisparr_paths_folder\"}\n"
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
		{"paths", map[string]string{immichPath: validImmich}},
		{"semantics page example", map[string]string{immichPath: specExample}},
		{"semantics page live role", map[string]string{"roles/lumen/meta/saltbox_role.yml": specLumenLive}},
		{"semantics page retired role", map[string]string{"roles_retired/lumen.yml": specLumenRetired}},
		// The rename example of the semantics page, in the file Saltbox
		// gives it: whisparr's old folder key renames, though whisparr is
		// also an instance, because nothing reads it per instance.
		{"semantics page rename", map[string]string{"roles/whisparr/meta/saltbox_role.yml": strings.Replace(specExample, "immich", "whisparr", 1) + specRenamedSuffix}},
		{"name and folder in a location", map[string]string{immichPath: "schema: 1\ninstances:\n  multi: [\"immich\"]\npaths:\n  folder: \"{name}-data\"\n  location: \"{appdata}/{name}/{folder}\"\n"}},
		{"literal location", map[string]string{immichPath: "schema: 1\ninstances:\n  single: \"immich\"\npaths:\n  folder: \"immich\"\n  location: \"{appdata}/media/immich\"\n"}},
		{"shared paths", map[string]string{"roles/plex_extra/meta/saltbox_role.yml": "schema: 1\ninstances:\n  single: \"plex_extra\"\npaths:\n  shared_with: \"plex\"\n", "roles/plex/meta/saltbox_role.yml": validPlex}},
		// The invented roles of Saltbox's schema/conformance/roles/
		// shared-with-moved.yml (98267b2f), each file as the case writes it.
		{"conformance shared-with-moved", map[string]string{
			"roles/quill/meta/saltbox_role.yml":         "schema: 1\ninstances:\n  single: \"quill\"\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n",
			"roles/quill_sync/meta/saltbox_role.yml":    "schema: 1\ninstances:\n  single: \"quill-sync\"\npaths:\n  shared_with: \"quill\"\n",
			"roles/ledger/meta/saltbox_role.yml":        "schema: 1\ninstances:\n  single: \"ledger\"\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n",
			"roles/ledger_import/meta/saltbox_role.yml": "schema: 1\ninstances:\n  single: \"ledger-import\"\npaths:\n  shared_with: \"ledger\"\n",
		}},
		{"instance name with a dot", map[string]string{immichPath: "schema: 1\ninstances:\n  multi: [\"immich.v2\"]\n"}},
		{"renamed owned and derived keys", map[string]string{immichPath: validImmich + "renamed_from:\n  immich_role_paths_location:\n    - {name: \"immich_paths_location_legacy\"}\n  immich_role_paths_config_location:\n    - {name: \"immich_paths_config_location\"}\n", "roles/immich/defaults/main.yml": "immich_role_paths_config_location: x\n"}},
		{"retired", map[string]string{"roles_retired/gone.yml": "schema: 1\ninstances:\n  single: \"gone\"\nretired: \"2026-11-30\"\n"}},
		// One document, with an end marker, comments after it and a second
		// end marker, which sb passes over.
		{"end markers", map[string]string{immichPath: specExample + "...\n# done\n...\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"roles/postgres/meta/saltbox_role.yml": validPostgres}
			for name, data := range tc.files {
				files[name] = data
			}
			if ds := metadataFindings(t, metadataProject(t, files)); len(ds) > 0 {
				t.Fatalf("unexpected %+v", ds)
			}
		})
	}
}

func TestRoleMetadataSchemaInvalid(t *testing.T) {
	base := "schema: 1\ninstances:\n  multi: [\"immich\"]\n"
	paths := func(folder, location string) string {
		return base + "paths:\n  folder: \"" + folder + "\"\n  location: \"" + location + "\"\n"
	}
	for _, tc := range []struct {
		name, path, data, want, span string
		extra                        map[string]string
	}{
		{"unsupported version", immichPath, "schema: 2\ninstances:\n  multi: []\n", "unsupported role metadata schema", "2", nil},
		{"quoted version", immichPath, "schema: \"1\"\ninstances:\n  multi: []\n", "unsupported role metadata schema", "\"1\"", nil},
		{"unknown field", immichPath, base + "extra: \"x\"\n", "additional", "extra", nil},
		{"both instance models", immichPath, "schema: 1\ninstances:\n  multi: []\n  single: \"x\"\n", "maxProperties", "", nil},
		{"bad instance name", immichPath, "schema: 1\ninstances:\n  single: \"-x\"\n", "does not match pattern", "\"-x\"", nil},
		// Saltbox 30b2cc8f: two characters at least, as Docker requires.
		{"one-character instance name", immichPath, "schema: 1\ninstances:\n  single: \"a\"\n", "does not match pattern", "\"a\"", nil},
		{"plain string", immichPath, "schema: 1\ninstances:\n  single: immich\n", "double-quoted", "immich", nil},
		{"single-quoted string", immichPath, "schema: 1\ninstances:\n  single: 'immich'\n", "double-quoted", "'immich'", nil},
		{"anchor", immichPath, "schema: 1\ninstances: &i\n  single: \"immich\"\n", "anchors", "", nil},
		{"tag", immichPath, "schema: 1\ninstances:\n  single: !!str \"immich\"\n", "tags", "", nil},
		{"absolute folder", immichPath, paths("/abs", "{appdata}/x"), "folder must be relative", "\"/abs\"", nil},
		{"location without root", immichPath, paths("{name}", "{name}/x"), "a location must start with {appdata}/", "\"{name}/x\"", nil},
		{"location under its folder", immichPath, paths("{name}", "{folder}/x"), "a location must start with {appdata}/", "\"{folder}/x\"", nil},
		{"absolute location", immichPath, paths("{name}", "/opt/{folder}"), "a location must start with {appdata}/", "\"/opt/{folder}\"", nil},
		{"bare appdata location", immichPath, paths("{name}", "{appdata}"), "a location must start with {appdata}/", "\"{appdata}\"", nil},
		{"appdata later", immichPath, paths("{name}", "{appdata}/{appdata}"), "can only start a location", "\"{appdata}/{appdata}\"", nil},
		{"appdata in a folder", immichPath, paths("{appdata}", "{appdata}/x"), "a folder uses only {name}, not {appdata}", "\"{appdata}\"", nil},
		{"folder in a folder", immichPath, paths("{folder}/x", "{appdata}/x"), "a folder uses only {name}, not {folder}", "\"{folder}/x\"", nil},
		{"folder placeholder without a folder", immichPath, base + "paths:\n  location: \"{appdata}/{folder}\"\n", "{folder} in a location needs a folder in the same paths", "\"{appdata}/{folder}\"", nil},
		{"empty component", immichPath, paths("{name}//x", "{appdata}/x"), "empty, . or ..", "\"{name}//x\"", nil},
		{"dot-dot component", immichPath, paths("{name}", "{appdata}/../x"), "empty, . or ..", "\"{appdata}/../x\"", nil},
		{"shared with unknown", immichPath, base + "paths:\n  shared_with: \"nope\"\n", "has no metadata", "\"nope\"", nil},
		{"shared with multi", immichPath, base + "paths:\n  shared_with: \"postgres\"\n", "must be single-instance", "\"postgres\"", nil},
		{"renamed foreign key", immichPath, base + "renamed_from:\n  other_role_x:\n    - {name: \"other_x\"}\n", "does not start with", "other_role_x", nil},
		{"renamed unknown key", immichPath, base + "renamed_from:\n  immich_role_x:\n    - {name: \"immich_x\"}\n", "neither owned", "immich_role_x", nil},
		{"retired without date", "roles_retired/gone.yml", "schema: 1\ninstances:\n  single: \"gone\"\n", "needs retired", "", nil},
		{"retired in live role", immichPath, base + "retired: \"2026-01-01\"\n", "only allowed in roles_retired", "\"2026-01-01\"", nil},
		{"live and retired", "roles_retired/immich.yml", "schema: 1\ninstances:\n  single: \"immich\"\nretired: \"2026-01-01\"\n", "both live and retired", "", map[string]string{immichPath: base}},
		// sb's two rules for one file (sb-rust d42a0aa9 metadata.rs), at the
		// later old name, in sb's words.
		{"old name under two keys", immichPath, validImmich + "renamed_from:\n  immich_role_paths_folder:\n    - {name: \"immich_old\"}\n  immich_role_paths_location:\n    - {name: \"immich_x\"}\n    - {name: \"immich_old\"}\n", "`renamed_from.immich_role_paths_location` lists `immich_old`, which `renamed_from.immich_role_paths_folder` lists too", "\"immich_old\"", nil},
		{"old name that is a renamed_from key", immichPath, validImmich + "renamed_from:\n  immich_role_paths_folder:\n    - {name: \"immich_role_paths_location\"}\n  immich_role_paths_location:\n    - {name: \"immich_x\"}\n", "`renamed_from.immich_role_paths_folder` lists `immich_role_paths_location`, which is also a key of `renamed_from`", "\"immich_role_paths_location\"", nil},
		{"old name the role owns", immichPath, validImmich + "renamed_from:\n  immich_role_paths_folder:\n    - {name: \"immich_instances\"}\n", "`renamed_from.immich_role_paths_folder` lists `immich_instances`, which this role's metadata owns", "\"immich_instances\"", nil},
		{"renamed bare string", immichPath, base + "renamed_from:\n  immich_role_x:\n    - \"immich_x\"\n", "want object", "\"immich_x\"", nil},
		{"renamed empty mapping", immichPath, base + "renamed_from:\n  immich_role_x:\n    - {}\n", "missing property 'name'", "{}", nil},
		{"empty renamed_from", immichPath, base + "renamed_from: {}\n", "minProperties", "{}", nil},
		{"repeated multi names", immichPath, "schema: 1\ninstances:\n  multi: [\"a\", \"a\"]\n", "items at 0 and 1 are equal", "", nil},
		{"float schema", immichPath, "schema: 1.0\ninstances:\n  single: \"immich\"\n", "unsupported role metadata schema", "1.0", nil},
		{"boolean schema", immichPath, "schema: true\ninstances:\n  single: \"immich\"\n", "unsupported role metadata schema", "true", nil},
		{"bad retired date", "roles_retired/gone.yml", "schema: 1\ninstances:\n  single: \"gone\"\nretired: \"2026-13-01\"\n", "does not match pattern", "\"2026-13-01\"", nil},
		// sb reads the file as one document (announcements-role's ANN-C050).
		{"an empty second document", immichPath, validImmich + "---\n", "must be one YAML document; sb refuses a second document", "---", nil},
		{"a second document", immichPath, validImmich + "---\n" + validImmich, "must be one YAML document; sb refuses a second document", "---", nil},
		{"a document after the end marker", "roles_retired/gone.yml", "schema: 1\ninstances:\n  single: \"gone\"\nretired: \"2026-11-30\"\n...\n---\n", "must be one YAML document; sb refuses a second document", "---", nil},
		{"an end marker before the document", immichPath, "...\n" + validImmich, "must be one YAML document; sb refuses a document end marker (`...`) with no document before it", "...", nil},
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

// Forms schema 1 dropped, and paths without both folder and location, are
// each reported once, by the schema, with a hint that names the change.
func TestRoleMetadataSchemaRemovedForms(t *testing.T) {
	base := "schema: 1\ninstances:\n  multi: [\"immich\"]\n"
	valid := base + "paths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n"
	type finding struct{ message, span, hint string }
	for _, tc := range []struct {
		name, data string
		want       []finding
	}{
		{"sidecars", valid + "sidecars:\n  postgres:\n    name: \"{parent.name}-postgres\"\n    folder: \"{parent.name}\"\n    location: \"{appdata}/{folder}/postgres\"\n", []finding{
			{"at /: additional properties 'sidecars' not allowed", "sidecars", "Keep an included role's keys"},
		}},
		{"parent placeholder in a folder", base + "paths:\n  folder: \"{parent.name}\"\n  location: \"{appdata}/{folder}\"\n", []finding{
			{"at /paths/folder: '{parent.name}' does not match pattern", "\"{parent.name}\"", "{parent.*} placeholders were removed"},
		}},
		{"parent placeholder in a location", base + "paths:\n  folder: \"{name}\"\n  location: \"{parent.location}/x\"\n", []finding{
			{"at /paths/location: '{parent.location}/x' does not match pattern", "\"{parent.location}/x\"", "{parent.*} placeholders were removed"},
		}},
		{"renamed_from instance", valid + "renamed_from:\n  immich_role_paths_location:\n    - {name: \"immich_paths_location\", instance: \"immich\"}\n", []finding{
			{"at /renamed_from/immich_role_paths_location/0: additional properties 'instance' not allowed", "instance", "instance form was removed"},
		}},
		{"paths without location", base + "paths:\n  folder: \"{name}\"\n", []finding{
			{"at /paths: missing property 'location'", "folder: \"{name}\"", "both folder and location"},
		}},
		{"paths without folder", base + "paths:\n  location: \"{appdata}/x\"\n", []finding{
			{"at /paths: missing property 'folder'", "location: \"{appdata}/x\"", "both folder and location"},
		}},
		{"empty paths", base + "paths: {}\n", []finding{
			{"at /paths: missing properties 'folder', 'location'", "{}", "both folder and location"},
			{"at /paths: missing property 'shared_with'", "{}", "Follow the role metadata schema"},
		}},
		{"shared_with beside a folder", base + "paths:\n  shared_with: \"plex\"\n  folder: \"{name}\"\n", []finding{
			{"at /paths: additional properties 'folder' not allowed", "folder", "Follow the role metadata schema"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := metadataFindings(t, metadataProject(t, map[string]string{immichPath: tc.data, "roles/plex/meta/saltbox_role.yml": validPlex}))
			if len(ds) != len(tc.want) {
				t.Fatalf("want %d findings, got %+v", len(tc.want), ds)
			}
			for i, want := range tc.want {
				d := ds[i]
				if !strings.Contains(d.Message, want.message) || tc.data[d.Span.Start:d.Span.End] != want.span || !strings.Contains(d.Expected, want.hint) {
					t.Errorf("finding %d=%+v, want %+v", i, d, want)
				}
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
	p = ansibleProject(t, "sandbox", map[string]string{immichPath: "schema: 1\ninstances:\n  single: immich\npaths:\n  shared_with: \"nope\"\n"})
	if ds := metadataFindings(t, p); len(ds) != 1 || !strings.Contains(ds[0].Message, "double-quoted") {
		t.Fatalf("Sandbox without Saltbox: %+v", ds)
	}
	p.saltbox = &externalSaltbox{files: map[string][]byte{metadataSchemaPath: metadataSchemaFixture(t)}}
	ds := metadataFindings(t, p)
	messages := ""
	for _, d := range ds {
		messages += d.Message + "\n"
	}
	if len(ds) != 2 || !strings.Contains(messages, "double-quoted") || !strings.Contains(messages, "shared_with names role \"nope\", which has no metadata") {
		t.Fatalf("Sandbox with Saltbox: %+v", ds)
	}
}

func TestRoleRenamedReference(t *testing.T) {
	const id = "role-renamed-reference"
	metadata := map[string]string{
		"roles/whisparr/meta/saltbox_role.yml":   "schema: 1\ninstances:\n  multi: [\"whisparr\"]\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\nrenamed_from:\n  whisparr_role_paths_folder:\n    - {name: \"whisparr_paths_folder\"}\n",
		"roles/rocketchat/meta/saltbox_role.yml": "schema: 1\ninstances:\n  single: \"rocketchat\"\nrenamed_from:\n  rocketchat_role_mongodb_docker_image:\n    - {name: \"rocketchat_mongodb_role_docker_image\"}\n",
		"roles/arr/meta/saltbox_role.yml":        "schema: 1\ninstances:\n  multi: [\"arr\", \"arr-4k\"]\nrenamed_from:\n  arr_role_api_key:\n    - {name: \"arr_4k_api_key\"}\n",
	}
	project := func(path, data string) *Project {
		files := map[string]string{path: data}
		for name, text := range metadata {
			files[name] = text
		}
		return ansibleProject(t, "saltbox", files)
	}
	for _, tc := range []struct{ name, path, data, span, message, expected string }{
		{"task read", "roles/other/tasks/main.yml", "- debug:\n    msg: \"{{ whisparr_paths_folder }}\"\n", "whisparr_paths_folder", "reads old name", "Use whisparr_role_paths_folder instead."},
		{"template read", "roles/other/templates/config.j2", "path={{ whisparr_paths_folder }}\n", "whisparr_paths_folder", "reads old name", "Use whisparr_role_paths_folder instead."},
		{"defaults read", "roles/other/defaults/main.yml", "other_role_x: \"{{ rocketchat_mongodb_role_docker_image }}\"\n", "rocketchat_mongodb_role_docker_image", "renamed to \"rocketchat_role_mongodb_docker_image\"", "Use rocketchat_role_mongodb_docker_image instead."},
		{"role-level lookup", "roles/other/tasks/main.yml", "- debug:\n    msg: \"{{ lookup('role_var', '_docker_image', role='rocketchat_mongodb') }}\"\n", "lookup('role_var', '_docker_image', role='rocketchat_mongodb')", "looks up old name", "Use rocketchat_role_mongodb_docker_image instead."},
		{"task vars", "roles/other/tasks/main.yml", "- include_role: {name: whisparr}\n  vars:\n    whisparr_paths_folder: /x\n", "whisparr_paths_folder", "sets old name", "Use whisparr_role_paths_folder instead."},
		{"set_fact", "roles/other/tasks/main.yml", "- set_fact:\n    whisparr_paths_folder: /x\n", "whisparr_paths_folder", "sets old name", "Use whisparr_role_paths_folder instead."},
		// An old name that role_var reads per instance is still that
		// instance's setting, so listing it in renamed_from is the mistake.
		{"role name as instance", "roles/whisparr/tasks/main.yml", "- debug:\n    msg: \"{{ lookup('role_var', '_paths_folder', role='whisparr') }}\"\n", "lookup('role_var', '_paths_folder', role='whisparr')", "looks up, as instance \"whisparr\"'s per-instance key, old name \"whisparr_paths_folder\"", "remove it from renamed_from in roles/whisparr/meta/saltbox_role.yml"},
		{"declared instance in its _ form", "roles/other/tasks/main.yml", "- debug:\n    msg: \"{{ lookup('role_var', '_api_key', role='arr') }}\"\n", "lookup('role_var', '_api_key', role='arr')", "as instance \"arr-4k\"'s per-instance key, old name \"arr_4k_api_key\"", "not a rename"},
		{"instance argument", "roles/other/tasks/main.yml", "- debug:\n    msg: \"{{ lookup('role_var', '_api_key', role='arr', instance='arr_4k') }}\"\n", "lookup('role_var', '_api_key', role='arr', instance='arr_4k')", "as instance \"arr_4k\"'s per-instance key", "not a rename"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := Analyze(project(tc.path, tc.data), dockerRules(id))
			if len(ds) != 1 || ds[0].Path != tc.path || tc.data[ds[0].Span.Start:ds[0].Span.End] != tc.span || !strings.Contains(ds[0].Message, tc.message) || !strings.Contains(ds[0].Expected, tc.expected) || len(ds[0].Related) != 1 {
				t.Fatalf("diagnostics=%+v", ds)
			}
		})
	}
	for _, tc := range []struct{ name, path, data string }{
		{"new name", "roles/other/tasks/main.yml", "- debug:\n    msg: \"{{ whisparr_role_paths_folder }}\"\n"},
		{"lookup of another suffix", "roles/whisparr/tasks/main.yml", "- debug:\n    msg: \"{{ lookup('role_var', '_paths_location', role='whisparr') }}\"\n"},
		{"other instance argument", "roles/other/tasks/main.yml", "- debug:\n    msg: \"{{ lookup('role_var', '_api_key', role='arr', instance='arr-uhd') }}\"\n"},
		{"dynamic instance argument", "roles/other/tasks/main.yml", "- debug:\n    msg: \"{{ lookup('role_var', '_api_key', role='arr', instance=item) }}\"\n"},
		{"literal text", "roles/other/tasks/main.yml", "- debug:\n    msg: whisparr_paths_folder\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if ds := Analyze(project(tc.path, tc.data), dockerRules(id)); len(ds) > 0 {
				t.Fatalf("unexpected %+v", ds)
			}
		})
	}
}

// An old name keeps one meaning across the live roles: no two roles list it,
// and it is no role's current variable. Both roles' files report a name they
// share, each related to the other; retired roles take no part.
func TestRoleMetadataOldNamesAcrossRoles(t *testing.T) {
	const (
		sonarrPath = "roles/sonarr/meta/saltbox_role.yml"
		radarrPath = "roles/radarr/meta/saltbox_role.yml"
		lidarrPath = "roles/lidarr/meta/saltbox_role.yml"
		lidarr     = "schema: 1\ninstances:\n  multi: [\"lidarr\"]\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n"
		sonarr     = "schema: 1\ninstances:\n  multi: [\"sonarr\"]\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n"
		radarr     = "schema: 1\ninstances:\n  multi: [\"radarr\"]\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\n"
	)
	renames := func(key, old string) string {
		return "renamed_from:\n  " + key + ":\n    - {name: \"" + old + "\"}\n"
	}
	type finding struct{ path, message, span, related string }
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  []finding
	}{
		{"distinct old names", map[string]string{sonarrPath: sonarr + renames("sonarr_role_paths_folder", "sonarr_old"), radarrPath: radarr + renames("radarr_role_paths_folder", "radarr_old")}, nil},
		// A retired role neither owns nor lists anything.
		{"retired roles", map[string]string{sonarrPath: sonarr + renames("sonarr_role_paths_folder", "gone_name"), radarrPath: radarr + renames("radarr_role_paths_folder", "gone_old"), "roles_retired/gone.yml": "schema: 1\nretired: \"2026-01-01\"\ninstances:\n  single: \"gone\"\n" + renames("gone_name", "gone_old")}, nil},
		{"listed by two roles", map[string]string{sonarrPath: sonarr + renames("sonarr_role_paths_folder", "arr_old"), radarrPath: radarr + renames("radarr_role_paths_folder", "arr_old")}, []finding{
			{radarrPath, "`renamed_from.radarr_role_paths_folder` lists `arr_old`, which is also listed in `renamed_from.sonarr_role_paths_folder` of role `sonarr`", "\"arr_old\"", sonarrPath},
			{sonarrPath, "`renamed_from.sonarr_role_paths_folder` lists `arr_old`, which is also listed in `renamed_from.radarr_role_paths_folder` of role `radarr`", "\"arr_old\"", radarrPath},
		}},
		{"another role's owned key", map[string]string{sonarrPath: sonarr + renames("sonarr_role_paths_folder", "radarr_role_paths_location"), radarrPath: radarr}, []finding{
			{sonarrPath, "`renamed_from.sonarr_role_paths_folder` lists `radarr_role_paths_location`, which the metadata of role `radarr` owns", "\"radarr_role_paths_location\"", radarrPath},
		}},
		{"another role's renamed_from key", map[string]string{sonarrPath: sonarr + renames("sonarr_role_paths_folder", "radarr_role_api_key"), radarrPath: radarr + renames("radarr_role_api_key", "radarr_api_key"), "roles/radarr/defaults/main.yml": "radarr_role_api_key: x\n"}, []finding{
			{sonarrPath, "`renamed_from.sonarr_role_paths_folder` lists `radarr_role_api_key`, which is a key of `renamed_from` in role `radarr`", "\"radarr_role_api_key\"", radarrPath},
		}},
		// Each other role reports once per kind; findings at one place sort by
		// message.
		{"owned by one role, listed by two", map[string]string{sonarrPath: sonarr + renames("sonarr_role_paths_folder", "radarr_role_paths_location"), radarrPath: radarr, lidarrPath: lidarr + renames("lidarr_role_paths_folder", "radarr_role_paths_location")}, []finding{
			{lidarrPath, "`renamed_from.lidarr_role_paths_folder` lists `radarr_role_paths_location`, which is also listed in `renamed_from.sonarr_role_paths_folder` of role `sonarr`", "\"radarr_role_paths_location\"", sonarrPath},
			{lidarrPath, "`renamed_from.lidarr_role_paths_folder` lists `radarr_role_paths_location`, which the metadata of role `radarr` owns", "\"radarr_role_paths_location\"", radarrPath},
			{sonarrPath, "`renamed_from.sonarr_role_paths_folder` lists `radarr_role_paths_location`, which is also listed in `renamed_from.lidarr_role_paths_folder` of role `lidarr`", "\"radarr_role_paths_location\"", lidarrPath},
			{sonarrPath, "`renamed_from.sonarr_role_paths_folder` lists `radarr_role_paths_location`, which the metadata of role `radarr` owns", "\"radarr_role_paths_location\"", radarrPath},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := metadataFindings(t, metadataProject(t, tc.files))
			if len(ds) != len(tc.want) {
				t.Fatalf("got %+v, want %+v", ds, tc.want)
			}
			for i, want := range tc.want {
				d := ds[i]
				data := tc.files[d.Path]
				if d.Path != want.path || d.Message != want.message || data[d.Span.Start:d.Span.End] != want.span || len(d.Related) != 1 || d.Related[0].Path != want.related {
					t.Errorf("finding %d=%+v, want %+v", i, d, want)
				}
			}
		})
	}
}

// Sandbox's roles and Saltbox's are one namespace. Only Sandbox's file is
// in the project, so only it reports. Saltbox's file is outside the project
// and gets no related location, so the message names it.
func TestRoleMetadataOldNamesWithSaltbox(t *testing.T) {
	sandbox, saltbox := t.TempDir(), t.TempDir()
	putFile(t, sandbox, "sandbox.yml", "- hosts: all\n")
	putFile(t, sandbox, "roles/tool/meta/saltbox_role.yml", "schema: 1\ninstances:\n  single: \"tool\"\nrenamed_from:\n  tool_name:\n    - {name: \"plex_old\"}\n    - {name: \"plex_name\"}\n    - {name: \"plex_role_api_key\"}\n")
	putFile(t, saltbox, "saltbox.yml", "- hosts: all\n")
	putFile(t, saltbox, metadataSchemaPath, string(metadataSchemaFixture(t)))
	putFile(t, saltbox, "roles/plex/meta/saltbox_role.yml", "schema: 1\ninstances:\n  single: \"plex\"\nrenamed_from:\n  plex_name:\n    - {name: \"plex_old\"}\n  plex_role_api_key:\n    - {name: \"plex_api\"}\n")
	p, err := Load(t.Context(), Options{Paths: []string{sandbox}, SaltboxRoot: saltbox, SaltboxRootRequired: true})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range metadataFindings(t, p) {
		if d.Path != "roles/tool/meta/saltbox_role.yml" || len(d.Related) != 0 {
			t.Errorf("unexpected %+v", d)
		}
		got = append(got, d.Message)
	}
	want := []string{
		"`renamed_from.tool_name` lists `plex_old`, which is also listed in `renamed_from.plex_name` of the Saltbox role `plex` (Saltbox's roles/plex/meta/saltbox_role.yml)",
		"`renamed_from.tool_name` lists `plex_name`, which the metadata of the Saltbox role `plex` owns (Saltbox's roles/plex/meta/saltbox_role.yml)",
		"`renamed_from.tool_name` lists `plex_role_api_key`, which is a key of `renamed_from` in the Saltbox role `plex` (Saltbox's roles/plex/meta/saltbox_role.yml)",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// sb refuses a file that breaks its own two rules, so announcements-role
// gives the role ANN-C050; a name another role shares leaves the file
// readable, as sb reads it.
func TestRoleMetadataOldNamesReadable(t *testing.T) {
	p := metadataProject(t, map[string]string{
		"roles/twice/meta/saltbox_role.yml":  "schema: 1\ninstances:\n  single: \"twice\"\nrenamed_from:\n  twice_name:\n    - {name: \"twice_old\"}\n  twice_role_x:\n    - {name: \"twice_old\"}\n",
		"roles/shared/meta/saltbox_role.yml": "schema: 1\ninstances:\n  single: \"shared\"\nrenamed_from:\n  shared_name:\n    - {name: \"twice_old\"}\n",
	})
	catalog := projectRoleCatalog(p)
	if roleMetadataReadable(p, catalog.lookup("twice")) {
		t.Error("a file sb refuses is readable")
	}
	if !roleMetadataReadable(p, catalog.lookup("shared")) {
		t.Error("a file sb reads is unreadable")
	}
}

// A role's old names are looked up in the catalog's indexes, so checking
// one role costs the same however many roles the project has. Comparing
// each old name with every role made 2000 roles of ten old names each take
// over a minute.
func TestRoleMetadataOldNamesScale(t *testing.T) {
	catalog := func(roles int, shared string) *roleCatalog {
		metas := make([]*roleMeta, 0, roles)
		for i := range roles {
			role := fmt.Sprintf("role%04d", i)
			var b strings.Builder
			fmt.Fprintf(&b, "schema: 1\ninstances:\n  multi: [%q]\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\nrenamed_from:\n  %s_role_paths_folder:\n", role, role)
			for j := range 10 {
				old := fmt.Sprintf("%s_old%d", role, j)
				if i == roles-1 && j == 9 && shared != "" {
					old = shared
				}
				fmt.Fprintf(&b, "    - {name: %q}\n", old)
			}
			source, _ := Parse("roles/"+role+"/meta/saltbox_role.yml", []byte(b.String()))
			m := parseRoleMeta(source)
			if m == nil || m.version != 1 || len(m.renamed) != 10 {
				t.Fatalf("generated metadata for %s didn't parse: %+v", role, m)
			}
			metas = append(metas, m)
		}
		return newRoleCatalog(metas)
	}
	report := func(n *Node, message, expected string) Diagnostic {
		return Diagnostic{Span: n.Span, Message: message, Expected: expected}
	}
	allocations := func(c *roleCatalog) float64 {
		m := c.live[len(c.live)/2]
		return testing.AllocsPerRun(10, func() {
			if ds := metadataOldNamesAcrossRoles(c, m, report); len(ds) != 0 {
				t.Fatalf("unexpected %+v", ds)
			}
		})
	}
	// Both counts were 28 in each of 400 runs, race and not, but the
	// runtime can add a few: a collection, or under the race detector a
	// sync.Pool item dropped on purpose. AllocsPerRun averages 10 calls,
	// rounding down, so those rarely show. A bound of one allocation per
	// 100 added roles leaves room for them; comparing with every role costs
	// about 100 per role.
	small, large := allocations(catalog(20, "")), allocations(catalog(2000, ""))
	if perRole := (large - small) / (2000 - 20); perRole > 0.01 {
		t.Fatalf("checking one role allocated %.0f times among 2000 roles, %.0f among 20 (%.3f for each added role, at most 0.01)", large, small, perRole)
	}
	// The indexes still find a name two roles far apart share.
	c := catalog(2000, "role0000_old0")
	for _, tc := range []struct {
		m    *roleMeta
		want string
	}{
		{c.live[0], "`renamed_from.role0000_role_paths_folder` lists `role0000_old0`, which is also listed in `renamed_from.role1999_role_paths_folder` of role `role1999`"},
		{c.live[1999], "`renamed_from.role1999_role_paths_folder` lists `role0000_old0`, which is also listed in `renamed_from.role0000_role_paths_folder` of role `role0000`"},
	} {
		if ds := metadataOldNamesAcrossRoles(c, tc.m, report); len(ds) != 1 || ds[0].Message != tc.want {
			t.Errorf("%s: got %+v, want %q", tc.m.role, ds, tc.want)
		}
	}
}
