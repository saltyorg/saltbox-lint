package lint

import (
	"cmp"
	"context"
	"fmt"
	"slices"
)

// Analyze is AnalyzeChecked for callers that treat a failure of the analysis
// itself as a bug, such as tests: it panics with the error. Commands, which
// report such a failure, use AnalyzeChecked.
func Analyze(project *Project, rules []Rule) []Diagnostic {
	diagnostics, err := AnalyzeChecked(project, rules)
	if err != nil {
		panic(fmt.Errorf("lint: analysis failed: %w", err))
	}
	return diagnostics
}

// AnalyzeChecked evaluates applicable checkers on parsed sources, then reports
// only selected primary locations. Related locations may refer to contextual
// files. A checker's Scope describes its context needs; it does not widen
// selection. An error is a failure of the linter itself, such as its regex
// checker not answering, never a finding; the findings would be incomplete,
// so none are returned with it.
func AnalyzeChecked(project *Project, rules []Rule) ([]Diagnostic, error) {
	return AnalyzeContext(context.Background(), project, rules)
}

// AnalyzeContext is AnalyzeChecked, stopping when ctx is done: between
// checks, and inside the checks that can take long. It then returns ctx's
// error and no findings.
func AnalyzeContext(ctx context.Context, project *Project, rules []Rule) ([]Diagnostic, error) {
	if project == nil {
		return nil, nil
	}
	names := sortedKeys(project.Sources)
	evaluation := *project
	evaluation.analysis = newAnalysis(project, names)
	evaluation.analysis.ctx = ctx
	project = &evaluation
	diagnostics := slices.Clone(project.Diagnostics)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		source := project.Sources[name]
		if source == nil || source.ExclusionReason != "" {
			continue
		}
		if len(source.parseDiagnostics) > 0 {
			diagnostics = append(diagnostics, source.parseDiagnostics...)
			continue
		}
		first := len(diagnostics)
		var evaluated []string
		for _, rule := range rules {
			if rule.Check == nil || (len(rule.Kinds) > 0 && !slices.Contains(rule.Kinds, source.Kind)) {
				continue
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			evaluated = append(evaluated, rule.ID)
			diagnostics = append(diagnostics, rule.Check(project, source)...)
		}
		diagnostics = append(diagnostics[:first], suppressLineFindings(source, diagnostics[first:], evaluated)...)
		if project.Selected[name] && source.Kind != Template {
			attachStructuralFixes(project, source, diagnostics[first:])
		}
	}
	// The unused-entry passes run before the last check, which then sees a
	// cancellation during them, even one they stopped for.
	if project.reportsConfiguration && slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == "role-mount-appdata" }) {
		diagnostics = append(diagnostics, unusedMountAllowances(project)...)
	}
	if project.reportsConfiguration && slices.ContainsFunc(rules, func(rule Rule) bool { return rule.ID == roleMetadataRequiredRule }) {
		diagnostics = append(diagnostics, unusedNonstandardRoles(project)...)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := project.analysis.failure(); err != nil {
		return nil, err
	}
	type diagnosticKey struct {
		path, rule, severity, message, expected string
		span                                    Span
		sequence                                int
	}
	seen := map[diagnosticKey][]Diagnostic{}
	result := make([]Diagnostic, 0, len(diagnostics))
	for _, d := range diagnostics {
		if !project.Selected[d.Path] && (d.Path != configurationPath || !project.reportsConfiguration) {
			continue
		}
		if source := project.Sources[d.Path]; source != nil && source.Kind == Template {
			d.Fix = nil
		}
		key := diagnosticKey{d.Path, d.RuleID, d.Severity, d.Message, d.Expected, d.Span, d.sequence}
		if slices.ContainsFunc(seen[key], func(prior Diagnostic) bool {
			return sameDiagnosticDetails(prior, d)
		}) {
			continue
		}
		seen[key] = append(seen[key], d)
		result = append(result, d)
	}
	slices.SortStableFunc(result, func(a, b Diagnostic) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Span.Start, b.Span.Start), cmp.Compare(a.Span.End, b.Span.End), cmp.Compare(a.RuleID, b.RuleID), cmp.Compare(a.sequence, b.sequence), cmp.Compare(a.Message, b.Message))
	})
	return result, nil
}

// Primary fields share a bucket; only equal explanatory and fix content makes
// a duplicate. Separate allocations of the same fix still compare equal.
// Display-only previews deliberately do not participate in diagnostic identity;
// differing suggestions must never create extra machine-visible findings.
func sameDiagnosticDetails(a, b Diagnostic) bool {
	if (a.Related == nil) != (b.Related == nil) || !slices.Equal(a.Related, b.Related) {
		return false
	}
	if a.Fix == nil || b.Fix == nil {
		return a.Fix == b.Fix
	}
	return a.Fix.Message == b.Fix.Message &&
		(a.Fix.Edits == nil) == (b.Fix.Edits == nil) && slices.Equal(a.Fix.Edits, b.Fix.Edits)
}
