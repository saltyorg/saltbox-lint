package lint

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// roleNamePattern is a role's name as role metadata schema 1 names roles.
var roleNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// variableNamePattern is a variable's name as localhost.yml writes the key
// (sb's D37): an ASCII letter or _, then ASCII letters, digits, _ and -;
// announcementMaxName bounds its length in bytes.
var variableNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// patternComponent is what a pattern component is (the spec's "Patterns"):
// plain, joined to the path as it is, or a regex; code and reason say why a
// regex doesn't compile (ANN-C030 to ANN-C032).
type patternComponent struct {
	regex        bool
	code, reason string
}

// patternClassifier classifies one pattern component as regex-syntax 0.8
// and regex 1 read it, with Unicode off. An error means it couldn't answer,
// never that the component is invalid; it stops when ctx is done.
type patternClassifier func(ctx context.Context, component string) (patternComponent, error)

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

// announcementConditions are an entry's conditions as read: every problem,
// the first of each value, and the conditions when they are valid.
type announcementConditions struct {
	present  bool
	node     *Node
	list     []*announcementCondition
	problems []announcementProblem
}

// conditionsCountCap is where a count of conditions stops: far past the
// limit, and far from overflowing.
const conditionsCountCap = 1 << 62

// addCount adds two counts of conditions, saturating at conditionsCountCap.
func addCount(a, b int) int {
	if a > conditionsCountCap-b {
		return conditionsCountCap
	}
	return a + b
}

// decodedKey is a node decoded at a depth: what a condition or list decodes
// to depends on nothing else.
type decodedKey struct {
	node  *Node
	depth int
}

// decoded is what a node decoded to: the condition (or list), whether it is
// valid, and how many conditions it holds, counted as sb counts its decoded
// tree, where an alias is a copy.
type decoded struct {
	condition *announcementCondition
	list      []*announcementCondition
	ok        bool
	count     int
}

// problemKey is a problem by its code and the node it is at, so a problem in
// an aliased subtree is reported once, at its first place.
type problemKey struct {
	code  string
	node  *Node
	place string
}

// conditionsDecoder decodes a file's conditions. Each node is decoded once
// per depth, whatever aliases copy it, so the work is linear in the file.
type conditionsDecoder struct {
	f          *announcementsFile
	classify   patternClassifier
	problems   []announcementProblem
	conditions map[decodedKey]decoded
	lists      map[decodedKey]decoded
	reported   map[problemKey]bool
	// open are the nodes being decoded, from the entry's conditions down.
	// A file with an alias inside its own anchor is refused before its
	// conditions are read (yamlSelfAliasMessage), so none is met again
	// inside itself; should one be, it is read as a scalar, so decoding
	// always ends.
	open map[*Node]bool
}

func newConditionsDecoder(f *announcementsFile, classify patternClassifier) *conditionsDecoder {
	return &conditionsDecoder{f: f, classify: classify, conditions: map[decodedKey]decoded{}, lists: map[decodedKey]decoded{}, reported: map[problemKey]bool{}, open: map[*Node]bool{}}
}

// enter marks node open, and reports false when it already is.
func (d *conditionsDecoder) enter(node *Node) bool {
	if d.open[node] {
		return false
	}
	d.open[node] = true
	return true
}

func (d *conditionsDecoder) problem(code, place, text string, n *Node) {
	key := problemKey{code: code, node: d.f.deref(n)}
	if key.node == nil {
		key.place = place
	}
	if d.reported[key] {
		return
	}
	d.reported[key] = true
	span := Span{}
	if n != nil {
		span = n.Span
	}
	d.problems = append(d.problems, announcementProblem{code: code, place: place, text: place + ": " + text, expected: announcementEntryHints[code], span: span})
}

// decode reads an entry's conditions as sb does, but past a problem: each
// value's first problem is reported, and a condition with one is not looked
// into further. A problem of a node an earlier entry shares, through an
// alias, was reported there.
func (d *conditionsDecoder) decode(e *announcementEntry) announcementConditions {
	result := announcementConditions{node: e.conditions}
	if e.conditions == nil || d.f.null(e.conditions) {
		return result
	}
	result.present = true
	d.problems = nil
	found := d.list(e.conditions, "conditions", 0)
	valid := found.ok
	if found.ok && found.count > announcementMaxConditions {
		valid = false
		count := fmt.Sprintf("has %d conditions", found.count)
		if found.count == conditionsCountCap {
			count = fmt.Sprintf("has more than %d conditions", conditionsCountCap-1)
		}
		d.problem(announcementTooMany, "conditions", fmt.Sprintf("%s; at most %d", count, announcementMaxConditions), e.conditions)
	}
	result.problems = d.problems
	if valid {
		result.list = found.list
	}
	return result
}

