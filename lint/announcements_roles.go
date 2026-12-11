package lint

import (
	"path"

	"github.com/goccy/go-yaml/lexer"
)

// The roles an entry's conditions name (Saltbox's schema/announcements.v1.md,
// "Roles"): each must have role metadata sb can read, or the entry is shown
// to everyone running sb.
const (
	announcementsRoleRule   = "announcements-role"
	announcementRoleUnknown = "ANN-C050"
)

const announcementRoleHint = "Name a role with valid role metadata schema 1 (roles/<role>/meta/saltbox_role.yml, or roles_retired/<role>.yml), or correct the role's metadata."

// namedRoles visits each role a condition names, by role or by a
// {role:<name>} path or pattern, in the file's order.
func namedRoles(list []*announcementCondition, visit func(c *announcementCondition)) {
	for _, c := range list {
		if c == nil {
			continue
		}
		if c.role != "" {
			visit(c)
		}
		namedRoles(c.members, visit)
	}
}

// checkAnnouncementRoles reports the roles a repository's own
// announcements.yml names that have no readable metadata, looked up as the
// entry's repository sees them: Saltbox's roles, resources/roles, then
// roles_retired; for Sandbox, its roles, then Saltbox's, then Sandbox's and
// Saltbox's roles_retired. Without a Saltbox checkout, a Sandbox role not
// found in Sandbox's roles is not reported; the load notes the skipped check.
func checkAnnouncementRoles(p *Project, s *Source) []Diagnostic {
	if p == nil || p.Name != "saltbox" && p.Name != "sandbox" {
		return nil
	}
	f, conditions := projectConditions(p, s)
	if len(conditions) == 0 {
		return nil
	}
	readable := map[*announcementRoleFile]bool{}
	files := map[string]*announcementRoleFile{}
	// A condition an alias copies is reported once, at its first place.
	named := map[*Node]bool{}
	var ds []Diagnostic
	for i, found := range conditions {
		e := f.entries[i]
		namedRoles(found.list, func(c *announcementCondition) {
			if named[f.deref(c.value)] {
				return
			}
			named[f.deref(c.value)] = true
			file, known := announcementRoleLookup(p, c.role)
			if !known {
				return
			}
			if file != nil {
				// One file, one verdict, however many conditions name it.
				if first := files[file.key()]; first != nil {
					file = first
				} else {
					files[file.key()] = file
					readable[file] = file.meta != nil && oneDocument(file.meta.source) && roleMetadataReadable(p, file.meta)
				}
				if readable[file] {
					return
				}
			}
			problem := announcementProblem{code: announcementRoleUnknown, place: c.place, text: c.place + ": `role` '" + announcementShown(c.role) + "' has no metadata sb can read; the entry is shown to everyone running sb", expected: announcementRoleHint, span: c.value.Span}
			if file != nil && file.source != nil {
				span := sourceFirstSpan(file.source)
				if file.meta != nil {
					span = metadataSpan(file.meta, nil)
				}
				problem.related = []RelatedLocation{{Path: file.path, Span: span, Message: "the role's metadata, which isn't valid role metadata schema 1"}}
			}
			ds = append(ds, announcementDiagnostic(s, announcementsRoleRule, problem, e))
		})
	}
	return numberContractPlaces(ds)
}

// announcementRoleFile is the metadata file sb reads for a role.
type announcementRoleFile struct {
	path     string
	external bool
	// meta is nil when the file isn't one YAML document the linter could
	// parse, which isn't valid role metadata either.
	meta *roleMeta
	// source is the project's own file, nil for Saltbox's.
	source *Source
}

func (f *announcementRoleFile) key() string {
	if f.external {
		return "saltbox:" + f.path
	}
	return f.path
}

// announcementRoleLookup is the first metadata file of a role in the
// entry's repository's order, as sb finds it: a role folder without one is
// passed over, and a file found is the role's, whatever it holds. A nil file
// is a role without metadata. known is false when the linter can't tell:
// the first file that could be the role's is excluded from linting, which
// never reads its bytes, or is Saltbox's, without a Saltbox checkout.
// Sandbox's Ansible reads only its own roles/, so its resources/roles/ is
// passed over.
func announcementRoleLookup(p *Project, role string) (file *announcementRoleFile, known bool) {
	live := "roles/" + role + "/meta/" + roleMetadataFile
	resources := "resources/" + live
	retired := retiredRolesDirectory + "/" + role + ".yml"
	type place struct {
		path     string
		external bool
	}
	places := []place{{live, false}, {resources, false}, {retired, false}}
	if p.Name == "sandbox" {
		places = []place{{live, false}, {live, true}, {resources, true}, {retired, false}, {retired, true}}
	}
	for _, at := range places {
		if at.external {
			if p.saltbox == nil {
				return nil, false
			}
			if _, ok := p.saltbox.files[at.path]; ok {
				return &announcementRoleFile{path: at.path, external: true, meta: p.saltbox.meta(at.path)}, true
			}
			continue
		}
		source := p.Sources[at.path]
		if source != nil && source.ExclusionReason == "" {
			return &announcementRoleFile{path: at.path, meta: parseRoleMeta(source), source: source}, true
		}
		if source != nil || p.pathExcluded(at.path) {
			return nil, false
		}
	}
	return nil, true
}

// oneDocument reports whether sb's loader reads a parsed file as one
// document. The parser drops an empty document after the first and a `...`
// before any, which sb refuses as Ansible's loader does.
func oneDocument(s *Source) bool {
	at, _ := yamlDocumentProblem(lexer.Tokenize(string(s.Data)))
	return at == nil
}

// pathExcluded reports whether a path, or a folder above it, is excluded
// from linting by the configuration or Git's ignore rules.
func (p *Project) pathExcluded(name string) bool {
	if p.configuration.excludes(name) {
		return true
	}
	for at := name; at != "." && at != "/"; at = path.Dir(at) {
		if p.excluded[at] {
			return true
		}
	}
	return false
}
