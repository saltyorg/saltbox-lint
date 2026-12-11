// Package lint analyzes Saltbox and Sandbox sources without executing them.
package lint

import (
	"os"

	"github.com/saltyorg/saltbox-lint/yamlindex"
)

// Span is a half-open range of UTF-8 byte offsets in the original source.
type Span struct{ Start, End int }

// Position uses one-based lines and Unicode code point columns.
type Position struct{ Line, Column int }

// Node is a source-preserving view of YAML syntax. Aliases remain references;
// they are not expanded into copied mappings. Styles are plain, single-quoted,
// double-quoted, literal, folded, block, or flow. Spans include tag/anchor prefixes.
type Node struct {
	Kind, Value, Style, Tag, Anchor string
	Span                            Span
	Entries                         []Entry
	Items                           []*Node
	// Scalar action arguments retain their original scalar's membership and a
	// byte map after Ansible unquoting/escape decoding. These views are rebuilt
	// by TasksIn; they never replace or cache entries in the public source tree.
	scalarOrigin *Node
	scalarMap    []Span
}
type Entry struct{ Key, Value *Node }

// Get returns the first mapping value with the given scalar key.
func (n *Node) Get(key string) *Node {
	if n == nil {
		return nil
	}
	for _, e := range n.Entries {
		if e.Key != nil && e.Key.Value == key {
			return e.Value
		}
	}
	return nil
}

type Kind string

const (
	Generic   Kind = "generic"
	Defaults  Kind = "defaults"
	Tasks     Kind = "tasks"
	Handlers  Kind = "handlers"
	Vars      Kind = "vars"
	Inventory Kind = "inventory"
	Playbook  Kind = "playbook"
	Template  Kind = "template"
	// RoleMetadata is roles/<role>/meta/saltbox_role.yml; RetiredRole is
	// roles_retired/<role>.yml, the metadata of a removed role.
	RoleMetadata Kind = "role-metadata"
	RetiredRole  Kind = "retired-role"
	// Announcements is announcements.yml at the root of a Saltbox or Sandbox
	// checkout, read as Saltbox's announcements contract describes it.
	Announcements Kind = "announcements"
)

type Source struct {
	// ExclusionReason marks an explicit snapshot retained only for identity and
	// invalidation. Its bytes are never parsed, linted or used as role context.
	ExclusionReason        string
	Path                   string
	Data                   []byte
	Kind                   Kind
	Role, RolePath         string
	Documents              []*Node
	parseDiagnostics       []Diagnostic
	lineStarts             []int
	yamlComments           []Span
	yamlDocumentBoundaries []Span
	// documentProblem is where role metadata, which sb reads as one YAML
	// document, has another document or content past its end marker
	// (yamlDocumentProblem); it is empty for a single document.
	documentProblem   string
	documentProblemAt Span
	sourceIndex       *yamlindex.Index
	// Disk write authority comes only from the file opened by the loader.
	// Parsed values and editor overlays have no physical write authority.
	diskIdentity *sourceDiskIdentity
	// Loaded templates retain their context owner, not cached derived facts.
	// Admission is rechecked against current tasks on every scan.
	templateProject *Project
	// The admitted read identity is separate from the selected diagnostic path.
	// Template aliases share ownership only for this invocation's same snapshot.
	templatePath string
	// Original admitted spellings retain lexical role configuration even after
	// a directory alias has been resolved or a canonical editor snapshot used.
	templateSpellings []string
}

type sourceDiskIdentity struct {
	path               string
	root, parent, file os.FileInfo
}

// YAMLComments returns exact source spans for comments recognized by the YAML
// lexer. Quoted and block-scalar hash text is not a YAML comment.
func (s *Source) YAMLComments() []Span {
	if s == nil {
		return nil
	}
	return append([]Span(nil), s.yamlComments...)
}

type RelatedLocation struct {
	Path, Message string
	Span          Span
}
type Edit struct {
	Span Span
	Text string
}
type Fix struct {
	fixRules []string
	Message  string
	Edits    []Edit
}