// list is a list of conditions at place, whose members are at depth+1.
func (d *conditionsDecoder) list(n *Node, place string, depth int) decoded {
	node := d.f.deref(n)
	key := decodedKey{node, depth}
	if found, ok := d.lists[key]; ok {
		return found
	}
	if !d.enter(node) {
		d.problem(announcementNotAList, place, "must be a list, not a scalar", n)
		return decoded{}
	}
	found := d.decodeList(n, node, place, depth)
	delete(d.open, node)
	d.lists[key] = found
	return found
}

func (d *conditionsDecoder) decodeList(n, node *Node, place string, depth int) decoded {
	if node.Kind != "sequence" {
		d.problem(announcementNotAList, place, "must be a list, not "+d.f.kindName(n), n)
		return decoded{}
	}
	found := decoded{ok: true}
	for i, item := range node.Items {
		member := d.condition(item, fmt.Sprintf("%s[%d]", place, i), depth+1)
		found.ok = found.ok && member.ok
		found.list = append(found.list, member.condition)
		found.count = addCount(found.count, member.count)
	}
	return found
}

// condition is one condition at place and depth: a mapping with one kind.
func (d *conditionsDecoder) condition(n *Node, place string, depth int) decoded {
	if !d.f.live() {
		// The analysis fails; what's left isn't read.
		return decoded{}
	}
	if depth > announcementMaxDepth {
		d.problem(announcementTooDeep, place, fmt.Sprintf("nested deeper than %d", announcementMaxDepth), n)
		return decoded{}
	}
	node := d.f.deref(n)
	key := decodedKey{node, depth}
	if found, ok := d.conditions[key]; ok {
		return found
	}
	if !d.enter(node) {
		d.problem(announcementNotAMapping, place, "must be a mapping with one kind, not a scalar", n)
		return decoded{}
	}
	c, ok, count := d.decodeCondition(n, node, place, depth)
	delete(d.open, node)
	found := decoded{condition: c, ok: ok, count: addCount(1, count)}
	d.conditions[key] = found
	return found
}

