package lint

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// An entry's problems and its conditions' (Saltbox's schema/announcements.v1.md,
// "Fields", "Conditions" and "How check reports them").
const (
	announcementsEntryRule      = "announcements-entry"
	announcementsConditionsRule = "announcements-conditions"

	announcementFieldMissing        = "ANN-E001"
	announcementDateFormat          = "ANN-E002"
	announcementDuplicateEntry      = "ANN-E003"
	announcementUnknownKey          = "ANN-E004"
	announcementLegacyKey           = "ANN-E010"
	announcementMessageHTML         = "ANN-E020"
	announcementMessageLink         = "ANN-E021"
	announcementMigrationTagMissing = "ANN-E030"

	announcementNotAList            = "ANN-C001"
	announcementNotAMapping         = "ANN-C002"
	announcementKindCount           = "ANN-C003"
	announcementUnknownKind         = "ANN-C004"
	announcementEmpty               = "ANN-C005"
	announcementTooDeep             = "ANN-C006"
	announcementTooMany             = "ANN-C007"
	announcementNotAString          = "ANN-C010"
	announcementNotAbsolute         = "ANN-C020"
	announcementEmptyComponent      = "ANN-C021"
	announcementDotComponent        = "ANN-C022"
	announcementUnknownPlaceholder  = "ANN-C023"
	announcementMisplacedPlacholder = "ANN-C024"
	announcementRoleName            = "ANN-C025"
	announcementValueTooLong        = "ANN-C026"
	announcementComponentTooLong    = "ANN-C027"
	announcementLiteralPattern      = "ANN-C040"
	announcementVariableName        = "ANN-C060"

	announcementMaxDepth      = 4
	announcementMaxConditions = 32
	announcementMaxPath       = 4096
	announcementMaxName       = 255
	announcementKinds         = "folder, file, folder_match, file_match, role, variable, any, all and not"
)

var announcementEntryHints = map[string]string{
	announcementFieldMissing:        "Give every entry a date, a title and a message, each a quoted string.",
	announcementDateFormat:          "Write the date as a real calendar date in double quotes: date: \"2027-01-10\".",
	announcementDuplicateEntry:      "Give each entry its own date and title: the pair identifies the entry.",
	announcementUnknownKey:          "Use only the entry keys date, title, message, migration and conditions, and write each one out instead of merging (<<).",
	announcementLegacyKey:           "Remove required_folder and required_file and say the same with conditions: (folder or file).",
	announcementMessageHTML:         "Write the message in Markdown without HTML, which sb shows as text; put HTML meant as an example in a code span.",
	announcementMessageLink:         "Define each label the message references ([label]: https://example.com), or write the link inline: [text](https://example.com).",
	announcementMigrationTagMissing: "Name the tag the migration runs in migration.tag, bare (without sandbox-), or set required: false.",
	announcementNotAList:            "Write the conditions, and an any or all, as a list of conditions.",
	announcementNotAMapping:         "Write each condition as a mapping with exactly one kind: - folder: \"/srv/x\".",
	announcementKindCount:           "Give each condition exactly one kind; combine several with any or all.",
	announcementUnknownKind:         "Use one of the kinds " + announcementKinds + ".",
	announcementEmpty:               "Give the condition a value: a quoted path, pattern, role name or variable name, or at least one condition under any, all or not.",
	announcementTooDeep:             "Nest any, all and not at most four conditions deep.",
	announcementTooMany:             "Use at most 32 conditions in an entry, counting any, all and not with their members.",
	announcementNotAString:          "Write the value as a string in double quotes, so YAML 1.1 and 1.2 readers read it alike.",
	announcementNotAbsolute:         "Start the path with / or with {appdata} or {role:<name>} as its whole first component.",
	announcementEmptyComponent:      "Remove the empty component: no // and no trailing /.",
	announcementDotComponent:        "Write the path without . and .. components.",
	announcementUnknownPlaceholder:  "Use the placeholders {appdata} and {role:<name>}.",
	announcementMisplacedPlacholder: "Use a placeholder only as the whole first component.",
	announcementRoleName:            "Name the role as role metadata schema 1 does: a lower-case letter, then lower-case letters, digits and _.",
	announcementValueTooLong:        "Keep the path or pattern within 4,096 bytes.",
	announcementComponentTooLong:    "Keep each component within 255 bytes.",
	"ANN-C030":                      "Write the regex component in the syntax of Rust's regex crate, with Unicode off, or quote its metacharacters with \\.",
	"ANN-C031":                      "Simplify the regex component so it compiles within 64 KiB, for example with fewer or smaller repetitions.",
	"ANN-C032":                      "Nest the regex component's groups, classes and repetitions less deeply.",
	announcementLiteralPattern:      "Use folder for a folder_match, or file for a file_match, whose components have no metacharacters.",
	announcementVariableName:        "Name the variable as localhost.yml writes its key: an ASCII letter or _, then letters, digits, _ and -, at most 255 bytes.",
}

