package lint

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type defaultDeclaration struct {
	Name       string
	Key, Value *Node
}

var defaultVariableName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func topLevelDeclarations(source *Source) []defaultDeclaration {
	var declarations []defaultDeclaration
	if source == nil {
		return declarations
	}
	for _, document := range source.Documents {
		if document == nil || document.Kind != "mapping" {
			continue
		}
		for _, entry := range document.Entries {
			if entry.Key == nil || entry.Key.Kind != "string" {
				continue
			}
			declarations = append(declarations, defaultDeclaration{Name: entry.Key.Value, Key: entry.Key, Value: entry.Value})
		}
	}
	return declarations
}

func declarationsByName(source *Source) map[string]defaultDeclaration {
	declarations := make(map[string]defaultDeclaration)
	for _, declaration := range topLevelDeclarations(source) {
		declarations[declaration.Name] = declaration
	}
	return declarations
}

func expressionsForDeclaration(source *Source, declaration defaultDeclaration) []Expression {
	if declaration.Value == nil {
		return nil
	}
	nodes := declarationNodes(declaration.Value)
	for node := range nodes {
		if node.scalarOrigin != nil {
			return newDeclarationExpressionQuery(source).expressions(declaration)
		}
	}
	return expressionsMatching(source, func(node *Node) bool { return nodes[node] })
}

type declarationExpressionQuery struct {
	index      expressionIndex
	visited    map[*Node]uint64
	generation uint64
	matches    []indexedExpression
}

func newDeclarationExpressionQuery(source *Source) *declarationExpressionQuery {
	return &declarationExpressionQuery{index: newExpressionIndex(source), visited: make(map[*Node]uint64)}
}

func (query *declarationExpressionQuery) expressions(declaration defaultDeclaration) []Expression {
	if declaration.Value == nil {
		return nil
	}
	query.generation++
	query.matches = query.matches[:0]
	query.collect(declaration.Value)
	slices.SortFunc(query.matches, func(a, b indexedExpression) int {
		return cmp.Or(cmp.Compare(a.order, b.order), cmp.Compare(a.within, b.within))
	})
	expressions := make([]Expression, len(query.matches))
	for i, match := range query.matches {
		expressions[i] = match.expression
	}
	return expressions
}

func (query *declarationExpressionQuery) collect(node *Node) {
	if node == nil || query.visited[node] == query.generation {
		return
	}
	query.visited[node] = query.generation
	if node.scalarOrigin != nil {
		query.matches = append(query.matches, projectedArgumentExpressions(node, query.index.scalarOrders[node.scalarOrigin])...)
	} else {
		query.matches = append(query.matches, query.index.expressions[node]...)
	}
	for _, entry := range node.Entries {
		query.collect(entry.Key)
		query.collect(entry.Value)
	}
	for _, item := range node.Items {
		query.collect(item)
	}
}

func declarationNodes(value *Node) map[*Node]bool {
	nodes := make(map[*Node]bool)
	var visit func(*Node)
	visit = func(node *Node) {
		if node == nil {
			return
		}
		nodes[node] = true
		for _, entry := range node.Entries {
			visit(entry.Key)
			visit(entry.Value)
		}
		for _, item := range node.Items {
			visit(item)
		}
	}
	visit(value)
	return nodes
}

func checkRoleVariablePrefix(project *Project, source *Source) []Diagnostic {
	var diagnostics []Diagnostic
	owners := roleNamespaceOwners(project)
	var configuration projectConfiguration
	if project != nil {
		configuration = project.configuration
	}
	for _, declaration := range topLevelDeclarations(source) {
		if !defaultVariableName.MatchString(declaration.Name) {
			continue
		}
		var related []RelatedLocation
		var foreign []string
		allowedPrefix := strings.HasPrefix(declaration.Name, source.Role+"_")
		for _, owner := range configuration.namespaceSharing[source.Role] {
			allowedPrefix = allowedPrefix || strings.HasPrefix(declaration.Name, owner+"_")
		}
		for _, prefix := range declarationRolePrefixes(declaration.Name) {
			if prefix == source.Role || len(owners[prefix]) == 0 || configuration.allowsNamespace(source.Role, prefix) {
				continue
			}
			reads := relatedNamespaceReads(project, source, declaration.Name, []string{prefix + "_"})
			if strings.HasPrefix(declaration.Name, source.Role+"_") && len(reads) == 0 {
				continue
			}
			foreign = append(foreign, prefix+"_")
			related = append(related, owners[prefix]...)
			related = append(related, reads...)
		}
		expectedPrefix := source.Role + "_"
		if len(foreign) == 0 && (!strings.Contains(declaration.Name, "_role_") || allowedPrefix) {
			continue
		}
		expected := fmt.Sprintf("Use an owning-role name such as %q, beginning with %q.", expectedPrefix+declaration.Name, expectedPrefix)
		if len(foreign) > 0 {
			expected = fmt.Sprintf("Declare defaults under %q without conflicting with the foreign namespaces %s. Role-matching companion prefixes are allowed unless an explicit role_var read captures the variable. Resolve the captured lookup shown in related locations; variable-duplicate separately reports declaration clashes.", expectedPrefix, strings.Join(foreign, ", "))
		}
		diagnostics = append(diagnostics, Diagnostic{
			Path:     source.Path,
			RuleID:   "role-variable-prefix",
			Severity: "error",
			Span:     declaration.Key.Span,
			Message:  fmt.Sprintf("role default %q uses a prefix owned by another role", declaration.Name),
			Expected: expected,
			Related:  related,
		})
	}
	return diagnostics
}

