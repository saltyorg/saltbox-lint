package lint

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Announcement files are read by the contract's own YAML rules, sb's, fixed
// for version 1 (Saltbox's schema/announcements.v1.md, "Reading the file"):
// one document libyaml 0.2.5 parses, YAML 1.1 implicit types and the tags it
// lists. They were drawn from what ansible-core 2.22.0's loader (PyYAML's
// SafeLoader plus Ansible's !unsafe and !vault) accepts, and differ from it
// chiefly in duplicate keys and sb's reader limits. The source parser
// supplies the syntax tree; this file decides what would be constructed from
// it, as sb's port of PyYAML's resolver.py and constructor.py and
// ansible-core's constructor (sb-rust crates/cli-core/src/config/yaml/
// construct.rs) does.

const yamlCoreTag = "tag:yaml.org,2002:"

// yaml11Implicit are PyYAML's implicit resolvers in resolver.py's order; the
// first that matches gives a plain scalar its type.
var yaml11Implicit = []struct {
	name    string
	pattern *regexp.Regexp
}{
	{"bool", regexp.MustCompile(`^(?:yes|Yes|YES|no|No|NO|true|True|TRUE|false|False|FALSE|on|On|ON|off|Off|OFF)$`)},
	{"float", regexp.MustCompile(`^(?:[-+]?(?:[0-9][0-9_]*)\.[0-9_]*(?:[eE][-+][0-9]+)?|\.[0-9][0-9_]*(?:[eE][-+][0-9]+)?|[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+\.[0-9_]*|[-+]?\.(?:inf|Inf|INF)|\.(?:nan|NaN|NAN))$`)},
	{"int", regexp.MustCompile(`^(?:[-+]?0b[0-1_]+|[-+]?0[0-7_]+|[-+]?(?:0|[1-9][0-9_]*)|[-+]?0x[0-9a-fA-F_]+|[-+]?[1-9][0-9_]*(?::[0-5]?[0-9])+)$`)},
	{"merge", regexp.MustCompile(`^(?:<<)$`)},
	{"null", regexp.MustCompile(`^(?:~|null|Null|NULL|)$`)},
	{"timestamp", regexp.MustCompile(`^(?:[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]|[0-9][0-9][0-9][0-9]-[0-9][0-9]?-[0-9][0-9]?(?:[Tt]|[ \t]+)[0-9][0-9]?:[0-9][0-9]:[0-9][0-9](?:\.[0-9]*)?(?:[ \t]*(?:Z|[-+][0-9][0-9]?(?::[0-9][0-9])?))?)$`)},
	{"value", regexp.MustCompile(`^(?:=)$`)},
}

// yaml11ImplicitType is the core type YAML 1.1 gives a plain scalar, or "str".
// Python's $ also matches before a final line break, so a text ending in one
// resolves as without it, unless nothing is left: PyYAML picks resolvers by
// the first character, and a lone line break has none.
func yaml11ImplicitType(text string) string {
	line, trimmed := strings.CutSuffix(text, "\n")
	for _, resolver := range yaml11Implicit {
		if resolver.pattern.MatchString(text) || trimmed && line != "" && resolver.pattern.MatchString(line) {
			return resolver.name
		}
	}
	return "str"
}

// yamlTag is a node's tag as the loader resolves it: the core prefix for !!
// and verbatim core tags, other tags as written. Tags with other handles are
// kept as written, which no constructor matches.
func yamlTag(n *Node) string {
	tag := n.Tag
	switch {
	case strings.HasPrefix(tag, "!!"):
		return yamlCoreTag + tag[2:]
	case strings.HasPrefix(tag, "!<") && strings.HasSuffix(tag, ">"):
		return tag[2 : len(tag)-1]
	}
	return tag
}

