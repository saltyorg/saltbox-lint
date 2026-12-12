package lint

import "strconv"

// yamlMaxDepth is how deep sb lets collections nest in a file it reads: an
// alias counts as the collections it copies. sb-rust's cli-core
// (crates/cli-core/src/config/yaml.rs, MAX_DEPTH) refuses a file past it in
// its pre-pass, before its loader and constructor checks, at the collection
// or alias that goes past.
const yamlMaxDepth = 23_000

// yamlTooDeepMessage is sb's words for a file nested deeper than that.
var yamlTooDeepMessage = "syntax error: nested deeper than " + strconv.Itoa(yamlMaxDepth) + " levels"

// yamlMaxFlowLevel is how deep sb's YAML parser lets flow collections, in
// brackets, nest: saphyr-parser 0.3.3 keeps the level in a u8
// (src/scanner.rs, increase_flow_level), and its scanner refuses the 256th
// bracket inside the others in these words.
const yamlMaxFlowLevel = 255

const yamlFlowTooDeepMessage = "syntax error: recursion limit exceeded"

const yamlTooDeepHint = "Nest collections less deeply: sb reads at most 23,000 levels, an alias counting as what it copies, and at most 255 levels of [ and { brackets."

// yamlCollectionKeyMessage is sb's words (sb-rust's
// crates/cli-core/src/config/yaml.rs, COLLECTION_KEY) for a mapping key
// that is a collection or an alias to one, which Ansible's loader refuses
// too ("found unhashable key").
const yamlCollectionKeyMessage = "syntax error: a mapping key must be a scalar, not a collection"

const yamlCollectionKeyHint = "Use a scalar as the key: Ansible's loader can't use a list or a mapping as a mapping key, through an alias either."

// yamlTreeTooDeep is the node at which a parsed document nests deeper than
// sb reads, and sb's words for it: deeper than limit, counted as sb counts,
// each open collection and an alias as the height of what it names, or
// brackets deeper than flowLimit. sb's same pass over the document refuses
// a mapping key that is a collection, or an alias to one, finished or still
// open around the alias, there too, whichever comes first. It is nil when
// the document has neither.
func yamlTreeTooDeep(root *Node, anchors map[*Node]*Node, data []byte, limit, flowLimit int) (*Node, string) {
	heights := map[*Node]int{}
	// walking are the collections open around the node being walked.
	walking := map[*Node]bool{}
	var stop *Node
	message := ""
	// height walks n, open collections and flow brackets deep, and returns
	// its height.
	var height func(n *Node, open, flow int) int
	height = func(n *Node, open, flow int) int {
		if n == nil || stop != nil {
			return 0
		}
		switch n.Kind {
		case "alias":
			// A node's height is recorded when its walk ends. An alias
			// inside its own anchor's collection, still being walked, adds
			// none, as sb counts it.
			h := heights[anchors[n]]
			if open+h > limit {
				stop, message = n, yamlTooDeepMessage
			}
			return h
		case "mapping", "sequence":
		default:
			return 0
		}
		open++
		if start := n.Span.Start; n.Style == "flow" && start < len(data) && (data[start] == '[' || data[start] == '{') {
			flow++
		}
		switch {
		case flow > flowLimit:
			stop, message = n, yamlFlowTooDeepMessage
			return 0
		case open > limit:
			stop, message = n, yamlTooDeepMessage
			return 0
		}
		walking[n] = true
		defer delete(walking, n)
		tallest := 0
		for _, entry := range n.Entries {
			if key := entry.Key; key != nil && stop == nil {
				switch {
				case key.Kind == "mapping", key.Kind == "sequence",
					key.Kind == "alias" && (heights[anchors[key]] > 0 || walking[anchors[key]]):
					stop, message = key, yamlCollectionKeyMessage
					return 0
				}
			}
			tallest = max(tallest, height(entry.Key, open, flow), height(entry.Value, open, flow))
		}
		for _, item := range n.Items {
			tallest = max(tallest, height(item, open, flow))
		}
		heights[n] = tallest + 1
		return tallest + 1
	}
	height(root, 0, 0)
	return stop, message
}

// yamlDepthFrame is a collection open at a point of the scan.
type yamlDepthFrame struct {
	flow bool
	// sequence and indent are a block collection's: its kind and the column
	// of its entries or keys.
	sequence bool
	indent   int
	// pair is a flow sequence's implicit mapping of one pair.
	pair    bool
	anchor  string
	tallest int
}

