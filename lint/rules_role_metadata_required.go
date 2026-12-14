package lint

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

const roleMetadataRequiredRule = "role-metadata-required"

// requiredMetadataKinds are the role sources whose uses make a role need its
// metadata file. Directory checks and a role's context read all of them.
var requiredMetadataKinds = []Kind{Defaults, Tasks, Handlers, Vars, Template}

// metadataUse is the first place in a role that needs its metadata file: a
// loop over the role's instances, or a read or role_var lookup of its name
// or one of its _role_paths_ variables.
type metadataUse struct {
	source  *Source
	span    Span
	message string
}

// projectHasRoleMetadata reports whether the project has any role metadata
// file of its own, live or retired. Until it has one, the project hasn't
// moved to role metadata and role-metadata-required reports nothing. Saltbox's
// files, which a Sandbox project reads, don't count: Sandbox moves on its own.
func projectHasRoleMetadata(p *Project) bool {
	if p.analysis != nil && p.analysis.hasRoleMetadata != nil {
		return *p.analysis.hasRoleMetadata
	}
	found := false
	for _, s := range p.Sources {
		if s != nil && s.ExclusionReason == "" && (s.Kind == RoleMetadata || s.Kind == RetiredRole) {
			found = true
			break
		}
	}
	if p.analysis != nil {
		p.analysis.hasRoleMetadata = &found
	}
	return found
}

// roleHasOwnMetadata reports whether the role directory has its own metadata
// file, whatever it holds: role-metadata-schema judges the file.
func roleHasOwnMetadata(p *Project, rolePath string) bool {
	s := p.Sources[rolePath+"/meta/"+roleMetadataFile]
	return s != nil && s.ExclusionReason == "" && s.Kind == RoleMetadata
}

// firstMetadataUse finds the role's first use, in path order and then in
// source order, so that every check of the role, whichever of its files it
// selects, anchors the one finding at the same place.
func firstMetadataUse(p *Project, s *Source) *metadataUse {
	if p.analysis != nil {
		if use, ok := p.analysis.metadataUses[s.RolePath]; ok {
			return use
		}
	}
	var first *metadataUse
	for _, source := range traefikRoleSources(p, s, requiredMetadataKinds...) {
		if source.ExclusionReason != "" || len(source.parseDiagnostics) > 0 || source.Role != s.Role {
			continue
		}
		if first = sourceMetadataUse(p, source); first != nil {
			break
		}
	}
	if p.analysis != nil {
		if p.analysis.metadataUses == nil {
			p.analysis.metadataUses = map[string]*metadataUse{}
		}
		p.analysis.metadataUses[s.RolePath] = first
	}
	return first
}

// sourceMetadataUse is the first use in one source of its role's instances
// loop, name or _role_paths_ variables. It reads the same expressions and
// role_var lookups as the other role metadata rules.
func sourceMetadataUse(p *Project, s *Source) *metadataUse {
	role := s.Role
	var first *metadataUse
	consider := func(span Span, message string) {
		if first == nil || span.Start < first.span.Start {
			first = &metadataUse{source: s, span: span, message: message}
		}
	}
	if s.Kind == Tasks {
		instances := role + "_instances"
		for _, task := range TasksIn(s) {
			if !loopsOver(task, instances) {
				continue
			}
			loop := taskLoop(task)
			span := loop.Key.Span
			if loop.Value != nil {
				span = loop.Value.Span
			}
			consider(span, fmt.Sprintf("loops over `%s`", instances))
		}
	}
	ownsName := func(name string) bool {
		return name == role+"_name" || strings.HasPrefix(name, role+"_role_paths_")
	}
	for _, expression := range analysisRuntimeExpressions(p, s) {
		for _, token := range VariableReads(expression) {
			if ownsName(token.Text) {
				consider(token.Span, fmt.Sprintf("reads `%s`", token.Text))
			}
		}
	}
	// Only the bare role_var lookup counts: the reference index treats a
	// qualified name, such as saltbox.core.role_var, as an external plugin
	// whose contract it doesn't know, and reads no suffix from it.
	for _, read := range namespaceSourceReads(p, s) {
		if read.LookupKind != "role_var" || read.Target != role || slices.Contains(read.Reasons, "local-callee-binding") {
			continue
		}
		for _, suffix := range read.Suffixes {
			name := role + "_role" + suffix
			if suffix == "_name" {
				name = role + suffix
			}
			if ownsName(name) {
				consider(Span(read.Location.Span), fmt.Sprintf("looks up `%s`", name))
			}
		}
	}
	return first
}