// yamlConstructed are the tags sb constructs, as Ansible's loader does
// (PyYAML's SafeConstructor and ansible-core's constructor). A non-specific
// ! resolves as if untagged.
var yamlConstructed = map[string]string{
	yamlCoreTag + "binary":         "scalar",
	yamlCoreTag + "bool":           "scalar",
	yamlCoreTag + "float":          "scalar",
	yamlCoreTag + "int":            "scalar",
	yamlCoreTag + "null":           "scalar",
	yamlCoreTag + "python/unicode": "scalar",
	yamlCoreTag + "str":            "scalar",
	yamlCoreTag + "timestamp":      "scalar",
	yamlCoreTag + "omap":           "sequence",
	yamlCoreTag + "pairs":          "sequence",
	yamlCoreTag + "seq":            "sequence",
	yamlCoreTag + "map":            "mapping",
	yamlCoreTag + "python/dict":    "mapping",
	yamlCoreTag + "set":            "mapping",
	"!unsafe":                      "",
	"!vault":                       "",
	"!vault-encrypted":             "",
}

// yamlNodeKind is a node's YAML kind: scalar, sequence, mapping or alias.
func yamlNodeKind(n *Node) string {
	switch n.Kind {
	case "mapping", "sequence", "alias":
		return n.Kind
	}
	return "scalar"
}

// yamlSelfAliasMessage is sb's words for an alias inside its own anchor's
// collection (sb-rust's crates/ops/src/announcements.rs, decision D35 of
// its announcement conditions spec): Ansible's loader builds a structure
// that holds itself, and saphyr, which records an anchor when its
// collection ends, a bad value; sb refuses the announcements file instead.
const yamlSelfAliasMessage = "syntax error: an alias inside its own anchor"

const yamlSelfAliasHint = "Alias a list or a mapping only after it ends: sb refuses an alias inside its own anchor, which would make the collection hold itself."

// yamlRefusal is why the loader would not construct a node: a syntax-like
// refusal (ANN-F001: no constructor) or a value that doesn't fit its type
// (ANN-F004).
type yamlRefusal struct {
	code, message string
	node          *Node
}

// yamlScalarOutcome is what the loader makes of a scalar.
type yamlScalarOutcome int

const (
	yamlTaken yamlScalarOutcome = iota
	yamlMergeKey
	yamlRefused
)

// yamlScalar decides a scalar's construction. A plain untagged scalar, and one
// tagged !, !unsafe or !vault in any style, is resolved as YAML 1.1 resolves
// it; !vault then needs a string. A core tag's constructor must take the
// text. flattenedKey is a key of a mapping construct_mapping builds, whose
// flatten_mapping reads a << key as a merge key and a = key as text.
func yamlScalar(tag string, plain bool, text string, flattenedKey bool) (yamlScalarOutcome, string, string) {
	keysRead, vault := false, ""
	switch {
	case tag == "" && plain:
		keysRead = true
	case tag == "":
		return yamlTaken, "", ""
	case tag == "!":
		keysRead = true
	case tag == "!unsafe":
	case tag == "!vault" || tag == "!vault-encrypted":
		vault = tag
	default:
		name, core := strings.CutPrefix(tag, yamlCoreTag)
		if !core {
			return yamlTaken, "", ""
		}
		switch want := yamlConstructed[tag]; {
		case want == "scalar" && !yamlScalarFits(name, text):
			return yamlRefused, announcementFieldType, "a value that doesn't fit its tag `!!" + name + "` (Ansible's YAML loader refuses it)"
		case want != "" && want != "scalar":
			return yamlRefused, announcementFieldType, "a scalar tagged `!!" + name + "`, which Ansible's YAML loader reads only on a " + want
		}
		return yamlTaken, "", ""
	}
	implicit := yaml11ImplicitType(text)
	switch {
	case implicit == "merge" && keysRead && flattenedKey:
		return yamlMergeKey, "", ""
	case implicit == "value" && keysRead && flattenedKey:
		return yamlTaken, "", ""
	case implicit == "merge" || implicit == "value":
		written := map[string]string{"merge": "<<", "value": "="}[implicit]
		return yamlRefused, announcementYAMLSyntax, "a `" + written + "` value is YAML 1.1's " + implicit + " tag, which Ansible's YAML loader has no constructor for (quote it, untagged or tagged `!!str`)"
	case implicit != "str" && !yamlScalarFits(implicit, text):
		return yamlRefused, announcementFieldType, "a value YAML 1.1 reads as `!!" + implicit + "` that doesn't fit it (Ansible's YAML loader refuses it; quote it, untagged or tagged `!!str`, to keep it text)"
	case implicit != "str" && vault != "":
		return yamlRefused, announcementFieldType, "a `" + vault + "` value YAML 1.1 reads as `!!" + implicit + "`, not a string (Ansible's YAML loader refuses it)"
	}
	return yamlTaken, "", ""
}

