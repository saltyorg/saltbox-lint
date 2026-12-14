package lint

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const configurationPath = ".saltbox-lint"

type projectConfiguration struct {
	namespaceSharing map[string][]string
	excludePaths     []string
	mountAppdata     []mountAllowance
	// nonstandardRoles maps each role exempt from role-metadata-required to
	// its entry, for reporting an entry that exempts nothing.
	nonstandardRoles map[string]nonstandardRole
	observation      DependencyFile
	// source is the parsed file, for findings located in it.
	source *Source
}

// nonstandardRole is one nonstandard_roles entry: a role without standard
// metadata and the reason it has none.
type nonstandardRole struct {
	reason string
	node   *Node
}

// mountAllowance is one mount_appdata entry: a container mount source that
// may reach server_appdata_path directly, for the listed roles or all roles.
type mountAllowance struct {
	source string
	roles  []string
	node   *Node
}

func (c projectConfiguration) excludes(name string) bool {
	for _, excluded := range c.excludePaths {
		if name == excluded || strings.HasPrefix(name, excluded+"/") {
			return true
		}
	}
	return false
}

func (c projectConfiguration) allowsNamespace(role, owner string) bool {
	return slices.Contains(c.namespaceSharing[role], owner)
}

func (l *sourceLoader) loadConfiguration() (projectConfiguration, error) {
	config := projectConfiguration{observation: DependencyFile{Path: configurationPath, State: "missing"}}
	info, err := l.files.Lstat(configurationPath)
	if errors.Is(err, fs.ErrNotExist) {
		return config, nil
	}
	if err != nil {
		return config, fmt.Errorf("inspect %s: %w", configurationPath, err)
	}
	if !info.Mode().IsRegular() {
		return config, fmt.Errorf("%s must be a regular file", configurationPath)
	}
	if info.Size() > 1<<20 {
		return config, fmt.Errorf("%s exceeds the 1 MiB configuration limit", configurationPath)
	}
	data, err := l.readFile(filepath.Join(l.project.Root, configurationPath))
	if err != nil {
		return config, fmt.Errorf("read %s: %w", configurationPath, err)
	}
	if len(data) > 1<<20 {
		return config, fmt.Errorf("%s exceeds the 1 MiB configuration limit", configurationPath)
	}
	config.observation.State = "read"
	config.observation.SHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	source, diagnostics := Parse(configurationPath, data)
	if len(diagnostics) > 0 {
		d := diagnostics[0]
		position := source.Position(d.Span.Start)
		return config, fmt.Errorf("%s:%d:%d: %s", configurationPath, position.Line, position.Column, d.Message)
	}
	config.source = source
	if len(source.Documents) == 0 {
		return config, nil
	}
	if len(source.Documents) != 1 || !configurationNode(source.Documents[0], "mapping") {
		return config, fmt.Errorf("%s must contain one YAML mapping", configurationPath)
	}
	seen := map[string]bool{}
	for _, field := range source.Documents[0].Entries {
		if !configurationNode(field.Key, "string") || seen[field.Key.Value] {
			return config, fmt.Errorf("%s: expected unique configuration keys", configurationPath)
		}
		seen[field.Key.Value] = true
		switch field.Key.Value {
		case "exclude_paths":
			if !configurationNode(field.Value, "sequence") {
				return config, fmt.Errorf("%s: exclude_paths must be a list of source-root-relative files or folders", configurationPath)
			}
			for _, item := range field.Value.Items {
				if !configurationNode(item, "string") {
					return config, fmt.Errorf("%s: exclude_paths entries must be strings", configurationPath)
				}
				name := strings.TrimSuffix(strings.TrimPrefix(item.Value, "./"), "/")
				if strings.TrimSpace(name) == "" || name == "." || path.IsAbs(name) || path.Clean(name) != name || strings.ContainsAny(name, "\\:*?[]\x00\r\n") || slices.Contains(strings.Split(name, "/"), "..") {
					return config, fmt.Errorf("%s: invalid exclude_paths entry %q; use a relative file or folder with forward slashes, without globs or parent traversal", configurationPath, item.Value)
				}
				if slices.Contains(config.excludePaths, name) {
					return config, fmt.Errorf("%s: repeated exclude_paths entry %q", configurationPath, item.Value)
				}
				config.excludePaths = append(config.excludePaths, name)
			}
			continue
		case "mount_appdata":
			allowances, err := parseMountAppdata(field.Value)
			if err != nil {
				return config, err
			}
			config.mountAppdata = allowances
			continue
		case "nonstandard_roles":
			if !configurationNode(field.Value, "mapping") {
				return config, fmt.Errorf("%s: nonstandard_roles must map role names to the reason each has no standard role metadata", configurationPath)
			}
			config.nonstandardRoles = map[string]nonstandardRole{}
			for _, role := range field.Value.Entries {
				if !configurationRole(role.Key) || !configurationNode(role.Value, "string") || strings.TrimSpace(role.Value.Value) == "" {
					return config, fmt.Errorf("%s: each nonstandard_roles entry maps a snake_case role name to a non-empty reason", configurationPath)
				}
				if _, exists := config.nonstandardRoles[role.Key.Value]; exists {
					return config, fmt.Errorf("%s: repeated nonstandard_roles role %q", configurationPath, role.Key.Value)
				}
				config.nonstandardRoles[role.Key.Value] = nonstandardRole{reason: role.Value.Value, node: role.Key}
			}
			continue
		case "namespace_sharing":
		default:
			return config, fmt.Errorf("%s: unknown configuration key %q; expected exclude_paths, mount_appdata, namespace_sharing or nonstandard_roles", configurationPath, field.Key.Value)
		}
		if !configurationNode(field.Value, "mapping") {
			return config, fmt.Errorf("%s: namespace_sharing must map role names to lists of allowed namespaces", configurationPath)
		}
		config.namespaceSharing = map[string][]string{}
		for _, role := range field.Value.Entries {
			if !configurationRole(role.Key) || !configurationNode(role.Value, "sequence") {
				return config, fmt.Errorf("%s: each namespace_sharing role must have a list of snake_case role names", configurationPath)
			}
			name := role.Key.Value
			if _, exists := config.namespaceSharing[name]; exists {
				return config, fmt.Errorf("%s: repeated namespace_sharing role %q", configurationPath, name)
			}
			config.namespaceSharing[name] = []string{}
			for _, owner := range role.Value.Items {
				if !configurationRole(owner) {
					return config, fmt.Errorf("%s: allowed namespaces must be snake_case role names", configurationPath)
				}
				if slices.Contains(config.namespaceSharing[name], owner.Value) {
					return config, fmt.Errorf("%s: role %q repeats namespace %q", configurationPath, name, owner.Value)
				}
				config.namespaceSharing[name] = append(config.namespaceSharing[name], owner.Value)
			}
		}
	}
	return config, nil
}

