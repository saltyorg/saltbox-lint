package lint

import (
	"fmt"
	"regexp"
	"strings"
)

// roleNamePattern is a role's name as role metadata schema 1 names roles.
var roleNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// patternComponent is what a pattern component is (the spec's "Patterns"):
// plain, joined to the path as it is, or a regex; code and reason say why a
// regex doesn't compile (ANN-C030 to ANN-C032).
type patternComponent struct {
	regex        bool
	code, reason string
}

// patternClassifier classifies one pattern component as regex-syntax 0.8
// and regex 1 read it, with Unicode off. An error means it couldn't answer,
// never that the component is invalid.
type patternClassifier func(component string) (patternComponent, error)

// patternComponents classifies the components of folder_match and
// file_match patterns: sb's own code, through internal/annregex. Tests swap
// it for a double.
var patternComponents patternClassifier = regexComponents.classify

// announcementCondition is one decoded condition at its place in the entry.
type announcementCondition struct {
	kind  string
	place string
	key   *Node
	value *Node
	text  string
	role  string
	// literal is true for a folder_match or file_match whose components are
	// all plain.
	literal bool
	members []*announcementCondition
}

// count is the condition and every one inside it.
func (c *announcementCondition) count() int {
	n := 1
	for _, member := range c.members {
		n += member.count()
	}
	return n
}

// announcementConditions are an entry's conditions as read: every problem,
// the first of each value, and the conditions when there is none.
type announcementConditions struct {
	present  bool
	node     *Node
	list     []*announcementCondition
	problems []announcementProblem
}

type conditionsDecoder struct {
	f        *announcementsFile
	classify patternClassifier
	problems []announcementProblem
}

func (d *conditionsDecoder) problem(code, place, text string, n *Node) {
	span := Span{}
	if n != nil {
		span = n.Span
	}
	d.problems = append(d.problems, announcementProblem{code: code, text: place + ": " + text, expected: announcementEntryHints[code], span: span})
}

// decodeConditions reads an entry's conditions as sb does, but past a
// problem: each value's first problem is reported, and a condition with
// one is not looked into further.
func decodeConditions(f *announcementsFile, e *announcementEntry, classify patternClassifier) announcementConditions {
	result := announcementConditions{node: e.conditions}
	if e.conditions == nil || f.null(e.conditions) {
		return result
	}
	result.present = true
	d := &conditionsDecoder{f: f, classify: classify}
	list, ok := d.list(e.conditions, "conditions", 0)
	if ok {
		count := 0
		for _, c := range list {
			count += c.count()
		}
		if count > announcementMaxConditions {
			d.problem(announcementTooMany, "conditions", fmt.Sprintf("has %d conditions; at most %d", count, announcementMaxConditions), e.conditions)
		}
	}
	result.problems = d.problems
	if len(d.problems) == 0 {
		result.list = list
	}
	return result
}

// list is a list of conditions at place, whose members are at depth+1.
func (d *conditionsDecoder) list(n *Node, place string, depth int) ([]*announcementCondition, bool) {
	node := d.f.deref(n)
	if node.Kind != "sequence" {
		d.problem(announcementNotAList, place, "must be a list, not "+d.f.kindName(n), n)
		return nil, false
	}
	var list []*announcementCondition
	ok := true
	for i, item := range node.Items {
		c, fine := d.condition(item, fmt.Sprintf("%s[%d]", place, i), depth+1)
		ok = ok && fine
		list = append(list, c)
	}
	return list, ok
}

