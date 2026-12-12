package lint

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Saltbox and Sandbox keep their announcements in announcements.yml at the
// root of their repository (Saltbox's schema/announcements.v1.md). Every
// problem carries the contract's stable code, which also ends its message.
const (
	announcementsPath     = "announcements.yml"
	announcementsMaxBytes = 1 << 20

	announcementYAMLSyntax         = "ANN-F001"
	announcementDuplicateKey       = "ANN-F002"
	announcementRootNotMapping     = "ANN-F003"
	announcementFieldType          = "ANN-F004"
	announcementUnreadable         = "ANN-F005"
	announcementSchemaUnsupported  = "ANN-F010"
	announcementSchemaNotANumber   = "ANN-F011"
	announcementsFileRule          = "announcements-file"
	announcementsSupportedSchema   = 1
	announcementsSchemaDescription = "Saltbox's schema/announcements.v1.md"
)

// announcementFileHints name the fix for each file problem.
var announcementFileHints = map[string]string{
	announcementYAMLSyntax:        "Write YAML that Ansible's loader reads: quote values, and use only the YAML types' tags, !unsafe and !vault.",
	announcementDuplicateKey:      "Keep one of the repeated keys; a mapping names each key once.",
	announcementRootNotMapping:    "Write the file as a mapping with announcements: (and schema: 1) at the top level.",
	announcementFieldType:         "Give the field the type " + announcementsSchemaDescription + " describes, and quote text so Ansible's loader keeps it text.",
	announcementUnreadable:        "Save the file as UTF-8 text of at most 1 MiB.",
	announcementSchemaUnsupported: "Write schema: 1, the contract version this checker supports, or leave schema: out.",
	announcementSchemaNotANumber:  "Write the contract version as the plain integer 1: schema: 1.",
}

// announcementProblem is one problem with its code and its text, which starts
// with its place where it has one; the rule adds the entry's label.
type announcementProblem struct {
	code, text, expected string
	// place is where in its entry an entry's problem is, such as
	// conditions[0].folder or message; "" for the entry itself.
	place   string
	span    Span
	related []RelatedLocation
}

// announcementsFile is an announcements file as the loader reads it.
// Problems of the file are the loader's: once any of them but the version's
// is found, the entries are not read.
type announcementsFile struct {
	source   *Source
	problems []announcementProblem
	// loaded is true when the loader read the file; entries are then checked.
	loaded bool
	// version is the problem of a schema: this checker doesn't support; the
	// entries' conditions are then not read as version 1.
	version *announcementProblem
	root    *Node
	entries []*announcementEntry
	anchors map[*Node]*Node
	// conditions are the entries' conditions, read once (projectConditions).
	conditions []announcementConditions
	// messages are the Markdown checks' results, by message text.
	messages map[string]messageResult
	// failure is why a pattern component or a message wasn't checked, or
	// the analysis's context ending: a failure of the linter, which fails
	// the analysis (AnalyzeChecked).
	failure error
	// ctx is the analysis's context: the checks stop when it is done.
	ctx context.Context
}

// live reports whether the file's checks go on: no check has failed, and
// the analysis's context isn't done (which is then the failure).
func (f *announcementsFile) live() bool {
	if f.failure == nil {
		f.failure = f.ctx.Err()
	}
	return f.failure == nil
}

// announcementEntry is one entry as sb-go's Announcement type holds it: each
// text field the scalar's text as written, empty when absent or null.
type announcementEntry struct {
	number                       int
	node                         *Node
	date, title, message         string
	requiredFolder, requiredFile string
	migrationRequired            bool
	migrationTag                 string
	fields                       map[string]*Node
	migration                    *Node
	conditions                   *Node
	unknown                      []*Node
	// twin counts the entries before this one with its date and title.
	twin int
}

// announcementEntryKeys are an entry's keys: the contract's fields and the
// legacy keys reported on their own.
var announcementEntryKeys = []string{"date", "title", "message", "migration", "conditions", "required_folder", "required_file"}

func announcementsSource(s *Source) bool {
	return s != nil && s.Kind == Announcements && s.ExclusionReason == "" && len(s.parseDiagnostics) == 0
}

// projectAnnouncements returns the loaded view of an announcements source,
// derived once per analysis.
func projectAnnouncements(p *Project, s *Source) *announcementsFile {
	if !announcementsSource(s) {
		return nil
	}
	if p != nil && p.analysis != nil {
		if file, ok := p.analysis.announcements[s]; ok {
			return file
		}
	}
	file := loadAnnouncements(s)
	file.ctx = context.Background()
	if p != nil && p.analysis != nil {
		file.ctx = p.analysis.context()
		if p.analysis.announcements == nil {
			p.analysis.announcements = map[*Source]*announcementsFile{}
		}
		p.analysis.announcements[s] = file
	}
	return file
}

