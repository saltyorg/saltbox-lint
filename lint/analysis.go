package lint

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// analysis owns derived facts for one sequential Analyze evaluation. Sources and
// nodes remain caller-owned and mutable between invocations; nothing is attached
// to them. Direct Rule.Check calls have no analysis and derive current facts.
type analysis struct {
	roles                map[string][]*Source
	runtime              map[*Source][]Expression
	renderers            map[traefikRoleIdentity]*traefikRoleFacts
	docker               *dockerPolicyFacts
	namespaces           map[string][]RelatedLocation
	namespaceReads       map[*Source][]RoleReference
	variableDeclarations map[string][]RelatedLocation
	roleCatalog          *roleCatalog
	announcements        map[*Source]*announcementsFile
	// templateOwners indexes the sources that configure templates, and base
	// is the project this evaluation copies: its templates scan here, with
	// the index, instead of through the project they were loaded from.
	templateOwners *templateOwners
	base           *Project
	// hasRoleMetadata and metadataUses cache role-metadata-required's
	// project gate and each role directory's first use.
	hasRoleMetadata *bool
	metadataUses    map[string]*metadataUse
	// mountAllowUsed records the mount_appdata entries a mount matched.
	mountAllowUsed map[int]bool
	// ctx is the evaluation's context; checks that can take long stop when
	// it is done, and the evaluation fails.
	ctx context.Context
}

func (a *analysis) context() context.Context {
	if a.ctx == nil {
		return context.Background()
	}
	return a.ctx
}

type traefikRoleIdentity struct{ path, name string }

type traefikRoleFacts struct {
	anchor                        *Source
	declaration                   defaultDeclaration
	invalidDefaults, invalidTasks []RelatedLocation
	renderers                     []traefikRenderer
	complete                      bool
}

type dockerPolicyFacts struct {
	policies map[string][]dockerPolicy
	invalid  []RelatedLocation
}

// failure is why the analysis itself failed, or nil: the announcements files
// whose pattern components the regex checker didn't classify.
func (a *analysis) failure() error {
	sources := slices.SortedFunc(maps.Keys(a.announcements), func(x, y *Source) int { return cmp.Compare(x.Path, y.Path) })
	var failures []error
	for _, s := range sources {
		if f := a.announcements[s]; f != nil && f.failure != nil {
			failures = append(failures, fmt.Errorf("%s: %w", s.Path, f.failure))
		}
	}
	return errors.Join(failures...)
}

func newAnalysis(p *Project, names []string) *analysis {
	a := &analysis{
		roles:     make(map[string][]*Source),
		runtime:   make(map[*Source][]Expression),
		renderers: make(map[traefikRoleIdentity]*traefikRoleFacts),
		base:      p,
	}
	for _, name := range names {
		s := p.Sources[name]
		if s != nil && s.RolePath != "" {
			a.roles[s.RolePath] = append(a.roles[s.RolePath], s)
		}
	}
	return a
}

func analysisRuntimeExpressions(p *Project, s *Source) []Expression {
	if p.analysis == nil {
		return RuntimeExpressions(s)
	}
	if expressions, ok := p.analysis.runtime[s]; ok {
		return expressions
	}
	var expressions []Expression
	if s != nil && s.Kind == Template && s.templateProject != nil && s.templateProject == p.analysis.base {
		expressions = runtimeExpressionsFrom(s, templateScanExpressions(analysisTemplateScan(p, s)))
	} else {
		expressions = RuntimeExpressions(s)
	}
	p.analysis.runtime[s] = expressions
	return expressions
}

// analysisTemplateScan is scanTemplate's scan of a template. A template loaded
// from the project the evaluation copies scans in the evaluation, with its
// indexes, which finds the same configuring tasks without reading every
// source.
func analysisTemplateScan(p *Project, s *Source) templateScan {
	if p == nil || p.analysis == nil || s.templateProject == nil || s.templateProject != p.analysis.base {
		return scanTemplate(s)
	}
	return scanProjectTemplate(p, s)
}

func analyzeTraefikRole(p *Project, s *Source) *traefikRoleFacts {
	key := traefikRoleIdentity{s.RolePath, s.Role}
	if p.analysis != nil {
		if facts, ok := p.analysis.renderers[key]; ok {
			return facts
		}
	}
	facts := deriveTraefikRole(p, s)
	if p.analysis != nil {
		p.analysis.renderers[key] = facts
	}
	return facts
}

func deriveTraefikRole(p *Project, s *Source) *traefikRoleFacts {
	defaults := traefikRoleSources(p, s, Defaults)
	facts := &traefikRoleFacts{invalidDefaults: invalidTraefikContext(defaults)}
	for _, def := range defaults {
		if enabled, ok := declarationsByName(def)[s.Role+"_role_traefik_enabled"]; ok {
			facts.anchor = def
			facts.declaration = enabled
			break
		}
	}
	if facts.anchor == nil && len(facts.invalidDefaults) == 0 {
		return facts
	}
	tasks := traefikRoleSources(p, s, Tasks, Handlers)
	facts.renderers = traefikRenderers(p, tasks)
	facts.invalidTasks = invalidTraefikContext(tasks)
	if facts.anchor == nil {
		return facts
	}
	facts.complete = hasTraefikDockerHelper(tasks) || retiredTraefikRole(p, tasks)
	if !facts.complete {
		for _, r := range facts.renderers {
			if len(r.Unavailable) == 0 && len(invalidTraefikRenderer(r)) == 0 && (traefikDockerLabelsOutput(r) || len(missingTraefikConsumption(r, s.Role)) == 0) {
				facts.complete = true
				break
			}
		}
	}
	return facts
}

func analyzeDockerPolicies(p *Project) *dockerPolicyFacts {
	if p.analysis != nil && p.analysis.docker != nil {
		return p.analysis.docker
	}
	facts := &dockerPolicyFacts{policies: make(map[string][]dockerPolicy)}
	for _, name := range sortedKeys(p.Sources) {
		source := p.Sources[name]
		if !dockerResource(source) {
			continue
		}
		if len(source.parseDiagnostics) > 0 {
			facts.invalid = append(facts.invalid, RelatedLocation{Path: name, Span: source.parseDiagnostics[0].Span, Message: "Docker policy context has invalid YAML"})
			continue
		}
		for _, policy := range dockerPolicies(source, analysisRuntimeExpressions(p, source)) {
			facts.policies[policy.Suffix] = append(facts.policies[policy.Suffix], policy)
		}
	}
	if p.analysis != nil {
		p.analysis.docker = facts
	}
	return facts
}