// yamlScalarFits reports whether the constructor of a core scalar type takes
// text: construct_yaml_bool, _int, _float, _timestamp and _binary; str, null
// and python/unicode take any text.
func yamlScalarFits(name, text string) bool {
	switch name {
	case "bool":
		switch strings.ToLower(text) {
		case "yes", "no", "true", "false", "on", "off":
			return true
		}
		return false
	case "int":
		return pythonYAMLInt(text)
	case "float":
		return pythonYAMLFloat(text)
	case "timestamp":
		return pythonYAMLTimestamp(text)
	case "binary":
		return pythonBase64(text)
	}
	return true
}

func withoutSign(text string) string {
	if strings.HasPrefix(text, "-") || strings.HasPrefix(text, "+") {
		return text[1:]
	}
	return text
}

// pythonYAMLInt is construct_yaml_int: underscores dropped, one sign, then 0,
// 0b, 0x, a leading 0 (octal), sexagesimal parts, or decimal, each read by
// Python's int().
func pythonYAMLInt(text string) bool {
	value := withoutSign(strings.ReplaceAll(text, "_", ""))
	switch {
	case value == "0":
		return true
	case strings.HasPrefix(value, "0b"):
		return pythonInt(value[2:], 2)
	case strings.HasPrefix(value, "0x"):
		return pythonInt(value[2:], 16)
	case strings.HasPrefix(value, "0"):
		return pythonInt(value, 8)
	case strings.Contains(value, ":"):
		for part := range strings.SplitSeq(value, ":") {
			if !pythonInt(part, 10) {
				return false
			}
		}
		return true
	}
	return pythonInt(value, 10)
}

// pythonInt is Python's int(text, base) on ASCII digits: white space around,
// a sign, the base's own prefix for 2, 8 and 16, then at least one digit.
func pythonInt(text string, base int) bool {
	text = withoutSign(strings.TrimSpace(text))
	prefixes := map[int]string{2: "0b", 8: "0o", 16: "0x"}
	if prefix, ok := prefixes[base]; ok && len(text) >= 2 && strings.EqualFold(text[:2], prefix) {
		text = text[2:]
	}
	if text == "" {
		return false
	}
	for _, c := range text {
		if c > 0x7f {
			return false
		}
		digit, err := strconv.ParseInt(string(c), 36, 8)
		if err != nil || int(digit) >= base {
			return false
		}
	}
	return true
}

var pythonFloatText = regexp.MustCompile(`^[-+]?(?:(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:e[-+]?[0-9]+)?|inf|infinity|nan)$`)

// pythonYAMLFloat is construct_yaml_float: underscores dropped, lower case, one
// sign, then .inf, .nan, sexagesimal parts, or what Python's float() reads.
func pythonYAMLFloat(text string) bool {
	value := withoutSign(strings.ToLower(strings.ReplaceAll(text, "_", "")))
	if value == ".inf" || value == ".nan" {
		return true
	}
	for part := range strings.SplitSeq(value, ":") {
		if !pythonFloatText.MatchString(strings.TrimSpace(part)) {
			return false
		}
	}
	return true
}

var pythonTimestamp = regexp.MustCompile(`^([0-9]{4})-([0-9]{1,2})-([0-9]{1,2})(?:(?:[Tt]|[ \t]+)([0-9]{1,2}):([0-9]{2}):([0-9]{2})(?:\.[0-9]*)?(?:[ \t]*(?:Z|[-+]([0-9]{1,2})(?::([0-9]{2}))?))?)?$`)