func (f *announcementsFile) fileProblem(code, text string, n *Node, related ...RelatedLocation) {
	span := Span{}
	if n != nil {
		span = n.Span
	}
	f.problems = append(f.problems, announcementProblem{code: code, text: text, expected: announcementFileHints[code], span: span, related: related})
}

// loadAnnouncements reads a parsed file as the loader would: what it refuses
// to construct, duplicate keys, the root's kind, then each field's type.
func loadAnnouncements(s *Source) *announcementsFile {
	f := &announcementsFile{source: s}
	if len(s.Documents) == 0 {
		f.loaded = true
		return f
	}
	root := s.Documents[0]
	anchors, selfAlias, refusal := yamlConstructRefusal(root)
	f.anchors = anchors
	// The parse's pre-scan (yamlTooDeepOffset) found no nesting past sb's
	// limits; the parsed tree is counted too. sb refuses it before anything
	// the constructor refuses.
	if at, message := yamlTreeTooDeep(root, anchors, s.Data, yamlMaxDepth, yamlMaxFlowLevel); at != nil {
		hint := yamlTooDeepHint
		if message == yamlCollectionKeyMessage {
			hint = yamlCollectionKeyHint
		}
		f.problems = append(f.problems, announcementProblem{code: announcementYAMLSyntax, text: message, expected: hint, span: Span{at.Span.Start, at.Span.Start + 1}})
		return f
	}
	if refusal != nil {
		f.fileProblem(refusal.code, refusal.message, refusal.node)
		return f
	}
	// sb refuses the file for its first alias inside its own anchor, after
	// its pre-pass and before its loader (decision D35).
	if selfAlias != nil {
		f.problems = append(f.problems, announcementProblem{code: announcementYAMLSyntax, text: yamlSelfAliasMessage, expected: yamlSelfAliasHint, span: selfAlias.Span})
		return f
	}
	f.duplicateKeys(root)
	if len(f.problems) > 0 {
		return f
	}
	// sb's loader reports what its aliases copy after the duplicate keys.
	if at := yamlAliasBudget(root, anchors, yamlAliasLimit); at != nil {
		f.problems = append(f.problems, announcementProblem{code: announcementYAMLSyntax, text: yamlAliasBudgetMessage, expected: yamlAliasBudgetHint, span: at.Span})
		return f
	}
	if root.Kind == "alias" {
		root = f.deref(root)
	}
	switch {
	case f.null(root):
		f.loaded = true
		return f
	case root.Kind != "mapping":
		f.fileProblem(announcementRootNotMapping, "the file must be a mapping of keys, not "+f.kindName(root), root)
		return f
	}
	f.root = root
	f.version = f.schemaVersion(f.get(root, "schema"))
	f.decodeEntries(f.get(root, "announcements"))
	if len(f.problems) > 0 {
		f.version = nil
		return f
	}
	f.loaded = true
	return f
}

func (f *announcementsFile) deref(n *Node) *Node {
	if n != nil && n.Kind == "alias" {
		return f.anchors[n]
	}
	return n
}

// get returns the value of key in a mapping, keys matched by their text.
func (f *announcementsFile) get(n *Node, key string) *Node {
	n = f.deref(n)
	if n == nil || n.Kind != "mapping" {
		return nil
	}
	for _, entry := range n.Entries {
		if k := f.deref(entry.Key); k != nil && yamlNodeKind(k) == "scalar" && k.Value == key {
			return entry.Value
		}
	}
	return nil
}

// null reports whether a node is a null scalar as YAML 1.1 reads it.
func (f *announcementsFile) null(n *Node) bool {
	n = f.deref(n)
	if n == nil || yamlNodeKind(n) != "scalar" {
		return false
	}
	kind, _ := yaml11Value(n)
	return kind == "null"
}

func (f *announcementsFile) kindName(n *Node) string {
	switch f.deref(n).Kind {
	case "mapping":
		return "a mapping"
	case "sequence":
		return "a sequence"
	}
	return "a scalar"
}

