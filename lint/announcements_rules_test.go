package lint

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func withPatternComponents(t *testing.T, classify patternClassifier) {
	t.Helper()
	previous := patternComponents
	patternComponents = classify
	t.Cleanup(func() { patternComponents = previous })
}

// announcementEntry is a valid entry with extra lines added.
func announcementEntryText(extra string) string {
	return "announcements:\n  - date: \"2027-01-10\"\n    title: \"Example\"\n    message: \"Text.\"\n" + extra
}

func announcementRuleFindings(t *testing.T, text, rule string) []Diagnostic {
	t.Helper()
	var found []Diagnostic
	for _, d := range announcementFindings(t, text) {
		if d.RuleID == rule {
			found = append(found, d)
		}
	}
	return found
}

type announcementExpectation struct{ code, message, span string }

func assertAnnouncementProblems(t *testing.T, text, rule string, want ...announcementExpectation) {
	t.Helper()
	got := announcementRuleFindings(t, text, rule)
	if len(got) != len(want) {
		t.Fatalf("%q: %d problems, want %d: %+v", text, len(got), len(want), got)
	}
	// Diagnostics come sorted by place; each expectation matches one.
	used := make([]bool, len(got))
	for _, w := range want {
		found := false
		for i, d := range got {
			if !used[i] && d.Code == w.code && strings.Contains(d.Message, w.message) && text[d.Span.Start:d.Span.End] == w.span {
				used[i], found = true, true
				break
			}
		}
		if !found {
			t.Errorf("%q: no %s with %q at %q in %+v", text, w.code, w.message, w.span, got)
		}
	}
}

func TestAnnouncementEntriesValid(t *testing.T) {
	for name, text := range map[string]string{
		"minimal":           announcementEntryText(""),
		"migration":         announcementEntryText("    migration:\n      required: true\n      tag: \"traefik\"\n"),
		"not required":      announcementEntryText("    migration:\n      required: false\n"),
		"empty legacy":      announcementEntryText("    required_folder: \"\"\n    required_file:\n"),
		"conditions":        announcementEntryText("    conditions:\n      - folder: \"{appdata}/sonarr\"\n      - any:\n          - file: \"/srv/a b/c~\"\n          - not: {role: \"plex_auth\"}\n      - folder_match: \"{role:sonarr}/[a-z]+\"\n      - all: [{file_match: \"/srv/x/.*\\\\.yml\"}]\n"),
		"empty list":        announcementEntryText("    conditions: []\n"),
		"null conditions":   announcementEntryText("    conditions: ~\n"),
		"two entries":       announcementEntryText("") + "  - date: \"2027-01-10\"\n    title: \"Other\"\n    message: \"Text.\"\n",
		"plain text":        "announcements:\n  - date: 2027-01-10\n    title: Example\n    message: >\n      Text.\n",
		"placeholder alone": announcementEntryText("    conditions:\n      - folder: \"{appdata}\"\n      - file: \"{role:x}/{Appdata}/a{2,3}/{}\"\n"),
		"depth four":        announcementEntryText("    conditions:\n      - not: {any: [{all: [{folder: \"/x\"}]}]}\n"),
		// A variable name; a name no role knows isn't reported.
		"variables": announcementEntryText("    conditions:\n      - variable: whisparr_paths_location\n      - variable: \"sonarr-4k_paths_location\"\n      - variable: _x9\n      - variable: \"" + strings.Repeat("a", 255) + "\"\n      - any: [{variable: \"nobody_paths_location\"}, {not: {variable: \"Plex_Name\"}}]\n      - not: {any: [{all: [{variable: \"x\"}]}]}\n"),
	} {
		t.Run(name, func(t *testing.T) {
			for _, d := range announcementFindings(t, text) {
				t.Errorf("unexpected %s %s", d.Code, d.Message)
			}
		})
	}
}

