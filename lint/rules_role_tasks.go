package lint

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ownRoleMeta returns the live metadata of the project role a source belongs
// to, or nil when the role has none. Saltbox's metadata never describes a
// Sandbox role, so only the project's own files are consulted.
func ownRoleMeta(p *Project, s *Source) *roleMeta {
	if p == nil || s.Role == "" {
		return nil
	}
	m := projectRoleCatalog(p).local[s.Role]
	if m == nil || m.retired || m.version != 1 {
		return nil
	}
	return m
}

// liveOwnedKeys indexes a metadata file's current (not renamed) owned keys.
func liveOwnedKeys(m *roleMeta) map[string]ownedKey {
	keys := map[string]ownedKey{}
	for _, key := range m.ownedKeys() {
		if !key.old {
			keys[key.name] = key
		}
	}
	return keys
}

// taskLoop returns a task's loop keyword entry: loop or any with_* lookup.
func taskLoop(task Task) *Entry {
	for i, entry := range task.Node.Entries {
		if key := entry.Key.Value; key == "loop" || strings.HasPrefix(key, "with_") {
			return &task.Node.Entries[i]
		}
	}
	return nil
}

// loopsOver reports whether a task's loop expression reads name.
func loopsOver(task Task, name string) bool {
	loop := taskLoop(task)
	if loop == nil {
		return false
	}
	kind, text := EffectiveScalar(loop.Value)
	return kind == "string" && regexp.MustCompile(`\b`+regexp.QuoteMeta(name)+`\b`).MatchString(text)
}

// sameExpression compares two single Jinja expressions, ignoring spaces.
func sameExpression(text, want string) bool {
	return strings.Join(strings.Fields(text), "") == strings.Join(strings.Fields(want), "")
}

// taskSetEntries returns the variables a task sets: its vars and, for
// set_fact, the facts it assigns.
func taskSetEntries(task Task) (vars, facts []Entry) {
	if task.Vars != nil && task.Vars.Kind == "mapping" {
		vars = task.Vars.Entries
	}
	if task.Module == "set_fact" {
		facts = task.mappingArgumentEntries()
	}
	return vars, facts
}

func checkRolePathsNotInTasks(p *Project, s *Source) []Diagnostic {
	m := ownRoleMeta(p, s)
	var owned map[string]ownedKey
	if m != nil {
		owned = liveOwnedKeys(m)
	}
	var ds []Diagnostic
	for _, task := range TasksIn(s) {
		vars, facts := taskSetEntries(task)
		check := func(entries []Entry, how string) {
			for _, entry := range entries {
				if entry.Key == nil || entry.Key.Kind != "string" {
					continue
				}
				name := entry.Key.Value
				if name == "server_appdata_path" {
					ds = append(ds, ansibleDiagnostic(s, "role-paths-not-in-tasks", entry.Key.Span, how+" server_appdata_path", "Leave server_appdata_path to the inventory; build paths from the role's *_paths_location variables."))
					continue
				}
				// A multi-instance role's name is set per instance, only by a
				// loop over its instances; role-instance-loop checks that loop.
				if m != nil && m.multi != nil && name == m.role+"_name" {
					if how == "task vars set" && loopsOver(task, m.role+"_instances") {
						continue
					}
					ds = append(ds, ansibleDiagnostic(s, "role-paths-not-in-tasks", entry.Key.Span, fmt.Sprintf("%s %q outside a loop over %s_instances", how, name, m.role), fmt.Sprintf("Set %s only in the vars of a task that loops over %s_instances.", name, m.role)))
					continue
				}
				key, found := owned[name]
				if !found {
					continue
				}
				ds = append(ds, Diagnostic{Path: s.Path, RuleID: "role-paths-not-in-tasks", Severity: "error", Span: entry.Key.Span, Message: fmt.Sprintf("%s %q, which %s defines", how, name, m.describe()), Expected: "Change the value in the role's metadata, or in the inventory for one install; tasks only read it.", Related: []RelatedLocation{{Path: m.source.Path, Span: key.node.Span, Message: "the metadata defines the variable here"}}})
			}
		}
		check(vars, "task vars set")
		check(facts, "set_fact sets")
	}
	return ds
}

func checkRoleInstanceLoop(p *Project, s *Source) []Diagnostic {
	m := ownRoleMeta(p, s)
	if m == nil || m.multi == nil {
		return nil
	}
	instances, name := m.role+"_instances", m.role+"_name"
	var ds []Diagnostic
	report := func(span Span, message, expected string) {
		ds = append(ds, ansibleDiagnostic(s, "role-instance-loop", span, message, expected))
	}
	const shape = "Loop with loop: or with_items: over exactly \"{{ %s }}\", set loop_control.loop_var, and set only %s to the loop variable in vars."
	for _, task := range TasksIn(s) {
		if task.Module != "include_tasks" && task.Module != "include_role" {
			continue
		}
		if !loopsOver(task, instances) {
			continue
		}
		expected := fmt.Sprintf(shape, instances, name)
		loop := taskLoop(task)
		if key := loop.Key.Value; key != "loop" && key != "with_items" {
			report(loop.Key.Span, fmt.Sprintf("instance loop over %s uses %s", instances, key), expected)
		} else if _, text := EffectiveScalar(loop.Value); !sameExpression(text, "{{ "+instances+" }}") {
			report(loop.Value.Span, fmt.Sprintf("instance loop changes %s before looping over it", instances), expected)
		}
		loopVar := "item"
		if node := task.Node.Get("loop_control").Get("loop_var"); node != nil {
			if kind, text := EffectiveScalar(node); kind == "string" && strings.TrimSpace(text) != "" {
				loopVar = strings.TrimSpace(text)
			}
		}
		vars, _ := taskSetEntries(task)
		set := false
		for _, entry := range vars {
			if entry.Key == nil {
				continue
			}
			if entry.Key.Value != name {
				report(entry.Key.Span, fmt.Sprintf("instance loop over %s also sets %s", instances, entry.Key.Value), expected)
				continue
			}
			set = true
			if _, text := EffectiveScalar(entry.Value); !sameExpression(text, "{{ "+loopVar+" }}") {
				report(entry.Value.Span, fmt.Sprintf("instance loop sets %s to something other than its loop variable %s", name, loopVar), expected)
			}
		}
		if !set {
			report(task.ModuleSpan, fmt.Sprintf("instance loop over %s does not set %s", instances, name), expected)
		}
	}
	return ds
}

