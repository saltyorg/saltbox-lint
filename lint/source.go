package lint

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/lexer"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"
	"github.com/saltyorg/saltbox-lint/yamlindex"
)

// Parse preserves the supplied bytes and reports invalid YAML as a located
// diagnostic. Templates are raw text and are never interpreted as YAML.
func Parse(filename string, data []byte) (*Source, []Diagnostic) {
	return parseOwnedSource(filename, bytes.Clone(data))
}

// parseOwnedSource takes ownership of data. Disk reads already supply an owned
// buffer; public Parse and editor buffers must retain their copying boundary.
func parseOwnedSource(filename string, data []byte) (*Source, []Diagnostic) {
	return parseSource(filename, data, false)
}

func parseSource(filename string, data []byte, retainIndex bool) (*Source, []Diagnostic) {
	s := &Source{Path: path.Clean(filename), Data: data, lineStarts: []int{0}}
	s.Kind, s.Role, s.RolePath = classify(s.Path)
	for i, b := range s.Data {
		if b == '\n' {
			s.lineStarts = append(s.lineStarts, i+1)
		}
	}
	if s.Kind == Template {
		return s, nil
	}
	announcements := s.Kind == Announcements
	if announcements && len(data) > announcementsMaxBytes {
		s.parseDiagnostics = []Diagnostic{announcementParseDiagnostic(s, announcementUnreadable, "the file is larger than 1 MiB", sourceFirstSpan(s))}
		return s, slices.Clone(s.parseDiagnostics)
	}
	// The lexer can accept forbidden bytes in comments. Reject literal encoding
	// errors before lexing so malformed YAML can never authorize source edits.
	// Escaped control characters remain ordinary valid scalar syntax.
	for offset := 0; offset < len(data); {
		r, size := utf8.DecodeRune(data[offset:])
		message := ""
		if r == utf8.RuneError && size == 1 {
			message = "source is not valid UTF-8"
		} else if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r >= 0x7f && r <= 0x9f && r != 0x85 || r == 0xfffe || r == 0xffff {
			message = fmt.Sprintf("forbidden literal YAML character U+%04X", r)
		}
		if message != "" {
			s.parseDiagnostics = []Diagnostic{{Path: s.Path, RuleID: "yaml-syntax", Severity: "error", Message: message, Span: Span{offset, offset + size}}}
			if announcements {
				code := announcementYAMLSyntax
				if size == 1 && r == utf8.RuneError {
					code = announcementUnreadable
				}
				s.parseDiagnostics = []Diagnostic{announcementParseDiagnostic(s, code, message, Span{offset, offset + size})}
			}
			return s, slices.Clone(s.parseDiagnostics)
		}
		offset += size
	}
	if announcements {
		// sb refuses a file nested past its limits before reading it; the
		// parser, whose cost grows with depth, never sees one.
		if at, message := yamlTooDeepOffset(s.Data, yamlMaxDepth, yamlMaxFlowLevel); at >= 0 {
			d := announcementParseDiagnostic(s, announcementYAMLSyntax, message, Span{at, at + 1})
			d.Expected = yamlTooDeepHint
			s.parseDiagnostics = []Diagnostic{d}
			return s, slices.Clone(s.parseDiagnostics)
		}
	}
	text := string(s.Data)
	tokens := lexer.Tokenize(text)
	if retainIndex {
		// Semantic indexing is independent of lint syntax acceptance. Its failure
		// leaves presentation on the normal classifier fallback.
		s.sourceIndex, _ = yamlindex.FromTokens(text, tokens)
	}
	a := sourceAdapter{Source: s, text: text, spans: make(map[*token.Token]Span), originEnds: make(map[*token.Token]int)}
	err := a.locateTokens(tokens)
	if err == nil {
		for _, sourceToken := range tokens {
			if sourceToken.Type == token.CommentType {
				s.yamlComments = append(s.yamlComments, a.tokenSpan(sourceToken))
			}
			if sourceToken.Type == token.DocumentHeaderType || sourceToken.Type == token.DocumentEndType {
				s.yamlDocumentBoundaries = append(s.yamlDocumentBoundaries, a.tokenSpan(sourceToken))
			}
		}
	}
	documentAt, documentProblem := Span{}, ""
	metadata := s.Kind == RoleMetadata || s.Kind == RetiredRole
	if (announcements || metadata) && err == nil {
		if at, problem := yamlDocumentProblem(tokens); at != nil {
			documentAt, documentProblem = a.tokenSpan(at), problem
		}
	}
	if metadata {
		// sb reads role metadata as one document too; role-metadata-schema
		// reports the marker or content past it.
		s.documentProblem, s.documentProblemAt = documentProblem, documentAt
		documentProblem = ""
	}
	var file *ast.File
	if err == nil {
		options := []parser.Option{}
		if announcements {
			// Duplicate keys are the announcements contract's own problem,
			// reported with their YAML paths after the file parses.
			options = append(options, parser.AllowDuplicateMapKey())
		}
		file, err = parser.Parse(tokens, parser.ParseComments, options...)
	}
	if err == nil {
		for _, doc := range file.Docs {
			if doc.Body == nil {
				continue
			}
			switch doc.Body.(type) {
			case *ast.CommentGroupNode, *ast.DirectiveNode:
				// Comments and directives are preserved in Data, but do not
				// contribute a value document to rule evaluation.
				continue
			}
			var n *Node
			n, err = a.adapt(doc.Body)
			if err != nil {
				break
			}
			s.Documents = append(s.Documents, n)
		}
	}
	if err != nil {
		span := Span{}
		var failed *token.Token
		var located interface{ GetToken() *token.Token }
		var property aliasPropertyError
		switch {
		case errors.As(err, &property):
			span = Span{property.alias.Start, property.alias.Start + 1}
		case errors.As(err, &located):
			failed = located.GetToken()
			span = a.tokenSpan(failed)
		}
		s.Documents = nil
		s.parseDiagnostics = []Diagnostic{{Path: s.Path, RuleID: "yaml-syntax", Severity: "error", Message: err.Error(), Span: span}}
		if announcements {
			message := err.Error()
			var described interface{ GetMessage() string }
			if errors.As(err, &described) {
				message = described.GetMessage()
			}
			s.parseDiagnostics = []Diagnostic{announcementParseDiagnostic(s, announcementYAMLSyntax, "syntax error: "+message, span)}
			if key := yamlLiteralCollectionKey(tokens, failed, message); key != nil {
				// sb's words and place for a list or mapping written as a key.
				span = a.tokenSpan(key)
				s.parseDiagnostics = []Diagnostic{announcementDiagnostic(s, announcementsFileRule, announcementProblem{code: announcementYAMLSyntax, text: yamlCollectionKeyMessage, expected: yamlCollectionKeyHint, span: span}, nil)}
			}
			// The loader stops at whichever comes first.
			if documentProblem != "" && documentAt.Start <= span.Start {
				s.parseDiagnostics = []Diagnostic{announcementParseDiagnostic(s, announcementYAMLSyntax, documentProblem, documentAt)}
			}
		}
	} else if documentProblem != "" && !yamlFirstPassBefore(s.Documents, documentAt) {
		s.parseDiagnostics = []Diagnostic{announcementParseDiagnostic(s, announcementYAMLSyntax, documentProblem, documentAt)}
		s.Documents = nil
	} else if documentProblem != "" {
		// sb's first pass refuses a collection-alias key or an anchor
		// mistake in the first document before it reaches the marker;
		// loadAnnouncements reports it in order with the nesting limits.
		s.Documents = s.Documents[:1]
	} else if key := yamlCollectionAliasKey(s.Documents, false); key != nil && !announcements {
		// announcements.yml refuses it in document order with its nesting
		// limits (yamlTreeTooDeep).
		s.parseDiagnostics = []Diagnostic{{Path: s.Path, RuleID: "yaml-syntax", Severity: "error", Message: strings.TrimPrefix(yamlCollectionKeyMessage, "syntax error: "), Span: Span{key.Span.Start, key.Span.Start + 1}}}
		s.Documents = nil
	} else if announcements && len(s.Documents) > 1 {
		// Ansible's loader reads one document per file.
		s.parseDiagnostics = []Diagnostic{announcementParseDiagnostic(s, announcementYAMLSyntax, "syntax error: a second document (Ansible reads one document per file)", s.Documents[1].Span)}
		s.Documents = nil
	}
	if s.Kind == Generic && !strings.Contains(s.Path, "/") && rootPlaybook(s.Documents) {
		s.Kind = Playbook
	}
	return s, slices.Clone(s.parseDiagnostics)
}

