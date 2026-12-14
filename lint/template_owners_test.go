package lint

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// analysisOf is the evaluation copy AnalyzeContext makes of a loaded project.
func analysisOf(p *Project) *Project {
	evaluation := *p
	evaluation.analysis = newAnalysis(p, sortedKeys(p.Sources))
	return &evaluation
}

// An analysis finds a template's configuring tasks through its index, and
// finds what scanning the whole project finds: owners in the template's role
// and in the roles of its other spellings, invalid owners, and owners that
// render other templates.
func TestTemplateOwnersIndexMatchesProjectScan(t *testing.T) {
	root := t.TempDir()
	canonical := putFile(t, root, "roles/demo/templates/config.j2", "{{ demo_value }}\n")
	templateAlias(t, root, "roles/other/templates/alias.j2", canonical)
	putFile(t, root, "roles/demo/templates/plain.j2", "{{ plain }}\n")
	putFile(t, root, "roles/demo/tasks/main.yml", "- template: {src: plain.j2, dest: /plain}\n")
	putFile(t, root, "roles/other/tasks/main.yml", "- template: {src: alias.j2, variable_start_string: '[[', dest: /alias}\n")
	putFile(t, root, "roles/broken/templates/x.j2", "{{ x }}\n")
	putFile(t, root, "roles/broken/handlers/main.yml", "- template: {src: x.j2\n")
	putFile(t, root, "roles/quiet/templates/y.j2", "{{ y }}\n")
	putFile(t, root, "roles/quiet/tasks/main.yml", "- template: {src: y.j2, dest: /y}\n")
	p, err := Load(t.Context(), Options{Root: root, Paths: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	evaluation := analysisOf(p)
	unavailable := 0
	for _, name := range sortedKeys(p.Sources) {
		s := p.Sources[name]
		if s.Kind != Template {
			continue
		}
		if s.templateProject != p {
			t.Fatalf("%s wasn't loaded from the project", name)
		}
		scanned, indexed := scanTemplate(s), scanProjectTemplate(evaluation, s)
		if !slices.Equal(scanned.reasonMessages(), indexed.reasonMessages()) || len(scanned.expressions) != len(indexed.expressions) {
			t.Errorf("%s: project scan %q (%d expressions), indexed %q (%d expressions)", name, scanned.reasonMessages(), len(scanned.expressions), indexed.reasonMessages(), len(indexed.expressions))
		}
		if indexed.configurationUnavailable {
			unavailable++
		}
	}
	// config.j2 and alias.j2 through the alias's delimiter task, x.j2 through
	// its invalid handlers; plain.j2 and y.j2 are configured.
	if unavailable != 3 || evaluation.analysis.templateOwners == nil {
		t.Fatalf("%d templates without configuration, index %v; want 3, built", unavailable, evaluation.analysis.templateOwners != nil)
	}
}

// In an analysis, a template's configuration and lookups read its roles' tasks
// from the index and its expressions once, so checking a template costs the
// same however many roles the project has. Sorting every source for each
// template made the role-metadata-required rule alone take 13 s on 2000 roles.
func TestTemplateOwnersScale(t *testing.T) {
	project := func(roles int) *Project {
		root := t.TempDir()
		for i := range roles {
			role := fmt.Sprintf("r%05d", i)
			putFile(t, root, "roles/"+role+"/tasks/main.yml", "- template: {src: x.j2, dest: /x}\n")
			putFile(t, root, "roles/"+role+"/templates/x.j2", "{{ lookup('role_var', '_name', role='"+role+"') }}\n")
		}
		p, err := Load(t.Context(), Options{Root: root, Paths: []string{root}})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Bytes allocated by reading one template's expressions and lookups in a
	// fresh analysis whose index is already built.
	allocated := func(p *Project) uint64 {
		evaluation := analysisOf(p)
		template := p.Sources["roles/r00010/templates/x.j2"]
		// The lookups read the cached expressions, which the index scanned.
		namespaceSourceReads(evaluation, template)
		if evaluation.analysis.templateOwners == nil || evaluation.analysis.runtime[template] == nil {
			t.Fatalf("lookups didn't scan through the analysis: index %v, cached expressions %d", evaluation.analysis.templateOwners != nil, len(evaluation.analysis.runtime[template]))
		}
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		for range 10 {
			evaluation.analysis.runtime = map[*Source][]Expression{}
			evaluation.analysis.namespaceReads = nil
			if reads := namespaceSourceReads(evaluation, template); len(reads) != 1 {
				t.Fatalf("template lookups %+v", reads)
			}
		}
		runtime.ReadMemStats(&after)
		return (after.TotalAlloc - before.TotalAlloc) / 10
	}
	small, large := allocated(project(20)), allocated(project(200))
	// A scan of every source allocates at least 16 bytes per source, two
	// sources per role, for each template. The index allocates nothing more
	// per role; a byte per added role leaves room for the runtime.
	if large > small && float64(large-small)/(200-20) > 1 {
		t.Fatalf("one template allocated %d bytes among 200 roles, %d among 20", large, small)
	}
}

// role-renamed-reference reads a template's expressions even past its syntax
// errors, so it scans the template itself. In an analysis that scan goes
// through the analysis's index too, even when no other check has built it:
// scanning through the loaded project instead reads every source to find
// the configuring tasks, an allocation-free pass the scale tests can't see.
func TestRoleRenamedReferenceScansTemplatesInTheAnalysis(t *testing.T) {
	root := t.TempDir()
	putFile(t, root, "saltbox.yml", "- hosts: localhost\n")
	putFile(t, root, "roles/a/meta/saltbox_role.yml", "schema: 1\ninstances:\n  single: \"a\"\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\nrenamed_from:\n  a_role_paths_location: [{name: \"a_old\"}]\n")
	putFile(t, root, "roles/a/tasks/main.yml", "- name: Write the configuration\n  ansible.builtin.template:\n    src: x.j2\n    dest: /x\n    mode: \"0644\"\n")
	putFile(t, root, "roles/a/templates/x.j2", "{{ a_old }}\n")
	p, err := Load(t.Context(), Options{Root: root, Paths: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	evaluation := analysisOf(p)
	if ds := checkRoleRenamedReference(evaluation, p.Sources["roles/a/templates/x.j2"]); len(ds) != 1 || !strings.Contains(ds[0].Message, `"a_old"`) {
		t.Fatalf("findings %+v; want the old name a_old read", ds)
	}
	if evaluation.analysis.templateOwners == nil {
		t.Fatal("the template was scanned outside the analysis")
	}
}