// yamlDepthScan finds, without parsing, where a file's first document nests
// deeper than a limit, so that a file sb refuses for its depth never reaches
// the parser, whose cost grows with depth. It follows YAML's block
// structure by indentation, flow collections by their brackets, and quoted
// and block scalars, comments, anchors and aliases, well enough to count
// the depth of any file the parser reads. Its error is only ever an
// overcount by a scalar's continuation line that looks like a collection,
// which a file needs thousands of to matter; the parsed tree is counted
// again (yamlTreeTooDeep).
type yamlDepthScan struct {
	data      []byte
	limit     int
	i         int
	lineStart int
	stack     []yamlDepthFrame
	heights   map[string]int
	// pending is an anchor not yet on a node; pendingLine the line it is on.
	pending     string
	pendingLine int
	// plain is true after a plain scalar ends a line: the lines more
	// indented than plainIndent, the block collection holding it, continue
	// the scalar.
	plain       bool
	plainIndent int
	// flowLimit and flowLevel are the brackets' limit and level.
	flowLimit, flowLevel int
	// at is where the depth first went past a limit, or -1, and message
	// sb's words for it.
	at      int
	message string
}

// yamlTooDeepOffset is the offset of the collection or alias at which data
// nests deeper than limit, or -1.
func yamlTooDeepOffset(data []byte, limit, flowLimit int) (int, string) {
	s := &yamlDepthScan{data: data, limit: limit, flowLimit: flowLimit, heights: map[string]int{}, at: -1}
	s.scan()
	return s.at, s.message
}

// stop records the first place a limit is passed.
func (s *yamlDepthScan) stop(at int, message string) {
	if s.at < 0 {
		s.at, s.message = at, message
	}
}

func (s *yamlDepthScan) eol(i int) bool {
	return i >= len(s.data) || s.data[i] == '\n' || s.data[i] == '\r'
}

func (s *yamlDepthScan) blank(i int) bool {
	return s.eol(i) || s.data[i] == ' ' || s.data[i] == '\t'
}

// nextLine moves to the start of the next line.
func (s *yamlDepthScan) nextLine() {
	for !s.eol(s.i) {
		s.i++
	}
	if s.i < len(s.data) && s.data[s.i] == '\r' {
		s.i++
	}
	if s.i < len(s.data) && s.data[s.i] == '\n' {
		s.i++
	}
	s.lineStart = s.i
}

func (s *yamlDepthScan) push(frame yamlDepthFrame, at int) {
	if s.pending != "" {
		frame.anchor, s.pending = s.pending, ""
	}
	s.stack = append(s.stack, frame)
	if frame.flow && !frame.pair {
		// saphyr-parser's scanner refuses the bracket before its parser
		// opens the collection.
		s.flowLevel++
		if s.flowLevel > s.flowLimit {
			s.stop(at, yamlFlowTooDeepMessage)
		}
	}
	if len(s.stack) > s.limit {
		s.stop(at, yamlTooDeepMessage)
	}
}

// child records a node's height in the collection holding it.
func (s *yamlDepthScan) child(height int) {
	if len(s.stack) > 0 {
		top := &s.stack[len(s.stack)-1]
		top.tallest = max(top.tallest, height)
	}
}

func (s *yamlDepthScan) pop() {
	frame := s.stack[len(s.stack)-1]
	s.stack = s.stack[:len(s.stack)-1]
	if frame.flow && !frame.pair {
		s.flowLevel--
	}
	height := frame.tallest + 1
	if frame.anchor != "" {
		s.heights[frame.anchor] = height
	}
	s.child(height)
}

// scalar records a scalar node, which takes a pending anchor.
func (s *yamlDepthScan) scalar() {
	if s.pending != "" {
		delete(s.heights, s.pending)
		s.pending = ""
	}
}

// alias records the alias at s.i and moves past its name.
func (s *yamlDepthScan) alias() {
	start := s.i
	s.i++
	name := s.name()
	height := s.heights[name]
	if len(s.stack)+height > s.limit {
		s.stop(start, yamlTooDeepMessage)
	}
	s.child(height)
}

// name reads an anchor's or alias's name.
func (s *yamlDepthScan) name() string {
	start := s.i
	for !s.blank(s.i) {
		switch s.data[s.i] {
		case ',', '[', ']', '{', '}':
			return string(s.data[start:s.i])
		}
		s.i++
	}
	return string(s.data[start:s.i])
}

func (s *yamlDepthScan) skipSpaces() {
	for s.i < len(s.data) && (s.data[s.i] == ' ' || s.data[s.i] == '\t') {
		s.i++
	}
}