// yamlDocumentProblem is where sb's loader, like Ansible's, stops at a
// file's document markers: a document after the first, even an empty one
// (Ansible reads one document per file), a `...` before any document, or
// content after the `...` that ends the document. Comments and directives
// don't count; another `...` after the end is passed over. The message is
// empty when the markers are fine.
func yamlDocumentProblem(tokens token.Tokens) (*token.Token, string) {
	opened, ended := false, false
	// A directive's parameters are the tokens on its line.
	directive := -1
	for _, t := range tokens {
		if t.Type == token.DirectiveType {
			directive = t.Position.Line
		}
		if t.Type != token.DocumentHeaderType && t.Type != token.DocumentEndType && t.Position.Line == directive {
			continue
		}
		switch t.Type {
		case token.CommentType:
		case token.DocumentEndType:
			if !opened {
				return t, "syntax error: a document end marker (`...`) with no document before it"
			}
			ended = true
		case token.DocumentHeaderType:
			if opened {
				return t, "syntax error: a second document (Ansible reads one document per file)"
			}
			opened = true
		default:
			if ended {
				return t, "syntax error: content after the document's end marker (`...`)"
			}
			opened = true
		}
	}
	return nil, ""
}

func rootPlaybook(documents []*Node) bool {
	for _, document := range documents {
		if document.Kind != "sequence" {
			continue
		}
		for _, play := range document.Items {
			if play.Get("hosts") != nil || play.Get("import_playbook") != nil {
				return true
			}
		}
	}
	return false
}