// announcementShown is text as a problem line shows it: control characters
// escaped, so a problem stays on one line.
func announcementShown(text string) string {
	var out strings.Builder
	for _, r := range text {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			quoted := strconv.QuoteRune(r)
			out.WriteString(quoted[1 : len(quoted)-1])
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

// label is the entry as a problem names it: entry 2 (2027-01-11, "Title").
func (e *announcementEntry) label() string {
	date, title := "no date", "no title"
	if e.date != "" {
		date = announcementShown(e.date)
	}
	if e.title != "" {
		title = `"` + announcementShown(e.title) + `"`
	}
	return fmt.Sprintf("entry %d (%s, %s)", e.number, date, title)
}

// key is the key node of an entry's field, when the entry has it.
func (f *announcementsFile) key(e *announcementEntry, name string) *Node {
	node := f.deref(e.node)
	if node == nil || node.Kind != "mapping" {
		return nil
	}
	for _, entry := range node.Entries {
		if k := f.deref(entry.Key); k != nil && yamlNodeKind(k) == "scalar" && k.Value == name {
			return entry.Key
		}
	}
	return nil
}

// where is the source a problem of a field points at: its value, else its
// key, else the entry.
func (f *announcementsFile) where(e *announcementEntry, name string) Span {
	if value := e.fields[name]; value != nil && value.Span.End > value.Span.Start {
		return value.Span
	}
	if key := f.key(e, name); key != nil {
		return key.Span
	}
	return f.entrySpan(e)
}

func (f *announcementsFile) entrySpan(e *announcementEntry) Span {
	if e.node != nil && e.node.Span.End > e.node.Span.Start {
		return e.node.Span
	}
	return sourceFirstSpan(f.source)
}

// longDate reports whether text is a date as YYYY-MM-DD that exists.
func longDate(text string) bool {
	if len(text) != 10 || text[4] != '-' || text[7] != '-' {
		return false
	}
	for i, c := range []byte(text) {
		if i != 4 && i != 7 && (c < '0' || c > '9') {
			return false
		}
	}
	year, _ := strconv.Atoi(text[:4])
	month, _ := strconv.Atoi(text[5:7])
	day, _ := strconv.Atoi(text[8:])
	return year > 0 && realDate(year, month, day)
}

func checkAnnouncementEntries(p *Project, s *Source) []Diagnostic {
	f := projectAnnouncements(p, s)
	if f == nil || !f.loaded {
		return nil
	}
	var ds []Diagnostic
	add := func(e *announcementEntry, code, place, text string, span Span, related ...RelatedLocation) *Diagnostic {
		ds = append(ds, announcementDiagnostic(s, announcementsEntryRule, announcementProblem{code: code, place: place, text: text, expected: announcementEntryHints[code], span: span, related: related}, e))
		return &ds[len(ds)-1]
	}
	// An entry, or a message, that an alias copies has its problems reported
	// once, at its first place.
	checked := map[*Node]bool{}
	first := func(n *Node) bool {
		n = f.deref(n)
		if n == nil {
			return true
		}
		if checked[n] {
			return false
		}
		checked[n] = true
		return true
	}
	seen := map[[2]string]*announcementEntry{}
	for _, e := range f.entries {
		if first(e.node) {
			f.checkEntry(e, add, first)
		}
		if e.date != "" || e.title != "" {
			identity := [2]string{e.date, e.title}
			if first := seen[identity]; first != nil {
				add(e, announcementDuplicateEntry, "", fmt.Sprintf("same date and title as entry %d", first.number), f.entrySpan(e), RelatedLocation{Path: s.Path, Span: f.entrySpan(first), Message: "the first entry with this date and title"})
			} else {
				seen[identity] = e
			}
		}
	}
	return numberContractPlaces(ds)
}

// checkEntry reports an entry's own problems, all but a repeated date and
// title. first reports whether a node is met for the first time.
func (f *announcementsFile) checkEntry(e *announcementEntry, add func(e *announcementEntry, code, place, text string, span Span, related ...RelatedLocation) *Diagnostic, first func(*Node) bool) {
	for _, field := range []struct{ name, value string }{{"date", e.date}, {"title", e.title}, {"message", e.message}} {
		if strings.TrimSpace(field.value) == "" {
			add(e, announcementFieldMissing, field.name, "`"+field.name+"` is missing", f.where(e, field.name))
		}
	}
	if e.date != "" && !longDate(e.date) {
		add(e, announcementDateFormat, "date", "`date` '"+announcementShown(e.date)+"' isn't a date as YYYY-MM-DD", f.where(e, "date"))
	}
	for _, field := range []struct{ name, value string }{{"required_folder", e.requiredFolder}, {"required_file", e.requiredFile}} {
		if field.value != "" {
			add(e, announcementLegacyKey, field.name, "`"+field.name+"` is read only by sb-go; use `conditions`", f.key(e, field.name).Span)
		}
	}
	for _, key := range e.unknown {
		text := "merge keys (`<<`) aren't supported in announcements files"
		if k := f.deref(key); yamlNodeKind(k) != "scalar" || !announcementMergeKey(k) {
			name := f.kindName(key)
			if yamlNodeKind(k) == "scalar" {
				name = k.Value
			}
			text = "`" + announcementShown(name) + "` isn't an entry key; the keys are date, title, message, migration and conditions"
		}
		add(e, announcementUnknownKey, "key "+strconv.Itoa(slices.Index(e.unknown, key)), text, key.Span)
	}
	if e.message != "" && f.live() && first(e.fields["message"]) {
		problems, err := f.messageProblems(e.message)
		if err != nil {
			// Not a finding: the analysis fails (announcementsFile.failure).
			f.failure = err
		}
		// sb reports every problem, in its order, two alike included.
		for i, problem := range problems {
			add(e, problem.code, "message", announcementShown(problem.text), f.where(e, "message")).sequence = i + 1
		}
	}
	if e.migrationRequired && strings.TrimSpace(e.migrationTag) == "" {
		span := f.where(e, "migration")
		if required := f.get(e.migration, "required"); required != nil {
			span = required.Span
		}
		add(e, announcementMigrationTagMissing, "migration", "`migration.required` is true and `migration.tag` is empty", span)
	}
}

// messageResult is what the Markdown check found in a message's text.
type messageResult struct {
	problems []messageProblem
	err      error
}

// messageProblems checks a message's Markdown once per text: messages that
// say the same are read once.
func (f *announcementsFile) messageProblems(message string) ([]messageProblem, error) {
	if found, ok := f.messages[message]; ok {
		return found.problems, found.err
	}
	problems, err := messageProblems(f.ctx, message)
	if f.messages == nil {
		f.messages = map[string]messageResult{}
	}
	f.messages[message] = messageResult{problems, err}
	return problems, err
}
