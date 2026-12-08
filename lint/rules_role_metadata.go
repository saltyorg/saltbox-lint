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

func schemaLeaves(e *jsonschema.ValidationError, out []*jsonschema.ValidationError) []*jsonschema.ValidationError {
	if len(e.Causes) == 0 {
		return append(out, e)
	}
	for _, cause := range e.Causes {
		out = schemaLeaves(cause, out)
	}
	return out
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
	m := parseRoleMeta(s)
	if m == nil {
		return nil
	}
	report := func(n *Node, message, expected string) Diagnostic {
		return Diagnostic{Path: s.Path, RuleID: "role-metadata-schema", Severity: "error", Span: metadataSpan(m, n), Message: message, Expected: expected}
	}
	if m.document == nil || m.document.Kind != "mapping" {
		return []Diagnostic{report(nil, "role metadata must be one YAML mapping", "Write the metadata as one mapping that starts with schema: 1.")}
	}
	kind, value := EffectiveScalar(m.schema)
	version, err := strconv.Atoi(value)
	if m.schema == nil || kind != "number" || err != nil || !slices.Contains(supportedRoleSchemas, version) {
		return []Diagnostic{report(m.schema, fmt.Sprintf("unsupported role metadata schema %q", value), "Use a schema version this linter supports: schema: 1.")}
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
				ds = append(ds, report(node, fmt.Sprintf("%s at %s: %s", origin, where, text), "Follow the role metadata schema; see Saltbox's schema/saltbox_role.v1.md."))
			}
		}
	}
	ds = append(ds, metadataStyle(m, report)...)
	ds = append(ds, metadataTemplates(m, report)...)
	ds = append(ds, metadataTargets(p, m, report)...)
	return ds
}

// metadataStyle checks the representation rules: double-quoted strings, a
// plain integer version, and no anchors, aliases or tags.
func metadataStyle(m *roleMeta, report func(*Node, string, string) Diagnostic) []Diagnostic {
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
		if !key && n.Kind == "string" && n.Style != "double-quoted" {
			ds = append(ds, report(n, "role metadata strings must be double-quoted", "Quote the value with double quotes, so YAML 1.1 and 1.2 readers read it alike."))
		}
	}
	walk(m.document, false)
	return ds
}

var placeholderPattern = regexp.MustCompile(`\{([a-z.]+)\}`)

type templateField struct {
	node    *Node
	field   string // folder, location or name
	sidecar bool
	folder  bool // a folder is declared or defaulted for {folder}
}

func (m *roleMeta) templates() []templateField {
	var fields []templateField
	if m.paths != nil && m.shared == nil {
		fields = append(fields, templateField{m.paths.Get("folder"), "folder", false, true}, templateField{m.paths.Get("location"), "location", false, true})
	}
	for _, sidecar := range m.sidecars {
		hasFolder := !sidecar.existing || sidecar.folder != nil
		fields = append(fields, templateField{sidecar.name, "name", true, false}, templateField{sidecar.folder, "folder", true, false}, templateField{sidecar.location, "location", true, hasFolder})
	}
	return fields
}