// sidecarSuffixes maps an included role's own keys to the sidecar key that
// supplies each.
func sidecarSuffixes(target *roleMeta) map[string]string {
	suffixes := map[string]string{target.role + "_role_paths_folder": "_paths_folder", target.role + "_role_paths_location": "_paths_location"}
	if target.multi != nil {
		suffixes[target.role+"_instances"] = "_name"
	} else {
		suffixes[target.role+"_name"] = "_name"
	}
	return suffixes
}

func checkRoleSidecarInclude(p *Project, s *Source) []Diagnostic {
	m := ownRoleMeta(p, s)
	if m == nil {
		return nil
	}
	catalog := projectRoleCatalog(p)
	owned := liveOwnedKeys(m)
	var ds []Diagnostic
	for _, task := range TasksIn(s) {
		if task.Module != "include_role" && task.Module != "import_role" {
			continue
		}
		nameNode := task.argument("name")
		kind, target := EffectiveScalar(nameNode)
		if kind != "string" || target == "" || target == m.role {
			continue
		}
		targetMeta := catalog.lookup(target)
		if targetMeta == nil || targetMeta.retired {
			continue
		}
		targetOwned := liveOwnedKeys(targetMeta)
		suffixes := sidecarSuffixes(targetMeta)
		vars, _ := taskSetEntries(task)
		var passed []Entry
		for _, entry := range vars {
			if entry.Key == nil {
				continue
			}
			if _, found := targetOwned[entry.Key.Value]; found && suffixes[entry.Key.Value] != "" {
				passed = append(passed, entry)
			}
		}
		if len(passed) == 0 {
			continue
		}
		index := slices.IndexFunc(m.sidecars, func(sidecar roleSidecar) bool {
			return sidecar.role == target || (sidecar.role == "" && sidecar.id == target)
		})
		if index < 0 {
			names := make([]string, len(passed))
			for i, entry := range passed {
				names[i] = entry.Key.Value
			}
			ds = append(ds, Diagnostic{Path: s.Path, RuleID: "role-sidecar-include", Severity: "error", Span: nameNode.Span, Message: fmt.Sprintf("%s passes %s's %s, but %s declares no sidecar for %s", task.Module, target, strings.Join(names, ", "), m.describe(), target), Expected: fmt.Sprintf("Declare the %s sidecar under sidecars: in the role's metadata, and pass its keys through lookup('role_var', '_<id>_name', role='%s') and the matching paths lookups.", target, m.role), Related: []RelatedLocation{{Path: m.source.Path, Span: m.document.Span, Message: "the role's metadata"}}})
			continue
		}
		sidecar := m.sidecars[index]
		for _, entry := range passed {
			if _, found := owned[m.role+"_role_"+sidecar.id+suffixes[entry.Key.Value]]; found {
				continue
			}
			ds = append(ds, Diagnostic{Path: s.Path, RuleID: "role-sidecar-include", Severity: "error", Span: entry.Key.Span, Message: fmt.Sprintf("%s passes %s, but the %s sidecar in %s has no %s", task.Module, entry.Key.Value, sidecar.id, m.describe(), strings.TrimPrefix(suffixes[entry.Key.Value], "_")), Expected: "Pass only the keys the sidecar defines: a sidecar with data: false has no paths, and one with shape: \"existing\" has only the folder and location it declares.", Related: []RelatedLocation{{Path: m.source.Path, Span: sidecar.key.Span, Message: "the sidecar is declared here"}}})
		}
	}
	return ds
}

func checkRoleSidecarShape(_ *Project, s *Source) []Diagnostic {
	m := parseRoleMeta(s)
	if m == nil || m.retired || m.version != 1 {
		return nil
	}
	var ds []Diagnostic
	for _, sidecar := range m.sidecars {
		if sidecar.existing || sidecar.noData {
			continue
		}
		for _, field := range []struct {
			name string
			node *Node
			want string
		}{{"folder", sidecar.folder, "{parent.folder}/" + sidecar.id}, {"location", sidecar.location, "{parent.location}/" + sidecar.id}} {
			if field.node == nil {
				continue
			}
			if kind, text := EffectiveScalar(field.node); kind == "string" && text == field.want {
				continue
			}
			ds = append(ds, ansibleDiagnostic(s, "role-sidecar-shape", field.node.Span, fmt.Sprintf("new sidecar %s sets %s outside the standard layout %q", sidecar.id, field.name, field.want), fmt.Sprintf("Omit %s to use %q. A sidecar that kept its layout from before metadata takes shape: \"existing\" instead.", field.name, field.want)))
		}
	}
	return ds
}