// pythonYAMLTimestamp is construct_yaml_timestamp: PyYAML's pattern matches
// and Python's date, time and timezone take the parts: a real date from year
// 1, a time within the day, an offset under 24 hours.
func pythonYAMLTimestamp(text string) bool {
	text = strings.TrimSuffix(text, "\n")
	parts := pythonTimestamp.FindStringSubmatch(text)
	if parts == nil {
		return false
	}
	number := func(i int) int {
		value, _ := strconv.Atoi(parts[i])
		return value
	}
	year, month, day := number(1), number(2), number(3)
	if year == 0 || !realDate(year, month, day) {
		return false
	}
	if parts[4] != "" && (number(4) > 23 || number(5) > 59 || number(6) > 59) {
		return false
	}
	return parts[7] == "" || number(7)*60+number(8) < 24*60
}

// realDate reports whether a year, month and day name a calendar date.
func realDate(year, month, day int) bool {
	if month < 1 || month > 12 || day < 1 {
		return false
	}
	date := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	return date.Year() == year && int(date.Month()) == month && date.Day() == day
}

// pythonBase64 is construct_yaml_binary's base64.decodebytes: ASCII text whose
// data characters, others skipped, leave no single one over a group of four,
// and two or three only with enough = after the last of them.
func pythonBase64(text string) bool {
	data := func(c byte) bool {
		return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/'
	}
	count, padding := 0, 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c > 0x7f {
			return false
		}
		if data(c) {
			count++
			padding = 0
		} else if c == '=' {
			padding++
		}
	}
	switch left := count % 4; left {
	case 0:
		return true
	case 1:
		return false
	default:
		return left+padding >= 4
	}
}

// yamlWants is what a node's place asks of it: a merge key's value is a
// mapping or a list of mappings, each item of that list a mapping, and each
// item of an !!omap or !!pairs a mapping of one key.
type yamlWants int

const (
	yamlAnything yamlWants = iota
	yamlMergeValue
	yamlMergeItem
	yamlOneKey
)

// yamlConstruction walks a document in order and keeps the first node the
// loader would refuse, as PyYAML stops at the first error. self are the
// aliases inside their own anchor's collection, which sb's pre-pass passes
// where they are: it knows an anchor's shape only once its node ends.
type yamlConstruction struct {
	anchors map[*Node]*Node
	self    map[*Node]bool
	refused *yamlRefusal
}

// yamlAnchors maps each alias node to the node its anchor names, in document
// order, and gives the aliases inside the collection they name, whose
// anchor is still open there at any depth (`&a [&b [*a]]` too), and the
// first of them. YAML has no forward alias, so every cycle has one.
// PyYAML's composer refuses an anchor defined twice and an alias to an
// anchor not yet defined.
func yamlAnchors(root *Node) (map[*Node]*Node, map[*Node]bool, *Node, *yamlRefusal) {
	defined := map[string]*Node{}
	aliases := map[*Node]*Node{}
	self := map[*Node]bool{}
	var first *Node
	open := map[*Node]bool{}
	var refusal *yamlRefusal
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil || refusal != nil {
			return
		}
		if n.Anchor != "" {
			if _, twice := defined[n.Anchor]; twice {
				refusal = &yamlRefusal{announcementYAMLSyntax, "the anchor `&" + n.Anchor + "` is defined twice (Ansible's YAML loader refuses it)", n}
				return
			}
			// The composer registers an anchor before composing what it holds.
			defined[n.Anchor] = n
		}
		if n.Kind == "alias" {
			target := defined[n.Value]
			if target == nil {
				refusal = &yamlRefusal{announcementYAMLSyntax, "the alias `*" + n.Value + "` names no anchor before it", n}
				return
			}
			aliases[n] = target
			if open[target] {
				self[n] = true
				if first == nil {
					first = n
				}
			}
			return
		}
		open[n] = true
		for _, entry := range n.Entries {
			walk(entry.Key)
			walk(entry.Value)
		}
		for _, item := range n.Items {
			walk(item)
		}
		delete(open, n)
	}
	walk(root)
	return aliases, self, first, refusal
}

