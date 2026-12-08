package lint

import (
	"path/filepath"
	"strings"
	"testing"
)

const saltboxRootMetadata = "schema: 1\ninstances:\n  multi: [\"plex\"]\npaths:\n  folder: \"{name}\"\n"

func saltboxRootFixture(t *testing.T) (sandbox, saltbox string) {
	t.Helper()
	sandbox, saltbox = t.TempDir(), t.TempDir()
	putFile(t, sandbox, "sandbox.yml", "- hosts: all\n")
	putFile(t, sandbox, "roles/demo/defaults/main.yml", "plex_role_paths_location: /opt/plex\n")
	putFile(t, saltbox, "saltbox.yml", "- hosts: all\n")
	putFile(t, saltbox, "roles/plex/meta/saltbox_role.yml", saltboxRootMetadata)
	putFile(t, saltbox, "resources/roles/plex/meta/saltbox_role.yml", "schema: 1\ninstances:\n  single: \"shadowed\"\n")
	putFile(t, saltbox, "roles_retired/gone.yml", "schema: 1\ninstances:\n  single: \"gone\"\nretired: \"2026-01-01\"\n")
	putFile(t, saltbox, "schema/saltbox_role.v1.schema.json", "{}\n")
	return sandbox, saltbox
}

func ownedKeyFindings(t *testing.T, p *Project) []Diagnostic {
	t.Helper()
	return Analyze(p, dockerRules("role-metadata-owned-keys"))
}

func TestSaltboxRootResolution(t *testing.T) {
	sandbox, saltbox := saltboxRootFixture(t)
	missing := filepath.Join(t.TempDir(), "absent")

	p, err := Load(t.Context(), Options{Paths: []string{sandbox}, SaltboxRoot: saltbox, SaltboxRootRequired: true})
	if err != nil || p.saltbox == nil || len(p.Notes) != 0 {
		t.Fatalf("explicit root: %v notes=%v", err, p.Notes)
	}
	if got := len(p.saltbox.metas); got != 3 {
		t.Errorf("Saltbox metadata files=%d want 3", got)
	}
	if _, ok := p.saltbox.files["schema/saltbox_role.v1.schema.json"]; !ok {
		t.Error("schema not read")
	}
	catalog := projectRoleCatalog(p)
	if m := catalog.lookup("plex"); m == nil || !m.external || m.source.Path != "roles/plex/meta/saltbox_role.yml" {
		t.Errorf("plex lookup=%+v", m)
	}
	if m := catalog.lookup("gone"); m == nil || !m.retired {
		t.Errorf("retired lookup=%+v", m)
	}
	ds := ownedKeyFindings(t, p)
	if len(ds) != 1 || !strings.Contains(ds[0].Message, "Saltbox's roles/plex/meta/saltbox_role.yml") || len(ds[0].Related) != 0 {
		t.Fatalf("Saltbox-owned key: %+v", ds)
	}

	p, err = Load(t.Context(), Options{Paths: []string{sandbox}, SaltboxRootDefault: saltbox})
	if err != nil || p.saltbox == nil || len(ownedKeyFindings(t, p)) != 1 {
		t.Fatalf("default root: %v", err)
	}

	p, err = Load(t.Context(), Options{Paths: []string{sandbox}, SaltboxRootDefault: missing})
	if err != nil || p.saltbox != nil || len(p.Notes) != 1 || !strings.Contains(p.Notes[0], "SALTBOX_LINT_SALTBOX_ROOT") || len(ownedKeyFindings(t, p)) != 0 {
		t.Fatalf("absent default: %v notes=%v", err, p.Notes)
	}

	for _, tc := range []struct {
		name string
		opts Options
		want string
	}{
		{"explicit missing", Options{SaltboxRoot: missing}, "is not a Saltbox checkout"},
		{"explicit Sandbox", Options{SaltboxRoot: sandbox}, "is not a Saltbox checkout"},
		{"required unset", Options{SaltboxRootRequired: true, SaltboxRootDefault: saltbox}, "SALTBOX_LINT_SALTBOX_ROOT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.opts.Paths = []string{sandbox}
			if _, err := Load(t.Context(), tc.opts); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v want %q", err, tc.want)
			}
		})
	}

	// Saltbox itself ignores the setting, even an invalid one.
	p, err = Load(t.Context(), Options{Paths: []string{saltbox}, SaltboxRoot: missing, SaltboxRootRequired: true})
	if err != nil || p.saltbox != nil || len(p.Notes) != 0 {
		t.Fatalf("Saltbox project: %v", err)
	}
}
