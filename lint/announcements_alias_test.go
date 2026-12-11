package lint

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// aliasLevels is a file whose entry's conditions copy, through aliases,
// three lists of n: n^3 leaves, 1+n(1+n(1+n)) conditions as sb counts its
// decoded tree. The leaf is written once.
func aliasLevels(n int, leaf string) string {
	repeat := func(item string) string { return strings.TrimSuffix(strings.Repeat(item+", ", n), ", ") }
	return "x1: &l1 [" + repeat(leaf) + "]\n" +
		"x2: &l2 [" + repeat("{any: *l1}") + "]\n" +
		"x3: &l3 [" + repeat("{any: *l2}") + "]\n" +
		announcementEntryText("    conditions: [{any: *l3}]\n")
}

// Each node is decoded once, however often aliases copy it: the count of
// conditions is computed, not walked, and a pattern is classified once.
func TestAnnouncementAliasedConditionsDecodeOnce(t *testing.T) {
	classified := 0
	withPatternComponents(t, func(_ context.Context, component string) (patternComponent, error) {
		classified++
		return patternComponent{regex: true}, nil
	})
	// Within sb's alias budget (yamlAliasBudget): 51,761 nodes copied.
	n := 20
	count := 1 + n*(1+n*(1+n))
	text := "x0: &leaf {folder_match: \"/a.b\"}\n" + aliasLevels(n, "*leaf")
	assertAnnouncement(t, text, announcementTooMany, fmt.Sprintf("conditions: has %d conditions; at most 32 [ANN-C007]", count), "[{any: *l3}]")
	if classified != 1 {
		t.Errorf("the pattern was classified %d times, want once", classified)
	}
}

// A count past what an int holds stays a count: it saturates.
func TestAnnouncementConditionsCountSaturates(t *testing.T) {
	if got := addCount(conditionsCountCap-1, 5); got != conditionsCountCap {
		t.Errorf("addCount saturated at %d, want %d", got, conditionsCountCap)
	}
	if got := addCount(2, 3); got != 5 {
		t.Errorf("addCount(2, 3) = %d", got)
	}
}

// A problem in a subtree that aliases copy is reported once, at its first
// place, within an entry and across entries.
func TestAnnouncementAliasedProblemsReportedOnce(t *testing.T) {
	text := "x: &bad {folder: \"rel\"}\n" +
		"announcements:\n" +
		"  - date: \"2027-01-10\"\n    title: \"One\"\n    message: \"Text.\"\n    conditions: &c [*bad, {not: *bad}, {any: [*bad]}]\n" +
		"  - date: \"2027-01-11\"\n    title: \"Two\"\n    message: \"Text.\"\n    conditions: *c\n" +
		"  - date: \"2027-01-12\"\n    title: \"Three\"\n    message: \"Text.\"\n    conditions: [{all: [*bad]}]\n"
	ds := announcementRuleFindings(t, text, announcementsConditionsRule)
	if len(ds) != 1 {
		t.Fatalf("%d problems, want one: %+v", len(ds), ds)
	}
	want := `entry 1 (2027-01-10, "One"): conditions[0].folder: ` + "`rel`" + ` isn't an absolute path or a placeholder [ANN-C020]`
	if ds[0].Message != want || text[ds[0].Span.Start:ds[0].Span.End] != `"rel"` {
		t.Errorf("got %q at %q, want %q", ds[0].Message, text[ds[0].Span.Start:ds[0].Span.End], want)
	}
}

// Too many conditions, from one list two entries share, is reported once;
// the second entry's conditions are still invalid, so nothing more is.
func TestAnnouncementAliasedConditionsTooManyOnce(t *testing.T) {
	text := "x: &many [" + strings.TrimSuffix(strings.Repeat(`{folder_match: "/srv/a"}, `, 33), ", ") + "]\n" +
		"announcements:\n" +
		"  - date: \"2027-01-10\"\n    title: \"One\"\n    message: \"Text.\"\n    conditions: *many\n" +
		"  - date: \"2027-01-11\"\n    title: \"Two\"\n    message: \"Text.\"\n    conditions: *many\n"
	ds := announcementRuleFindings(t, text, announcementsConditionsRule)
	if len(ds) != 1 || ds[0].Code != announcementTooMany || !strings.HasPrefix(ds[0].Message, "entry 1 ") {
		t.Fatalf("got %+v, want one ANN-C007 for entry 1", ds)
	}
}