// deref follows an alias to its anchored node.
func (c *yamlConstruction) deref(n *Node) *Node {
	if n != nil && n.Kind == "alias" {
		return c.anchors[n]
	}
	return n
}

func (c *yamlConstruction) refuse(code, message string, n *Node) {
	if c.refused == nil {
		c.refused = &yamlRefusal{code, message, n}
	}
}

// wanted checks a node against what its place asks of it.
func (c *yamlConstruction) wanted(n *Node, wants yamlWants, tag string) {
	target := c.deref(n)
	if target == nil || c.self[n] {
		// sb's pre-pass has no shape yet for an alias inside its own
		// anchor; the file is refused for the alias itself after it.
		return
	}
	shape := "a scalar"
	switch target.Kind {
	case "mapping":
		shape = "a mapping of " + strconv.Itoa(len(target.Entries)) + " keys"
	case "sequence":
		shape = "a sequence"
	}
	switch wants {
	case yamlMergeValue:
		switch target.Kind {
		case "mapping":
		case "sequence":
			if n.Kind == "alias" {
				// sb's pre-pass reads an alias by its anchor's shape, noted
				// when the list ended: a list of mappings or a list of
				// other nodes, refused at the alias. PyYAML's
				// flatten_mapping refuses the first item that isn't a
				// mapping, at that item, in the same files.
				for _, item := range target.Items {
					if it := c.deref(item); it == nil || it.Kind != "mapping" || c.self[item] {
						c.refuse(announcementFieldType, "a merge key (`<<`) takes a mapping or a list of mappings, not a list of other nodes (Ansible's YAML loader refuses it)", n)
						return
					}
				}
				return
			}
			// A list written here: the first item that isn't a mapping, at
			// that item.
			for _, item := range target.Items {
				c.wanted(item, yamlMergeItem, tag)
			}
		default:
			c.refuse(announcementFieldType, "a merge key (`<<`) takes a mapping or a list of mappings, not "+shape+" (Ansible's YAML loader refuses it)", n)
		}
	case yamlMergeItem:
		if target.Kind != "mapping" {
			c.refuse(announcementFieldType, "a merge key's (`<<`) list holds only mappings (Ansible's YAML loader refuses it)", n)
		}
	case yamlOneKey:
		if target.Kind != "mapping" || len(target.Entries) != 1 {
			c.refuse(announcementFieldType, "an item of `"+tag+"` is a mapping of one key, not "+shape+" (Ansible's YAML loader refuses it)", n)
		}
	}
}

// node checks n and what it holds. asKey and flattened describe its place: a
// key of a mapping construct_mapping builds. It reports whether n is a merge
// key, whose value is then a merge value.
func (c *yamlConstruction) node(n *Node, wants yamlWants, oneKeyTag string, asKey, flattened bool) bool {
	if n == nil || c.refused != nil {
		return false
	}
	c.wanted(n, wants, oneKeyTag)
	if c.refused != nil || n.Kind == "alias" {
		return false
	}
	merge := false
	// A merge key's value, an item of its list and an !!omap or !!pairs item
	// are never constructed by their own tag.
	if wants == yamlAnything {
		tag := yamlTag(n)
		kind := yamlNodeKind(n)
		want, known := yamlConstructed[tag]
		switch {
		case tag != "" && tag != "!" && !known:
			c.refuse(announcementYAMLSyntax, "a tag Ansible's YAML loader has no constructor for (it takes the YAML types' tags, !unsafe and !vault)", n)
		case kind != "scalar" && (tag == "!vault" || tag == "!vault-encrypted"):
			c.refuse(announcementFieldType, "a "+kind+" tagged `"+tag+"`, which Ansible's YAML loader reads only on a scalar", n)
		case kind != "scalar" && want != "" && want != kind:
			c.refuse(announcementFieldType, "a "+kind+" tagged `!!"+strings.TrimPrefix(tag, yamlCoreTag)+"`, which Ansible's YAML loader reads only on a "+want, n)
		case kind == "scalar":
			outcome, code, message := yamlScalar(tag, n.Style == "plain", n.Value, asKey && flattened)
			switch outcome {
			case yamlRefused:
				c.refuse(code, message, n)
			case yamlMergeKey:
				merge = true
			}
		}
	}
	switch n.Kind {
	case "mapping":
		own := wants != yamlOneKey
		for _, entry := range n.Entries {
			isMerge := c.node(entry.Key, yamlAnything, "", true, own)
			valueWants := yamlAnything
			if isMerge {
				valueWants = yamlMergeValue
			}
			c.node(entry.Value, valueWants, "", false, false)
		}
	case "sequence":
		items, itemTag := yamlAnything, ""
		switch tag := yamlTag(n); {
		case wants == yamlMergeValue:
			items = yamlMergeItem
		case tag == yamlCoreTag+"omap" || tag == yamlCoreTag+"pairs":
			items, itemTag = yamlOneKey, "!!"+strings.TrimPrefix(tag, yamlCoreTag)
		}
		for _, item := range n.Items {
			c.node(item, items, itemTag, false, false)
		}
	}
	return merge
}