// decodeCondition decodes a condition: what it holds, whether it is valid,
// and how many conditions are inside it.
func (d *conditionsDecoder) decodeCondition(n, node *Node, place string, depth int) (*announcementCondition, bool, int) {
	if node.Kind != "mapping" {
		d.problem(announcementNotAMapping, place, "must be a mapping with one kind, not "+d.f.kindName(n), n)
		return nil, false, 0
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
		return nil, false, 0
	}
	key, value := node.Entries[0].Key, node.Entries[0].Value
	kind := d.keyText(key)
	here := place + "." + kind
	c := &announcementCondition{kind: kind, place: here, key: key, value: value}
	switch kind {
	case "folder", "file", "folder_match", "file_match", "role", "variable":
		if value == nil || d.f.null(value) {
			d.problem(announcementEmpty, here, "is empty", d.at(value, key))
			return c, false, 0
		}
	}
	switch kind {
	case "folder", "file", "folder_match", "file_match":
		spec, ok := d.pathSpec(value, here, kind == "folder_match" || kind == "file_match")
		c.text, c.role, c.literal = spec.text, spec.role, spec.literal
		return c, ok, 0
	case "role":
		text, ok := d.string(value, here)
		if ok && !roleNamePattern.MatchString(text) {
			d.problem(announcementRoleName, here, "`"+announcementShown(text)+"` isn't a role name (a lower-case letter, then lower-case letters, digits and _)", value)
			ok = false
		}
		c.role = text
		return c, ok, 0
	case "variable":
		// A variable names no role: a name no role knows isn't reported.
		text, ok := d.string(value, here)
		if ok && (len(text) > announcementMaxName || !variableNamePattern.MatchString(text)) {
			d.problem(announcementVariableName, here, fmt.Sprintf("`%s` isn't a variable name: an ASCII letter or `_`, then letters, digits, `_` and `-`, at most %d bytes", announcementShown(text), announcementMaxName), value)
			ok = false
		}
		return c, ok, 0
	case "any", "all":
		if value == nil || d.f.null(value) {
			d.problem(announcementEmpty, here, "is empty", d.at(value, key))
			return c, false, 0
		}
		members := d.list(value, here, depth)
		if members.ok && len(members.list) == 0 {
			d.problem(announcementEmpty, here, "is empty", value)
			return c, false, 0
		}
		c.members = members.list
		return c, members.ok, members.count
	case "not":
		if value == nil || d.f.null(value) {
			d.problem(announcementEmpty, here, "is empty", d.at(value, key))
			return c, false, 0
		}
		inner := d.condition(value, here, depth+1)
		c.members = []*announcementCondition{inner.condition}
		return c, inner.ok, inner.count
	}
	d.problem(announcementUnknownKind, place, "unknown kind `"+announcementShown(kind)+"`; the kinds are "+announcementKinds, key)
	return nil, false, 0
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

// announcementPlaceholder is the inside of a component of a placeholder's
// shape, the whole component matching \{[a-z_]+(?::[^}]*)?\}: {word} or
// {word:...}, the word lower-case letters and _, no } inside.
func announcementPlaceholder(component string) (string, bool) {
	if len(component) < 2 || component[0] != '{' || component[len(component)-1] != '}' {
		return "", false
	}
	inner := component[1 : len(component)-1]
	if strings.Contains(inner, "}") {
		return "", false
	}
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
	if !pattern {
		return spec, true
	}
	literal := true
	for _, component := range components {
		if !d.f.live() {
			return spec, true
		}
		kind, err := d.classify(d.f.ctx, component)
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
		d := newConditionsDecoder(f, patternComponents)
		f.conditions = make([]announcementConditions, len(f.entries))
		for i, e := range f.entries {
			f.conditions[i] = d.decode(e)
		}
	}
	return f, f.conditions
}

// literalPatterns are the valid folder_match and file_match conditions whose
// components are all plain, with what each says the same as. A condition
// several places share through an alias is visited once, at its first.
func literalPatterns(conditions []announcementConditions, visit func(entry int, c *announcementCondition, plain string)) {
	seen := map[*Node]bool{}
	var walk func(entry int, list []*announcementCondition)
	walk = func(entry int, list []*announcementCondition) {
		for _, c := range list {
			switch {
			case c == nil:
			case c.literal && (c.kind == "folder_match" || c.kind == "file_match"):
				if !seen[c.key] {
					seen[c.key] = true
					visit(entry, c, strings.TrimSuffix(c.kind, "_match"))
				}
			default:
				walk(entry, c.members)
			}
		}
	}
	for i, found := range conditions {
		walk(i, found.list)
	}
}

func checkAnnouncementConditions(p *Project, s *Source) []Diagnostic {
	f, conditions := projectConditions(p, s)
	var ds []Diagnostic
	for i, found := range conditions {
		for _, problem := range found.problems {
			ds = append(ds, announcementDiagnostic(s, announcementsConditionsRule, problem, f.entries[i]))
		}
	}
	literalPatterns(conditions, func(entry int, c *announcementCondition, plain string) {
		problem := announcementProblem{code: announcementLiteralPattern, place: c.place, text: c.place + ": `" + announcementShown(c.text) + "` has no metacharacters; use `" + plain + "`", expected: announcementEntryHints[announcementLiteralPattern], span: c.key.Span}
		ds = append(ds, announcementDiagnostic(s, announcementsConditionsRule, problem, f.entries[entry]))
	})
	return numberContractPlaces(ds)
}

var literalPatternFixProvider = structuralFixProvider{propose: literalPatternFixes, requireProposal: true}

// literalPatternFixes renames each ANN-C040 condition's kind to the one that
// says the same: folder_match to folder, file_match to file. Only the key's
// _match goes; its quoting and every other byte stay. Given the analysis's
// project, it reuses the conditions the analysis decoded.
func literalPatternFixes(p *Project, s *Source) []structuralFix {
	if !announcementsSource(s) {
		return nil
	}
	f, conditions := projectConditions(p, s)
	if f == nil || f.failure != nil {
		return nil
	}
	var fixes []structuralFix
	literalPatterns(conditions, func(_ int, c *announcementCondition, plain string) {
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
	return fixes
}
