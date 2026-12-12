package lint

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	schemakind "github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// supportedRoleSchemas are the metadata versions this linter understands. A
// version it doesn't know is an error, never a guess.
var supportedRoleSchemas = []int{1}

func roleSchemaFile(version int) string {
	return fmt.Sprintf("schema/saltbox_role.v%d.schema.json", version)
}

// readOwnRoleSchemas loads a Saltbox project's schema files from its own tree.
// Sandbox projects take them from the Saltbox checkout instead.
func readOwnRoleSchemas(root string) (map[string][]byte, error) {
	files, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("open source root %s: %w", root, err)
	}
	defer func() { _ = files.Close() }()
	schemas := map[string][]byte{}
	for _, version := range supportedRoleSchemas {
		name := roleSchemaFile(version)
		data, err := fs.ReadFile(files.FS(), name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", filepath.FromSlash(name), err)
		}
		schemas[name] = data
	}
	return schemas, nil
}

// roleSchemaSource returns the schema bytes and where they came from, or
// ok=false when no Saltbox tree is available to read them from.
func (p *Project) roleSchema(version int) (data []byte, origin string, available, ok bool) {
	name := roleSchemaFile(version)
	switch {
	case p.Name == "sandbox" && p.saltbox != nil:
		data, ok = p.saltbox.files[name]
		return data, "Saltbox's " + name, true, ok
	case p.Name == "sandbox":
		return nil, "", false, false
	default:
		data, ok = p.roleSchemas[name]
		return data, name, true, ok
	}
}

type denyLoader struct{}

func (denyLoader) Load(url string) (any, error) {
	return nil, fmt.Errorf("schema reference %s is outside the schema file", url)
}

var schemaMessages = message.NewPrinter(language.English)

func compileRoleSchema(data []byte) (*jsonschema.Schema, error) {
	document, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	compiler.UseLoader(denyLoader{})
	const location = "urn:saltbox-lint:role-schema"
	if err := compiler.AddResource(location, document); err != nil {
		return nil, err
	}
	return compiler.Compile(location)
}

// metadataJSON converts parsed YAML into the JSON data model. Anchors, tags
// and aliases are rejected separately, so plain values are enough here.
func metadataJSON(n *Node) any {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case "mapping":
		object := map[string]any{}
		for _, entry := range n.Entries {
			if entry.Key != nil {
				object[entry.Key.Value] = metadataJSON(entry.Value)
			}
		}
		return object
	case "sequence":
		array := make([]any, 0, len(n.Items))
		for _, item := range n.Items {
			array = append(array, metadataJSON(item))
		}
		return array
	}
	kind, value := EffectiveScalar(n)
	switch kind {
	case "bool":
		return value == "true"
	case "null":
		return nil
	case "number":
		if _, err := strconv.ParseInt(value, 10, 64); err == nil {
			return jsonNumber(value)
		}
		if f, err := strconv.ParseFloat(value, 64); err == nil {
			return f
		}
	}
	return n.Value
}

func jsonNumber(value string) any {
	n, err := jsonschema.UnmarshalJSON(strings.NewReader(value))
	if err != nil {
		return value
	}
	return n
}

// nodeAt follows a JSON instance location through the YAML tree.
func nodeAt(n *Node, location []string) *Node {
	for _, step := range location {
		switch {
		case n == nil:
			return nil
		case n.Kind == "mapping":
			next := (*Node)(nil)
			for _, entry := range n.Entries {
				if entry.Key != nil && entry.Key.Value == step {
					next = entry.Value
				}
			}
			n = next
		case n.Kind == "sequence":
			index, err := strconv.Atoi(step)
			if err != nil || index < 0 || index >= len(n.Items) {
				return nil
			}
			n = n.Items[index]
		default:
			return nil
		}
	}
	return n
}

