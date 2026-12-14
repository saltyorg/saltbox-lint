package lint

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var (
	mountListKey     = regexp.MustCompile(`^[a-z0-9_]+_role_docker_(?:volumes_(?:default|legacy|global|migration)|mounts_default)$`)
	mountRoleVar     = regexp.MustCompile(`^lookup\(\s*['"]role_var['"]\s*,\s*['"](_[a-z0-9_]+)['"]\s*(?:,\s*role\s*=\s*['"]([a-z0-9_]+)['"]\s*)?\)$`)
	mountBareName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	mountDepthLimit  = 12
	mountAppdataName = "server_appdata_path"
)

// mountEntry is one container volume or mount source as written.
type mountEntry struct {
	source string
	node   *Node
}

// mountSourceText returns the part of a volume string before the first ':'
// outside Jinja, which is the host side of the mount.
func mountSourceText(entry string) string {
	depth := 0
	for i := 0; i < len(entry); i++ {
		switch {
		case strings.HasPrefix(entry[i:], "{{"):
			depth++
			i++
		case strings.HasPrefix(entry[i:], "}}"):
			depth--
			i++
		case entry[i] == ':' && depth == 0:
			return entry[:i]
		}
	}
	return entry
}

// mountEntries reads a volumes or mounts list: strings are volume
// specifications, mappings carry a source.
func mountEntries(list *Node) []mountEntry {
	if list == nil || list.Kind != "sequence" {
		return nil
	}
	var entries []mountEntry
	for _, item := range list.Items {
		switch item.Kind {
		case "string":
			if kind, text := EffectiveScalar(item); kind == "string" {
				entries = append(entries, mountEntry{mountSourceText(text), item})
			}
		case "mapping":
			if source := item.Get("source"); source != nil {
				if kind, text := EffectiveScalar(source); kind == "string" {
					entries = append(entries, mountEntry{text, source})
				}
			}
		}
	}
	return entries
}

// mountResolver follows a mount source through the owning role's defaults.
// It stops at a *_paths_location variable (the source is the role's own
// appdata) or at server_appdata_path (the finding). Anything else it cannot
// follow with the context it has, such as another role's variables, is left
// unjudged rather than guessed.
type mountResolver struct {
	role     string
	defaults map[string]*Node
}

func newMountResolver(p *Project, s *Source) mountResolver {
	r := mountResolver{role: s.Role, defaults: map[string]*Node{}}
	for _, name := range sortedKeys(p.Sources) {
		source := p.Sources[name]
		if source.Kind != Defaults || source.RolePath != s.RolePath || source.ExclusionReason != "" {
			continue
		}
		for _, declaration := range topLevelDeclarations(source) {
			if _, exists := r.defaults[declaration.Name]; !exists {
				r.defaults[declaration.Name] = declaration.Value
			}
		}
	}
	return r
}

// reaches reports whether a source reaches server_appdata_path directly, with
// the variables followed on the way.
func (r mountResolver) reaches(text string, trail []string) (bool, []string) {
	if len(trail) > mountDepthLimit {
		return false, trail
	}
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "{{") {
		return false, trail
	}
	end := strings.Index(text, "}}")
	if end < 0 {
		return false, trail
	}
	expression := strings.TrimSpace(text[2:end])
	if match := mountRoleVar.FindStringSubmatch(expression); match != nil {
		suffix, target := match[1], cmpOr(match[2], r.role)
		if strings.HasSuffix(suffix, "_paths_location") || target != r.role {
			return false, trail
		}
		return r.reachesName(target+"_role"+suffix, trail)
	}
	if mountBareName.MatchString(expression) {
		return r.reachesName(expression, trail)
	}
	return false, trail
}

func (r mountResolver) reachesName(name string, trail []string) (bool, []string) {
	trail = append(trail, name)
	if name == mountAppdataName {
		return true, trail
	}
	if strings.HasSuffix(name, "_paths_location") {
		return false, trail
	}
	value := r.defaults[name]
	if kind, text := EffectiveScalar(value); value != nil && kind == "string" {
		return r.reaches(text, trail)
	}
	return false, trail
}

func cmpOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func checkRoleMountAppdata(p *Project, s *Source) []Diagnostic {
	if ownRoleMeta(p, s) == nil {
		return nil
	}
	var entries []mountEntry
	if s.Kind == Defaults {
		for _, declaration := range topLevelDeclarations(s) {
			if mountListKey.MatchString(declaration.Name) {
				entries = append(entries, mountEntries(declaration.Value)...)
			}
		}
	} else {
		for _, task := range TasksIn(s) {
			if task.Module == "docker_container" || task.Module == "community.docker.docker_container" {
				entries = append(entries, mountEntries(task.argument("volumes"))...)
				entries = append(entries, mountEntries(task.argument("mounts"))...)
			}
		}
	}
	if len(entries) == 0 {
		return nil
	}
	resolver := newMountResolver(p, s)
	var ds []Diagnostic
	for _, entry := range entries {
		reaches, trail := resolver.reaches(entry.source, nil)
		if !reaches || p.allowMount(s.Role, entry.source) {
			continue
		}
		via := ""
		if len(trail) > 1 {
			via = " through " + strings.Join(trail[:len(trail)-1], ", ")
		}
		ds = append(ds, ansibleDiagnostic(s, "role-mount-appdata", entry.node.Span, fmt.Sprintf("mount source %q reaches server_appdata_path%s without a *_paths_location variable", entry.source, via), "Build the source from the role's path, such as {{ lookup('role_var', '_paths_location', role='"+s.Role+"') }}, or list a shared mount under mount_appdata in .saltbox-lint with a reason."))
	}
	return ds
}

// allowMount reports whether .saltbox-lint lists a mount source for a role,
// and records the entry as used.
func (p *Project) allowMount(role, source string) bool {
	for i, allowance := range p.configuration.mountAppdata {
		if !sameMountSource(allowance.source, source) || (len(allowance.roles) > 0 && !slices.Contains(allowance.roles, role)) {
			continue
		}
		if p.analysis != nil {
			if p.analysis.mountAllowUsed == nil {
				p.analysis.mountAllowUsed = map[int]bool{}
			}
			p.analysis.mountAllowUsed[i] = true
		}
		return true
	}
	return false
}

// unusedMountAllowances reports mount_appdata entries no mount matched. It
// runs only when the whole project was checked. An entry is not judged while
// a role it applies to, among the roles with a metadata file, the only ones
// the rule checks, has a file the rule can't read: defaults or tasks with a
// YAML error, or metadata that isn't valid schema 1. That file may hold the
// mount, and its own error is reported already. A role without metadata
// never uses an entry, so its errors don't hide one.
func unusedMountAllowances(p *Project) []Diagnostic {
	metadata, broken := map[string]bool{}, map[string]bool{}
	for _, s := range p.Sources {
		if s == nil || s.Role == "" || s.ExclusionReason != "" {
			continue
		}
		if s.Kind == RoleMetadata {
			metadata[s.Role] = true
			if len(s.parseDiagnostics) > 0 || ownRoleMeta(p, s) == nil {
				broken[s.Role] = true
			}
		}
		if (s.Kind == Defaults || s.Kind == Tasks) && len(s.parseDiagnostics) > 0 {
			broken[s.Role] = true
		}
	}
	unread := map[string]bool{}
	for role := range broken {
		if metadata[role] {
			unread[role] = true
		}
	}
	var ds []Diagnostic
	for i, allowance := range p.configuration.mountAppdata {
		if p.analysis != nil && p.analysis.mountAllowUsed[i] {
			continue
		}
		if len(allowance.roles) == 0 && len(unread) > 0 || slices.ContainsFunc(allowance.roles, func(role string) bool { return unread[role] }) {
			continue
		}
		scope := "any role"
		if len(allowance.roles) > 0 {
			scope = strings.Join(allowance.roles, ", ")
		}
		ds = append(ds, Diagnostic{Path: configurationPath, RuleID: "role-mount-appdata", Severity: "error", Span: allowance.node.Span, Message: fmt.Sprintf("mount_appdata entry for %q (%s) matches no mount", allowance.source, scope), Expected: "Remove the entry, or correct its source or roles to match the mount it allows."})
	}
	return ds
}
