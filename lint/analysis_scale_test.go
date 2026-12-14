package lint

import (
	"fmt"
	"runtime"
	"slices"
	"testing"
)

// scaleProject loads a project of roles that each exercise the checks that
// look at other files: a template its task renders, metadata with an old
// name, a docker volume default, and a default in the previous role's
// namespace that reads that role's variable.
func scaleProject(t *testing.T, roles int) *Project {
	t.Helper()
	root := t.TempDir()
	putFile(t, root, "saltbox.yml", "- hosts: localhost\n")
	for i := range roles {
		role := fmt.Sprintf("r%05d", i)
		previous := fmt.Sprintf("r%05d", (i+roles-1)%roles)
		putFile(t, root, "roles/"+role+"/meta/saltbox_role.yml", "schema: 1\ninstances:\n  single: \""+role+"\"\npaths:\n  folder: \"{name}\"\n  location: \"{appdata}/{folder}\"\nrenamed_from:\n  "+role+"_role_paths_location: [{name: \""+role+"_old_location\"}]\n")
		putFile(t, root, "roles/"+role+"/tasks/main.yml", "- name: Write the configuration\n  ansible.builtin.template:\n    src: x.j2\n    dest: /tmp/"+role+"\n    mode: \"0644\"\n")
		putFile(t, root, "roles/"+role+"/templates/x.j2", "{{ "+role+"_old_location }} {{ lookup('role_var', '_name', role='"+role+"') }}\n")
		putFile(t, root, "roles/"+role+"/defaults/main.yml", role+"_role_docker_volumes_default:\n  - \"{{ lookup('role_var', '_paths_location', role='"+role+"') }}:/config\"\n"+previous+"_role_extra: \"{{ lookup('role_var', '_name', role='"+previous+"') }}\"\n")
	}
	p, err := Load(t.Context(), Options{Root: root, Paths: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// In an analysis, checking one role's files costs the same however many
// roles the project has: no check sorts or copies every source, or every
// old name, for each source or template. The checks here are the ones that
// once did; the project's other checks read only their own file. Bytes
// allocated stand in for time, which a loaded host or the race detector
// skews. A sort of every source for one check of one file allocates at
// least 16 bytes per source, 64 per role. The analysis's indexes are built
// before the measured checks, which allocate nothing more per role; the
// bound is 16 bytes per added role.
//
// Pools only ever add to a reading. Under the race detector, sync.Pool's Put
// drops a quarter of what it is given at random, so about one run in four
// allocates regexp's 36 KB backtracking state afresh, whatever the size of
// the project; streaks of eight such runs occur. A collection empties the
// pools too, so none is forced before a run. Each size keeps its least of
// 40 runs: all 40 read high with probability about 0.26^40, below 1e-23.
// A pass over every source that allocates nothing doesn't show here.
func TestAnalysisChecksScale(t *testing.T) {
	ids := []string{"traefik-renderer-contract", "role-renamed-reference", "role-mount-appdata", "role-variable-prefix"}
	var rules []Rule
	for _, rule := range Rules() {
		if slices.Contains(ids, rule.ID) {
			rules = append(rules, rule)
		}
	}
	if len(rules) != len(ids) {
		t.Fatalf("found %d of the rules %v", len(rules), ids)
	}
	allocated := func(p *Project) uint64 {
		evaluation := analysisOf(p)
		var sources []*Source
		for _, name := range sortedKeys(p.Sources) {
			if p.Sources[name].RolePath == "roles/r00001" {
				sources = append(sources, p.Sources[name])
			}
		}
		check := func() map[string]int {
			findings := map[string]int{}
			for _, s := range sources {
				for _, rule := range rules {
					if len(rule.Kinds) == 0 || slices.Contains(rule.Kinds, s.Kind) {
						for _, d := range rule.Check(evaluation, s) {
							findings[d.RuleID]++
						}
					}
				}
			}
			return findings
		}
		// The first run builds the indexes and caches the role's files.
		if findings := check(); len(sources) != 4 || findings["role-renamed-reference"] != 1 || findings["role-variable-prefix"] != 1 || len(findings) != 2 {
			t.Fatalf("%d sources gave %v; want 4 sources, the old name read and the foreign prefix", len(sources), findings)
		}
		least := uint64(0)
		for run := range 40 {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			check()
			runtime.ReadMemStats(&after)
			if b := after.TotalAlloc - before.TotalAlloc; run == 0 || b < least {
				least = b
			}
		}
		return least
	}
	const few, many = 10, 200
	small, large := allocated(scaleProject(t, few)), allocated(scaleProject(t, many))
	t.Logf("one role's checks allocated %d bytes among %d roles, %d among %d", small, few, large, many)
	if large > small && float64(large-small)/(many-few) > 16 {
		t.Fatalf("one role's checks allocated %d bytes among %d roles but %d among %d; the cost grows with the project", small, few, large, many)
	}
}