func classify(filename string) (Kind, string, string) {
	parts := strings.Split(filename, "/")
	roleStart := 0
	if len(parts) >= 5 && parts[0] == "resources" && parts[1] == "roles" {
		roleStart = 1
	}
	if len(parts) >= roleStart+4 && parts[roleStart] == "roles" {
		kind := Generic
		if len(parts) == roleStart+4 && parts[roleStart+2] == "meta" && parts[roleStart+3] == roleMetadataFile {
			return RoleMetadata, parts[roleStart+1], strings.Join(parts[:roleStart+2], "/")
		}
		switch parts[roleStart+2] {
		case "defaults":
			kind = Defaults
		case "tasks":
			kind = Tasks
		case "handlers":
			kind = Handlers
		case "vars":
			kind = Vars
		case "templates":
			kind = Template
		}
		if strings.HasSuffix(filename, ".j2") {
			kind = Template
		}
		return kind, parts[roleStart+1], strings.Join(parts[:roleStart+2], "/")
	}
	if templateLocation(filename) {
		return Template, "", ""
	}
	if len(parts) >= 3 && parts[0] == "resources" {
		switch parts[1] {
		case "tasks":
			return Tasks, "", ""
		case "templates":
			return Template, "", ""
		}
	}
	if len(parts) >= 2 {
		switch parts[0] {
		case "tasks":
			return Tasks, "", ""
		case "handlers":
			return Handlers, "", ""
		case "playbooks":
			return Playbook, "", ""
		}
	}
	if len(parts) == 2 && parts[0] == retiredRolesDirectory && strings.HasSuffix(parts[1], ".yml") {
		return RetiredRole, "", ""
	}
	if parts[0] == "group_vars" || parts[0] == "host_vars" {
		return Inventory, "", ""
	}
	if len(parts) > 1 && (parts[0] == "inventory" || parts[0] == "inventories") {
		for _, dir := range parts[1 : len(parts)-1] {
			if dir == "group_vars" || dir == "host_vars" {
				return Inventory, "", ""
			}
		}
	}
	switch filename {
	case announcementsPath:
		return Announcements, "", ""
	case "inventory.yml", "inventory.yaml":
		return Inventory, "", ""
	case "saltbox.yml", "saltbox.yaml", "sandbox.yml", "sandbox.yaml":
		return Playbook, "", ""
	case "vars.yml", "vars.yaml":
		return Vars, "", ""
	}
	return Generic, "", ""
}