// yamlConstructRefusal is the first node of a document the loader would
// refuse, or nil, with the node each alias names (yamlAnchors) and the
// first alias inside its own anchor's collection, or nil. The refusals are
// the ones sb's pre-pass shares with PyYAML; it passes an alias inside its
// own anchor where it is, and refuses the announcements file for it after
// them (yamlSelfAliasMessage). The construction walk never follows an alias
// further than the node it names.
func yamlConstructRefusal(root *Node) (map[*Node]*Node, *Node, *yamlRefusal) {
	anchors, self, first, refusal := yamlAnchors(root)
	if refusal != nil {
		return anchors, first, refusal
	}
	c := &yamlConstruction{anchors: anchors, self: self}
	c.node(root, yamlAnything, "", false, false)
	return anchors, first, c.refused
}

// yaml11Value is a scalar's type and text as the loader reads it: str, bool,
// int, float, null, timestamp or binary. Quoted and block scalars are strings
// unless tagged; ! resolves in any style; !unsafe and !vault are text.
func yaml11Value(n *Node) (string, string) {
	tag := yamlTag(n)
	switch {
	case tag == "" && n.Style == "plain", tag == "!":
		return yaml11ImplicitType(n.Value), n.Value
	case tag == "", tag == "!unsafe", tag == "!vault", tag == "!vault-encrypted":
		return "str", n.Value
	}
	name := strings.TrimPrefix(tag, yamlCoreTag)
	if name == "python/unicode" {
		name = "str"
	}
	return name, n.Value
}

// yamlV3Kind is what yaml.v3 decodes a scalar to, as far as schema: needs it.
type yamlV3Kind int

const (
	yamlV3Other yamlV3Kind = iota
	yamlV3Null
	yamlV3Int
)

// yamlV3Number is a scalar as yaml.v3 (go.yaml.in/yaml/v3 v3.0.5, resolve.go
// and decode.go) decodes it into Go's interface{}, the way sb types schema:
// (sb-rust's config/src/scalar.rs): null, an integer (int64 or uint64) and
// its value, or anything else, a tag the text doesn't fit included. A quoted
// or block scalar untagged or tagged ! is a string, a plain one tagged !
// resolves as if untagged, and a tag yaml.v3 doesn't resolve leaves it a
// string. Timestamps aren't told apart: no timestamp is an integer.
func yamlV3Number(n *Node) (yamlV3Kind, *big.Int) {
	tag := yamlTag(n)
	if name, core := strings.CutPrefix(tag, yamlCoreTag); core {
		tag = "!!" + name
	}
	if tag == "!!str" || (n.Style != "plain" && (tag == "" || tag == "!")) {
		return yamlV3Other, nil
	}
	if tag == "!" {
		tag = ""
	}
	switch tag {
	case "", "!!bool", "!!int", "!!float", "!!null", "!!timestamp":
	default:
		return yamlV3Other, nil
	}
	text := n.Value
	kind, value := yamlV3Other, (*big.Int)(nil)
	switch {
	case text == "" || text == "~" || text == "null" || text == "Null" || text == "NULL":
		kind = yamlV3Null
	case text[0] == '+' || text[0] == '-' || (text[0] >= '0' && text[0] <= '9'):
		plain := strings.ReplaceAll(text, "_", "")
		if i, err := strconv.ParseInt(plain, 0, 64); err == nil {
			kind, value = yamlV3Int, big.NewInt(i)
		} else if u, err := strconv.ParseUint(plain, 0, 64); err == nil {
			kind, value = yamlV3Int, new(big.Int).SetUint64(u)
		}
	}
	// A tag that names another type (!!float on an integer is a float)
	// leaves no null and no integer.
	switch {
	case tag == "",
		kind == yamlV3Null && tag == "!!null",
		kind == yamlV3Int && tag == "!!int":
		return kind, value
	}
	return yamlV3Other, nil
}

