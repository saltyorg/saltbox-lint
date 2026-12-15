package lint

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// ContextRequirement declares reads beyond the selected source. File-local
// rules use the zero value. OwningRole conservatively includes all conventional
// role directories because the shared Traefik analysis derives role-wide facts.
type ContextRequirement string

const (
	OwningRole           ContextRequirement = "owning-role"
	SharedDocker         ContextRequirement = "shared-docker"
	ProjectIdentity      ContextRequirement = "project-identity"
	RoleNamespaces       ContextRequirement = "role-namespaces"
	VariableDeclarations ContextRequirement = "variable-declarations"
	// RoleMetadataCatalog reads every role's metadata and defaults: metadata
	// rules resolve other roles and the role's own declarations.
	RoleMetadataCatalog ContextRequirement = "role-metadata"
)

// AnalysisRecord is an optional, data-only check projection. Generation hashes
// the observed source set and bytes; request ordering belongs to the consumer.
type AnalysisRecord struct {
	SchemaVersion int                  `json:"schema_version"`
	Root          string               `json:"root"`
	Generation    string               `json:"generation"`
	Complete      bool                 `json:"complete"`
	Sources       []SourceDependencies `json:"sources"`
	Selection     *SelectionRecord     `json:"selection,omitempty"`
}
type SourceDependencies struct {
	Path         string                `json:"path"`
	SourceSHA256 string                `json:"source_sha256"`
	Files        []DependencyFile      `json:"files"`
	Directories  []DependencyDirectory `json:"directories"`
	Identity     []DependencyFile      `json:"identity"`
	Discovery    []DependencyFile      `json:"discovery"`
}
type DependencyFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256,omitempty"`
	State  string `json:"state"`
}
type DependencyDirectory struct {
	State         string   `json:"state"`
	Path          string   `json:"path"`
	Members       []string `json:"members"`
	VariablesOnly bool     `json:"variables_only,omitempty"`
	// MetadataOnly observes only role metadata files below the directory.
	MetadataOnly bool `json:"metadata_only,omitempty"`
}

// contextMode is how much of a context directory a source reads. A directory
// needed in several modes is read in the widest one.
type contextMode uint8

const (
	metadataContext contextMode = iota + 1
	variableContext
	fullContext
)

// admits reports whether a file below a directory read in this mode is part
// of the observation.
func (m contextMode) admits(name string) bool {
	switch m {
	case metadataContext:
		return roleMetadataPath(name)
	case variableContext:
		return variableDeclarationPath(name)
	}
	return true
}

func directoryMode(d DependencyDirectory) contextMode {
	switch {
	case d.MetadataOnly:
		return metadataContext
	case d.VariablesOnly:
		return variableContext
	}
	return fullContext
}

func contextRequirements(s *Source, rules []Rule) []ContextRequirement {
	if s.ExclusionReason != "" {
		return nil
	}
	needs := map[ContextRequirement]bool{}
	for _, rule := range rules {
		if len(rule.Kinds) > 0 && !slices.Contains(rule.Kinds, s.Kind) {
			continue
		}
		for _, need := range rule.Context {
			needs[need] = true
		}
	}
	return sortedContextRequirements(needs)
}

func sortedContextRequirements(needs map[ContextRequirement]bool) []ContextRequirement {
	values := make([]ContextRequirement, 0, len(needs))
	for need := range needs {
		values = append(values, need)
	}
	slices.Sort(values)
	return values
}