// condition is one condition at place and depth: a mapping with one kind.
func (d *conditionsDecoder) condition(n *Node, place string, depth int) (*announcementCondition, bool) {
	if depth > announcementMaxDepth {
		d.problem(announcementTooDeep, place, fmt.Sprintf("nested deeper than %d", announcementMaxDepth), n)
		return nil, false
	}
	node := d.f.deref(n)
	if node.Kind != "mapping" {
		d.problem(announcementNotAMapping, place, "must be a mapping with one kind, not "+d.f.kindName(n), n)
		return nil, false
	}
	if len(node.Entries) != 1 {
		text := "has no kind; a condition has exactly one"
		if len(node.Entries) > 1 {
			var keys []string
			for _, entry := range node.Entries {
				keys = append(keys, d.keyText(entry.Key))
			}
			text = fmt.Sprintf("has %d kinds (%s); a condition has exactly one", len(keys), strings.Join(keys, ", "))
		}
		d.problem(announcementKindCount, place, text, n)
		return nil, false
	}
	key, value := node.Entries[0].Key, node.Entries[0].Value
	kind := d.keyText(key)
	here := place + "." + kind
	c := &announcementCondition{kind: kind, place: here, key: key, value: value}
	switch kind {
	case "folder", "file", "folder_match", "file_match", "role":
		if value == nil || d.f.null(value) {
			d.problem(announcementEmpty, here, "is empty", d.at(value, key))
			return c, false
		}
	}
	switch kind {
	case "folder", "file", "folder_match", "file_match":
		spec, ok := d.pathSpec(value, here, kind == "folder_match" || kind == "file_match")
		c.text, c.role, c.literal = spec.text, spec.role, spec.literal
		return c, ok
	case "role":
		text, ok := d.string(value, here)
		if ok && !roleNamePattern.MatchString(text) {
			d.problem(announcementRoleName, here, "`"+announcementShown(text)+"` isn't a role name (a lower-case letter, then lower-case letters, digits and _)", value)
			ok = false
		}
		c.role = text
		return c, ok
	case "any", "all":
		if value == nil || d.f.null(value) {
			d.problem(announcementEmpty, here, "is empty", d.at(value, key))
			return c, false
		}
		members, ok := d.list(value, here, depth)
		if ok && len(members) == 0 {
			d.problem(announcementEmpty, here, "is empty", value)
			return c, false
		}
		c.members = members
		return c, ok
	case "not":
		if value == nil || d.f.null(value) {
			d.problem(announcementEmpty, here, "is empty", d.at(value, key))
			return c, false
		}
		inner, ok := d.condition(value, here, depth+1)
		c.members = []*announcementCondition{inner}
		return c, ok
	}
	d.problem(announcementUnknownKind, place, "unknown kind `"+announcementShown(kind)+"`; the kinds are "+announcementKinds, key)
	return nil, false
}

// at is a value's node, or its key when the value is empty.
func (d *conditionsDecoder) at(value, key *Node) *Node {
	if value != nil && value.Span.End > value.Span.Start {
		return value
	}
	return key
}

// keyText is a key as a condition names it; a collection by its kind.
func (d *conditionsDecoder) keyText(n *Node) string {
	if key := d.f.deref(n); key != nil && yamlNodeKind(key) == "scalar" {
		return key.Value
	}
	return d.f.kindName(n)
}

// string is a condition's value as a string: quoted, tagged as one, or plain
// and read by YAML 1.1 as a string.
func (d *conditionsDecoder) string(n *Node, place string) (string, bool) {
	if n == nil || d.f.null(n) {
		d.problem(announcementEmpty, place, "is empty", n)
		return "", false
	}
	value := d.f.deref(n)
	if yamlNodeKind(value) != "scalar" {
		d.problem(announcementNotAString, place, "must be a string, not "+d.f.kindName(n), n)
		return "", false
	}
	kind, text := yaml11Value(value)
	switch {
	case kind != "str":
		d.problem(announcementNotAString, place, "`"+announcementShown(value.Value)+"` must be a string", n)
		return "", false
	case text == "":
		d.problem(announcementEmpty, place, "is empty", n)
		return "", false
	}
	return text, true
}