func TestAnnouncementEntriesInvalid(t *testing.T) {
	label := `entry 1 (2027-01-10, "Example"): `
	for _, tc := range []struct {
		name, text string
		want       []announcementExpectation
	}{
		{"missing fields", "announcements:\n  - date: \"2027-01-10\"\n    title: \" \"\n", []announcementExpectation{{announcementFieldMissing, `entry 1 (2027-01-10, " "): ` + "`title` is missing", `" "`}, {announcementFieldMissing, "`message` is missing", "date: \"2027-01-10\"\n    title: \" \""}}},
		{"null entry", "announcements:\n  - ~\n", []announcementExpectation{{announcementFieldMissing, "entry 1 (no date, no title): `date` is missing", "~"}, {announcementFieldMissing, "`title` is missing", "~"}, {announcementFieldMissing, "`message` is missing", "~"}}},
		{"impossible date", strings.Replace(announcementEntryText(""), "2027-01-10", "2027-02-30", 1), []announcementExpectation{{announcementDateFormat, "`date` '2027-02-30' isn't a date as YYYY-MM-DD", `"2027-02-30"`}}},
		{"short date", strings.Replace(announcementEntryText(""), "2027-01-10", "2027-1-10", 1), []announcementExpectation{{announcementDateFormat, "'2027-1-10'", `"2027-1-10"`}}},
		{"blank date", strings.Replace(announcementEntryText(""), "2027-01-10", " ", 1), []announcementExpectation{{announcementFieldMissing, "`date` is missing", `" "`}, {announcementDateFormat, "`date` ' ' isn't a date", `" "`}}},
		{"legacy keys", announcementEntryText("    required_folder: \"/opt/x\"\n    required_file: \"/opt/y\"\n"), []announcementExpectation{{announcementLegacyKey, label + "`required_folder` is read only by sb-go; use `conditions`", "required_folder"}, {announcementLegacyKey, "`required_file`", "required_file"}}},
		{"unknown keys", announcementEntryText("    condition:\n      - folder: \"/x\"\n    \"<<\": 1\n    condition: 2\n"), nil},
		{"merge key", "base: &base {message: \"Text.\"}\nannouncements:\n  - date: \"2027-01-10\"\n    title: \"Example\"\n    message: \"Text.\"\n    <<: *base\n", []announcementExpectation{{announcementUnknownKey, label + "merge keys (`<<`) aren't supported in announcements files", "<<"}}},
		{"quoted merge key", announcementEntryText("    \"<<\": {a: 1}\n"), []announcementExpectation{{announcementUnknownKey, "`<<` isn't an entry key; the keys are date, title, message, migration and conditions", `"<<"`}}},
		{"migration tag", announcementEntryText("    migration:\n      required: yes\n      tag: \" \"\n"), []announcementExpectation{{announcementMigrationTagMissing, label + "`migration.required` is true and `migration.tag` is empty", "yes"}}},
		{"duplicate entry", announcementEntryText("") + "  - date: \"2027-01-10\"\n    title: \"Example\"\n    message: \"Other.\"\n", []announcementExpectation{{announcementDuplicateEntry, `entry 2 (2027-01-10, "Example"): same date and title as entry 1`, "date: \"2027-01-10\"\n    title: \"Example\"\n    message: \"Other.\""}}},
		{"control characters", "announcements:\n  - date: \"2027\\n01\"\n    title: \"a\\tb\"\n    message: \"Text.\"\n", []announcementExpectation{{announcementDateFormat, `entry 1 (2027\n01, "a\tb"): ` + "`date` '2027\\n01'", `"2027\n01"`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.want == nil {
				return
			}
			assertAnnouncementProblems(t, tc.text, announcementsEntryRule, tc.want...)
		})
	}
	text := announcementEntryText("    condition:\n      - folder: \"/x\"\n    \"<<\": 1\n    mesage: 2\n")
	assertAnnouncementProblems(t, text, announcementsEntryRule,
		announcementExpectation{announcementUnknownKey, "`condition` isn't an entry key", "condition"},
		announcementExpectation{announcementUnknownKey, "`<<` isn't an entry key", `"<<"`},
		announcementExpectation{announcementUnknownKey, "`mesage` isn't an entry key", "mesage"})
}

// The duplicate entry points at the first one.
func TestAnnouncementDuplicateEntryRelated(t *testing.T) {
	text := announcementEntryText("") + "  - date: \"2027-01-10\"\n    title: \"Example\"\n    message: \"Other.\"\n"
	ds := announcementRuleFindings(t, text, announcementsEntryRule)
	if len(ds) != 1 || len(ds[0].Related) != 1 || !strings.HasPrefix(text[ds[0].Related[0].Span.Start:], "date: \"2027-01-10\"\n    title: \"Example\"\n    message: \"Text.\"") {
		t.Fatalf("duplicate entry without its first entry: %+v", ds)
	}
}

// A file problem stops entry and condition checks; an unsupported version
// stops only the conditions.
func TestAnnouncementProblemsStopAtTheFile(t *testing.T) {
	bad := announcementEntryText("    title: \"Again\"\n    conditions: [{folder: \"x\"}]\n")
	if ds := announcementFindings(t, bad); len(ds) != 1 || ds[0].Code != announcementDuplicateKey {
		t.Fatalf("a duplicate key must be the only problem: %+v", ds)
	}
	text := "schema: 2\n" + announcementEntryText("    required_file: \"/x\"\n    conditions: [{folder: \"x\"}, {folder_match: \"/srv/a\"}]\n")
	var codes []string
	for _, d := range announcementFindings(t, text) {
		codes = append(codes, d.Code)
	}
	if !slices.Equal(codes, []string{announcementSchemaUnsupported, announcementLegacyKey}) {
		t.Fatalf("codes %v, want the version and the entry's problem only", codes)
	}
}

func TestAnnouncementConditionsInvalid(t *testing.T) {
	label := `entry 1 (2027-01-10, "Example"): `
	long := strings.Repeat("a", 256)
	for _, tc := range []struct {
		name, conditions string
		want             []announcementExpectation
	}{
		{"not a list", `{folder: "/x"}`, []announcementExpectation{{announcementNotAList, label + "conditions: must be a list, not a mapping", `{folder: "/x"}`}}},
		{"not a mapping", `["/x"]`, []announcementExpectation{{announcementNotAMapping, "conditions[0]: must be a mapping with one kind, not a scalar", `"/x"`}}},
		{"no kind", `[{}]`, []announcementExpectation{{announcementKindCount, "conditions[0]: has no kind; a condition has exactly one", "{}"}}},
		{"two kinds", `[{folder: "/x", file: "/y"}]`, []announcementExpectation{{announcementKindCount, "conditions[0]: has 2 kinds (folder, file); a condition has exactly one", `{folder: "/x", file: "/y"}`}}},
		{"unknown kind", `[{folders: "/x"}]`, []announcementExpectation{{announcementUnknownKind, "conditions[0]: unknown kind `folders`; the kinds are folder, file, folder_match, file_match, role, variable, any, all and not", "folders"}}},
		{"empty any", `[{any: []}]`, []announcementExpectation{{announcementEmpty, "conditions[0].any: is empty", "[]"}}},
		{"null all", `[{all: }]`, []announcementExpectation{{announcementEmpty, "conditions[0].all: is empty", "all"}}},
		{"null not", `[{not: ~}]`, []announcementExpectation{{announcementEmpty, "conditions[0].not: is empty", "~"}}},
		{"any not a list", `[{any: "/x"}]`, []announcementExpectation{{announcementNotAList, "conditions[0].any: must be a list, not a scalar", `"/x"`}}},
		{"empty value", `[{folder: ""}]`, []announcementExpectation{{announcementEmpty, "conditions[0].folder: is empty", `""`}}},
		{"null value", `[{role: null}]`, []announcementExpectation{{announcementEmpty, "conditions[0].role: is empty", "null"}}},
		{"too deep", `[{not: {not: {not: {not: {folder: "/x"}}}}}]`, []announcementExpectation{{announcementTooDeep, "conditions[0].not.not.not.not: nested deeper than 4", `{folder: "/x"}`}}},
		{"plain number", `[{file: 0755}]`, []announcementExpectation{{announcementNotAString, "conditions[0].file: `0755` must be a string", "0755"}}},
		{"tagged bool", `[{file: !!bool "yes"}]`, []announcementExpectation{{announcementNotAString, "`yes` must be a string", `!!bool "yes"`}}},
		{"mapping value", `[{file: {a: 1}}]`, []announcementExpectation{{announcementNotAString, "conditions[0].file: must be a string, not a mapping", "{a: 1}"}}},
		{"relative", `[{folder: "opt/x"}]`, []announcementExpectation{{announcementNotAbsolute, "conditions[0].folder: `opt/x` isn't an absolute path or a placeholder", `"opt/x"`}}},
		{"placeholder prefix", `[{folder: "{appdata}-old/x"}]`, []announcementExpectation{{announcementNotAbsolute, "`{appdata}-old/x` isn't", `"{appdata}-old/x"`}}},
		// A placeholder's shape has no } inside, so these aren't of it.
		{"brace in a role placeholder", `[{folder: "{role:a}b}/x"}]`, []announcementExpectation{{announcementNotAbsolute, "`{role:a}b}/x` isn't an absolute path or a placeholder", `"{role:a}b}/x"`}}},
		{"brace in an appdata argument", `[{folder: "{appdata:x}y}"}]`, []announcementExpectation{{announcementNotAbsolute, "`{appdata:x}y}` isn't an absolute path or a placeholder", `"{appdata:x}y}"`}}},
		{"root alone", `[{folder: "/"}]`, []announcementExpectation{{announcementEmptyComponent, "`/` has an empty component", `"/"`}}},
		{"trailing slash", `[{folder: "/srv/"}]`, []announcementExpectation{{announcementEmptyComponent, "`/srv/` has an empty component", `"/srv/"`}}},
		{"dot dot", `[{file: "/srv/../x"}]`, []announcementExpectation{{announcementDotComponent, "`/srv/../x` has a `..` component", `"/srv/../x"`}}},
		{"unknown placeholder", `[{folder: "{home}/x"}]`, []announcementExpectation{{announcementUnknownPlaceholder, "`{home}` isn't a placeholder; they are {appdata} and {role:<name>}", `"{home}/x"`}}},
		{"appdata argument", `[{folder: "{appdata:x}"}]`, []announcementExpectation{{announcementUnknownPlaceholder, "`{appdata:x}` isn't a placeholder", `"{appdata:x}"`}}},
		{"misplaced placeholder", `[{folder: "/srv/{appdata}"}]`, []announcementExpectation{{announcementMisplacedPlacholder, "`/srv/{appdata}` has a placeholder that isn't its whole first component", `"/srv/{appdata}"`}}},
		{"placeholder in a component", `[{folder: "{appdata}/{role:sonarr}.bak"}]`, []announcementExpectation{{announcementMisplacedPlacholder, "has a placeholder", `"{appdata}/{role:sonarr}.bak"`}}},
		{"role name", `[{role: "Sonarr"}]`, []announcementExpectation{{announcementRoleName, "conditions[0].role: `Sonarr` isn't a role name (a lower-case letter, then lower-case letters, digits and _)", `"Sonarr"`}}},
		{"role placeholder name", `[{folder: "{role:sonarr-uhd}/x"}]`, []announcementExpectation{{announcementRoleName, "`sonarr-uhd` isn't a role name", `"{role:sonarr-uhd}/x"`}}},
		{"empty role placeholder", `[{folder: "{role:}"}]`, []announcementExpectation{{announcementRoleName, "`` isn't a role name", `"{role:}"`}}},
		{"value too long", `[{folder: "/` + strings.Repeat("a/", 2048) + `"}]`, []announcementExpectation{{announcementValueTooLong, "conditions[0].folder: the value is longer than 4096 bytes", `"/` + strings.Repeat("a/", 2048) + `"`}}},
		{"component too long", `[{folder: "/` + long + `"}]`, []announcementExpectation{{announcementComponentTooLong, "has a component longer than 255 bytes", `"/` + long + `"`}}},
		{"regex", `[{folder_match: "/srv/("}]`, []announcementExpectation{{"ANN-C030", "conditions[0].folder_match: `/srv/(` component `(` doesn't compile: unclosed group", `"/srv/("`}}},
		// A variable value is a nonempty string (ANN-C005, ANN-C010) before
		// it is a variable name (ANN-C060), at any depth.
		{"variable bool", `[{variable: yes}]`, []announcementExpectation{{announcementNotAString, "conditions[0].variable: `yes` must be a string", "yes"}}},
		{"variable list", `[{variable: [a]}]`, []announcementExpectation{{announcementNotAString, "conditions[0].variable: must be a string, not a sequence", "[a]"}}},
		{"variable empty", `[{variable: ""}]`, []announcementExpectation{{announcementEmpty, "conditions[0].variable: is empty", `""`}}},
		{"variable null", `[{variable: }]`, []announcementExpectation{{announcementEmpty, "conditions[0].variable: is empty", "variable"}}},
		{"variable tilde", `[{variable: ~}]`, []announcementExpectation{{announcementEmpty, "conditions[0].variable: is empty", "~"}}},
		{"variable digit first", `[{variable: "1abc"}]`, []announcementExpectation{{announcementVariableName, "conditions[0].variable: `1abc` isn't a variable name: an ASCII letter or `_`, then letters, digits, `_` and `-`, at most 255 bytes", `"1abc"`}}},
		{"variable space", `[{variable: "a b"}]`, []announcementExpectation{{announcementVariableName, "`a b` isn't a variable name", `"a b"`}}},
		{"variable dot", `[{variable: "a.b"}]`, []announcementExpectation{{announcementVariableName, "`a.b` isn't a variable name", `"a.b"`}}},
		{"variable hyphen first", `[{variable: "-a"}]`, []announcementExpectation{{announcementVariableName, "`-a` isn't a variable name", `"-a"`}}},
		{"variable non-ASCII", `[{variable: "été"}]`, []announcementExpectation{{announcementVariableName, "`été` isn't a variable name", `"été"`}}},
		{"variable braces", `[{variable: "a{b}"}]`, []announcementExpectation{{announcementVariableName, "`a{b}` isn't a variable name", `"a{b}"`}}},
		{"variable 256 bytes", `[{variable: "` + long + `"}]`, []announcementExpectation{{announcementVariableName, "`" + long + "` isn't a variable name", `"` + long + `"`}}},
		{"variable nested", `[{any: [{folder: "/srv"}, {not: {variable: "a/b"}}]}]`, []announcementExpectation{{announcementVariableName, "conditions[0].any[1].not.variable: `a/b` isn't a variable name", `"a/b"`}}},
		{"variable too deep", `[{not: {not: {not: {not: {variable: "x"}}}}}]`, []announcementExpectation{{announcementTooDeep, "conditions[0].not.not.not.not: nested deeper than 4", `{variable: "x"}`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := announcementEntryText("    conditions: " + tc.conditions + "\n")
			assertAnnouncementProblems(t, text, announcementsConditionsRule, tc.want...)
		})
	}
}

// The order within a value is the spec's: the length, the first component,
// then each later component's problems, then the regex components.
func TestAnnouncementConditionValueOrder(t *testing.T) {
	for value, code := range map[string]string{
		`"opt//.."`:    announcementNotAbsolute,
		`"{home}//.."`: announcementUnknownPlaceholder,
		`"/a/./b//c"`:  announcementDotComponent,
		`"/a//./b"`:    announcementEmptyComponent,
		`"/{appdata}/` + strings.Repeat("b", 256) + `"`: announcementMisplacedPlacholder,
		`"/` + strings.Repeat("b", 256) + `/{appdata}"`: announcementComponentTooLong,
		`"/(/{appdata}"`: announcementMisplacedPlacholder,
		`"/(/a/"`:        announcementEmptyComponent,
	} {
		text := announcementEntryText("    conditions: [{folder_match: " + value + "}]\n")
		ds := announcementRuleFindings(t, text, announcementsConditionsRule)
		if len(ds) != 1 || ds[0].Code != code {
			t.Errorf("%s: %+v, want one %s", value, ds, code)
		}
	}
}

// D6: every condition with a problem is reported, the first of each value,
// in the entry's order; the count only when there is no other problem.
func TestAnnouncementConditionsReportEveryValue(t *testing.T) {
	text := announcementEntryText("    conditions:\n      - folder: \"x\"\n      - any: [{file: 5}, {role: \"ok\"}, {not: {}}]\n      - folder_match: \"/srv/sonarr\"\n      - folder: \"/a//..\"\n")
	assertAnnouncementProblems(t, text, announcementsConditionsRule,
		announcementExpectation{announcementNotAbsolute, "conditions[0].folder:", `"x"`},
		announcementExpectation{announcementNotAString, "conditions[1].any[0].file:", "5"},
		announcementExpectation{announcementKindCount, "conditions[1].any[2].not:", "{}"},
		announcementExpectation{announcementEmptyComponent, "conditions[3].folder:", `"/a//.."`})
	many := strings.Repeat("{folder: \"/x\"}, ", 33)
	assertAnnouncementProblems(t, announcementEntryText("    conditions: ["+many+"]\n"), announcementsConditionsRule,
		announcementExpectation{announcementTooMany, "conditions: has 33 conditions; at most 32", "[" + many + "]"})
	assertAnnouncementProblems(t, announcementEntryText("    conditions: ["+many+"{folder: \"x\"}]\n"), announcementsConditionsRule,
		announcementExpectation{announcementNotAbsolute, "conditions[33].folder:", `"x"`})
	nots := strings.Repeat("{not: {folder: \"/x\"}}, ", 16)
	assertAnnouncementProblems(t, announcementEntryText("    conditions: ["+nots+"]\n"), announcementsConditionsRule)
	// A variable counts as one condition, like every other kind.
	variables := strings.Repeat("{not: {variable: \"x\"}}, ", 16)
	assertAnnouncementProblems(t, announcementEntryText("    conditions: ["+variables+"]\n"), announcementsConditionsRule)
	assertAnnouncementProblems(t, announcementEntryText("    conditions: ["+variables+"{variable: \"x\"}]\n"), announcementsConditionsRule,
		announcementExpectation{announcementTooMany, "conditions: has 33 conditions; at most 32", "[" + variables + "{variable: \"x\"}]"})
	// A variable with a problem is reported among the others, and the count
	// waits for it.
	assertAnnouncementProblems(t, announcementEntryText("    conditions: ["+variables+"{variable: \"x.y\"}]\n"), announcementsConditionsRule,
		announcementExpectation{announcementVariableName, "conditions[16].variable:", `"x.y"`})
	two := announcementEntryText("    conditions: [{folder: \"x\"}]\n") + "  - date: \"2027-01-11\"\n    title: \"Other\"\n    message: \"Text.\"\n    conditions: [{file: \"y\"}]\n"
	assertAnnouncementProblems(t, two, announcementsConditionsRule,
		announcementExpectation{announcementNotAbsolute, `entry 1 (2027-01-10, "Example"): conditions[0].folder:`, `"x"`},
		announcementExpectation{announcementNotAbsolute, `entry 2 (2027-01-11, "Other"): conditions[0].file:`, `"y"`})
}

func TestAnnouncementLiteralPatterns(t *testing.T) {
	text := announcementEntryText("    conditions:\n      - folder_match: \"{appdata}/sonarr-uhd\"\n      - any:\n          - file_match: '/srv/café/a b#&~]}'\n          - not:\n              \"folder_match\": \"{appdata}\"\n      - folder_match: \"/srv/sonarr.*\"\n      - file_match: \"/srv/a\\\\.b\"\n")
	assertAnnouncementProblems(t, text, announcementsConditionsRule,
		announcementExpectation{announcementLiteralPattern, `entry 1 (2027-01-10, "Example"): conditions[0].folder_match: ` + "`{appdata}/sonarr-uhd` has no metacharacters; use `folder` [ANN-C040]", "folder_match"},
		announcementExpectation{announcementLiteralPattern, "conditions[1].any[0].file_match: `/srv/café/a b#&~]}` has no metacharacters; use `file`", "file_match"},
		announcementExpectation{announcementLiteralPattern, "conditions[1].any[1].not.folder_match: `{appdata}` has no metacharacters; use `folder`", `"folder_match"`})
	// A literal pattern in an entry whose conditions are invalid is not
	// reported: ANN-C040 applies to valid conditions.
	invalid := announcementEntryText("    conditions: [{folder_match: \"/srv/a\"}, {folder: \"x\"}]\n")
	assertAnnouncementProblems(t, invalid, announcementsConditionsRule, announcementExpectation{announcementNotAbsolute, "conditions[1].folder:", `"x"`})
}

// The regex components are sb's: each answer comes from internal/annregex.
// A problem is reported at the value, on one line in sb's words.
func TestAnnouncementRegexComponents(t *testing.T) {
	label := `entry 1 (2027-01-10, "Example"): `
	for _, tc := range []struct {
		name, value string
		want        announcementExpectation
	}{
		{"unclosed group", `"/srv/(a"`, announcementExpectation{"ANN-C030", label + "conditions[0].folder_match: `/srv/(a` component `(a` doesn't compile: unclosed group [ANN-C030]", `"/srv/(a"`}},
		{"anchors kept", `"/srv/a)|(?:.*"`, announcementExpectation{"ANN-C030", "component `a)|(?:.*` doesn't compile: unopened group", `"/srv/a)|(?:.*"`}},
		{"repetition range", `"{appdata}/x/a{2,1}"`, announcementExpectation{"ANN-C030", "component `a{2,1}` doesn't compile: invalid repetition count range, the start must be <= the end", `"{appdata}/x/a{2,1}"`}},
		{"unicode class", `"/srv/\\p{L}+"`, announcementExpectation{"ANN-C030", "doesn't compile: Unicode not allowed here", `"/srv/\\p{L}+"`}},
		{"too big", `"/srv/.{0,50000}"`, announcementExpectation{"ANN-C031", "component `.{0,50000}` doesn't compile: it compiles to more than the 65536-byte limit [ANN-C031]", `"/srv/.{0,50000}"`}},
		{"too deep", `"/srv/a` + strings.Repeat("*", 201) + `"`, announcementExpectation{"ANN-C032", "doesn't compile: ", `"/srv/a` + strings.Repeat("*", 201) + `"`}},
		// regex's multi-line error, which quotes the component's printed
		// form, keeps its first and last lines.
		{"printed form", `"/srv/(?u)\\w"`, announcementExpectation{"ANN-C030", "component `(?u)\\w` doesn't compile: regex parse error: Unicode not allowed here [ANN-C030]", `"/srv/(?u)\\w"`}},
		{"file_match", `"/srv/x/[b"`, announcementExpectation{"ANN-C030", "doesn't compile: unclosed character class", `"/srv/x/[b"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kind := "folder_match"
			if tc.name == "file_match" {
				kind = "file_match"
			}
			text := announcementEntryText("    conditions: [{" + kind + ": " + tc.value + "}]\n")
			assertAnnouncementProblems(t, text, announcementsConditionsRule, tc.want)
			for _, d := range announcementRuleFindings(t, text, announcementsConditionsRule) {
				if strings.Contains(d.Message, "\n") {
					t.Errorf("a message of more than one line: %q", d.Message)
				}
			}
		})
	}
	// A regex that compiles, and one whose components are each plain but
	// for one, is no problem.
	assertAnnouncementProblems(t, announcementEntryText("    conditions: [{folder_match: \"{role:sonarr}/[a-z0-9._-]{1,255}\"}, {file_match: \"/srv/backups?/(delugevpn|qbittorrentvpn)\\\\d*\"}]\n"), announcementsConditionsRule)
}

func TestRegexReason(t *testing.T) {
	for reason, want := range map[string]string{
		"unclosed group": "unclosed group",
		"regex parse error:\n    (?:\\A[É]\\z)\n          ^\nerror: Unicode not allowed here":   "regex parse error: Unicode not allowed here",
		"regex parse error:\n    (?:\\A[É]\\z)\n          ^\nerror: Unicode not allowed here\n": "regex parse error: Unicode not allowed here",
		"first line\n  second   line": "first line second line",
	} {
		if got := regexReason(reason); got != want {
			t.Errorf("regexReason(%q) = %q, want %q", reason, got, want)
		}
	}
}

// A classifier that can't answer fails the analysis instead of reporting a
// finding, and the fix provider offers no fix for the pattern.
func TestAnnouncementRegexClassifierFailure(t *testing.T) {
	failure := errors.New("module trapped")
	withPatternComponents(t, func(context.Context, string) (patternComponent, error) { return patternComponent{}, failure })
	text := announcementEntryText("    conditions: [{folder_match: \"/srv/a\"}, {folder: \"/x\"}]\n")
	s, parse := Parse(announcementsPath, []byte(text))
	if len(parse) != 0 {
		t.Fatal(parse)
	}
	p := &Project{Sources: map[string]*Source{announcementsPath: s}, Selected: map[string]bool{announcementsPath: true}}
	ds, err := AnalyzeChecked(p, Rules())
	if !errors.Is(err, failure) || !strings.HasPrefix(err.Error(), announcementsPath+": ") || ds != nil {
		t.Fatalf("diagnostics %+v, error %v; want no diagnostics and the classifier's error", ds, err)
	}
	if fixes := literalPatternFixes(nil, s); len(fixes) != 0 {
		t.Fatalf("fixes %+v, want none", fixes)
	}
	defer func() {
		if recovered := recover(); recovered == nil {
			t.Fatal("Analyze returned despite the failure")
		}
	}()
	Analyze(p, Rules())
}

// A message's Markdown is read by sb's own code (internal/annregex): each
// problem is a finding at the message, in sb's order and words, two alike
// included.
func TestAnnouncementMessageMarkdown(t *testing.T) {
	label := `entry 1 (2027-01-10, "Example"): `
	entry := func(message string) string {
		return "announcements:\n  - date: \"2027-01-10\"\n    title: \"Example\"\n    message: " + message + "\n"
	}
	for _, message := range []string{
		`"Text."`,
		`"An autolink <https://example.com>, <name@example.com>, an entity &lt;b&gt; and a code span ` + "`<b>`" + `."`,
		`"See [the guide][guide].\n\n[guide]: https://example.com"`,
		`"A [shortcut] and a footnote[^1].\n\n[^1]: Note."`,
		`"Math $a<b$ and ~~struck~~ text."`,
		"|\n      ```\n      <b>code</b>\n      ```",
	} {
		assertAnnouncementProblems(t, entry(message), announcementsEntryRule)
	}
	text := entry(`"<b>a</b> <b>b</b> [x][y] [x][y] [STRASSE][]\n\n[straße]: https://example.com"`)
	want := []string{
		"ANN-E020 " + label + "`message` has HTML, which sb shows as text: '<b>' [ANN-E020]",
		"ANN-E020 " + label + "`message` has HTML, which sb shows as text: '</b>' [ANN-E020]",
		"ANN-E020 " + label + "`message` has HTML, which sb shows as text: '<b>' [ANN-E020]",
		"ANN-E020 " + label + "`message` has HTML, which sb shows as text: '</b>' [ANN-E020]",
		"ANN-E021 " + label + "`message` links to '[y]', which it doesn't define [ANN-E021]",
		"ANN-E021 " + label + "`message` links to '[y]', which it doesn't define [ANN-E021]",
	}
	var got []string
	for _, d := range announcementRuleFindings(t, text, announcementsEntryRule) {
		if span := text[d.Span.Start:d.Span.End]; !strings.HasPrefix(span, `"<b>a</b>`) {
			t.Errorf("%s at %q, want the message", d.Code, span)
		}
		got = append(got, d.Code+" "+d.Message)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// An HTML block is one problem, quoted by its first line.
	assertAnnouncementProblems(t, entry("|\n      <div>\n      text\n      </div>"), announcementsEntryRule,
		announcementExpectation{announcementMessageHTML, "`message` has HTML, which sb shows as text: '<div>' [ANN-E020]", "|\n      <div>\n      text\n      </div>\n"})
}

// The longest message a 1 MiB file holds is checked: \L in double quotes
// decodes two bytes to U+2028's three, so 800 KB of them is a 1.2 MB message,
// and a file of nothing else nearly 1.5 MiB. U+2028 is white space, so a
// message of nothing else is missing, as sb trims it.
func TestAnnouncementMessageLongestDecoded(t *testing.T) {
	for _, c := range []struct {
		before string
		code   string
	}{{"", announcementFieldMissing}, {"<b>", announcementMessageHTML}} {
		for _, escapes := range []int{400_000, (announcementsMaxBytes - 100) / 2} {
			text := "announcements:\n  - date: \"2027-01-10\"\n    title: \"T\"\n    message: \"" + c.before + strings.Repeat(`\L`, escapes) + "\"\n"
			if len(text) > announcementsMaxBytes {
				t.Fatalf("the file is %d bytes", len(text))
			}
			if ds := announcementFindings(t, text); len(ds) != 1 || ds[0].Code != c.code {
				t.Errorf("%q and %d escapes: %+v, want one %s", c.before, escapes, ds, c.code)
			}
		}
	}
}

// A Markdown check that can't answer fails the analysis instead of
// reporting a finding.
func TestAnnouncementMessageCheckerFailure(t *testing.T) {
	failure := errors.New("module trapped")
	previous := messageProblems
	messageProblems = func(context.Context, string) ([]messageProblem, error) { return nil, failure }
	t.Cleanup(func() { messageProblems = previous })
	s, parse := Parse(announcementsPath, []byte(announcementEntryText("")))
	if len(parse) != 0 {
		t.Fatal(parse)
	}
	p := &Project{Sources: map[string]*Source{announcementsPath: s}, Selected: map[string]bool{announcementsPath: true}}
	ds, err := AnalyzeChecked(p, Rules())
	if !errors.Is(err, failure) || !strings.HasPrefix(err.Error(), announcementsPath+": ") || ds != nil {
		t.Fatalf("diagnostics %+v, error %v; want no diagnostics and the checker's error", ds, err)
	}
	// The source-local checks the format verifier runs fail alike.
	ds, err = SourceLocalDiagnostics(t.Context(), s)
	if !errors.Is(err, failure) || ds != nil {
		t.Fatalf("source-local: diagnostics %+v, error %v; want no diagnostics and the checker's error", ds, err)
	}
}

// The analysis's context reaches the regex and Markdown checks, and once it
// is done nothing more is checked: the analysis gives the context's error
// and no findings. Each double cancels at its first call.
func TestAnnouncementChecksStopWithTheContext(t *testing.T) {
	type key struct{}
	var conditions strings.Builder
	var entries strings.Builder
	entries.WriteString("announcements:\n")
	for i := range 50 {
		fmt.Fprintf(&conditions, "{folder_match: \"/srv/a%d+\"}, ", i)
		fmt.Fprintf(&entries, "  - {date: \"2027-01-10\", title: \"T%d\", message: \"<b%d>\"}\n", i, i)
	}
	for _, c := range []struct {
		name, text string
		double     func(cancel func(), calls *int)
	}{
		{"patterns", announcementEntryText("    conditions: [" + conditions.String() + "]\n"), func(cancel func(), calls *int) {
			withPatternComponents(t, func(ctx context.Context, _ string) (patternComponent, error) {
				*calls++
				if ctx.Value(key{}) == nil {
					t.Error("the classifier was given another context")
				}
				cancel()
				return patternComponent{regex: true}, nil
			})
		}},
		{"messages", entries.String(), func(cancel func(), calls *int) {
			previous := messageProblems
			messageProblems = func(ctx context.Context, _ string) ([]messageProblem, error) {
				*calls++
				if ctx.Value(key{}) == nil {
					t.Error("the Markdown check was given another context")
				}
				cancel()
				return nil, nil
			}
			t.Cleanup(func() { messageProblems = previous })
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.WithValue(t.Context(), key{}, true))
			calls := 0
			c.double(cancel, &calls)
			s, parse := Parse(announcementsPath, []byte(c.text))
			if len(parse) != 0 {
				t.Fatal(parse)
			}
			p := &Project{Sources: map[string]*Source{announcementsPath: s}, Selected: map[string]bool{announcementsPath: true}}
			ds, err := AnalyzeContext(ctx, p, Rules())
			if !errors.Is(err, context.Canceled) || ds != nil || calls != 1 {
				t.Fatalf("diagnostics %+v, error %v, %d calls; want the context's error after one call", ds, err, calls)
			}
			ctx, cancel = context.WithCancel(context.WithValue(t.Context(), key{}, true))
			calls = 0
			c.double(cancel, &calls)
			ds, err = SourceLocalDiagnostics(ctx, s)
			if !errors.Is(err, context.Canceled) || ds != nil || calls != 1 {
				t.Fatalf("source-local: diagnostics %+v, error %v, %d calls; want the context's error after one call", ds, err, calls)
			}
			// A context done before the analysis checks nothing.
			calls = 0
			if ds, err := AnalyzeContext(ctx, p, Rules()); !errors.Is(err, context.Canceled) || ds != nil || calls != 0 {
				t.Fatalf("done before: diagnostics %+v, error %v, %d calls", ds, err, calls)
			}
		})
	}
}

func TestAnnouncementLiteralPatternFix(t *testing.T) {
	before := "# Announcements.\nannouncements:\n  - date: \"2027-01-10\"  # when\n    title: \"Example\"\n    message: \"Text.\"\n    conditions:\n      - folder_match: \"{appdata}/sonarr-uhd\"   # keep\n      - any:\n          - 'file_match': '/srv/a'\n          - {\"folder_match\": \"/srv/b\", }\n      - folder_match: \"/srv/sonarr.*\"\n      - not:\n          !!str file_match: \"/srv/c\"\n"
	after := "# Announcements.\nannouncements:\n  - date: \"2027-01-10\"  # when\n    title: \"Example\"\n    message: \"Text.\"\n    conditions:\n      - folder: \"{appdata}/sonarr-uhd\"   # keep\n      - any:\n          - 'file': '/srv/a'\n          - {\"folder\": \"/srv/b\", }\n      - folder_match: \"/srv/sonarr.*\"\n      - not:\n          !!str file_match: \"/srv/c\"\n"
	s, parse := Parse(announcementsPath, []byte(before))
	if len(parse) != 0 {
		t.Fatal(parse)
	}
	// Not a checkout: announcements-role, which reads role metadata, has its
	// own tests.
	p := &Project{Sources: map[string]*Source{announcementsPath: s}, Selected: map[string]bool{announcementsPath: true}}
	ds := Analyze(p, Rules())
	fixable := 0
	for _, d := range ds {
		if d.Code != announcementLiteralPattern {
			t.Fatalf("unexpected %s", d.Message)
		}
		if d.Fix != nil {
			fixable++
		}
	}
	if len(ds) != 4 || fixable != 3 {
		t.Fatalf("%d problems, %d fixable; want 4 and 3 (a tagged key stays manual): %+v", len(ds), fixable, ds)
	}
	changes, err := PlanFixes(p, ds)
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes=%d err=%v", len(changes), err)
	}
	if got := string(changes[0].After); got != after {
		t.Fatalf("fixed\n%s\nwant\n%s", got, after)
	}
	fixed, _ := Parse(announcementsPath, changes[0].After)
	again := &Project{Sources: map[string]*Source{announcementsPath: fixed}, Selected: map[string]bool{announcementsPath: true}}
	rest := Analyze(again, Rules())
	if len(rest) != 1 || rest[0].Fix != nil {
		t.Fatalf("after the fix: %+v, want only the tagged key, without a fix", rest)
	}
	if changes, _ := PlanFixes(again, rest); len(changes) != 0 {
		t.Fatal("the fix is not idempotent")
	}
}