// metadataTemplates applies the placeholder rules per field, which the
// schema's shared template pattern cannot express.
func metadataTemplates(m *roleMeta, report func(*Node, string, string) Diagnostic) []Diagnostic {
	var ds []Diagnostic
	for _, field := range m.templates() {
		if field.node == nil || field.node.Kind != "string" {
			continue
		}
		text := field.node.Value
		var problems []string
		for i, match := range placeholderPattern.FindAllStringSubmatchIndex(text, -1) {
			placeholder := text[match[2]:match[3]]
			switch {
			case strings.HasPrefix(placeholder, "parent.") && !field.sidecar:
				problems = append(problems, fmt.Sprintf("{%s} is only allowed in sidecars", placeholder))
			case field.field == "folder" && !slices.Contains([]string{"name", "parent.name", "parent.folder"}, placeholder):
				problems = append(problems, fmt.Sprintf("a folder uses only {name}, {parent.name} and {parent.folder}, not {%s}", placeholder))
			case field.field == "name" && placeholder != "parent.name":
				problems = append(problems, fmt.Sprintf("a sidecar name uses only {parent.name}, not {%s}", placeholder))
			case field.field == "location" && (placeholder == "appdata" || placeholder == "parent.location") && (i > 0 || match[0] != 0):
				problems = append(problems, fmt.Sprintf("{%s} can only start a location", placeholder))
			case field.field == "location" && placeholder == "folder" && !field.folder:
				problems = append(problems, "{folder} needs a declared folder in an existing-shape sidecar")
			}
		}
		switch field.field {
		case "folder":
			if strings.HasPrefix(text, "/") {
				problems = append(problems, "a folder must be relative")
			}
		case "location":
			if text != "{parent.location}" && !strings.HasPrefix(text, "{appdata}/") && !strings.HasPrefix(text, "{parent.location}/") {
				problems = append(problems, "a location must be {parent.location} or start with {appdata}/ or {parent.location}/")
			}
		case "name":
			if strings.Contains(text, "/") {
				problems = append(problems, "a sidecar name cannot contain /")
			}
		}
		if field.field != "name" {
			components := strings.Split(placeholderPattern.ReplaceAllString(strings.TrimPrefix(text, "/"), "x"), "/")
			if slices.ContainsFunc(components, func(c string) bool { return c == "" || c == "." || c == ".." }) {
				problems = append(problems, "a path cannot have empty, . or .. components")
			}
		}
		for _, problem := range problems {
			ds = append(ds, report(field.node, problem, "Follow the placeholder rules in Saltbox's schema/saltbox_role.v1.md."))
		}
	}
	return ds
}

// metadataTargets checks the rules that need other files: role targets,
// renamed variables and where retired metadata may live.
func metadataTargets(p *Project, m *roleMeta, report func(*Node, string, string) Diagnostic) []Diagnostic {
	var ds []Diagnostic
	catalog := projectRoleCatalog(p)
	known := p.Name != "sandbox" || p.saltbox != nil
	retired := m.document.Get("retired")
	switch {
	case m.retired && retired == nil:
		ds = append(ds, report(nil, "retired role metadata needs retired: \"YYYY-MM-DD\"", "Add the date the role was removed."))
	case !m.retired && retired != nil:
		ds = append(ds, report(retired, "retired: is only allowed in roles_retired/<role>.yml", "Remove retired: from a live role's metadata."))
	}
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
	for _, sidecar := range m.sidecars {
		if !known || catalog.lookup(sidecar.role) != nil {
			continue
		}
		node := sidecar.key
		if sidecar.value != nil && sidecar.value.Get("role") != nil {
			node = sidecar.value.Get("role")
		}
		ds = append(ds, report(node, fmt.Sprintf("sidecar role %q has no metadata", sidecar.role), "Name a role with metadata in roles/ or roles_retired/."))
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
	return ds
}

// checkRoleRenamedReference rejects uses of renamed_from old names: reads in
// Jinja, assignments in task vars and set_fact, and role_var lookups whose
// role-level name is an old name. A per-instance key that is also an old name
// still works through role_var, so alias lookups are not reported.
func checkRoleRenamedReference(p *Project, s *Source) []Diagnostic {
	if p == nil {
		return nil
	}
	old := map[string]ownedKey{}
	for name, owners := range projectRoleCatalog(p).owned {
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
	report := func(span Span, name, use string) {
		owner := old[name]
		d := Diagnostic{Path: s.Path, RuleID: "role-renamed-reference", Severity: "error", Span: span, Message: fmt.Sprintf("%s old name %q, renamed to %q in %s", use, name, owner.replacement, owner.meta.describe()), Expected: fmt.Sprintf("Use %s instead.", owner.replacement)}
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
				report(token.Span, token.Text, "reads")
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
		for _, suffix := range read.Suffixes {
			name := read.Target + "_role" + suffix
			if suffix == "_name" {
				name = read.Target + suffix
			}
			if _, found := old[name]; found {
				report(Span(read.Location.Span), name, "looks up")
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
					report(entry.Key.Span, entry.Key.Value, "sets")
				}
			}
		}
	}
	return ds
}