// Position clamps out-of-range offsets and counts code points, not bytes.
// The line comes from the parse's line starts, by binary search, so
// positioning many findings in a large file stays linear in their count;
// a source without them (an excluded snapshot, one built by hand) is
// counted from its bytes.
func (s *Source) Position(offset int) Position {
	if s == nil {
		return Position{1, 1}
	}
	offset = min(max(offset, 0), len(s.Data))
	if line, ok := slices.BinarySearch(s.lineStarts, offset); len(s.lineStarts) > 0 && s.lineStarts[0] == 0 {
		if !ok {
			line--
		}
		start := s.lineStarts[line]
		if start <= offset && (start == 0 || s.Data[start-1] == '\n') && bytes.IndexByte(s.Data[start:offset], '\n') < 0 {
			return Position{line + 1, utf8.RuneCount(s.Data[start:offset]) + 1}
		}
	}
	start := bytes.LastIndexByte(s.Data[:offset], '\n') + 1
	return Position{bytes.Count(s.Data[:offset], []byte{'\n'}) + 1, utf8.RuneCount(s.Data[start:offset]) + 1}
}

func (s *sourceAdapter) offset(pos *token.Position) int {
	return yamlindex.RuneOffset(s.text, s.lineStarts, pos)
}

// sourceAdapter keeps parser-library objects out of the shared source model.
type sourceAdapter struct {
	*Source
	text       string
	spans      map[*token.Token]Span
	originEnds map[*token.Token]int
}

func (s *sourceAdapter) locateTokens(tokens token.Tokens) error {
	locations, err := yamlindex.LocateTokens(s.text, tokens)
	if err != nil {
		return err
	}
	for i, t := range tokens {
		if t.Origin == "" && t.Type != token.DoubleQuoteType {
			continue
		}
		location := locations[i]
		s.spans[t] = Span{location.Start, location.End}
		s.originEnds[t] = location.OriginEnd
	}
	return nil
}

func (s *sourceAdapter) tokenSpan(t *token.Token) Span {
	if t == nil {
		return Span{}
	}
	if span, ok := s.spans[t]; ok {
		return span
	}
	start := s.offset(t.Position)
	if t.Type == token.ImplicitNullType {
		return Span{start, start}
	}
	raw := strings.Trim(t.Origin, " \t\r\n")
	return Span{start, min(start+len(raw), len(s.Data))}
}