// schemaLeaves flattens a validation error into its leaves. When no branch
// of a oneOf or anyOf matches, only the branches with the fewest failures
// are followed, so a value is judged against the form it was written in
// rather than against every alternative.
func schemaLeaves(e *jsonschema.ValidationError, out []*jsonschema.ValidationError) []*jsonschema.ValidationError {
	if len(e.Causes) == 0 {
		return append(out, e)
	}
	causes := e.Causes
	if oneOf, ok := e.ErrorKind.(*schemakind.OneOf); (ok && oneOf.Subschemas == nil) || isAnyOf(e.ErrorKind) {
		counts := make([]int, len(causes))
		for i, cause := range causes {
			counts[i] = len(schemaLeaves(cause, nil))
		}
		fewest := slices.Min(counts)
		causes = nil
		for i, cause := range e.Causes {
			if counts[i] == fewest {
				causes = append(causes, cause)
			}
		}
	}
	for _, cause := range causes {
		out = schemaLeaves(cause, out)
	}
	return out
}

func isAnyOf(k jsonschema.ErrorKind) bool {
	_, ok := k.(*schemakind.AnyOf)
	return ok
}

// schemaHint names the fix for a schema failure. Forms that schema 1 had and
// then removed get their own hint, since they are the likely cause.
func schemaHint(leaf *jsonschema.ValidationError) string {
	at := leaf.InstanceLocation
	switch k := leaf.ErrorKind.(type) {
	case *schemakind.AdditionalProperties:
		switch {
		case len(at) == 0 && slices.Contains(k.Properties, "sidecars"):
			return "Remove sidecars: they were removed from schema 1. Keep an included role's keys, such as the name and paths it is given, in this role's defaults/main.yml."
		case len(at) == 3 && at[0] == "renamed_from" && slices.Contains(k.Properties, "instance"):
			return "Remove this entry: renamed_from's instance form was removed from schema 1. An old name that is still an instance's per-instance key is not a rename, so renamed_from doesn't list it."
		}
	case *schemakind.Pattern:
		if strings.Contains(k.Got, "{parent.") {
			return "Use only {appdata}, {name} and {folder}: the {parent.*} placeholders were removed from schema 1 with sidecars."
		}
	case *schemakind.Required:
		if slices.Equal(at, []string{"paths"}) && (slices.Contains(k.Missing, "folder") || slices.Contains(k.Missing, "location")) {
			return "Give paths both folder and location, which schema 1 no longer defaults, or only shared_with."
		}
	}
	return "Follow the role metadata schema; see Saltbox's schema/saltbox_role.v1.md."
}

func metadataSpan(m *roleMeta, n *Node) Span {
	if n == nil || n == m.document {
		if m.document != nil && len(m.document.Entries) > 0 && m.document.Entries[0].Key != nil {
			return m.document.Entries[0].Key.Span
		}
		return sourceFirstSpan(m.source)
	}
	return n.Span
}

func checkRoleMetadataSchema(p *Project, s *Source) []Diagnostic {
	if s.documentProblem != "" && s.ExclusionReason == "" && len(s.parseDiagnostics) == 0 {
		// sb reads the file as one YAML document and refuses the rest, as
		// announcements-role's ANN-C050 says for a role this file is.
		return []Diagnostic{{Path: s.Path, RuleID: "role-metadata-schema", Severity: "error", Span: s.documentProblemAt, Message: "role metadata must be one YAML document; sb refuses " + strings.TrimPrefix(s.documentProblem, "syntax error: "), Expected: "Keep one document: remove the extra `---` or `...` marker and anything after the metadata."}}
	}
	m := parseRoleMeta(s)
	if m == nil {
		return nil
	}
	report := func(n *Node, message, expected string) Diagnostic {
		return Diagnostic{Path: s.Path, RuleID: "role-metadata-schema", Severity: "error", Span: metadataSpan(m, n), Message: message, Expected: expected}
	}
	ds, complete := roleMetadataFileProblems(p, m, report, true)
	if complete {
		ds = append(ds, metadataTargets(p, m, report)...)
	}
	return ds
}

