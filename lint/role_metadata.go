package lint

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

const (
	roleMetadataFile      = "saltbox_role.yml"
	retiredRolesDirectory = "roles_retired"
)

// roleMetadataPath reports the paths that hold role metadata: a live role's
// meta/saltbox_role.yml and a removed role's roles_retired/<role>.yml.
func roleMetadataPath(name string) bool {
	if !supportedSource(name) {
		return false
	}
	kind, _, _ := classify(name)
	return kind == RoleMetadata || kind == RetiredRole
}

// roleMeta is the parsed view of one metadata file. Fields keep their YAML
// nodes so rules report on the exact value; shapes the JSON Schema rejects
// are left empty here and reported by role-metadata-schema.
type roleMeta struct {
	source   *Source
	role     string
	retired  bool
	external bool
	document *Node
	schema   *Node
	version  int
	single   *Node
	multi    *Node
	paths    *Node
	shared   *Node
	renamed  []renamedName
}

type renamedName struct {
	key     string
	keyNode *Node
	old     string
	node    *Node
}

// ownedKey is a variable the metadata defines. Old names from renamed_from
// are owned too, so that nothing else defines or reads them.
type ownedKey struct {
	name string
	node *Node
	meta *roleMeta
	old  bool
	// replacement is the variable that replaced an old name.
	replacement string
}

func metadataRoleName(s *Source) string {
	if s.Kind == RetiredRole {
		return strings.TrimSuffix(path.Base(s.Path), ".yml")
	}
	return s.Role
}

func parseRoleMeta(s *Source) *roleMeta {
	if s == nil || (s.Kind != RoleMetadata && s.Kind != RetiredRole) || s.ExclusionReason != "" || len(s.parseDiagnostics) > 0 || len(s.Documents) != 1 {
		return nil
	}
	doc := s.Documents[0]
	m := &roleMeta{source: s, role: metadataRoleName(s), retired: s.Kind == RetiredRole, document: doc}
	if doc == nil || doc.Kind != "mapping" {
		return m
	}
	m.schema = doc.Get("schema")
	if kind, value := EffectiveScalar(m.schema); kind == "number" && value == "1" {
		m.version = 1
	}
	if instances := doc.Get("instances"); instances != nil && instances.Kind == "mapping" {
		m.single, m.multi = instances.Get("single"), instances.Get("multi")
	}
	if paths := doc.Get("paths"); paths != nil && paths.Kind == "mapping" {
		m.paths = paths
		m.shared = paths.Get("shared_with")
	}
	if renamed := doc.Get("renamed_from"); renamed != nil && renamed.Kind == "mapping" {
		for _, entry := range renamed.Entries {
			if entry.Key == nil || entry.Key.Kind != "string" || entry.Value == nil || entry.Value.Kind != "sequence" {
				continue
			}
			for _, item := range entry.Value.Items {
				// Schema 1 lists each old name as {name}. Other forms, such as
				// the removed {name, instance}, rename nothing; they are left
				// to role-metadata-schema.
				if item.Kind != "mapping" || len(item.Entries) != 1 {
					continue
				}
				if old := item.Get("name"); old != nil && old.Kind == "string" {
					m.renamed = append(m.renamed, renamedName{key: entry.Key.Value, keyNode: entry.Key, old: old.Value, node: old})
				}
			}
		}
	}
	return m
}

// ownedKeys lists the variables this metadata defines. Unsupported schema
// versions and retired roles own nothing: the role is unknown or gone.
func (m *roleMeta) ownedKeys() []ownedKey {
	if m == nil || m.version != 1 || m.retired {
		return nil
	}
	var keys []ownedKey
	add := func(name string, node *Node, old bool) {
		keys = append(keys, ownedKey{name: name, node: node, meta: m, old: old})
	}
	r := m.role
	if m.multi != nil {
		add(r+"_instances", m.multi, false)
	} else if m.single != nil {
		add(r+"_name", m.single, false)
	}
	// Each key points at the value that sets it, or at the paths mapping
	// when the value is missing, which role-metadata-schema reports.
	at := func(declared, fallback *Node) *Node {
		if declared != nil {
			return declared
		}
		return fallback
	}
	if m.paths != nil {
		add(r+"_role_paths_folder", at(at(m.shared, m.paths.Get("folder")), m.paths), false)
		add(r+"_role_paths_location", at(at(m.shared, m.paths.Get("location")), m.paths), false)
	}
	for _, name := range m.renamed {
		add(name.old, name.node, true)
		keys[len(keys)-1].replacement = name.key
	}
	return keys
}

// roleCatalog indexes every metadata file the project can see. Live roles
// shadow retired ones; the project's own roles shadow Saltbox's.
type roleCatalog struct {
	local, localRetired       map[string]*roleMeta
	external, externalRetired map[string]*roleMeta
	owned                     map[string][]ownedKey
	// live is every live role the project resolves, each once: the
	// project's roles, then Saltbox's that the project doesn't shadow.
	live []*roleMeta
	// order is each live role's place in live. renamedKeys indexes the
	// live roles' renamed_from keys by name, in live order like owned.
	order       map[*roleMeta]int
	renamedKeys map[string][]renamedKey
	// oldNames indexes the owned keys that are old names, each name to its
	// last owner in owned, for checks of every source.
	oldNames map[string]ownedKey
}