func (s *sourceAdapter) adapt(input ast.Node) (*Node, error) {
	if input == nil {
		return nil, nil
	}
	n := &Node{Span: s.tokenSpan(input.GetToken()), Style: "plain"}
	switch a := input.(type) {
	case *ast.MappingNode:
		n.Kind, n.Style = "mapping", "block"
		for _, e := range a.Values {
			key, err := s.adapt(e.Key)
			if err != nil {
				return nil, err
			}
			value, err := s.adapt(e.Value)
			if err != nil {
				return nil, err
			}
			n.Entries = append(n.Entries, Entry{key, value})
			if len(n.Entries) == 1 && !a.IsFlowStyle {
				n.Span.Start = key.Span.Start
			}
			n.Span.End = max(n.Span.End, value.Span.End)
		}
		if a.IsFlowStyle {
			n.Style = "flow"
			n.Span.End = s.tokenSpan(a.End).End
		}
	case *ast.MappingValueNode:
		key, err := s.adapt(a.Key)
		if err != nil {
			return nil, err
		}
		value, err := s.adapt(a.Value)
		if err != nil {
			return nil, err
		}
		n.Kind, n.Style, n.Span = "mapping", "block", Span{key.Span.Start, value.Span.End}
		n.Entries = []Entry{{key, value}}
	case *ast.MappingKeyNode:
		return s.adapt(a.Value)
	case *ast.SequenceNode:
		n.Kind, n.Style = "sequence", "block"
		for _, item := range a.Values {
			child, err := s.adapt(item)
			if err != nil {
				return nil, err
			}
			n.Items = append(n.Items, child)
			n.Span.End = max(n.Span.End, child.Span.End)
		}
		if a.IsFlowStyle {
			n.Style = "flow"
			n.Span.End = s.tokenSpan(a.End).End
		}
	case *ast.StringNode:
		n.Kind, n.Value = "string", a.Value
		switch a.Token.Type {
		case token.SingleQuoteType:
			n.Style = "single-quoted"
		case token.DoubleQuoteType:
			n.Style = "double-quoted"
		}
	case *ast.LiteralNode:
		n.Kind, n.Style = "string", "literal"
		if a.Start.Type == token.FoldedType {
			n.Style = "folded"
		}
		if a.Value != nil {
			n.Value = a.Value.Value
			n.Span.End = max(n.Span.End, s.originEnds[a.Value.Token])
		}
	case *ast.BoolNode:
		n.Kind, n.Value = "bool", a.Token.Value
	case *ast.IntegerNode:
		n.Kind, n.Value = "number", a.Token.Value
	case *ast.FloatNode:
		n.Kind, n.Value = "number", a.Token.Value
	case *ast.InfinityNode:
		n.Kind, n.Value = "number", a.Token.Value
	case *ast.NanNode:
		n.Kind, n.Value = "number", a.Token.Value
	case *ast.NullNode:
		n.Kind = "null"
		if a.Token.Type != token.ImplicitNullType {
			n.Value = a.Token.Value
		}
	case *ast.MergeKeyNode:
		n.Kind, n.Value = "string", "<<"
	case *ast.AnchorNode:
		child, err := s.adapt(a.Value)
		if err != nil {
			return nil, err
		}
		if child.Kind == "alias" {
			return nil, aliasPropertyError{child.Span}
		}
		child.Anchor, child.Span.Start = a.Name.GetToken().Value, n.Span.Start
		return child, nil
	case *ast.AliasNode:
		n.Kind, n.Value = "alias", a.Value.GetToken().Value
		n.Span.End = s.tokenSpan(a.Value.GetToken()).End
	case *ast.TagNode:
		child, err := s.adapt(a.Value)
		if err != nil {
			return nil, err
		}
		if child.Kind == "alias" {
			return nil, aliasPropertyError{child.Span}
		}
		child.Tag, child.Span.Start = a.Start.Value, n.Span.Start
		return child, nil
	default:
		return nil, fmt.Errorf("unsupported YAML syntax %T", input)
	}
	return n, nil
}