// roleMetadataReadable reports whether a metadata file is valid role
// metadata schema 1 on its own, as a reader of the one file sees it: the
// schema and the rules of the file itself, without this linter's quoting
// convention or the rules that need other files.
func roleMetadataReadable(p *Project, m *roleMeta) bool {
	if m == nil {
		return false
	}
	report := func(_ *Node, message, expected string) Diagnostic {
		return Diagnostic{Path: m.source.Path, Message: message, Expected: expected}
	}
	ds, complete := roleMetadataFileProblems(p, m, report, false)
	return complete && len(ds) == 0
}

// roleMetadataFileProblems are a metadata file's problems that the file shows
// on its own; complete is false when it isn't schema 1 metadata to check
// further. quoting adds the double-quoted strings convention.
func roleMetadataFileProblems(p *Project, m *roleMeta, report func(*Node, string, string) Diagnostic, quoting bool) ([]Diagnostic, bool) {
	if m.document == nil || m.document.Kind != "mapping" {
		return []Diagnostic{report(nil, "role metadata must be one YAML mapping", "Write the metadata as one mapping that starts with schema: 1.")}, false
	}
	kind, value := EffectiveScalar(m.schema)
	version, err := strconv.Atoi(value)
	if m.schema == nil || kind != "number" || err != nil || !slices.Contains(supportedRoleSchemas, version) {
		return []Diagnostic{report(m.schema, fmt.Sprintf("unsupported role metadata schema %q", value), "Use a schema version this linter supports: schema: 1.")}, false
	}
	var ds []Diagnostic
	data, origin, available, found := p.roleSchema(version)
	switch {
	case !available:
		// No Saltbox checkout: the load already noted the skipped checks.
	case !found:
		ds = append(ds, report(m.schema, fmt.Sprintf("schema %d has no schema file %s", version, origin), "Add the frozen schema file for this version to Saltbox's schema folder."))
	default:
		schema, err := compileRoleSchema(data)
		if err != nil {
			ds = append(ds, report(m.schema, fmt.Sprintf("%s does not compile: %v", origin, err), "Fix the schema file; metadata cannot be checked against it."))
			break
		}
		var invalid *jsonschema.ValidationError
		if err := schema.Validate(metadataJSON(m.document)); errors.As(err, &invalid) {
			seen := map[string]bool{}
			for _, leaf := range schemaLeaves(invalid, nil) {
				text := leaf.ErrorKind.LocalizedString(schemaMessages)
				where := "/" + strings.Join(leaf.InstanceLocation, "/")
				if seen[where+text] {
					continue
				}
				seen[where+text] = true
				node := nodeAt(m.document, leaf.InstanceLocation)
				// An unknown key is reported on the key itself.
				if extra, ok := leaf.ErrorKind.(*schemakind.AdditionalProperties); ok && node != nil && len(extra.Properties) > 0 {
					for _, entry := range node.Entries {
						if entry.Key != nil && entry.Key.Value == extra.Properties[0] {
							node = entry.Key
						}
					}
				}
				ds = append(ds, report(node, fmt.Sprintf("%s at %s: %s", origin, where, text), schemaHint(leaf)))
			}
		}
	}
	ds = append(ds, metadataStyle(m, report, quoting)...)
	ds = append(ds, metadataTemplates(m, report)...)
	ds = append(ds, metadataOldNames(m, report)...)
	retired := m.document.Get("retired")
	switch {
	case m.retired && retired == nil:
		ds = append(ds, report(nil, "retired role metadata needs retired: \"YYYY-MM-DD\"", "Add the date the role was removed."))
	case !m.retired && retired != nil:
		ds = append(ds, report(retired, "retired: is only allowed in roles_retired/<role>.yml", "Remove retired: from a live role's metadata."))
	}
	return ds, true
}

