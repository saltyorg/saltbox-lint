package lint

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// Candidate spellings authorize context reads, not ownership. Only admitted
// role defaults declarations can establish a namespace below.
func declarationRolePrefixes(name string) []string {
	var prefixes []string
	for i := range len(name) {
		if name[i] == '_' && i > 0 {
			prefixes = append(prefixes, name[:i])
		}
	}
	return prefixes
}

func roleNamespaceDirectories(source *Source) []string {
	dirs := map[string]bool{}
	for _, declaration := range topLevelDeclarations(source) {
		if !defaultVariableName.MatchString(declaration.Name) {
			continue
		}
		for _, prefix := range declarationRolePrefixes(declaration.Name) {
			if prefix == source.Role {
				continue
			}
			for _, role := range referenceRolePaths(source, prefix) {
				// meta holds the role metadata, which owns a namespace too.
				for _, kind := range []string{"defaults", "tasks", "handlers", "vars", "meta"} {
					dirs[path.Join(role, kind)] = true
				}
			}
		}
	}
	return sortedKeys(dirs)
}

func roleNamespaceOwners(project *Project) map[string][]RelatedLocation {
	if project == nil {
		return nil
	}
	if project.analysis != nil && project.analysis.namespaces != nil {
		return project.analysis.namespaces
	}
	type anchor struct {
		role     string
		location RelatedLocation
		rank     int
	}
	anchors := map[string]anchor{}
	for _, name := range sortedKeys(project.Sources) {
		source := project.Sources[name]
		if source == nil || source.Role == "" || source.RolePath == "" || len(source.parseDiagnostics) > 0 {
			continue
		}
		// A role's metadata defines its variables, so it establishes the
		// namespace even for a role without defaults. A role's defaults sort
		// first and keep anchoring roles that have both.
		if meta := parseRoleMeta(source); meta != nil && meta.version == 1 && !meta.retired && source.Kind == RoleMetadata {
			if _, ok := anchors[source.RolePath]; !ok {
				node := meta.single
				if node == nil {
					node = meta.multi
				}
				if node == nil {
					node = meta.document
				}
				anchors[source.RolePath] = anchor{role: source.Role, rank: 1, location: RelatedLocation{
					Path: source.Path, Span: node.Span,
					Message: fmt.Sprintf("role %q owns the %q variable namespace", source.Role, source.Role+"_"),
				}}
			}
			continue
		}
		if source.Kind != Defaults {
			continue
		}
		declarations := topLevelDeclarations(source)
		if len(declarations) == 0 {
			continue
		}
		span, rank := declarations[0].Key.Span, 1
		for _, declaration := range declarations {
			if declaration.Name == source.Role+"_name" {
				span, rank = declaration.Key.Span, 2
				break
			}
		}
		if prior, ok := anchors[source.RolePath]; ok && prior.rank >= rank {
			continue
		}
		anchors[source.RolePath] = anchor{role: source.Role, rank: rank, location: RelatedLocation{
			Path: source.Path, Span: span,
			Message: fmt.Sprintf("role %q owns the %q variable namespace", source.Role, source.Role+"_"),
		}}
	}
	owners := map[string][]RelatedLocation{}
	for _, rolePath := range sortedKeys(anchors) {
		owner := anchors[rolePath]
		owners[owner.role] = append(owners[owner.role], owner.location)
	}
	if project.analysis != nil {
		project.analysis.namespaces = owners
	}
	return owners
}

func namespaceSourceReads(project *Project, source *Source) []RoleReference {
	if project.analysis != nil {
		if reads, ok := project.analysis.namespaceReads[source]; ok {
			return reads
		}
	}
	reads := sourceRoleReferencesFrom(source, analysisRuntimeExpressions(project, source))
	if project.analysis != nil {
		if project.analysis.namespaceReads == nil {
			project.analysis.namespaceReads = map[*Source][]RoleReference{}
		}
		project.analysis.namespaceReads[source] = reads
	}
	return reads
}

// These locations explain literal reads, not evaluated resolution or cycles.
// Unrelated callers cannot widen a selected-file diagnostic beyond its
// declared namespace context.
func relatedNamespaceReads(project *Project, source *Source, key string, ownerPrefixes []string) []RelatedLocation {
	if project == nil {
		return nil
	}
	targets, roles := map[string]bool{}, map[string]bool{}
	for _, prefix := range ownerPrefixes {
		target := strings.TrimSuffix(prefix, "_")
		targets[target] = true
		for _, role := range referenceRolePaths(source, target) {
			roles[role] = true
		}
	}
	// An analysis lists the roles' sources; otherwise every source is
	// filtered. Either way they're read in name order.
	var contexts []*Source
	if project.analysis != nil {
		if project.Sources[source.Path] == source {
			contexts = append(contexts, source)
		}
		for role := range roles {
			for _, context := range project.analysis.roles[role] {
				if context != source {
					contexts = append(contexts, context)
				}
			}
		}
		slices.SortFunc(contexts, func(a, b *Source) int { return strings.Compare(a.Path, b.Path) })
	} else {
		for _, name := range sortedKeys(project.Sources) {
			if context := project.Sources[name]; context == source || context != nil && roles[context.RolePath] {
				contexts = append(contexts, context)
			}
		}
	}
	var related []RelatedLocation
	for _, context := range contexts {
		if context == nil || context.Kind == Template || len(context.parseDiagnostics) > 0 {
			continue
		}
		for _, read := range namespaceSourceReads(project, context) {
			if read.LookupKind != "role_var" || read.TargetKind != "explicit" || read.State == "dynamic" || !targets[read.Target] {
				continue
			}
			for _, suffix := range read.Suffixes {
				if key != read.Target+suffix && (suffix == "_name" || key != read.Target+"_role"+suffix) {
					continue
				}
				related = append(related, RelatedLocation{Path: context.Path, Span: Span(read.Location.Span),
					Message: fmt.Sprintf("explicit role_var read of %q in role %q; runtime instance resolution is not evaluated", suffix, read.Target)})
			}
		}
	}
	return related
}