// duplicateKeys reports every key repeated in a mapping, by its text whatever
// its quoting, an alias by its anchor, with the first one as related. The
// path to each key is kept as a stack of segments and joined only for a
// duplicate, so a deep file costs its depth, not its depth squared.
func (f *announcementsFile) duplicateKeys(root *Node) {
	var segments []string
	var walk func(n *Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		switch n.Kind {
		case "mapping":
			seen := map[string]*Node{}
			for _, entry := range n.Entries {
				label, identity := "<key>", "collection:"+entry.Key.Kind
				switch {
				case entry.Key.Kind == "alias":
					label, identity = "<alias>", "alias:"+entry.Key.Value
				case yamlNodeKind(entry.Key) == "scalar":
					label, identity = entry.Key.Value, "text:"+entry.Key.Value
				}
				if label == "" {
					label = `""`
				}
				if len(segments) > 0 {
					label = "." + label
				}
				segments = append(segments, label)
				if first, repeated := seen[identity]; repeated {
					f.fileProblem(announcementDuplicateKey, strings.Join(segments, "")+": duplicate key", entry.Key, RelatedLocation{Path: f.source.Path, Span: first.Span, Message: "the key is first here"})
				} else {
					seen[identity] = entry.Key
				}
				walk(entry.Value)
				segments = segments[:len(segments)-1]
			}
		case "sequence":
			for i, item := range n.Items {
				segments = append(segments, "["+strconv.Itoa(i)+"]")
				walk(item)
				segments = segments[:len(segments)-1]
			}
		}
	}
	walk(root)
}

// schemaVersion checks schema:, typed as sb types it: as yaml.v3 does, not as
// the loader's YAML 1.1 (the contract's "Versions"). The two differ only on
// forms a file has no reason to use: 0o1 is the integer 1 and 1:00 a string.
// A missing or null schema: is version 1.
func (f *announcementsFile) schemaVersion(n *Node) *announcementProblem {
	n = f.deref(n)
	if n == nil {
		return nil
	}
	problem := func(code, text string) *announcementProblem {
		return &announcementProblem{code: code, text: text, expected: announcementFileHints[code], span: n.Span}
	}
	if yamlNodeKind(n) != "scalar" {
		return problem(announcementSchemaNotANumber, "the file's `schema:` is "+f.kindName(n)+", not a version number")
	}
	switch kind, version := yamlV3Number(n); kind {
	case yamlV3Null:
		return nil
	case yamlV3Int:
		if version.IsInt64() && version.Int64() == announcementsSupportedSchema {
			return nil
		}
		return problem(announcementSchemaUnsupported, "the file's `schema: "+n.Value+"` isn't a version this checker supports")
	}
	return problem(announcementSchemaNotANumber, "the file's `schema:` '"+n.Value+"' isn't a version number")
}

// decodeEntries reads announcements: as sb-go's yaml.v3 decode does: every
// field of the wrong type is a problem of the file.
func (f *announcementsFile) decodeEntries(n *Node) {
	const path = "announcements"
	if n == nil || f.null(n) {
		return
	}
	list := f.deref(n)
	if list.Kind != "sequence" {
		f.fileProblem(announcementFieldType, path+": must be a sequence, not "+f.kindName(n), n)
		return
	}
	twins := map[[2]string]int{}
	for i, item := range list.Items {
		e := f.decodeEntry(item, fmt.Sprintf("%s[%d]", path, i), i+1)
		e.twin = twins[[2]string{e.date, e.title}]
		twins[[2]string{e.date, e.title}]++
		f.entries = append(f.entries, e)
	}
}

func (f *announcementsFile) decodeEntry(n *Node, path string, number int) *announcementEntry {
	entry := &announcementEntry{number: number, node: n, fields: map[string]*Node{}}
	if f.null(n) {
		return entry
	}
	node := f.deref(n)
	if node.Kind != "mapping" {
		f.fileProblem(announcementFieldType, path+": must be a mapping, not "+f.kindName(n), n)
		return entry
	}
	for _, key := range announcementEntryKeys {
		if value := f.get(node, key); value != nil {
			entry.fields[key] = value
		}
	}
	text := func(key string) string { return f.text(entry.fields[key], path+"."+key) }
	entry.date, entry.title, entry.message = text("date"), text("title"), text("message")
	entry.requiredFolder, entry.requiredFile = text("required_folder"), text("required_file")
	if migration := entry.fields["migration"]; migration != nil && !f.null(migration) {
		entry.migration = migration
		if f.deref(migration).Kind != "mapping" {
			f.fileProblem(announcementFieldType, path+".migration: must be a mapping, not "+f.kindName(migration), migration)
		} else {
			entry.migrationRequired = f.required(f.get(migration, "required"), path+".migration.required")
			entry.migrationTag = f.text(f.get(migration, "tag"), path+".migration.tag")
		}
	}
	entry.conditions = entry.fields["conditions"]
	seen := map[string]bool{}
	for _, field := range node.Entries {
		key := f.deref(field.Key)
		identity := ""
		switch {
		case key != nil && yamlNodeKind(key) == "scalar" && announcementMergeKey(key):
			identity = "<<merge"
		case key != nil && yamlNodeKind(key) == "scalar":
			identity = key.Value
			if slices.Contains(announcementEntryKeys, identity) {
				continue
			}
		default:
			identity = "<" + f.kindName(field.Key) + ">"
		}
		if !seen[identity] {
			seen[identity] = true
			entry.unknown = append(entry.unknown, field.Key)
		}
	}
	return entry
}