// A literal pattern that aliases copy is one finding and one fix.
func TestAnnouncementAliasedLiteralPatternOnce(t *testing.T) {
	text := "x: &lit {folder_match: \"/srv/a\"}\n" + announcementEntryText("    conditions: [*lit, {not: *lit}]\n")
	s, parse := Parse(announcementsPath, []byte(text))
	if len(parse) != 0 {
		t.Fatal(parse)
	}
	p := &Project{Sources: map[string]*Source{announcementsPath: s}, Selected: map[string]bool{announcementsPath: true}}
	ds := Analyze(p, Rules())
	if len(ds) != 1 || ds[0].Code != announcementLiteralPattern || ds[0].Fix == nil {
		t.Fatalf("got %+v, want one fixable ANN-C040", ds)
	}
	changes, err := PlanFixes(p, ds)
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes=%d err=%v", len(changes), err)
	}
	if got, want := string(changes[0].After), strings.Replace(text, "folder_match", "folder", 1); got != want {
		t.Fatalf("fixed\n%s\nwant\n%s", got, want)
	}
}

// The fix provider reuses the analysis's conditions: one decode for the
// analysis and one for the verifier's own parse of the bytes, not three.
func TestAnnouncementLiteralPatternFixReusesTheAnalysis(t *testing.T) {
	classified := 0
	withPatternComponents(t, func(_ context.Context, component string) (patternComponent, error) {
		classified++
		return patternComponent{}, nil
	})
	s, parse := Parse(announcementsPath, []byte(announcementEntryText("    conditions: [{folder_match: \"/srv\"}]\n")))
	if len(parse) != 0 {
		t.Fatal(parse)
	}
	p := &Project{Sources: map[string]*Source{announcementsPath: s}, Selected: map[string]bool{announcementsPath: true}}
	ds := Analyze(p, Rules())
	if len(ds) != 1 || ds[0].Fix == nil {
		t.Fatalf("got %+v, want one fixable ANN-C040", ds)
	}
	if classified != 2 {
		t.Errorf("the pattern was classified %d times, want twice (the analysis, then the verifier's parse)", classified)
	}
}

// Entries an alias copies have their problems reported once, at the first
// entry; each copy still repeats the first's date and title. A message is
// checked once per text.
func TestAnnouncementAliasedEntriesReportedOnce(t *testing.T) {
	checked := 0
	previous := messageProblems
	messageProblems = func(ctx context.Context, message string) ([]messageProblem, error) {
		checked++
		return previous(ctx, message)
	}
	t.Cleanup(func() { messageProblems = previous })
	text := "x: &e {date: \"2027-01-10\", title: \"T\", message: \"<b> <i>\", required_file: \"/x\"}\n" +
		"announcements:\n  - *e\n  - *e\n  - *e\n" +
		"  - date: \"2027-01-11\"\n    title: \"Other\"\n    message: \"<b> <i>\"\n"
	var got []string
	for _, d := range announcementFindings(t, text) {
		got = append(got, d.Message)
	}
	want := []string{
		`entry 1 (2027-01-10, "T"): ` + "`message`" + ` has HTML, which sb shows as text: '<b>' [ANN-E020]`,
		`entry 1 (2027-01-10, "T"): ` + "`message`" + ` has HTML, which sb shows as text: '<i>' [ANN-E020]`,
		`entry 1 (2027-01-10, "T"): ` + "`required_file`" + ` is read only by sb-go; use ` + "`conditions`" + ` [ANN-E010]`,
		`entry 2 (2027-01-10, "T"): same date and title as entry 1 [ANN-E003]`,
		`entry 3 (2027-01-10, "T"): same date and title as entry 1 [ANN-E003]`,
		`entry 4 (2027-01-11, "Other"): ` + "`message`" + ` has HTML, which sb shows as text: '<b>' [ANN-E020]`,
		`entry 4 (2027-01-11, "Other"): ` + "`message`" + ` has HTML, which sb shows as text: '<i>' [ANN-E020]`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if checked != 1 {
		t.Errorf("the message's Markdown was checked %d times, want once", checked)
	}
}