// yamlLiteralCollectionKey is where a list or mapping written as a mapping
// key starts, when the parser's error at failed is about that key, or nil.
// The parser stops at the `:` after a flow collection key (`[1]: x`,
// `{? [1] : x}`), "found an invalid key for this map", or at a block
// collection after an explicit key's `?` (`? - 1`, `? a: 1`); sb refuses the
// key at its start.
func yamlLiteralCollectionKey(tokens token.Tokens, failed *token.Token, message string) *token.Token {
	i := slices.Index(tokens, failed)
	if i < 0 {
		return nil
	}
	previous := func(j int) int {
		for j--; j >= 0 && tokens[j].Type == token.CommentType; j-- {
		}
		return j
	}
	// withProperties is where the node at j starts, with its tag and
	// anchor, as sb reports it.
	withProperties := func(j int) int {
		for {
			k := previous(j)
			switch {
			case k >= 0 && tokens[k].Type == token.TagType:
				j = k
			case k >= 1 && tokens[k].Type == token.StringType && tokens[k-1].Type == token.AnchorType:
				j = k - 1
			default:
				return j
			}
		}
	}
	j := previous(i)
	if j < 0 {
		return nil
	}
	switch {
	case message == "found an invalid key for this map" && failed.Type == token.MappingValueType &&
		(tokens[j].Type == token.SequenceEndType || tokens[j].Type == token.MappingEndType):
		closed := tokens[j].Position.Line
		depth := 0
		for ; j >= 0; j-- {
			switch tokens[j].Type {
			case token.SequenceEndType, token.MappingEndType:
				depth++
			case token.SequenceStartType, token.MappingStartType:
				if depth--; depth > 0 {
					continue
				}
				opened := tokens[j].Position.Line
				j = withProperties(j)
				// An explicit key's `?` takes a collection on any lines.
				// An implicit key is on one line with its `:`: a collection
				// that starts on an earlier line, or a `:` on a later one,
				// isn't a key sb sees, and it refuses the `:` instead.
				if k := previous(j); k >= 0 && tokens[k].Type == token.MappingKeyType {
					return tokens[j]
				}
				if opened != failed.Position.Line || closed != failed.Position.Line {
					return nil
				}
				// A collection after a key's `:` on its line is that
				// key's value (`x: [1]: y`), which sb refuses at the
				// second `:` instead. After an explicit value's `:`, at
				// the start of its line, it is a key (`: [1]: y`).
				if k := previous(j); k >= 0 && tokens[k].Type == token.MappingValueType && tokens[k].Position.Line == tokens[j].Position.Line {
					if key := previous(k); key >= 0 && tokens[key].Position.Line == tokens[k].Position.Line {
						return nil
					}
				}
				return tokens[j]
			}
		}
	case message == "unexpected scalar value type" && tokens[j].Type == token.MappingKeyType &&
		(failed.Type == token.SequenceEntryType || failed.Type == token.SequenceStartType || failed.Type == token.MappingStartType):
		return failed
	case message == "mapping value is not allowed in this context":
		// The parser stops at the `:` of `? a: 1` or at the value after it.
		colon := i
		if failed.Type != token.MappingValueType {
			colon = j
		}
		key := previous(colon)
		if colon < 0 || tokens[colon].Type != token.MappingValueType || key < 0 {
			return nil
		}
		switch tokens[key].Type {
		case token.StringType, token.SingleQuoteType, token.DoubleQuoteType, token.IntegerType, token.BoolType, token.NullType, token.FloatType:
		default:
			return nil
		}
		start := withProperties(key)
		if k := previous(start); k >= 0 && tokens[k].Type == token.MappingKeyType && tokens[k].Position.Line == tokens[colon].Position.Line && tokens[start].Position.Line == tokens[colon].Position.Line {
			return tokens[start]
		}
	}
	return nil
}

// yamlFirstPassBefore reports whether the first document, before at (a
// document marker or content past the document's end that announcements.yml
// refuses), has something sb refuses before reaching at: a mapping key that
// is an alias to a list or a mapping, an anchor defined twice, or an alias
// to no anchor defined before it. Which of those is reported is
// loadAnnouncements' choice, in document order; sb reports an anchor defined
// twice before an earlier such key (a known difference).
func yamlFirstPassBefore(documents []*Node, at Span) bool {
	if len(documents) == 0 {
		return false
	}
	if key := yamlCollectionAliasKey(documents[:1], true); key != nil && key.Span.Start < at.Start {
		return true
	}
	_, _, _, refusal := yamlAnchors(documents[0])
	return refusal != nil && refusal.node.Span.Start < at.Start
}