// announcementPlaceholder is the inside of a component written as a
// placeholder, {word} or {word:...}, the word lower-case letters and _.
func announcementPlaceholder(component string) (string, bool) {
	if len(component) < 2 || component[0] != '{' || component[len(component)-1] != '}' {
		return "", false
	}
	inner := component[1 : len(component)-1]
	word, _, _ := strings.Cut(inner, ":")
	if word == "" {
		return "", false
	}
	for _, b := range []byte(word) {
		if (b < 'a' || b > 'z') && b != '_' {
			return "", false
		}
	}
	return inner, true
}

// holdsPlaceholder reports whether a placeholder appears anywhere in a
// component.
func holdsPlaceholder(component string) bool {
	for start := range len(component) {
		if component[start] != '{' {
			continue
		}
		if end := strings.IndexByte(component[start:], '}'); end >= 0 {
			if _, ok := announcementPlaceholder(component[start : start+end+1]); ok {
				return true
			}
		}
	}
	return false
}

// announcementPathSpec is a path or pattern as written, the role its
// {role:<name>} placeholder names, and for a pattern whether its components
// are all plain.
type announcementPathSpec struct {
	text, role string
	literal    bool
}

// pathSpec checks a path or pattern in the spec's order.
func (d *conditionsDecoder) pathSpec(n *Node, place string, pattern bool) (announcementPathSpec, bool) {
	text, ok := d.string(n, place)
	spec := announcementPathSpec{text: text}
	if !ok {
		return spec, false
	}
	fail := func(code, message string) (announcementPathSpec, bool) {
		d.problem(code, place, message, n)
		return spec, false
	}
	if len(text) > announcementMaxPath {
		return fail(announcementValueTooLong, fmt.Sprintf("the value is longer than %d bytes", announcementMaxPath))
	}
	rest, hasRest := "", false
	if after, absolute := strings.CutPrefix(text, "/"); absolute {
		rest, hasRest = after, true
	} else {
		first, after, found := strings.Cut(text, "/")
		rest, hasRest = after, found
		inner, placeholder := announcementPlaceholder(first)
		if !placeholder {
			return fail(announcementNotAbsolute, "`"+announcementShown(text)+"` isn't an absolute path or a placeholder")
		}
		name, role := strings.CutPrefix(inner, "role:")
		switch {
		case inner == "appdata":
		case role && !roleNamePattern.MatchString(name):
			return fail(announcementRoleName, "`"+announcementShown(name)+"` isn't a role name (a lower-case letter, then lower-case letters, digits and _)")
		case !role:
			return fail(announcementUnknownPlaceholder, "`"+announcementShown(first)+"` isn't a placeholder; they are {appdata} and {role:<name>}")
		default:
			spec.role = name
		}
	}
	var components []string
	if hasRest {
		components = strings.Split(rest, "/")
	}
	for _, component := range components {
		switch {
		case component == "":
			return fail(announcementEmptyComponent, "`"+announcementShown(text)+"` has an empty component")
		case component == "." || component == "..":
			return fail(announcementDotComponent, "`"+announcementShown(text)+"` has a `"+component+"` component")
		case len(component) > announcementMaxName:
			return fail(announcementComponentTooLong, "`"+announcementShown(text)+fmt.Sprintf("` has a component longer than %d bytes", announcementMaxName))
		case holdsPlaceholder(component):
			return fail(announcementMisplacedPlacholder, "`"+announcementShown(text)+"` has a placeholder that isn't its whole first component")
		}
	}
	if !pattern || d.f.failure != nil {
		return spec, true
	}
	literal := true
	for _, component := range components {
		kind, err := d.classify(component)
		if err != nil {
			// Not a finding: the analysis fails (announcementsFile.failure),
			// and no fix is offered for the pattern.
			d.f.failure = err
			return spec, true
		}
		if kind.code != "" {
			return fail(kind.code, "`"+announcementShown(text)+"` component `"+announcementShown(component)+"` doesn't compile: "+regexReason(kind.reason))
		}
		literal = literal && !kind.regex
	}
	spec.literal = literal
	return spec, true
}