// comment reports whether a comment or the line's end is at s.i.
func (s *yamlDepthScan) comment() bool {
	return s.eol(s.i) || s.data[s.i] == '#'
}

// quoted moves past a quoted scalar starting at s.i, over lines.
func (s *yamlDepthScan) quoted() {
	quote := s.data[s.i]
	s.i++
	for s.i < len(s.data) {
		c := s.data[s.i]
		switch {
		case c == '\\' && quote == '"':
			s.i += 2
			continue
		case c == quote && quote == '\'' && s.i+1 < len(s.data) && s.data[s.i+1] == '\'':
			s.i += 2
			continue
		case c == quote:
			s.i++
			return
		case c == '\n':
			s.lineStart = s.i + 1
		}
		s.i++
	}
}

// flow moves past a flow collection starting at s.i, over lines.
func (s *yamlDepthScan) flow() {
	base := len(s.stack)
	// adjacent is true just after a quoted scalar or a flow collection,
	// where a : is a value indicator even before a non-blank, as in JSON.
	adjacent := false
	for s.i < len(s.data) && s.at < 0 {
		c := s.data[s.i]
		wasAdjacent := adjacent
		adjacent = false
		switch {
		case c == '[' || c == '{':
			s.push(yamlDepthFrame{flow: true, sequence: c == '['}, s.i)
			s.i++
		case c == ']' || c == '}':
			s.i++
			s.endPair()
			if len(s.stack) > base {
				s.pop()
			}
			if len(s.stack) == base {
				return
			}
			adjacent = true
		case c == ',':
			s.endPair()
			s.i++
		case (c == ':' && (wasAdjacent || s.blankOrFlow(s.i+1))) || (c == '?' && s.blank(s.i+1)):
			// A key and its value in a flow sequence are a mapping of one
			// pair, which the entry's end closes.
			if top := s.top(); top != nil && top.flow && top.sequence {
				s.push(yamlDepthFrame{flow: true, pair: true}, s.i)
			}
			s.i++
		case c == '"' || c == '\'':
			s.quoted()
			s.scalar()
			adjacent = true
		case c == '#' && s.afterBlank(s.i):
			for !s.eol(s.i) {
				s.i++
			}
		case c == '\n':
			s.i++
			s.lineStart = s.i
		case c == '&':
			s.i++
			s.pending, s.pendingLine = s.name(), s.lineStart
		case c == '*':
			s.alias()
		case c == '!':
			for !s.blank(s.i) && s.data[s.i] != ',' && s.data[s.i] != ']' && s.data[s.i] != '}' {
				s.i++
			}
		case c == ' ' || c == '\t' || c == '\r':
			s.i++
			adjacent = wasAdjacent
		default:
			// A plain scalar: in flow it stops at an indicator.
			s.i++
			for !s.eol(s.i) {
				c := s.data[s.i]
				if c == ',' || c == '[' || c == ']' || c == '{' || c == '}' || c == ':' && s.blankOrFlow(s.i+1) || c == '#' && s.afterBlank(s.i) {
					break
				}
				s.i++
			}
			s.scalar()
		}
	}
}

// endPair closes a flow sequence's mapping of one pair, at its entry's end.
func (s *yamlDepthScan) endPair() {
	if top := s.top(); top != nil && top.pair {
		s.pop()
	}
}

// afterBlank reports whether i starts its line or follows a blank, as a
// comment's # must.
func (s *yamlDepthScan) afterBlank(i int) bool {
	return i == 0 || s.blank(i-1)
}

func (s *yamlDepthScan) blankOrFlow(i int) bool {
	return s.blank(i) || s.data[i] == ',' || s.data[i] == ']' || s.data[i] == '}'
}

// blockScalar moves past a block scalar's header and its lines: those more
// indented than the block collection holding it.
func (s *yamlDepthScan) blockScalar() {
	parent := s.blockIndent()
	s.nextLine()
	for s.i < len(s.data) {
		j := s.i
		for j < len(s.data) && s.data[j] == ' ' {
			j++
		}
		if !s.eol(j) && j-s.lineStart <= parent {
			return
		}
		s.nextLine()
	}
}

// keyEnd is the offset of the `:` that ends an implicit key starting at s.i
// on this line, or -1.
func (s *yamlDepthScan) keyEnd() int {
	j := s.i
	if c := s.data[j]; c == '"' || c == '\'' {
		save, line := s.i, s.lineStart
		s.quoted()
		j = s.i
		s.i, s.lineStart = save, line
		for j < len(s.data) && (s.data[j] == ' ' || s.data[j] == '\t') {
			j++
		}
		if j < len(s.data) && s.data[j] == ':' && s.blank(j+1) {
			return j
		}
		return -1
	}
	for !s.eol(j) {
		if s.data[j] == ':' && s.blank(j+1) {
			return j
		}
		if s.data[j] == '#' && s.afterBlank(j) {
			return -1
		}
		j++
	}
	return -1
}