// contextDirectoryModes gives each context directory of a source the mode it
// is read in. Variable context directories are read for their declarations
// only; the metadata catalog alone reads only metadata files.
func contextDirectoryModes(s *Source, rules []Rule) map[string]contextMode {
	dirs := map[string]bool{}
	metadata := map[string]bool{}
	for _, need := range contextRequirements(s, rules) {
		switch need {
		case OwningRole:
			roles := []string{s.RolePath}
			if s.Kind == Template {
				_, _, lexicalRole := classify(s.Path)
				roles = append(roles, lexicalRole)
				for _, spelling := range s.templateSpellings {
					_, _, role := classify(spelling)
					roles = append(roles, role)
				}
			}
			for _, role := range roles {
				if role == "" {
					continue
				}
				for _, kind := range []string{"defaults", "tasks", "handlers", "vars", "templates"} {
					dirs[path.Join(role, kind)] = true
				}
			}
		case SharedDocker:
			if strings.HasPrefix(s.Path, "resources/tasks/docker/") {
				dirs["resources/tasks/docker"] = true
			}
		case RoleNamespaces:
			for _, dir := range roleNamespaceDirectories(s) {
				dirs[dir] = true
			}
		case RoleMetadataCatalog:
			for _, dir := range []string{"roles", "resources/roles", retiredRolesDirectory} {
				metadata[dir] = true
			}
		case VariableDeclarations:
			if variableDeclarationSource(s) {
				for _, dir := range variableContextDirectories {
					dirs[dir] = true
				}
			}
		}
	}
	modes := map[string]contextMode{}
	for dir := range metadata {
		modes[dir] = metadataContext
	}
	for dir := range dirs {
		modes[dir] = fullContext
		if variableContextDirectory(dir) {
			modes[dir] = variableContext
		}
	}
	return modes
}