// metadataOldNames applies sb's rule that an old name means one thing in a
// file: never a key of renamed_from, never listed under two keys. sb refuses
// the file for either, so announcements-role's ANN-C050 follows too. A name
// listed twice under one key is the schema's uniqueItems.
func metadataOldNames(m *roleMeta, report func(*Node, string, string) Diagnostic) []Diagnostic {
	keys := map[string]bool{}
	if renamed := m.document.Get("renamed_from"); renamed != nil && renamed.Kind == "mapping" {
		for _, entry := range renamed.Entries {
			if entry.Key != nil {
				keys[entry.Key.Value] = true
			}
		}
	}
	first := map[string]renamedName{}
	var ds []Diagnostic
	for _, name := range m.renamed {
		at := "renamed_from." + name.key
		if keys[name.old] {
			ds = append(ds, report(name.node, fmt.Sprintf("`%s` lists `%s`, which is also a key of `renamed_from`", at, name.old), "An old name is retired, so it can't also be a variable renamed_from keeps: remove it from one of the two."))
		}
		earlier, listed := first[name.old]
		switch {
		case !listed:
			first[name.old] = name
		case earlier.key != name.key:
			d := report(name.node, fmt.Sprintf("`%s` lists `%s`, which `renamed_from.%s` lists too", at, name.old, earlier.key), "An old name stands for one variable: list it under only one key.")
			d.Related = []RelatedLocation{{Path: m.source.Path, Span: earlier.node.Span, Message: "renamed_from lists the old name here first"}}
			ds = append(ds, d)
		}
	}
	return ds
}

// metadataStyle checks the representation rules: double-quoted strings, a
// plain integer version, and no anchors, aliases or tags.
func metadataStyle(m *roleMeta, report func(*Node, string, string) Diagnostic, quoting bool) []Diagnostic {
	var ds []Diagnostic
	var walk func(*Node, bool)
	walk = func(n *Node, key bool) {
		if n == nil {
			return
		}
		switch {
		case n.Kind == "alias" || n.Anchor != "":
			ds = append(ds, report(n, "role metadata cannot use anchors or aliases", "Write each value out in full."))
			return
		case n.Tag != "":
			ds = append(ds, report(n, "role metadata cannot use YAML tags", "Remove the tag."))
			return
		}
		for _, entry := range n.Entries {
			walk(entry.Key, true)
			if entry.Key != nil && entry.Key.Value == "schema" && n == m.document {
				if entry.Value != nil && (entry.Value.Kind != "number" || entry.Value.Style != "plain") {
					ds = append(ds, report(entry.Value, "schema must be a plain integer", "Write schema: 1 without quotes."))
				}
				continue
			}
			walk(entry.Value, false)
		}
		for _, item := range n.Items {
			walk(item, false)
		}
		if quoting && !key && n.Kind == "string" && n.Style != "double-quoted" {
			ds = append(ds, report(n, "role metadata strings must be double-quoted", "Quote the value with double quotes, so YAML 1.1 and 1.2 readers read it alike."))
		}
	}
	walk(m.document, false)
	return ds
}

var placeholderPattern = regexp.MustCompile(`\{([a-z.]+)\}`)

// schemaPlaceholders are the only placeholders schema 1 has. The schema's
// template pattern rejects any other, such as the removed {parent.*} forms.
var schemaPlaceholders = []string{"appdata", "name", "folder"}