var defaultsSectionOrder = []string{"Basics", "Settings", "Postgres", "Paths", "Web", "DNS", "Traefik", "Docker", "Dependencies"}

type sourceLine struct {
	Text string
	Span Span
}

func sourceLines(data []byte) []sourceLine {
	lines := make([]sourceLine, 0, 1+strings.Count(string(data), "\n"))
	for start := 0; start <= len(data); {
		end := start
		for end < len(data) && data[end] != '\n' {
			end++
		}
		contentEnd := end
		if contentEnd > start && data[contentEnd-1] == '\r' {
			contentEnd--
		}
		lines = append(lines, sourceLine{Text: string(data[start:contentEnd]), Span: Span{start, contentEnd}})
		if end == len(data) {
			break
		}
		start = end + 1
	}
	return lines
}

func checkDefaultsSections(_ *Project, source *Source) []Diagnostic {
	positions := make(map[string]int, len(defaultsSectionOrder))
	for index, section := range defaultsSectionOrder {
		positions[section] = index
	}
	lines := sourceLines(source.Data)
	seen := make(map[string]sourceLine)
	previousName := ""
	previousPosition := -1
	var diagnostics []Diagnostic
	for _, banner := range sectionBanners(source, lines) {
		line := banner.Title
		section := banner.Name
		position, canonical := positions[section]
		if !canonical || line.Text != "# "+section {
			continue
		}
		if first, duplicate := seen[section]; duplicate {
			diagnostics = append(diagnostics, Diagnostic{
				Path:     source.Path,
				RuleID:   "defaults-sections",
				Severity: "error",
				Span:     line.Span,
				Message:  fmt.Sprintf("defaults section %q is declared more than once", section),
				Expected: fmt.Sprintf("Declare the %q section once.", section),
				Related:  []RelatedLocation{{Path: source.Path, Span: first.Span, Message: "first section declaration"}},
			})
			continue
		}
		seen[section] = line
		if position < previousPosition {
			diagnostics = append(diagnostics, Diagnostic{
				Path:     source.Path,
				RuleID:   "defaults-sections",
				Severity: "error",
				Span:     line.Span,
				Message:  fmt.Sprintf("defaults section %q appears after %q", section, previousName),
				Expected: fmt.Sprintf("Place %q before %q; canonical order is %s.", section, previousName, strings.Join(defaultsSectionOrder, ", ")),
			})
			continue
		}
		previousName = section
		previousPosition = position
	}
	return diagnostics
}

func checkPathsRoleVar(_ *Project, source *Source) []Diagnostic {
	lines := sourceLines(source.Data)
	banners := sectionBanners(source, lines)
	if !slices.ContainsFunc(banners, func(banner sectionBanner) bool { return banner.Name == "Paths" }) {
		return nil
	}
	reads := sourceRoleReferences(source)
	var diagnostics []Diagnostic
	for index, banner := range banners {
		if banner.Name != "Paths" {
			continue
		}
		start, end := lines[banner.EndLine].Span.End, len(source.Data)
		if index+1 < len(banners) {
			end = banners[index+1].Title.Span.Start
		}
		for _, boundary := range source.yamlDocumentBoundaries {
			if boundary.Start > start && boundary.Start < end {
				end = boundary.Start
			}
		}
		for _, read := range reads {
			span := Span(read.Location.Span)
			if span.Start < start || span.Start >= end || (read.LookupKind != "role_var" && !strings.HasSuffix(read.LookupKind, ".role_var")) || slices.Contains(read.Reasons, "local-callee-binding") || ownPathsLocation(read, source.Role) {
				continue
			}
			diagnostics = append(diagnostics, Diagnostic{
				Path: source.Path, RuleID: "paths-role-var", Severity: "error", Span: span,
				Message:  "role_var lookup appears in the defaults Paths section",
				Expected: fmt.Sprintf("Use direct role-default references in Paths so the path set derives from the instance name; the one lookup allowed is the role's own per-instance location, lookup('role_var', '_paths_location', role='%s'). Resolve other role_var reads at consumers outside this section; no automatic rewrite is safe.", cmp.Or(source.Role, "<role>")),
				Related:  []RelatedLocation{{Path: source.Path, Span: banner.Title.Span, Message: "Paths section starts here"}},
			})
		}
	}
	return diagnostics
}