// Preview is a display-only suggestion. It never authorizes automatic edits.
// Every edit targets the diagnostic primary source, using its original bytes.
type Preview struct {
	Edits []Edit
}
type Diagnostic struct {
	fixDecision *FixDecision
	// sequence numbers, from 1, the findings a rule reports at one place
	// more than once, such as a message's Markdown problems: each is kept,
	// even when two read alike, and they stay in the rule's order. 0 for
	// every other finding.
	sequence                                  int
	Path, RuleID, Severity, Message, Expected string
	// Code is a contract's stable problem code, such as ANN-C040, for rules
	// that check a contract with codes of its own; empty for every other
	// rule. SARIF gives it as the result's "code" property. check's JSON
	// (schema 2) has no field for it: its diagnostic fields are fixed, and
	// these rules' messages end with the code, as "[ANN-C040]".
	Code    string `json:",omitempty"`
	Span    Span
	Related []RelatedLocation
	Preview *Preview
	Fix     *Fix
	// contract places a contract's problem in its entry, for an identity
	// that doesn't move when entries are added or the wording changes.
	contract *contractPlace
}

// contractPlace is where an announcement entry's problem is: the entry's
// date and title and how many entries before it share both, the place in
// the entry, and how many findings of the rule before it share all of
// that and the code.
type contractPlace struct {
	date, title string
	twin        int
	place       string
	occurrence  int
}

// ContractIdentity identifies a contract problem found in an entry of an
// announcements file by its entry's date and title, the place in the entry
// and its occurrence there, without the entry's number or the message's
// wording; nil for every other finding.
func (d Diagnostic) ContractIdentity() []any {
	if d.contract == nil {
		return nil
	}
	return []any{d.contract.date, d.contract.title, d.contract.twin, d.contract.place, d.contract.occurrence}
}

type Rule struct {
	structural                                        *structuralFixProvider
	ID, Summary, Explanation, GoodExample, BadExample string
	Kinds                                             []Kind
	Scope                                             string
	Context                                           []ContextRequirement
	Fixable                                           bool
	Check                                             func(*Project, *Source) []Diagnostic
}
type Project struct {
	excluded             map[string]bool
	selectionSpellings   []selectionSpelling
	referenceDirectories map[string][]string
	referenceFiles       []string
	discoverable         map[string]bool
	// explicit records sources selected by a named file target or stdin.
	// Directory and changed selection never grant or remove this status.
	explicit    map[string]bool
	identity    []DependencyFile
	discovery   []DependencyFile
	directories map[string]string
	analysis    *analysis
	saltbox     *externalSaltbox
	// reportsConfiguration is set when the whole project is checked without
	// analysis records, as CI does. Only then can configuration entries be
	// reported unused: the selection saw every source, and no analysis record
	// needs to cover the configuration file.
	reportsConfiguration bool
	roleSchemas          map[string][]byte
	configuration        projectConfiguration
	Root, Name           string
	Sources              map[string]*Source
	Selected             map[string]bool
	Diagnostics          []Diagnostic
	// Notes are operational remarks for stderr, never findings.
	Notes        []string
	Dependencies *AnalysisRecord
	Selection    *SelectionRecord
}
type Options struct {
	referenceContext    bool
	Root                string
	Paths               []string
	StdinFilename       string
	StdinSourceFilename string
	Stdin               []byte
	IncludeAnalysis     bool
	Statistics          *LoadStatistics
	ChangedSince        string
	allowEmpty          bool
	// SaltboxRoot is the Saltbox checkout a Sandbox project reads; it must be
	// a checkout when set. Without it, SaltboxRootRequired (CI) fails the
	// load, and otherwise SaltboxRootDefault is used when it is a checkout.
	SaltboxRoot         string
	SaltboxRootDefault  string
	SaltboxRootRequired bool
}
type Change struct {
	fixRules      []string
	fixEdits      []Edit
	Path          string
	Before, After []byte
}

// ReportSource returns the source a finding at path is reported in: a project
// source, or the parsed .saltbox-lint file for configuration findings.
func (p *Project) ReportSource(path string) *Source {
	if source := p.Sources[path]; source != nil {
		return source
	}
	if path == configurationPath && p.reportsConfiguration {
		return p.configuration.source
	}
	return nil
}