// metadataTemplates applies the placeholder rules per field, which the
// schema's shared template pattern cannot express. Templates appear only in
// a role's own folder and location.
func metadataTemplates(m *roleMeta, report func(*Node, string, string) Diagnostic) []Diagnostic {
	if m.paths == nil || m.shared != nil {
		return nil
	}
	folder := m.paths.Get("folder")
	var ds []Diagnostic
	for _, field := range []struct {
		name string
		node *Node
	}{{"folder", folder}, {"location", m.paths.Get("location")}} {
		if field.node == nil || field.node.Kind != "string" {
			continue
		}
		text := field.node.Value
		matches := placeholderPattern.FindAllStringSubmatchIndex(text, -1)
		// The schema reports a template with a placeholder schema 1 lacks;
		// judging the rest of it would report the same mistake twice.
		if slices.ContainsFunc(matches, func(match []int) bool { return !slices.Contains(schemaPlaceholders, text[match[2]:match[3]]) }) {
			continue
		}
		var problems []string
		for i, match := range matches {
			placeholder := text[match[2]:match[3]]
			switch {
			case field.name == "folder" && placeholder != "name":
				problems = append(problems, fmt.Sprintf("a folder uses only {name}, not {%s}", placeholder))
			case field.name == "location" && placeholder == "appdata" && (i > 0 || match[0] != 0):
				problems = append(problems, "{appdata} can only start a location")
			case field.name == "location" && placeholder == "folder" && folder == nil:
				problems = append(problems, "{folder} in a location needs a folder in the same paths")
			}
		}
		switch field.name {
		case "folder":
			if strings.HasPrefix(text, "/") {
				problems = append(problems, "a folder must be relative")
			}
		case "location":
			if !strings.HasPrefix(text, "{appdata}/") {
				problems = append(problems, "a location must start with {appdata}/")
			}
		}
		components := strings.Split(placeholderPattern.ReplaceAllString(strings.TrimPrefix(text, "/"), "x"), "/")
		if slices.ContainsFunc(components, func(c string) bool { return c == "" || c == "." || c == ".." }) {
			problems = append(problems, "a path cannot have empty, . or .. components")
		}
		for _, problem := range problems {
			ds = append(ds, report(field.node, problem, "Follow the placeholder rules in Saltbox's schema/saltbox_role.v1.md: a folder is relative and uses only {name}; a location starts with {appdata}/ and may use {name} and {folder}."))
		}
	}
	return ds
}

// metadataTargets checks the rules that need other files: the shared_with
// target, renamed variables and where retired metadata may live.
func metadataTargets(p *Project, m *roleMeta, report func(*Node, string, string) Diagnostic) []Diagnostic {
	var ds []Diagnostic
	catalog := projectRoleCatalog(p)
	known := p.Name != "sandbox" || p.saltbox != nil
	if m.retired && catalog.local[m.role] != nil {
		ds = append(ds, report(nil, fmt.Sprintf("role %q is both live and retired in this repository", m.role), "Remove the live role or its roles_retired file."))
	}
	if m.shared != nil && m.shared.Kind == "string" && known {
		target := catalog.lookup(m.shared.Value)
		switch {
		case target == nil:
			ds = append(ds, report(m.shared, fmt.Sprintf("shared_with names role %q, which has no metadata", m.shared.Value), "Name a role with metadata."))
		case target.single == nil || target.paths == nil || target.shared != nil:
			ds = append(ds, report(m.shared, fmt.Sprintf("shared_with role %q must be single-instance with its own folder and location", m.shared.Value), "Share paths only with a single-instance role that declares its own paths."))
		}
	}
	if m.retired {
		return ds
	}
	owned := map[string]bool{}
	for _, key := range m.ownedKeys() {
		owned[key.name] = !key.old
	}
	defined := map[string]bool{}
	for _, source := range p.Sources {
		if source.Kind == Defaults && source.RolePath == m.source.RolePath {
			for _, declaration := range sourceVariableDeclarations(source) {
				defined[declaration.Name] = true
			}
		}
	}
	reported := map[*Node]bool{}
	for _, name := range m.renamed {
		if reported[name.keyNode] {
			continue
		}
		reported[name.keyNode] = true
		switch {
		case !strings.HasPrefix(name.key, m.role+"_"):
			ds = append(ds, report(name.keyNode, fmt.Sprintf("renamed_from key %q does not start with %q", name.key, m.role+"_"), "List only this role's own variables."))
		case !owned[name.key] && !defined[name.key]:
			ds = append(ds, report(name.keyNode, fmt.Sprintf("renamed_from key %q is neither owned by this metadata nor defined in the role's defaults", name.key), "Name the variable that replaced the old names."))
		}
	}
	return append(ds, metadataOldNamesAcrossRoles(catalog, m, report)...)
}