// renamedKey is a renamed_from key of a live role.
type renamedKey struct {
	meta *roleMeta
	node *Node
}

func newRoleCatalog(metas []*roleMeta) *roleCatalog {
	c := &roleCatalog{local: map[string]*roleMeta{}, localRetired: map[string]*roleMeta{}, external: map[string]*roleMeta{}, externalRetired: map[string]*roleMeta{}, owned: map[string][]ownedKey{}, order: map[*roleMeta]int{}, renamedKeys: map[string][]renamedKey{}}
	// roles/ is read before resources/roles/, so sort the paths with that
	// order before taking the first file per role.
	slices.SortFunc(metas, func(a, b *roleMeta) int { return compareMetadataPaths(a.source.Path, b.source.Path) })
	for _, m := range metas {
		target := c.local
		switch {
		case m.external && m.retired:
			target = c.externalRetired
		case m.external:
			target = c.external
		case m.retired:
			target = c.localRetired
		}
		if _, exists := target[m.role]; !exists {
			target[m.role] = m
		}
	}
	for _, live := range []map[string]*roleMeta{c.local, c.external} {
		for _, role := range sortedKeys(live) {
			if live[role].external && c.local[role] != nil {
				continue
			}
			c.order[live[role]] = len(c.live)
			c.live = append(c.live, live[role])
			for _, key := range live[role].ownedKeys() {
				c.owned[key.name] = append(c.owned[key.name], key)
			}
			if live[role].version != 1 {
				continue
			}
			for _, name := range live[role].renamed {
				keys := c.renamedKeys[name.key]
				// A key holds several old names; index it once per role.
				if len(keys) == 0 || keys[len(keys)-1].meta != live[role] {
					c.renamedKeys[name.key] = append(keys, renamedKey{meta: live[role], node: name.keyNode})
				}
			}
		}
	}
	c.oldNames = map[string]ownedKey{}
	for name, owners := range c.owned {
		for _, owner := range owners {
			if owner.old {
				c.oldNames[name] = owner
			}
		}
	}
	return c
}

func compareMetadataPaths(a, b string) int {
	rank := func(p string) int {
		if strings.HasPrefix(p, "resources/") {
			return 1
		}
		return 0
	}
	if ra, rb := rank(a), rank(b); ra != rb {
		return ra - rb
	}
	return strings.Compare(a, b)
}

// lookup resolves a role name in the documented order: the project's roles,
// Saltbox's roles, then the project's and Saltbox's retired roles.
func (c *roleCatalog) lookup(role string) *roleMeta {
	for _, index := range []map[string]*roleMeta{c.local, c.external, c.localRetired, c.externalRetired} {
		if m := index[role]; m != nil {
			return m
		}
	}
	return nil
}

func projectRoleCatalog(p *Project) *roleCatalog {
	if p.analysis != nil && p.analysis.roleCatalog != nil {
		return p.analysis.roleCatalog
	}
	var metas []*roleMeta
	for _, name := range sortedKeys(p.Sources) {
		if m := parseRoleMeta(p.Sources[name]); m != nil {
			metas = append(metas, m)
		}
	}
	metas = append(metas, p.externalRoleMetadata()...)
	c := newRoleCatalog(metas)
	if p.analysis != nil {
		p.analysis.roleCatalog = c
	}
	return c
}

// externalRoleMetadata is Saltbox's metadata when this project is Sandbox.
func (p *Project) externalRoleMetadata() []*roleMeta {
	if p.saltbox == nil {
		return nil
	}
	return p.saltbox.metas
}

// describe names a metadata file for messages. Saltbox's files are outside
// the project root, so only the project's own files can be related.
func (m *roleMeta) describe() string {
	if m.external {
		return "Saltbox's " + m.source.Path
	}
	return m.source.Path
}

func checkRoleMetadataOwnedKeys(p *Project, s *Source) []Diagnostic {
	if p == nil {
		return nil
	}
	catalog := projectRoleCatalog(p)
	var ds []Diagnostic
	for _, declaration := range sourceVariableDeclarations(s) {
		for _, owner := range catalog.owned[declaration.Name] {
			d := Diagnostic{Path: s.Path, RuleID: "role-metadata-owned-keys", Severity: "error", Span: declaration.Key.Span}
			if owner.old {
				d.Message = fmt.Sprintf("%q is an old name listed in renamed_from of %s", declaration.Name, owner.meta.describe())
				d.Expected = "Remove the old name; define and use its replacement instead."
			} else {
				d.Message = fmt.Sprintf("%q is defined by %s", declaration.Name, owner.meta.describe())
				d.Expected = "Remove this definition; change the value in the role metadata, or override it in localhost.yml."
			}
			if !owner.meta.external {
				d.Related = []RelatedLocation{{Path: owner.meta.source.Path, Span: owner.node.Span, Message: "the metadata defines it here"}}
			}
			ds = append(ds, d)
		}
	}
	return ds
}
