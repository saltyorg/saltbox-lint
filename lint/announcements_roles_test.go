package lint

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const validRoleMetadata = "schema: 1\ninstances:\n  single: \"%s\"\n"

func roleMetadataText(role string) string {
	return strings.Replace(validRoleMetadata, "%s", role, 1)
}

// roleAnnouncements is an entry whose conditions name each role, by role and
// by a {role:} path in turn.
func roleAnnouncements(roles ...string) string {
	text := "announcements:\n  - date: \"2027-01-10\"\n    title: \"Roles\"\n    message: \"Text.\"\n    conditions:\n      - any:\n"
	for i, role := range roles {
		if i%2 == 0 {
			text += "          - role: \"" + role + "\"\n"
		} else {
			text += "          - folder: \"{role:" + role + "}/config\"\n"
		}
	}
	return text
}

// loadAnnouncementsOnly loads a checkout with only its announcements.yml
// selected, as --changed-since and the editor check one file.
func loadAnnouncementsOnly(t *testing.T, root string, options Options) *Project {
	t.Helper()
	options.Root, options.Paths, options.IncludeAnalysis = root, []string{filepath.Join(root, announcementsPath)}, true
	p, err := Load(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// unknownRoles are the roles C050 reports, in order.
func unknownRoles(t *testing.T, p *Project) []string {
	t.Helper()
	var roles []string
	for _, d := range Analyze(p, Rules()) {
		if d.RuleID != announcementsRoleRule {
			if d.Path == announcementsPath {
				t.Errorf("unexpected %s", d.Message)
			}
			continue
		}
		if d.Code != announcementRoleUnknown || d.Expected == "" || !strings.HasSuffix(d.Message, "the entry is shown to everyone running sb [ANN-C050]") {
			t.Errorf("not a role problem: %+v", d)
		}
		_, after, _ := strings.Cut(d.Message, "`role` '")
		role, _, _ := strings.Cut(after, "'")
		roles = append(roles, role)
	}
	return roles
}

func saltboxCheckoutFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	putFile(t, root, "saltbox.yml", "- hosts: localhost\n")
	putFile(t, root, metadataSchemaPath, string(metadataSchemaFixture(t)))
	return root
}

func TestAnnouncementRolesSaltbox(t *testing.T) {
	root := saltboxCheckoutFixture(t)
	putFile(t, root, "roles/plex/meta/saltbox_role.yml", roleMetadataText("plex"))
	// Single-quoted strings break only the linter's own convention.
	putFile(t, root, "resources/roles/common/meta/saltbox_role.yml", "schema: 1\ninstances:\n  single: 'common'\n")
	putFile(t, root, "roles_retired/oldapp.yml", "schema: 1\nretired: \"2026-01-01\"\ninstances:\n  single: \"oldapp\"\n")
	putFile(t, root, "roles/nometa/tasks/main.yml", "- debug: {msg: x}\n")
	putFile(t, root, "roles/broken/meta/saltbox_role.yml", "schema: 2\n")
	putFile(t, root, "roles/shadowed/meta/saltbox_role.yml", "schema: 1\ninstances: \"x\"\n")
	putFile(t, root, "roles_retired/shadowed.yml", "schema: 1\nretired: \"2026-01-01\"\ninstances:\n  single: \"shadowed\"\n")
	putFile(t, root, "roles/live/meta/saltbox_role.yml", roleMetadataText("live")+"retired: \"2026-01-01\"\n")
	putFile(t, root, announcementsPath, roleAnnouncements("plex", "common", "oldapp", "nometa", "broken", "shadowed", "missing", "live"))
	p := loadAnnouncementsOnly(t, root, Options{})
	if got, want := unknownRoles(t, p), []string{"nometa", "broken", "shadowed", "missing", "live"}; !slices.Equal(got, want) {
		t.Fatalf("unknown roles %v, want %v", got, want)
	}
	for _, d := range Analyze(p, Rules()) {
		if strings.Contains(d.Message, "'broken'") && (len(d.Related) != 1 || d.Related[0].Path != "roles/broken/meta/saltbox_role.yml") {
			t.Errorf("an invalid metadata file is not related: %+v", d)
		}
		if strings.Contains(d.Message, "'missing'") && len(d.Related) != 0 {
			t.Errorf("a missing role has a related file: %+v", d)
		}
	}
	// The metadata directories are part of the file's observed context, so
	// a change to role metadata checks announcements.yml again.
	var dirs []string
	for _, d := range p.Dependencies.Sources[0].Directories {
		if d.MetadataOnly {
			dirs = append(dirs, d.Path)
		}
	}
	if !slices.Equal(dirs, []string{"resources/roles", "roles", "roles_retired"}) {
		t.Fatalf("metadata context %v", dirs)
	}
	if len(p.Dependencies.Sources[0].Identity) == 0 {
		t.Fatal("the checkout's identity is not observed")
	}
}

func TestAnnouncementRolesOnlyForAValidOwnFile(t *testing.T) {
	// Not a checkout: the rule doesn't run.
	root := t.TempDir()
	putFile(t, root, announcementsPath, roleAnnouncements("missing"))
	if roles := unknownRoles(t, loadAnnouncementsOnly(t, root, Options{})); len(roles) != 0 {
		t.Fatalf("a file outside a checkout reported %v", roles)
	}
	// Invalid conditions and an unsupported version are not read for roles.
	root = saltboxCheckoutFixture(t)
	putFile(t, root, announcementsPath, roleAnnouncements("missing", "other")+"      - folder: \"x\"\n")
	p := loadAnnouncementsOnly(t, root, Options{})
	var codes []string
	for _, d := range Analyze(p, Rules()) {
		codes = append(codes, d.Code)
	}
	if !slices.Equal(codes, []string{announcementNotAbsolute}) {
		t.Fatalf("codes %v, want only the invalid condition", codes)
	}
	putFile(t, root, announcementsPath, "schema: 2\n"+roleAnnouncements("missing"))
	codes = nil
	for _, d := range Analyze(loadAnnouncementsOnly(t, root, Options{}), Rules()) {
		codes = append(codes, d.Code)
	}
	if !slices.Equal(codes, []string{announcementSchemaUnsupported}) {
		t.Fatalf("codes %v, want only the version", codes)
	}
}

func TestAnnouncementRolesSandbox(t *testing.T) {
	saltbox := saltboxCheckoutFixture(t)
	putFile(t, saltbox, "roles/plex/meta/saltbox_role.yml", roleMetadataText("plex"))
	putFile(t, saltbox, "resources/roles/common/meta/saltbox_role.yml", roleMetadataText("common"))
	putFile(t, saltbox, "roles_retired/oldapp.yml", "schema: 1\nretired: \"2026-01-01\"\ninstances:\n  single: \"oldapp\"\n")
	putFile(t, saltbox, "roles/broken/meta/saltbox_role.yml", "schema: 2\n")
	sandbox := t.TempDir()
	putFile(t, sandbox, "sandbox.yml", "- hosts: localhost\n")
	putFile(t, sandbox, "roles/tool/meta/saltbox_role.yml", roleMetadataText("tool"))
	putFile(t, sandbox, "roles/broken/meta/saltbox_role.yml", roleMetadataText("broken"))
	putFile(t, sandbox, "roles/bad/meta/saltbox_role.yml", "schema: 1\ninstances: 5\n")
	// Sandbox's Ansible doesn't read its resources/roles.
	putFile(t, sandbox, "resources/roles/extra/meta/saltbox_role.yml", roleMetadataText("extra"))
	putFile(t, sandbox, "roles_retired/gone.yml", "schema: 1\nretired: \"2026-01-01\"\ninstances:\n  single: \"gone\"\n")
	putFile(t, sandbox, announcementsPath, roleAnnouncements("tool", "plex", "common", "oldapp", "broken", "bad", "extra", "gone", "missing"))
	p := loadAnnouncementsOnly(t, sandbox, Options{SaltboxRoot: saltbox})
	if got, want := unknownRoles(t, p), []string{"bad", "extra", "missing"}; !slices.Equal(got, want) {
		t.Fatalf("with Saltbox: unknown roles %v, want %v", got, want)
	}
	// Without Saltbox, only the roles Sandbox has are judged; the schema
	// itself is Saltbox's, so Sandbox's own files are read without it. A note
	// says Saltbox's checks were skipped.
	p = loadAnnouncementsOnly(t, sandbox, Options{SaltboxRootDefault: filepath.Join(sandbox, "absent")})
	if p.saltbox != nil || !slices.ContainsFunc(p.Notes, func(note string) bool { return strings.Contains(note, "no Saltbox checkout found") }) {
		t.Fatalf("notes %v lack the skipped checks", p.Notes)
	}
	if got, want := unknownRoles(t, p), []string{}; !slices.Equal(got, want) {
		t.Fatalf("without Saltbox: unknown roles %v, want %v", got, want)
	}
}

// A metadata file sb finds is the role's, whatever it holds: one that
// doesn't parse, has more than one document or isn't schema 1 is reported,
// never passed over for a valid file further on. A file excluded from
// linting stops the lookup unjudged, as its bytes are never read.
func TestAnnouncementRolesFirstFileCounts(t *testing.T) {
	retiredText := func(role string) string {
		return "schema: 1\nretired: \"2026-01-01\"\ninstances:\n  single: \"" + role + "\"\n"
	}
	root := saltboxCheckoutFixture(t)
	putFile(t, root, ".saltbox-lint", "exclude_paths: [roles/hidden, resources/roles/ignored/meta/saltbox_role.yml]\n")
	broken := map[string]string{
		"unparsed": "schema: [1\n",
		"twodocs":  roleMetadataText("twodocs") + "---\n" + roleMetadataText("twodocs"),
		// An empty document after the first, and a `...` before any.
		"enddoc":   roleMetadataText("enddoc") + "...\n---\n",
		"endfirst": "...\n" + roleMetadataText("endfirst"),
		"schema2":  "schema: 2\ninstances:\n  single: \"schema2\"\n",
	}
	for _, role := range sortedKeys(broken) {
		putFile(t, root, "roles/"+role+"/meta/saltbox_role.yml", broken[role])
		putFile(t, root, "resources/roles/"+role+"/meta/saltbox_role.yml", roleMetadataText(role))
		putFile(t, root, "roles_retired/"+role+".yml", retiredText(role))
	}
	putFile(t, root, "resources/roles/resbroken/meta/saltbox_role.yml", "schema: [1\n")
	putFile(t, root, "roles_retired/resbroken.yml", retiredText("resbroken"))
	putFile(t, root, "roles_retired/retbroken.yml", "schema: 1\n---\nschema: 1\n")
	// Excluded: by a folder above it, or the file itself.
	putFile(t, root, "roles/hidden/meta/saltbox_role.yml", "schema: [1\n")
	putFile(t, root, "resources/roles/ignored/meta/saltbox_role.yml", "schema: [1\n")
	putFile(t, root, announcementsPath, roleAnnouncements("unparsed", "twodocs", "enddoc", "endfirst", "schema2", "resbroken", "retbroken", "hidden", "ignored"))
	p := loadAnnouncementsOnly(t, root, Options{})
	want := []string{"unparsed", "twodocs", "enddoc", "endfirst", "schema2", "resbroken", "retbroken"}
	if got := unknownRoles(t, p); !slices.Equal(got, want) {
		t.Fatalf("unknown roles %v, want %v", got, want)
	}
	for _, d := range Analyze(p, Rules()) {
		if d.RuleID != announcementsRoleRule {
			continue
		}
		_, after, _ := strings.Cut(d.Message, "`role` '")
		role, _, _ := strings.Cut(after, "'")
		at := "roles/" + role + "/meta/saltbox_role.yml"
		switch role {
		case "resbroken":
			at = "resources/" + at
		case "retbroken":
			at = "roles_retired/retbroken.yml"
		}
		if len(d.Related) != 1 || d.Related[0].Path != at {
			t.Errorf("%s: related %+v, want %s", role, d.Related, at)
		}
	}
}

// Sandbox's lookup stops at the first file too, its own or Saltbox's.
func TestAnnouncementRolesSandboxFirstFileCounts(t *testing.T) {
	retiredText := func(role string) string {
		return "schema: 1\nretired: \"2026-01-01\"\ninstances:\n  single: \"" + role + "\"\n"
	}
	saltbox := saltboxCheckoutFixture(t)
	sandbox := t.TempDir()
	putFile(t, sandbox, "sandbox.yml", "- hosts: localhost\n")
	// Sandbox's file doesn't parse; Saltbox's valid one is never reached.
	putFile(t, sandbox, "roles/own/meta/saltbox_role.yml", "schema: [1\n")
	putFile(t, saltbox, "roles/own/meta/saltbox_role.yml", roleMetadataText("own"))
	// Saltbox's live file has two documents; the retired files come after.
	putFile(t, saltbox, "roles/theirs/meta/saltbox_role.yml", "schema: 1\n---\nschema: 1\n")
	putFile(t, sandbox, "roles_retired/theirs.yml", retiredText("theirs"))
	putFile(t, saltbox, "roles_retired/theirs.yml", retiredText("theirs"))
	// Saltbox's resources/roles file doesn't parse; its retired file comes after.
	putFile(t, saltbox, "resources/roles/res/meta/saltbox_role.yml", "schema: [1\n")
	putFile(t, saltbox, "roles_retired/res.yml", retiredText("res"))
	// Sandbox's retired file is schema 2; Saltbox's valid one comes after.
	putFile(t, sandbox, "roles_retired/old.yml", "schema: 2\n")
	putFile(t, saltbox, "roles_retired/old.yml", retiredText("old"))
	// Saltbox's retired file doesn't parse.
	putFile(t, saltbox, "roles_retired/gone.yml", "schema: [1\n")
	// A Saltbox role without a metadata file is passed over.
	putFile(t, saltbox, "roles/nometa/tasks/main.yml", "- debug: {msg: x}\n")
	putFile(t, saltbox, "roles_retired/nometa.yml", retiredText("nometa"))
	putFile(t, sandbox, announcementsPath, roleAnnouncements("own", "theirs", "res", "old", "gone", "nometa"))
	p := loadAnnouncementsOnly(t, sandbox, Options{SaltboxRoot: saltbox})
	if got, want := unknownRoles(t, p), []string{"own", "theirs", "res", "old", "gone"}; !slices.Equal(got, want) {
		t.Fatalf("with Saltbox: unknown roles %v, want %v", got, want)
	}
	for _, d := range Analyze(p, Rules()) {
		if d.RuleID != announcementsRoleRule {
			continue
		}
		mine := strings.Contains(d.Message, "'own'") || strings.Contains(d.Message, "'old'")
		if mine != (len(d.Related) == 1) {
			t.Errorf("related %+v: %s", d.Related, d.Message)
		}
	}
	// Without Saltbox, Sandbox's own broken live file is still the role's;
	// a role past Sandbox's roles/ may be Saltbox's, so it isn't judged.
	p = loadAnnouncementsOnly(t, sandbox, Options{SaltboxRootDefault: filepath.Join(sandbox, "absent")})
	if got, want := unknownRoles(t, p), []string{"own"}; !slices.Equal(got, want) {
		t.Fatalf("without Saltbox: unknown roles %v, want %v", got, want)
	}
}

// A role named in a condition that aliases copy is reported once, at its
// first place; the same role named again elsewhere is reported there too.
func TestAnnouncementRolesAliasedOnce(t *testing.T) {
	root := saltboxCheckoutFixture(t)
	putFile(t, root, announcementsPath, "x: &r {role: \"missing\"}\n"+
		"announcements:\n"+
		"  - date: \"2027-01-10\"\n    title: \"One\"\n    message: \"Text.\"\n    conditions: [*r, {not: *r}, {any: [*r]}]\n"+
		"  - date: \"2027-01-11\"\n    title: \"Two\"\n    message: \"Text.\"\n    conditions: [*r, {role: \"missing\"}]\n")
	p := loadAnnouncementsOnly(t, root, Options{})
	var places []string
	for _, d := range Analyze(p, Rules()) {
		if d.RuleID == announcementsRoleRule {
			places = append(places, strings.Split(d.Message, ": `role`")[0])
		}
	}
	want := []string{`entry 1 (2027-01-10, "One"): conditions[0].role`, `entry 2 (2027-01-11, "Two"): conditions[1].role`}
	if !slices.Equal(places, want) {
		t.Fatalf("role problems at %q, want %q", places, want)
	}
}