// node reads what follows on a line from s.i: block entries, keys and
// their values, and the nodes they hold. It reports whether it moved on to
// the start of a line, past a block scalar.
func (s *yamlDepthScan) node() bool {
	for s.at < 0 {
		s.skipSpaces()
		if s.comment() {
			return false
		}
		c := s.data[s.i]
		column := s.i - s.lineStart
		switch {
		case (c == '-' || c == '?') && s.blank(s.i+1):
			if top := s.top(); top == nil || top.flow || top.indent != column || top.sequence != (c == '-') {
				s.push(yamlDepthFrame{sequence: c == '-', indent: column}, s.i)
			}
			s.i++
		case c == ':' && s.blank(s.i+1):
			s.i++
		case c == '&':
			s.i++
			s.pending, s.pendingLine = s.name(), s.lineStart
		case c == '!':
			for !s.blank(s.i) {
				s.i++
			}
		case c == '|' || c == '>':
			s.scalar()
			s.blockScalar()
			return true
		case c == '[' || c == '{':
			// A flow collection, as a value or, rarely, as a key.
			s.flow()
		default:
			if end := s.keyEnd(); end >= 0 {
				if top := s.top(); top == nil || top.flow || top.indent != column || top.sequence {
					// An anchor on the key's line names the key.
					anchor := ""
					if s.pending != "" && s.pendingLine == s.lineStart {
						anchor, s.pending = s.pending, ""
					}
					s.push(yamlDepthFrame{indent: column}, s.i)
					s.pending = anchor
				}
				s.key(end)
				continue
			}
			s.value()
		}
	}
	return false
}

// key moves past an implicit key ending at end.
func (s *yamlDepthScan) key(end int) {
	switch s.data[s.i] {
	case '*':
		s.alias()
	case '[', '{':
		s.flow()
	default:
		s.scalar()
	}
	s.i = end + 1
}

// value reads a node that is no key: a flow collection, an alias or a
// scalar, to the line's end.
func (s *yamlDepthScan) value() {
	switch s.data[s.i] {
	case '[', '{':
		s.flow()
		return
	case '*':
		s.alias()
		return
	case '"', '\'':
		s.quoted()
	default:
		for !s.eol(s.i) && (s.data[s.i] != '#' || !s.afterBlank(s.i)) {
			s.i++
		}
		s.plain, s.plainIndent = true, s.blockIndent()
	}
	s.scalar()
}

// blockIndent is the indentation of the innermost block collection, or -1.
func (s *yamlDepthScan) blockIndent() int {
	for k := len(s.stack) - 1; k >= 0; k-- {
		if !s.stack[k].flow {
			return s.stack[k].indent
		}
	}
	return -1
}

func (s *yamlDepthScan) top() *yamlDepthFrame {
	if len(s.stack) == 0 {
		return nil
	}
	return &s.stack[len(s.stack)-1]
}

// scan reads the first document line by line.
func (s *yamlDepthScan) scan() {
	content := false
	for s.i < len(s.data) && s.at < 0 {
		s.lineStart = s.i
		s.skipSpaces()
		column := s.i - s.lineStart
		if s.comment() {
			s.nextLine()
			continue
		}
		if column == 0 && s.data[s.i] == '%' && !content {
			s.nextLine()
			continue
		}
		if column == 0 && s.i+3 <= len(s.data) && (string(s.data[s.i:s.i+3]) == "---" || string(s.data[s.i:s.i+3]) == "...") && s.blank(s.i+3) {
			if content || s.data[s.i] == '.' {
				// Past the first document: the parser refuses a second.
				return
			}
			content = true
			s.i += 3
			if !s.node() {
				s.nextLine()
			}
			continue
		}
		content = true
		if s.plain && column > s.plainIndent {
			s.nextLine()
			continue
		}
		s.plain = false
		for {
			top := s.top()
			if top == nil || top.flow {
				break
			}
			entry := s.data[s.i] == '-' && s.blank(s.i+1)
			if top.indent > column || top.indent == column && top.sequence && !entry {
				s.pop()
				continue
			}
			break
		}
		if !s.node() {
			s.nextLine()
		}
	}
}
