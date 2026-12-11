package lint

import "strings"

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
// found in Sandbox is not reported; the load notes the skipped check.
func checkAnnouncementRoles(p *Project, s *Source) []Diagnostic {
	if p == nil || p.Name != "saltbox" && p.Name != "sandbox" {
		return nil
	}
	f, conditions := projectConditions(p, s)
	if len(conditions) == 0 {
		return nil
	}
	catalog := projectRoleCatalog(p)
	complete := p.Name == "saltbox" || p.saltbox != nil
	readable := map[*roleMeta]bool{}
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
			m := announcementRoleLookup(p, catalog, c.role)
			if m == nil && !complete {
				return
			}
			ok, known := readable[m]
			if !known {
				ok = roleMetadataReadable(p, m)
				readable[m] = ok
			}
			if ok {
				return
			}
			problem := announcementProblem{code: announcementRoleUnknown, text: c.place + ": `role` '" + announcementShown(c.role) + "' has no metadata sb can read; the entry is shown to everyone running sb", expected: announcementRoleHint, span: c.value.Span}
			if m != nil && !m.external {
				problem.related = []RelatedLocation{{Path: m.source.Path, Span: metadataSpan(m, nil), Message: "the role's metadata, which isn't valid role metadata schema 1"}}
			}
			ds = append(ds, announcementDiagnostic(s, announcementsRoleRule, problem, e.label()))
		})
	}
	return ds
}

// announcementRoleLookup is the first metadata file of a role in the
// entry's repository's order. Sandbox's Ansible reads only its own roles/,
// so its resources/roles/ is passed over.
func announcementRoleLookup(p *Project, catalog *roleCatalog, role string) *roleMeta {
	for _, index := range []map[string]*roleMeta{catalog.local, catalog.external, catalog.localRetired, catalog.externalRetired} {
		m := index[role]
		if m == nil || p.Name == "sandbox" && !m.external && strings.HasPrefix(m.source.Path, "resources/") {
			continue
		}
		return m
	}
	return nil
}