// metadataOldNamesAcrossRoles keeps an old name to one meaning across the
// live roles, Saltbox's and Sandbox's as one namespace: no other role lists
// it, and it is no role's current variable, one the metadata owns or a key
// of a renamed_from. Each role's file reports its own entry; retired roles
// take no part.
func metadataOldNamesAcrossRoles(catalog *roleCatalog, m *roleMeta, report func(*Node, string, string) Diagnostic) []Diagnostic {
	if len(m.renamed) == 0 {
		return nil
	}
	const current = "An old name is retired, so it can't be a variable in use: remove it from renamed_from."
	var ds []Diagnostic
	related := func(d Diagnostic, other *roleMeta, node *Node, message string) Diagnostic {
		if !other.external {
			d.Related = []RelatedLocation{{Path: other.source.Path, Span: node.Span, Message: message}}
		}
		return d
	}
	// use is what one other role does with an old name.
	type use struct {
		owned  []ownedKey
		key    *Node
		listed *ownedKey
	}
	own := m.ownedKeys()
	for _, name := range m.renamed {
		at := "renamed_from." + name.key
		// An old name that is also a key of this renamed_from is
		// metadataOldNames' case.
		for _, key := range own {
			if !key.old && key.name == name.old && !slices.ContainsFunc(m.renamed, func(r renamedName) bool { return r.key == name.old }) {
				ds = append(ds, report(name.node, fmt.Sprintf("`%s` lists `%s`, which this role's metadata owns", at, name.old), current))
			}
		}
		// The catalog indexes every live role's owned names, old names and
		// renamed_from keys, so an old name costs two lookups however many
		// roles the project has.
		var others []*roleMeta
		var uses map[*roleMeta]*use
		find := func(other *roleMeta) *use {
			if uses == nil {
				uses = map[*roleMeta]*use{}
			}
			u := uses[other]
			if u == nil {
				u = &use{}
				uses[other] = u
				others = append(others, other)
			}
			return u
		}
		for _, key := range catalog.owned[name.old] {
			if key.meta.role == m.role {
				continue
			}
			u := find(key.meta)
			if !key.old {
				u.owned = append(u.owned, key)
			} else if u.listed == nil {
				u.listed = &key
			}
		}
		for _, key := range catalog.renamedKeys[name.old] {
			if key.meta.role != m.role {
				if u := find(key.meta); u.key == nil {
					u.key = key.node
				}
			}
		}
		slices.SortFunc(others, func(a, b *roleMeta) int { return catalog.order[a] - catalog.order[b] })
		for _, other := range others {
			u := uses[other]
			// Saltbox's files have no related location in the project, so the
			// message names the file.
			who, in := fmt.Sprintf("role `%s`", other.role), ""
			if other.external {
				who, in = fmt.Sprintf("the Saltbox role `%s`", other.role), fmt.Sprintf(" (%s)", other.describe())
			}
			for _, key := range u.owned {
				ds = append(ds, related(report(name.node, fmt.Sprintf("`%s` lists `%s`, which the metadata of %s owns%s", at, name.old, who, in), current), other, key.node, "the metadata owns it here"))
			}
			if len(u.owned) == 0 && u.key != nil {
				ds = append(ds, related(report(name.node, fmt.Sprintf("`%s` lists `%s`, which is a key of `renamed_from` in %s%s", at, name.old, who, in), current), other, u.key, "renamed_from keeps the variable here"))
			}
			if u.listed != nil {
				ds = append(ds, related(report(name.node, fmt.Sprintf("`%s` lists `%s`, which is also listed in `renamed_from.%s` of %s%s", at, name.old, u.listed.replacement, who, in), "An old name stands for one variable of one role: list it in only one role's renamed_from."), other, u.listed.node, "renamed_from lists the old name here too"))
			}
		}
	}
	return ds
}

