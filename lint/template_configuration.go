package lint

import (
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Task overrides are outside this milestone's configuration grammar. Decline
// before scanning, even when a header supplies the same option: admitting the
// effective combination would require validating every owner configuration.
// An unknown task source can select any template in its owning role, so it
// limits coverage only when it could change the grammar of whichever template
// it renders: through delimiter arguments, module defaults or arguments that
// cannot be read statically. No runtime
// variable, condition, module default or include is evaluated here. Defaults
// ancestry is retained only to decline configuration that could change grammar.
func templateTaskConfigurationReasons(p *Project, s *Source) []string {
	if p == nil {
		return nil
	}
	_, _, lexicalRole := classify(s.Path)
	roles := map[string]bool{s.RolePath: true, lexicalRole: true}
	for _, spelling := range s.templateSpellings {
		_, _, role := classify(spelling)
		roles[role] = true
	}
	// Available aliases can name the same output from another role. They add
	// only their admitted lexical owner; unrelated roles do not supply facts.
	var owners []string
	if p.analysis != nil {
		index := analysisTemplateOwners(p)
		if s.Kind == Template {
			for _, candidate := range index.spellings[templateSourcePath(s)] {
				_, _, role := classify(candidate.Path)
				roles[role] = true
			}
		}
		for role := range roles {
			owners = append(owners, index.owners[role]...)
		}
	} else {
		for _, candidate := range p.Sources {
			if sameTemplateIdentity(candidate, s) {
				_, _, role := classify(candidate.Path)
				roles[role] = true
			}
		}
		for name, owner := range p.Sources {
			if templateOwnerSource(owner) && roles[owner.RolePath] {
				owners = append(owners, name)
			}
		}
	}
	slices.Sort(owners)
	var reasons []string
	for _, name := range owners {
		owner := p.Sources[name]
		if len(owner.parseDiagnostics) > 0 {
			reasons = append(reasons, "template configuration is unavailable: invalid owning task context")
			continue
		}
		for _, task := range TasksIn(owner) {
			// Legacy action resolution may select a template plugin. Keep this
			// conservative admission local; other policies still require builtin
			// module identity and must not acquire legacy module contracts.
			if task.Module != "template" && task.Module != "ansible.legacy.template" {
				continue
			}
			if reason := templateTaskSourceReason(task); reason != "" {
				if !templateTaskUsesDefaultGrammar(task) {
					reasons = append(reasons, reason)
				}
				continue
			}
			owns, reason := templateTaskOwnsSource(p, owner, s, task.argument("src").Value)
			if reason != "" {
				reasons = append(reasons, reason)
				continue
			}
			if !owns {
				continue
			}
			if templateModuleDefaultsUnknown(task) {
				reasons = append(reasons, "unsupported template configuration: applicable module defaults are not statically validated")
				continue
			}
			for _, key := range templateDelimiterArguments {
				if task.argument(key) != nil {
					reasons = append(reasons, "unsupported template configuration: owning task delimiter overrides are not statically validated")
					break
				}
			}
		}
	}
	slices.Sort(reasons)
	return slices.Compact(reasons)
}

// templateOwners indexes, for one evaluation, the sources that can configure
// a template: each role's tasks and handlers by name, and each template file's
// loaded spellings. Without it every template scans the whole project.
type templateOwners struct {
	owners    map[string][]string
	spellings map[string][]*Source
	// selected lists each template file's selected spellings by name, for
	// the diagnostic owner among them.
	selected map[string][]string
}

func templateOwnerSource(s *Source) bool {
	return s != nil && s.RolePath != "" && (s.Kind == Tasks || s.Kind == Handlers)
}

func analysisTemplateOwners(p *Project) *templateOwners {
	if p.analysis.templateOwners != nil {
		return p.analysis.templateOwners
	}
	index := &templateOwners{owners: map[string][]string{}, spellings: map[string][]*Source{}, selected: map[string][]string{}}
	for name, s := range p.Sources {
		switch {
		case s != nil && s.Kind == Template:
			index.spellings[templateSourcePath(s)] = append(index.spellings[templateSourcePath(s)], s)
		case templateOwnerSource(s):
			index.owners[s.RolePath] = append(index.owners[s.RolePath], name)
		}
	}
	for name, selected := range p.Selected {
		if s := p.Sources[name]; selected && s != nil && s.Kind == Template {
			index.selected[templateSourcePath(s)] = append(index.selected[templateSourcePath(s)], name)
		}
	}
	for _, names := range index.selected {
		slices.Sort(names)
	}
	p.analysis.templateOwners = index
	return index
}

// Only conventional role-relative sources are resolved here. Absolute paths,
// home expansion and dot traversal involve Ansible search behavior outside this
// milestone. Existing aliases use the same root admission as source loading,
// without reading another file or inferring ownership from equal file contents.
func templateTaskOwnsSource(p *Project, owner, selected *Source, src string) (bool, string) {
	unknown := "template configuration is unavailable: unsupported template task source resolution"
	target := path.Join(owner.RolePath, "templates", src)
	if target == selected.Path && selected.templatePath == "" {
		return true, ""
	}
	resolved, err := ownedSourcePath(p.Root, filepath.Join(p.Root, filepath.FromSlash(target)))
	if errors.Is(err, fs.ErrNotExist) {
		if sameTemplateIdentity(p.Sources[target], selected) {
			return false, "template configuration is unavailable: admitted task source is now missing"
		}
		return false, ""
	}
	if err != nil || !strings.HasPrefix(resolved, owner.RolePath+"/templates/") {
		return false, unknown
	}
	if admitted := p.Sources[target]; admitted != nil && admitted.templatePath != "" && resolved != admitted.templatePath {
		return false, "template configuration is unavailable: task source identity changed since admission"
	}
	selectedPath := templateSourcePath(selected)
	if selected.templatePath == "" {
		selectedPath, err = ownedSourcePath(p.Root, filepath.Join(p.Root, filepath.FromSlash(selected.Path)))
		if err != nil {
			return false, unknown
		}
	}
	return resolved == selectedPath, ""
}

func templateTaskSourceReason(task Task) string {
	args := task.Node.Get("args")
	if task.unknownArguments || args != nil && args.Kind != "mapping" {
		return "template configuration is unavailable: unknown template task arguments"
	}
	src := task.argument("src")
	if src == nil || src.Kind != "string" || src.Value == "" || src.Tag == "!unsafe" || strings.ContainsAny(src.Value, "{}\\") {
		return "template configuration is unavailable: dynamic template task source"
	}
	if strings.HasPrefix(src.Value, "/") || strings.HasPrefix(src.Value, "~") || strings.HasPrefix(src.Value, "templates/") || strings.Contains(src.Value, ":") || slices.ContainsFunc(strings.Split(src.Value, "/"), func(part string) bool { return part == "." || part == ".." || part == "" }) {
		return "template configuration is unavailable: unsupported template task source resolution"
	}
	return ""
}

// templateTaskUsesDefaultGrammar reports whether a task renders its source
// with the default delimiters, whatever that source turns out to be.
func templateTaskUsesDefaultGrammar(task Task) bool {
	args := task.Node.Get("args")
	if task.unknownArguments || args != nil && args.Kind != "mapping" {
		return false
	}
	if src := task.argument("src"); src == nil || src.Kind != "string" || src.Tag == "!unsafe" {
		return false
	}
	for _, key := range templateDelimiterArguments {
		if task.argument(key) != nil {
			return false
		}
	}
	return !templateModuleDefaultsUnknown(task)
}

var templateDelimiterArguments = []string{"variable_start_string", "variable_end_string", "block_start_string", "block_end_string", "comment_start_string", "comment_end_string"}

// Defaults may be inherited from a block and may name an action group whose
// membership requires a plugin loader. Do not resolve groups or template their
// values. Known unrelated actions and literal non-delimiter defaults stay clean.
func templateModuleDefaultsUnknown(task Task) bool {
	var unknown func(*Node) bool
	unknown = func(defaults *Node) bool {
		if defaults == nil || defaults.Kind == "null" {
			return false
		}
		if defaults.Kind == "sequence" {
			return slices.ContainsFunc(defaults.Items, unknown)
		}
		if defaults.Kind != "mapping" || defaults.Tag == "!unsafe" {
			return true
		}
		for _, entry := range defaults.Entries {
			key := entry.Key.Value
			if entry.Key.Kind != "string" || entry.Key.Tag == "!unsafe" || strings.ContainsAny(key, "{}") || strings.HasPrefix(key, "group/") {
				return true
			}
			if key != "template" && key != "ansible.builtin.template" && key != "ansible.legacy.template" {
				continue
			}
			if entry.Value.Kind != "mapping" || entry.Value.Tag == "!unsafe" {
				return true
			}
			for _, arg := range entry.Value.Entries {
				if arg.Key.Kind != "string" || arg.Key.Tag == "!unsafe" || strings.ContainsAny(arg.Key.Value, "{}") || slices.Contains(templateDelimiterArguments, arg.Key.Value) {
					return true
				}
			}
		}
		return false
	}
	return slices.ContainsFunc(task.moduleDefaults, unknown)
}