// metadataRequired reports whether the role of s needs a metadata file it
// doesn't have: the project has moved to role metadata, the role uses what
// its metadata would define, and nonstandard_roles doesn't exempt it.
func metadataRequired(p *Project, s *Source) *metadataUse {
	if p == nil || s.Role == "" || s.RolePath == "" || !slices.Contains(requiredMetadataKinds, s.Kind) {
		return nil
	}
	if _, exempt := p.configuration.nonstandardRoles[s.Role]; exempt {
		return nil
	}
	if !projectHasRoleMetadata(p) || roleHasOwnMetadata(p, s.RolePath) {
		return nil
	}
	return firstMetadataUse(p, s)
}

func checkRoleMetadataRequired(p *Project, s *Source) []Diagnostic {
	use := metadataRequired(p, s)
	if use == nil || use.source != s {
		return nil
	}
	file := s.RolePath + "/meta/" + roleMetadataFile
	expected := fmt.Sprintf("Add %s with schema 1, declaring the role's instances and paths, or list %s under nonstandard_roles in .saltbox-lint with the reason it has none.", file, s.Role)
	if retired := p.Sources[retiredRolesDirectory+"/"+s.Role+".yml"]; retired != nil && retired.Kind == RetiredRole {
		expected += fmt.Sprintf(" %s is a removed role's metadata and doesn't describe this live role.", retired.Path)
	}
	return []Diagnostic{{Path: s.Path, RuleID: roleMetadataRequiredRule, Severity: "error", Span: use.span, Message: fmt.Sprintf("role `%s` %s, but has no %s", s.Role, use.message, file), Expected: expected}}
}

// roleUnread reports whether a role directory has a source the rule can't
// read uses from: YAML with errors, or a template whose syntax or
// configuration keeps its expressions from being scanned. Its uses are
// unknown, and the source's own error is reported already.
func roleUnread(p *Project, s *Source) bool {
	for _, source := range traefikRoleSources(p, s, requiredMetadataKinds...) {
		if source.ExclusionReason != "" || source.Role != s.Role {
			continue
		}
		if len(source.parseDiagnostics) > 0 {
			return true
		}
		if source.Kind == Template {
			if scan := scanProjectTemplate(p, source); len(scan.diagnostics) > 0 || scan.configurationUnavailable {
				return true
			}
		}
	}
	return false
}

// unusedNonstandardRoles reports the nonstandard_roles entries that exempt
// nothing, at each entry's role name in .saltbox-lint: the project has role
// metadata, and the role is missing, has its metadata file, or uses nothing
// that would need one. An entry for a role with a file the rule can't read
// isn't judged. Only whole-project checks see every role. It stops, with
// no findings, when the evaluation is cancelled; the caller reports that.
func unusedNonstandardRoles(p *Project) []Diagnostic {
	if len(p.configuration.nonstandardRoles) == 0 || !projectHasRoleMetadata(p) {
		return nil
	}
	ctx := context.Background()
	if p.analysis != nil {
		ctx = p.analysis.context()
	}
	anchors := map[string][]*Source{}
	for _, name := range sortedKeys(p.Sources) {
		s := p.Sources[name]
		if s != nil && s.Role != "" && s.RolePath != "" && s.Kind != RetiredRole {
			if prior := anchors[s.Role]; len(prior) == 0 || prior[len(prior)-1].RolePath != s.RolePath {
				anchors[s.Role] = append(prior, s)
			}
		}
	}
	var ds []Diagnostic
	for _, role := range sortedKeys(p.configuration.nonstandardRoles) {
		if ctx.Err() != nil {
			return nil
		}
		reason := fmt.Sprintf("the project has no role `%s`", role)
		if sources := anchors[role]; len(sources) > 0 {
			reason = fmt.Sprintf("role `%s` has its metadata file", role)
			used := false
			for _, s := range sources {
				if roleHasOwnMetadata(p, s.RolePath) {
					continue
				}
				reason = fmt.Sprintf("role `%s` doesn't loop over `%s_instances` or use `%s_name` or a `%s_role_paths_` variable, so it needs no metadata file", role, role, role, role)
				if firstMetadataUse(p, s) != nil || roleUnread(p, s) {
					used = true
				}
			}
			if used {
				continue
			}
		}
		entry := p.configuration.nonstandardRoles[role]
		ds = append(ds, Diagnostic{Path: configurationPath, RuleID: roleMetadataRequiredRule, Severity: "error", Span: entry.node.Span, Message: fmt.Sprintf("nonstandard_roles entry for `%s` exempts nothing: %s", role, reason), Expected: "Remove the entry."})
	}
	return ds
}