// announcementMergeKey is a << key YAML 1.1 resolves as a merge key: plain and
// untagged, or tagged !.
func announcementMergeKey(key *Node) bool {
	return key.Value == "<<" && (key.Tag == "" && key.Style == "plain" || key.Tag == "!")
}

// text is a string field: the scalar's text as written, empty when null.
func (f *announcementsFile) text(n *Node, path string) string {
	if n == nil || f.null(n) {
		return ""
	}
	value := f.deref(n)
	if yamlNodeKind(value) != "scalar" {
		f.fileProblem(announcementFieldType, path+": must be a string, not "+f.kindName(n), n)
		return ""
	}
	return value.Value
}

// required is migration.required: a bool, or one of YAML 1.1's yes and no
// words, as yaml.v3 decodes a typed bool; false when null.
func (f *announcementsFile) required(n *Node, path string) bool {
	if n == nil || f.null(n) {
		return false
	}
	value := f.deref(n)
	if yamlNodeKind(value) != "scalar" {
		f.fileProblem(announcementFieldType, path+": must be a bool, not "+f.kindName(n), n)
		return false
	}
	text := value.Value
	plainBool := (value.Tag == "" && value.Style == "plain") || yamlTag(value) == yamlCoreTag+"bool"
	switch {
	case plainBool && (text == "true" || text == "True" || text == "TRUE"):
		return true
	case plainBool && (text == "false" || text == "False" || text == "FALSE"):
		return false
	}
	switch text {
	case "y", "Y", "yes", "Yes", "YES", "on", "On", "ON":
		return true
	case "n", "N", "no", "No", "NO", "off", "Off", "OFF":
		return false
	}
	f.fileProblem(announcementFieldType, path+": `"+text+"` must be a bool", n)
	return false
}

// announcementDiagnostic renders a problem as sb's check prints it: the
// entry's label, the problem's text, then its code.
func announcementDiagnostic(s *Source, rule string, problem announcementProblem, e *announcementEntry) Diagnostic {
	message := problem.text + " [" + problem.code + "]"
	d := Diagnostic{Path: s.Path, RuleID: rule, Severity: "error", Code: problem.code, Expected: problem.expected, Span: problem.span, Related: problem.related}
	if e != nil {
		message = e.label() + ": " + message
		d.contract = &contractPlace{date: e.date, title: e.title, twin: e.twin, place: problem.place}
	}
	d.Message = message
	return d
}

// numberContractPlaces numbers, in the rule's order, the findings that share
// a code and a contract place, so that each has an identity of its own.
func numberContractPlaces(ds []Diagnostic) []Diagnostic {
	seen := map[string]int{}
	for i := range ds {
		if place := ds[i].contract; place != nil {
			key := ds[i].Code + "\x00" + place.date + "\x00" + place.title + "\x00" + strconv.Itoa(place.twin) + "\x00" + place.place
			place.occurrence = seen[key]
			seen[key]++
		}
	}
	return ds
}

// announcementParseDiagnostic is a problem found before the file parses.
func announcementParseDiagnostic(s *Source, code, text string, span Span) Diagnostic {
	return announcementDiagnostic(s, announcementsFileRule, announcementProblem{code: code, text: text, expected: announcementFileHints[code], span: span}, nil)
}

func checkAnnouncementsFile(p *Project, s *Source) []Diagnostic {
	f := projectAnnouncements(p, s)
	if f == nil {
		return nil
	}
	var ds []Diagnostic
	for _, problem := range f.problems {
		if problem.span == (Span{}) {
			problem.span = sourceFirstSpan(s)
		}
		ds = append(ds, announcementDiagnostic(s, announcementsFileRule, problem, nil))
	}
	if f.version != nil {
		ds = append(ds, announcementDiagnostic(s, announcementsFileRule, *f.version, nil))
	}
	return ds
}