// ownPathsLocation reports the one role_var call a Paths section may make:
// lookup('role_var', '_paths_location', role='<the file's own role>'),
// which a derived path uses to follow the instance's location. The call is
// exactly these three arguments, as written: the plugin and suffix
// positional, the role by keyword, each a plain string literal in single or
// double quotes. Spacing is free. query, q, a collection name, another
// suffix or role, a missing role, an extra argument such as default= or
// instance=, or a computed string is not this call.
func ownPathsLocation(read RoleReference, role string) bool {
	args := read.call.Arguments
	if read.callee != "lookup" || role == "" || len(args) != 3 || args[0].Name != "" || args[1].Name != "" || args[2].Name != "role" {
		return false
	}
	plugin, pluginOK := jinjaStringLiteral(args[0].Tokens)
	suffix, suffixOK := jinjaStringLiteral(args[1].Tokens)
	target, targetOK := jinjaStringLiteral(args[2].Tokens)
	return pluginOK && suffixOK && targetOK && plugin == "role_var" && suffix == "_paths_location" && target == role
}

func precedingPhysicalLine(source *Source, offset int) string {
	if source == nil || offset <= 0 {
		return ""
	}
	currentStart := strings.LastIndexByte(string(source.Data[:offset]), '\n') + 1
	if currentStart == 0 {
		return ""
	}
	previousEnd := currentStart - 1
	if previousEnd > 0 && source.Data[previousEnd-1] == '\r' {
		previousEnd--
	}
	previousStart := strings.LastIndexByte(string(source.Data[:previousEnd]), '\n') + 1
	return string(source.Data[previousStart:previousEnd])
}

func checkComputedDefaultDocumentation(_ *Project, source *Source) []Diagnostic {
	prefix := source.Role + "_role_"
	var diagnostics []Diagnostic
	for _, declaration := range topLevelDeclarations(source) {
		if !strings.HasPrefix(declaration.Name, prefix) || !strings.HasSuffix(declaration.Name, "_lookup") || !defaultVariableName.MatchString(declaration.Name) {
			continue
		}
		line := precedingPhysicalLine(source, declaration.Key.Span.Start)
		if line == "# Skip docs" || line == "# Do not edit or override using the inventory" {
			continue
		}
		diagnostics = append(diagnostics, Diagnostic{
			Path:     source.Path,
			RuleID:   "computed-default-documentation",
			Severity: "error",
			Span:     declaration.Key.Span,
			Message:  fmt.Sprintf("computed default %q is exposed to generated inventory documentation", declaration.Name),
			Expected: "Put # Skip docs or # Do not edit or override using the inventory immediately above the declaration.",
		})
	}
	return diagnostics
}

func checkRoleDockerState(_ *Project, source *Source) []Diagnostic {
	var diagnostics []Diagnostic
	for _, declaration := range topLevelDeclarations(source) {
		if !strings.HasSuffix(declaration.Name, "_role_docker_state") {
			continue
		}
		diagnostics = append(diagnostics, Diagnostic{
			Path:     source.Path,
			RuleID:   "role-docker-state",
			Severity: "error",
			Span:     declaration.Key.Span,
			Message:  fmt.Sprintf("role default %q overrides container state ownership", declaration.Name),
			Expected: "Remove this state declaration; the shared Docker helper owns container state.",
		})
	}
	return diagnostics
}

func checkDockerImageContract(_ *Project, source *Source) []Diagnostic {
	declarations := declarationsByName(source)
	imageName := source.Role + "_role_docker_image"
	image, found := declarations[imageName]
	if !found {
		return nil
	}
	repoName := imageName + "_repo"
	tagName := imageName + "_tag"
	var missingDefaults []string
	for _, name := range []string{repoName, tagName} {
		if _, exists := declarations[name]; !exists {
			missingDefaults = append(missingDefaults, name)
		}
	}
	if len(missingDefaults) > 0 {
		return []Diagnostic{{
			Path:     source.Path,
			RuleID:   "docker-image-contract",
			Severity: "error",
			Span:     image.Key.Span,
			Message:  fmt.Sprintf("Docker image default %q is missing companion declarations", imageName),
			Expected: fmt.Sprintf("Define companion default(s) %s.", strings.Join(missingDefaults, ", ")),
		}}
	}
	expressions := expressionsForDeclaration(source, image)
	var missingReads []string
	for _, suffix := range []string{"_docker_image_repo", "_docker_image_tag"} {
		if !hasExplicitRoleVarLookup(expressions, suffix, source.Role) {
			missingReads = append(missingReads, suffix)
		}
	}
	if len(missingReads) == 0 {
		return nil
	}
	return []Diagnostic{{
		Path:     source.Path,
		RuleID:   "docker-image-contract",
		Severity: "error",
		Span:     image.Key.Span,
		Message:  fmt.Sprintf("Docker image default %q does not read all of its companion defaults", imageName),
		Expected: fmt.Sprintf("Read %s with explicit lookup('role_var', ..., role='%s') calls.", strings.Join(missingReads, " and "), source.Role),
	}}
}