// yamlCollectionAliasKey is the first mapping key, in document order, that
// is an alias to a list or a mapping, one that has ended or one still open
// around the alias (`x: &k {? *k : v}`), or nil. Ansible's loader refuses
// such a key ("found unhashable key"), and so does sb's reader of every
// config file. The key of an `!!omap` or `!!pairs` item is the exception
// unless ordered (announcements.yml, which follows sb): Ansible's loader
// keeps it in a pair without hashing it. It refuses only an alias to the
// item itself, which it then builds as a mapping, or to an `!!omap` or
// `!!pairs` it is still building ("found unconstructable recursive node").
// That loader builds an `!!omap` or `!!pairs`, its items' keys and values,
// and any `!!omap` or `!!pairs` among them at once, but fills a plain
// mapping or list later, after the enclosing one is built: so such an
// `!!omap` counts only on a path of those, not past a plain collection.
// Each document has its own anchors.
func yamlCollectionAliasKey(documents []*Node, ordered bool) *Node {
	var found *Node
	var defined map[string]*Node
	pairs := func(n *Node) bool {
		return n.Kind == "sequence" && (yamlTag(n) == yamlCoreTag+"omap" || yamlTag(n) == yamlCoreTag+"pairs")
	}
	// The !!omap and !!pairs nodes around the walk are numbered by their
	// nesting (open, depth). Those numbered eager or more are the ones the
	// loader is building at once around the node being walked: a plain
	// mapping or list raises eager past every one around it.
	open := map[*Node]int{}
	depth, eager := 0, 0
	building := func(target *Node) bool {
		at, ok := open[target]
		return ok && at >= eager
	}
	// walk checks n's keys. item is whether n is an !!omap or !!pairs item,
	// whose keys Ansible's loader doesn't hash.
	var walk func(n *Node, item bool)
	walk = func(n *Node, item bool) {
		if n == nil || found != nil {
			return
		}
		if n.Anchor != "" {
			// An anchor names its node from its start: an alias inside the
			// node names it too.
			defined[n.Anchor] = n
		}
		// An item's key and value are built with its !!omap or !!pairs; a
		// plain mapping's or list's contents later, on their own.
		if pairs(n) {
			open[n] = depth
			depth++
			defer func() {
				depth--
				delete(open, n)
			}()
		} else if !item {
			saved := eager
			eager = depth
			defer func() { eager = saved }()
		}
		for _, entry := range n.Entries {
			if key := entry.Key; key != nil && key.Kind == "alias" {
				target := defined[key.Value]
				if target != nil && (target.Kind == "mapping" || target.Kind == "sequence") &&
					(!item || target == n || building(target)) {
					found = key
					return
				}
			}
			walk(entry.Key, false)
			walk(entry.Value, false)
		}
		items := !ordered && pairs(n)
		for _, each := range n.Items {
			walk(each, items)
		}
	}
	for _, document := range documents {
		defined = map[string]*Node{}
		walk(document, false)
	}
	return found
}

// aliasPropertyError is a tag or an anchor on an alias, which YAML doesn't
// allow: an alias has no properties of its own. The parser takes it, but
// Ansible's loader and sb refuse it as a syntax error at the alias.
type aliasPropertyError struct{ alias Span }

func (aliasPropertyError) Error() string { return aliasPropertyMessage }

// GetMessage is the message without a position, as the parser's errors
// give it.
func (aliasPropertyError) GetMessage() string { return aliasPropertyMessage }

const aliasPropertyMessage = "an alias can't have a tag or an anchor (YAML gives an alias no properties of its own)"

// Template location is independent of the chosen source root. An absolute or
// narrowed-root path can prove read-only eligibility without proving a role
// owner whose context would be outside that root.
func templateLocation(filename string) bool {
	if strings.HasSuffix(filename, ".j2") {
		return true
	}
	parts := strings.Split(filename, "/")
	for i, part := range parts {
		if part == "roles" && i+3 < len(parts) && parts[i+2] == "templates" {
			return true
		}
		if part == "resources" && i+2 < len(parts) && parts[i+1] == "templates" {
			return true
		}
	}
	return false
}