// yamlAliasLimit is sb's YAML loader's budget for the nodes aliases copy:
// saphyr 0.3.3's DEFAULT_ALIAS_LIMIT (src/loader.rs), which sb-rust's
// sb-config (crates/config/src/parse.rs, loader) leaves at its default.
const yamlAliasLimit = 100_000

// yamlAliasBudgetMessage is sb's words, after "syntax error: ", for a file
// whose aliases copy more than the budget.
const yamlAliasBudgetMessage = "syntax error: alias expansion exceeded the maximum node budget (possible billion-laughs attack)"

const yamlAliasBudgetHint = "Alias less: sb's YAML loader builds at most 100,000 nodes from aliases in a file; write repeated parts out, or alias smaller parts."

// yamlAliasBudget is the alias at which sb's loader stops, or nil. saphyr's
// YamlLoader (resolve_alias and count_nodes_within_budget, src/loader.rs)
// copies an anchor's subtree, as it was when the anchored node ended, at
// each alias, in document order, and fails at the first alias whose copy
// would take the nodes copied in the whole document past the budget. A
// copy's size counts the node, each item of a sequence, and each pair of a
// mapping as one plus its value; keys aren't counted, and a collection with
// a tag outside YAML's core schema (!unsafe, !, a verbatim tag) is a single
// node. The sizes are computed once per node, so the check costs the file,
// not its copies. anchors is the node each alias names (yamlAnchors); limit
// is the budget: yamlAliasLimit, as sb has it. A file with an alias inside
// its own anchor is refused before this check (yamlSelfAliasMessage).
func yamlAliasBudget(root *Node, anchors map[*Node]*Node, limit int) *Node {
	// inProgress marks a node whose size is being computed: reaching it
	// again would be an alias inside its own anchor, whose file never gets
	// here. Should one, it counts one node, so the walk always ends.
	const inProgress = -1
	sizes := map[*Node]int{}
	var size func(n *Node) int
	size = func(n *Node) int {
		if n == nil {
			// An empty value is a null scalar.
			return 1
		}
		if n.Kind == "alias" {
			return size(anchors[n])
		}
		if known, ok := sizes[n]; ok {
			if known == inProgress {
				return 1
			}
			return known
		}
		sizes[n] = inProgress
		total := 1
		if n.Tag == "" || strings.HasPrefix(n.Tag, "!!") {
			for _, entry := range n.Entries {
				total = min(total+1+size(entry.Value), limit+1)
			}
			for _, item := range n.Items {
				total = min(total+size(item), limit+1)
			}
		}
		sizes[n] = total
		return total
	}
	remaining := limit
	var stop *Node
	var walk func(n *Node)
	walk = func(n *Node) {
		if n == nil || stop != nil {
			return
		}
		if n.Kind == "alias" {
			if anchors[n] == nil {
				return
			}
			copied := size(n)
			if copied > remaining {
				stop = n
				return
			}
			remaining -= copied
			return
		}
		for _, entry := range n.Entries {
			walk(entry.Key)
			walk(entry.Value)
		}
		for _, item := range n.Items {
			walk(item)
		}
	}
	walk(root)
	return stop
}
