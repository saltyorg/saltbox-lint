package lint

import (
	"slices"
	"strings"
	"testing"
)

// The count is an acceptance check for this catalog, not an engine limit.
// Executable metadata makes every advertised policy earn a pass and a failure.
func TestPolicyCatalogCompleteAndExamplesExecute(t *testing.T) {
	rules := Rules()
	if len(rules) != 46 {
		t.Fatalf("catalog has %d rules, want 29 migrated policies plus section spacing, two parentheses policies, when lists, two template policies, Paths lookup policy, duplicate variables, include loop variables and eight role metadata policies", len(rules))
	}
	seen := map[string]bool{}
	for _, r := range rules {
		t.Run(r.ID, func(t *testing.T) {
			if seen[r.ID] {
				t.Fatalf("duplicate ID %s", r.ID)
			}
			seen[r.ID] = true
			if r.ID == "" || r.Summary == "" || r.Explanation == "" || r.Scope == "" || r.GoodExample == "" || r.BadExample == "" || len(r.Kinds) == 0 || r.Check == nil {
				t.Fatalf("incomplete metadata: %+v", r)
			}
			for _, bad := range []bool{false, true} {
				input := r.GoodExample
				if bad {
					input = r.BadExample
				}
				path := "roles/example/tasks/main.yml"
				if slices.Contains(r.Kinds, Defaults) {
					path = "roles/example/defaults/main.yml"
				}
				switch r.ID {
				case "template-syntax", "template-partial-coverage":
					path = "roles/example/templates/config.j2"
				case "docker-vars-policy":
					path = "resources/tasks/docker/main.yml"
				case "role-directory-name":
					path = "roles/good_role/tasks/main.yml"
					if bad {
						path = "roles/bad-role/tasks/main.yml"
					}
				case "traefik-adapter-contract":
					path = "roles/example/tasks/main.yml"
				case "role-metadata-schema", "role-sidecar-shape":
					path = exampleMetadataPath
				}
				files := map[string]string{path: input}
				if roleMetadataExampleRules[r.ID] {
					files[exampleMetadataPath] = exampleMetadata
				}
				if r.ID == "role-sidecar-include" {
					files["roles/postgres/meta/saltbox_role.yml"] = "schema: 1\ninstances:\n  multi: [\"postgres\"]\npaths:\n  folder: \"{name}\"\n"
					files["roles/redis/meta/saltbox_role.yml"] = "schema: 1\ninstances:\n  multi: [\"redis\"]\npaths:\n  folder: \"{name}\"\n"
				}
				if !bad && (r.ID == "traefik-adapter-contract" || r.ID == "traefik-renderer-contract") {
					defaults, tasks, ok := strings.Cut(input, "\n---\n")
					if !ok {
						t.Fatal("good contract example needs defaults and task documents")
					}
					files = map[string]string{traefikDefaultsPath: defaults, traefikTasksPath: tasks}
				}
				p := traefikProject(files)
				if r.ID == "role-metadata-schema" {
					p.roleSchemas = map[string][]byte{metadataSchemaPath: metadataSchemaFixture(t)}
				}
				if len(r.Kinds) == 1 && r.Kinds[0] == Template {
					p.Selected[path] = true
				}
				if !bad && r.ID == "traefik-adapter-contract" && len(traefikAdapters(p.Sources[traefikTasksPath])) != 1 {
					t.Fatal("good example does not activate a namespaced adapter")
				}
				if !bad && r.ID == "traefik-renderer-contract" {
					if _, ok := declarationsByName(p.Sources[traefikDefaultsPath])["example_role_traefik_enabled"]; !ok {
						t.Fatal("good example does not declare Traefik support")
					}
				}

				for sourcePath, source := range p.Sources {
					if len(source.parseDiagnostics) > 0 {
						t.Fatalf("metadata %s is invalid YAML: %+v", sourcePath, source.parseDiagnostics)
					}
				}
				ds := Analyze(p, []Rule{r})
				if (len(ds) > 0) != bad {
					t.Fatalf("bad=%v diagnostics=%+v", bad, ds)
				}
				for _, d := range ds {
					if d.RuleID != r.ID || strings.TrimSpace(d.Expected) == "" {
						t.Errorf("unhelpful advertised diagnostic: %+v", d)
					}
				}
			}
		})
	}
}

// Metadata rules judge files against a role's metadata, so their examples
// run beside this one.
const exampleMetadataPath = "roles/example/meta/saltbox_role.yml"
const exampleMetadata = "schema: 1\ninstances:\n  multi: [\"example\"]\npaths:\n  folder: \"{name}\"\nsidecars:\n  postgres: {}\nrenamed_from:\n  example_role_paths_location:\n    - {name: \"example_paths_location\"}\n"

var roleMetadataExampleRules = map[string]bool{"role-metadata-owned-keys": true, "role-renamed-reference": true, "role-paths-not-in-tasks": true, "role-instance-loop": true, "role-sidecar-include": true, "role-mount-appdata": true}

func TestEngineAcceptsAdditionalPoliciesWithoutCatalogCeiling(t *testing.T) {
	p := traefikProject(map[string]string{"example.yml": "{}\n"})
	rules := append(Rules(), Rule{ID: "additional-policy", Kinds: []Kind{Generic}, Check: func(_ *Project, s *Source) []Diagnostic {
		return []Diagnostic{{Path: s.Path, RuleID: "additional-policy", Message: "additional check"}}
	}})
	ds := Analyze(p, rules)
	if !slices.ContainsFunc(ds, func(d Diagnostic) bool { return d.RuleID == "additional-policy" }) {
		t.Fatal("engine did not execute the additional rule")
	}
}