func dependencyRecord(p *Project, rules []Rule) *AnalysisRecord {
	result := &AnalysisRecord{SchemaVersion: 1, Root: p.Root, Complete: true, Sources: []SourceDependencies{}}
	generation := sha256.New()
	names := sortedKeys(p.Sources)
	hashes := map[string]string{}
	members := map[string][]string{}
	roles := map[string][]*Source{}
	for _, name := range names {
		source := p.Sources[name]
		hashes[name] = fmt.Sprintf("%x", sha256.Sum256(source.Data))
		if source.RolePath != "" {
			roles[source.RolePath] = append(roles[source.RolePath], source)
		}
		// Directory observations are lexical. A template alias takes its
		// target's role context, yet is a member of the role where it is
		// spelled.
		if _, _, lexicalRole := classify(name); lexicalRole != "" {
			relative := strings.TrimPrefix(name, lexicalRole+"/")
			kind, _, _ := strings.Cut(relative, "/")
			dir := path.Join(lexicalRole, kind)
			members[dir] = append(members[dir], name)
		}
		if strings.HasPrefix(name, "resources/tasks/docker/") {
			members["resources/tasks/docker"] = append(members["resources/tasks/docker"], name)
		}
	}
	for _, name := range sortedKeys(p.Selected) {
		source := p.Sources[name]
		record := SourceDependencies{Path: name, SourceSHA256: hashes[name], Files: []DependencyFile{}, Directories: []DependencyDirectory{}, Identity: []DependencyFile{}, Discovery: p.discovery}
		files := map[string]bool{name: true}
		if p.configuration.observation.Path != "" {
			files[p.configuration.observation.Path] = true
		}
		for _, file := range contextFiles(source, rules) {
			if !p.excluded[file] && !p.configuration.excludes(file) {
				files[file] = true
			}
		}
		for _, file := range p.referenceFiles {
			if source.ExclusionReason == "" && !p.excluded[file] && !p.configuration.excludes(file) {
				files[file] = true
			}
		}
		modes := contextDirectoryModes(source, rules)
		for _, dir := range p.referenceDirectories[name] {
			modes[dir] = fullContext
		}
		for _, dir := range sortedKeys(modes) {
			if p.excluded[dir] || p.configuration.excludes(dir) {
				continue
			}
			mode := modes[dir]
			directoryMembers := members[dir]
			if p.referenceDirectories != nil || mode != fullContext {
				directoryMembers = nil
				for _, context := range names {
					if strings.HasPrefix(context, dir+"/") && mode.admits(context) {
						directoryMembers = append(directoryMembers, context)
					}
				}
			}
			if directoryMembers == nil {
				directoryMembers = []string{}
			}
			for _, context := range directoryMembers {
				files[context] = true
			}
			record.Directories = append(record.Directories, DependencyDirectory{Path: dir, State: p.directories[dir], Members: directoryMembers, VariablesOnly: mode == variableContext, MetadataOnly: mode == metadataContext})
		}
		// Literal template targets include negative lookups. Directory observations
		// also invalidate newly admitted templates regardless of filename extension.
		for _, other := range roles[source.RolePath] {
			if !slices.Contains(contextRequirements(source, rules), OwningRole) {
				continue
			}
			for _, task := range TasksIn(other) {
				if task.Module != "template" {
					continue
				}
				if src := task.argument("src"); src != nil && src.Kind == "string" && src.Value != "" && !strings.ContainsAny(src.Value, "{}\\") {
					if target := path.Join(other.RolePath, "templates", src.Value); target != "." && target != ".." && !strings.HasPrefix(target, "../") && !strings.HasPrefix(target, "/") {
						files[target] = true
					}
				}
			}
		}
		// A template spelling can admit an extensionless physical owner which
		// has no separate parser source. Export the owner of its already opened
		// read so navigation can retain both identities without inventing a
		// source or replacing a conflicting canonical source observation.
		for _, file := range sortedKeys(files) {
			found := p.Sources[file]
			if found == nil || found.Kind != Template || found.diskIdentity == nil {
				continue
			}
			owner := found.diskIdentity.path
			files[owner] = true
			if _, exists := hashes[owner]; !exists {
				hashes[owner] = hashes[file]
			}
			for i := range record.Directories {
				directory := &record.Directories[i]
				if strings.HasPrefix(owner, directory.Path+"/") && directoryMode(*directory).admits(owner) && !slices.Contains(directory.Members, owner) {
					directory.Members = append(directory.Members, owner)
					slices.Sort(directory.Members)
				}
			}
		}
		for _, file := range sortedKeys(files) {
			// Collapsed query context can already contain this control. Emit its
			// captured read or absence once, rather than treating it as YAML.
			if file == p.configuration.observation.Path {
				record.Files = append(record.Files, p.configuration.observation)
				continue
			}
			dep := DependencyFile{Path: file, State: "unavailable"}
			if digest, found := hashes[file]; found {
				dep.State = "read"
				dep.SHA256 = digest
			}
			if dep.State != "read" {
				if _, err := ownedSourcePath(p.Root, filepath.Join(p.Root, filepath.FromSlash(file))); errors.Is(err, fs.ErrNotExist) {
					dep.State = "missing"
				}
			}
			record.Files = append(record.Files, dep)
		}
		// Project identity observes regular marker presence, including negative
		// candidates. projectName does not read their content.
		if slices.Contains(contextRequirements(source, rules), ProjectIdentity) {
			record.Identity = append(record.Identity, p.identity...)
		}
		slices.SortFunc(record.Files, func(a, b DependencyFile) int { return strings.Compare(a.Path, b.Path) })
		result.Sources = append(result.Sources, record)
	}
	// Ordered records include selection, negative targets and primary bytes.
	_ = json.NewEncoder(generation).Encode(result.Sources)
	excluded := map[string]string{}
	for _, name := range sortedKeys(p.Selected) {
		if reason := p.Sources[name].ExclusionReason; reason != "" {
			excluded[name] = reason
		}
	}
	if len(excluded) > 0 {
		// Opaque ancestor or administrative Git rules can change admission
		// without changing any source-root control bytes.
		_ = json.NewEncoder(generation).Encode(excluded)
	}
	if len(result.Sources) == 0 {
		_ = json.NewEncoder(generation).Encode(p.configuration.observation)
		_ = json.NewEncoder(generation).Encode(p.discovery)
	}
	result.Generation = fmt.Sprintf("%x", generation.Sum(nil))
	return result
}