// checkRoleRenamedReference rejects uses of renamed_from old names: reads in
// Jinja, assignments in task vars and set_fact, and role_var lookups that
// reach an old name, as the role-level name or as a per-instance key.
func checkRoleRenamedReference(p *Project, s *Source) []Diagnostic {
	if p == nil {
		return nil
	}
	catalog := projectRoleCatalog(p)
	old := map[string]ownedKey{}
	for name, owners := range catalog.owned {
		for _, owner := range owners {
			if owner.old {
				old[name] = owner
			}
		}
	}
	if len(old) == 0 {
		return nil
	}
	var ds []Diagnostic
	report := func(span Span, name, use, expected string) {
		owner := old[name]
		if expected == "" {
			expected = fmt.Sprintf("Use %s instead.", owner.replacement)
		}
		d := Diagnostic{Path: s.Path, RuleID: "role-renamed-reference", Severity: "error", Span: span, Message: fmt.Sprintf("%s old name %q, renamed to %q in %s", use, name, owner.replacement, owner.meta.describe()), Expected: expected}
		if !owner.meta.external {
			d.Related = []RelatedLocation{{Path: owner.meta.source.Path, Span: owner.node.Span, Message: "renamed_from lists the old name here"}}
		}
		ds = append(ds, d)
	}
	expressions := RuntimeExpressions(s)
	if s.Kind == Template {
		expressions = scanTemplate(s).expressions
	}
	for _, expression := range expressions {
		for _, token := range VariableReads(expression) {
			if _, found := old[token.Text]; found {
				report(token.Span, token.Text, "reads", "")
			}
		}
	}
	if s.Kind == Template {
		return ds
	}
	for _, read := range sourceRoleReferences(s) {
		if read.Target == "" || read.TargetKind == "dynamic" {
			continue
		}
		instances := lookupInstances(catalog, read)
		for _, suffix := range read.Suffixes {
			name := read.Target + "_role" + suffix
			if suffix == "_name" {
				name = read.Target + suffix
			}
			span := Span(read.Location.Span)
			if _, found := old[name]; found {
				report(span, name, "looks up", "")
			}
			seen := map[string]bool{name: true}
			for _, instance := range instances {
				for _, key := range []string{instance + suffix, strings.ReplaceAll(instance, "-", "_") + suffix} {
					if _, found := old[key]; found && !seen[key] {
						seen[key] = true
						report(span, key, fmt.Sprintf("looks up, as instance %q's per-instance key,", instance), fmt.Sprintf("role_var still reads %s for instance %s, so it is not a rename: remove it from renamed_from in %s.", key, instance, old[key].meta.describe()))
					}
				}
			}
		}
	}
	for _, task := range TasksIn(s) {
		var entries []Entry
		if task.Vars != nil && task.Vars.Kind == "mapping" {
			entries = append(entries, task.Vars.Entries...)
		}
		if task.Module == "set_fact" {
			entries = append(entries, task.mappingArgumentEntries()...)
		}
		for _, entry := range entries {
			if entry.Key != nil && entry.Key.Kind == "string" {
				if _, found := old[entry.Key.Value]; found {
					report(entry.Key.Span, entry.Key.Value, "sets", "")
				}
			}
		}
	}
	return ds
}

// lookupInstances lists the instances whose per-instance keys a role_var
// lookup may read: its literal instance argument, or else the role's own
// name and the instances its metadata declares. A dynamic instance argument
// names none that can be known.
func lookupInstances(catalog *roleCatalog, read RoleReference) []string {
	if read.instanceArgument {
		if read.instance == "" {
			return nil
		}
		return []string{read.instance}
	}
	instances := []string{read.Target}
	if m := catalog.lookup(read.Target); m != nil {
		if m.single != nil && m.single.Kind == "string" {
			instances = append(instances, m.single.Value)
		}
		if m.multi != nil {
			for _, item := range m.multi.Items {
				if item.Kind == "string" {
					instances = append(instances, item.Value)
				}
			}
		}
	}
	return instances
}