func configurationNode(node *Node, kind string) bool {
	return node != nil && node.Kind == kind && node.Tag == "" && node.Anchor == ""
}

func configurationRole(node *Node) bool {
	return configurationNode(node, "string") && ansibleRoleName.MatchString(node.Value)
}

// parseMountAppdata reads mount_appdata: a list of entries, each with a
// source, a reason and optionally the roles it is limited to.
func parseMountAppdata(node *Node) ([]mountAllowance, error) {
	shape := fmt.Errorf("%s: mount_appdata must be a list of entries with source, reason and optional roles", configurationPath)
	if !configurationNode(node, "sequence") {
		return nil, shape
	}
	var allowances []mountAllowance
	for _, item := range node.Items {
		if !configurationNode(item, "mapping") {
			return nil, shape
		}
		allowance := mountAllowance{node: item}
		seen := map[string]bool{}
		for _, field := range item.Entries {
			if !configurationNode(field.Key, "string") || seen[field.Key.Value] {
				return nil, shape
			}
			seen[field.Key.Value] = true
			switch field.Key.Value {
			case "source", "reason":
				if !configurationNode(field.Value, "string") || strings.TrimSpace(field.Value.Value) == "" {
					return nil, fmt.Errorf("%s: mount_appdata %s must be a non-empty string", configurationPath, field.Key.Value)
				}
				if field.Key.Value == "source" {
					allowance.source, allowance.node = field.Value.Value, field.Value
				}
			case "roles":
				if !configurationNode(field.Value, "sequence") || len(field.Value.Items) == 0 {
					return nil, fmt.Errorf("%s: mount_appdata roles must be a non-empty list of snake_case role names", configurationPath)
				}
				for _, role := range field.Value.Items {
					if !configurationRole(role) || slices.Contains(allowance.roles, role.Value) {
						return nil, fmt.Errorf("%s: mount_appdata roles must be a non-empty list of distinct snake_case role names", configurationPath)
					}
					allowance.roles = append(allowance.roles, role.Value)
				}
			default:
				return nil, fmt.Errorf("%s: unknown mount_appdata field %q; expected source, reason or roles", configurationPath, field.Key.Value)
			}
		}
		if !seen["source"] || !seen["reason"] {
			return nil, fmt.Errorf("%s: each mount_appdata entry needs a source and a reason", configurationPath)
		}
		for _, prior := range allowances {
			if sameMountSource(prior.source, allowance.source) && slices.Equal(prior.roles, allowance.roles) {
				return nil, fmt.Errorf("%s: repeated mount_appdata entry for %q", configurationPath, allowance.source)
			}
		}
		allowances = append(allowances, allowance)
	}
	return allowances, nil
}

// sameMountSource compares mount sources exactly, except for spaces inside
// {{ }}.
func sameMountSource(a, b string) bool {
	return compactJinja(a) == compactJinja(b)
}

func compactJinja(text string) string {
	var b strings.Builder
	depth := 0
	for i := 0; i < len(text); i++ {
		switch {
		case strings.HasPrefix(text[i:], "{{"):
			depth++
			b.WriteString("{{")
			i++
		case strings.HasPrefix(text[i:], "}}") && depth > 0:
			depth--
			b.WriteString("}}")
			i++
		case depth > 0 && (text[i] == ' ' || text[i] == '\t'):
		default:
			b.WriteByte(text[i])
		}
	}
	return b.String()
}