// regexReason is a regex problem's reason on one line, in sb's words. sb's
// reason is one line except for a component that parses but whose printed
// form doesn't compile, such as (?u)\w: there it is regex's error, which
// quotes the printed form (thousands of bytes for a Unicode class) between
// its first line and its last, "error: <kind>". That quote is regex's
// translation, not what the file says, so only the two lines are kept:
// "regex parse error: Unicode not allowed here".
func regexReason(reason string) string {
	lines := strings.Split(strings.TrimRight(reason, "\n"), "\n")
	if len(lines) == 1 {
		return reason
	}
	if kind, ok := strings.CutPrefix(lines[len(lines)-1], "error: "); ok {
		return strings.TrimSpace(lines[0]) + " " + kind
	}
	return strings.Join(strings.Fields(reason), " ")
}

// projectConditions returns each loaded entry's conditions, derived once
// per analysis, when the file's version is one this checker reads.
func projectConditions(p *Project, s *Source) (*announcementsFile, []announcementConditions) {
	f := projectAnnouncements(p, s)
	if f == nil || !f.loaded || f.version != nil {
		return f, nil
	}
	if f.conditions == nil {
		f.conditions = make([]announcementConditions, len(f.entries))
		for i, e := range f.entries {
			f.conditions[i] = decodeConditions(f, e, patternComponents)
		}
	}
	return f, f.conditions
}

// literalPatterns are the valid folder_match and file_match conditions whose
// components are all plain, with what each says the same as.
func literalPatterns(list []*announcementCondition, visit func(c *announcementCondition, plain string)) {
	for _, c := range list {
		switch {
		case c == nil:
		case c.literal && c.kind == "folder_match":
			visit(c, "folder")
		case c.literal && c.kind == "file_match":
			visit(c, "file")
		default:
			literalPatterns(c.members, visit)
		}
	}
}

func checkAnnouncementConditions(p *Project, s *Source) []Diagnostic {
	f, conditions := projectConditions(p, s)
	var ds []Diagnostic
	for i, found := range conditions {
		e := f.entries[i]
		for _, problem := range found.problems {
			ds = append(ds, announcementDiagnostic(s, announcementsConditionsRule, problem, e.label()))
		}
		literalPatterns(found.list, func(c *announcementCondition, plain string) {
			problem := announcementProblem{code: announcementLiteralPattern, text: c.place + ": `" + announcementShown(c.text) + "` has no metacharacters; use `" + plain + "`", expected: announcementEntryHints[announcementLiteralPattern], span: c.key.Span}
			ds = append(ds, announcementDiagnostic(s, announcementsConditionsRule, problem, e.label()))
		})
	}
	return ds
}

var literalPatternFixProvider = structuralFixProvider{propose: literalPatternFixes, requireProposal: true}

// literalPatternFixes renames each ANN-C040 condition's kind to the one that
// says the same: folder_match to folder, file_match to file. Only the key's
// _match goes; its quoting and every other byte stay.
func literalPatternFixes(s *Source) []structuralFix {
	if !announcementsSource(s) {
		return nil
	}
	_, conditions := projectConditions(nil, s)
	var fixes []structuralFix
	for _, found := range conditions {
		literalPatterns(found.list, func(c *announcementCondition, plain string) {
			key := c.key
			if key.Kind == "alias" || key.Tag != "" || key.Anchor != "" || key.Style != "plain" && key.Style != "single-quoted" && key.Style != "double-quoted" {
				return
			}
			raw := string(s.Data[key.Span.Start:key.Span.End])
			at := strings.Index(raw, c.kind)
			if at < 0 || strings.Count(raw, c.kind) != 1 {
				return
			}
			start := key.Span.Start + at + len(plain)
			edit := Edit{Span: Span{start, start + len("_match")}}
			fixes = append(fixes, structuralFix{rule: announcementsConditionsRule, span: key.Span, edits: []Edit{edit}, node: key, value: plain})
		})
	}
	return fixes
}
