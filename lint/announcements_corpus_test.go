package lint

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

const announcementFixtures = "testdata/announcements"

// announcementCase is one conformance case of Saltbox's corpus
// (schema/announcements.v1.md, "The conformance corpus").
type announcementCase struct {
	Repo   string                    `yaml:"repo"`
	Own    *bool                     `yaml:"own"`
	Roles  map[string]map[string]any `yaml:"roles"`
	File   string                    `yaml:"file"`
	Expect []announcementFound       `yaml:"expect"`
}

type announcementFound struct {
	Code  string `yaml:"code"`
	Entry int    `yaml:"entry"`
	At    string `yaml:"at"`
}

func (f announcementFound) String() string {
	where := "file"
	if f.Entry > 0 {
		where = fmt.Sprintf("entry %d", f.Entry)
	}
	if f.At != "" {
		where += " at " + f.At
	}
	return f.Code + " " + where
}

// announcementCodesPending are codes whose rules this linter doesn't
// implement yet. Their expectations are left out of the comparison; nothing
// else is. The message's Markdown (ANN-E020, ANN-E021) is not checked yet;
// pattern components are not read until the regex classifier is in place
// (ANN-C030 to ANN-C032, ANN-C040).
func announcementCodesPending(code string) bool {
	switch code {
	case "ANN-E020", "ANN-E021", "ANN-C030", "ANN-C031", "ANN-C032", "ANN-C040":
		return true
	}
	return false
}

func announcementCases(t *testing.T) map[string]announcementCase {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(announcementFixtures, "cases", "*.yml"))
	if err != nil || len(names) == 0 {
		t.Fatalf("no announcement cases: %v", err)
	}
	cases := map[string]announcementCase{}
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var c announcementCase
		decoder := yaml.NewDecoder(bytes.NewReader(data))
		decoder.KnownFields(true)
		if err := decoder.Decode(&c); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		cases[filepath.Base(name)] = c
	}
	return cases
}

func TestAnnouncementFixturesMatchTheirChecksums(t *testing.T) {
	sums, err := os.Open(filepath.Join(announcementFixtures, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sums.Close() }()
	listed := map[string]bool{}
	lines := bufio.NewScanner(sums)
	for lines.Scan() {
		want, name, ok := strings.Cut(lines.Text(), "  ")
		if !ok {
			t.Fatalf("malformed line %q", lines.Text())
		}
		data, err := os.ReadFile(filepath.Join(announcementFixtures, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != want {
			t.Errorf("%s: sha256 %x, SHA256SUMS says %s", name, got, want)
		}
		listed[name] = true
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	names, _ := filepath.Glob(filepath.Join(announcementFixtures, "cases", "*.yml"))
	names = append(names, filepath.Join(announcementFixtures, "announcements.v1.schema.json"))
	for _, name := range names {
		relative, _ := filepath.Rel(announcementFixtures, name)
		if !listed[filepath.ToSlash(relative)] {
			t.Errorf("%s is not in SHA256SUMS", relative)
		}
	}
	if len(listed) != 49 {
		t.Errorf("SHA256SUMS lists %d files, want the schema and 48 cases", len(listed))
	}
}

// announcementRolePlaces are where a case's role metadata goes: the Saltbox
// checkout is <work>/saltbox and the Sandbox one <work>/sandbox.
var announcementRolePlaces = map[string][2]string{
	"saltbox":           {"saltbox", "roles"},
	"saltbox_resources": {"saltbox", "resources/roles"},
	"saltbox_retired":   {"saltbox", "roles_retired"},
	"sandbox":           {"sandbox", "roles"},
	"sandbox_retired":   {"sandbox", "roles_retired"},
}

func writeFixture(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// announcementCaseProject builds a case's tree and loads its file as a
// directory scan of its repository would select it. A file that isn't a
// repository's own (own: false) is announcements.yml at the root of a tree
// that is neither checkout: the linter checks only a root announcements.yml.
func announcementCaseProject(t *testing.T, c announcementCase) *Project {
	t.Helper()
	work := t.TempDir()
	saltbox, sandbox := filepath.Join(work, "saltbox"), filepath.Join(work, "sandbox")
	writeFixture(t, filepath.Join(saltbox, "saltbox.yml"), []byte("- hosts: localhost\n"))
	writeFixture(t, filepath.Join(sandbox, "sandbox.yml"), []byte("- hosts: localhost\n"))
	writeFixture(t, filepath.Join(saltbox, filepath.FromSlash(metadataSchemaPath)), metadataSchemaFixture(t))
	for place, roles := range c.Roles {
		where, ok := announcementRolePlaces[place]
		if !ok {
			t.Fatalf("unknown role place %q", place)
		}
		base := filepath.Join(work, where[0], filepath.FromSlash(where[1]))
		for role, metadata := range roles {
			name := filepath.Join(base, role, "meta", roleMetadataFile)
			switch {
			case strings.HasSuffix(where[1], retiredRolesDirectory):
				name = filepath.Join(base, role+".yml")
			case metadata == nil:
				// A role folder without a metadata file.
				if err := os.MkdirAll(filepath.Join(base, role), 0o755); err != nil {
					t.Fatal(err)
				}
				continue
			}
			data, err := json.Marshal(metadata)
			if err != nil {
				t.Fatal(err)
			}
			writeFixture(t, name, append(data, '\n'))
		}
	}
	repo := c.Repo
	if repo == "" {
		repo = "saltbox"
	}
	root := map[string]string{"saltbox": saltbox, "sandbox": sandbox}[repo]
	if root == "" {
		t.Fatalf("repo must be saltbox or sandbox, not %q", repo)
	}
	options := Options{SaltboxRoot: saltbox}
	if c.Own != nil && !*c.Own {
		root, options = filepath.Join(work, "elsewhere"), Options{}
	}
	if repo != "sandbox" {
		options.SaltboxRoot = ""
	}
	target := filepath.Join(root, announcementsPath)
	writeFixture(t, target, []byte(c.File))
	options.Root, options.Paths = root, []string{root}
	p, err := Load(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Selected[announcementsPath] || p.Sources[announcementsPath].Kind != Announcements {
		t.Fatalf("a directory scan does not select %s as announcements: %v", announcementsPath, p.Selected)
	}
	return p
}

var (
	announcementProblemLine    = regexp.MustCompile(`^(?:entry (\d+) \((?:.*?)\): )?(.*) \[(ANN-[FEC]\d{3})\]$`)
	announcementConditionPlace = regexp.MustCompile(`^(conditions[\w.\[\]]*): `)
	announcementPlaces         = map[string]*regexp.Regexp{
		"ANN-F002": regexp.MustCompile(`^(?:(\S+): )?duplicate key`),
		"ANN-F004": regexp.MustCompile(`^(?:(announcements\S*): )?`),
		"ANN-E001": regexp.MustCompile("^`(date|title|message)` "),
		"ANN-E004": regexp.MustCompile("^(?:`(.*)` isn't an entry key|merge keys \\(`(<<)`\\))"),
		"ANN-E010": regexp.MustCompile("^`(required_folder|required_file)` "),
	}
)

// announcementFoundIn reads a diagnostic as Saltbox's runner reads sb's
// problem lines: the code the message ends with, its entry and its place.
func announcementFoundIn(d Diagnostic) (announcementFound, error) {
	parts := announcementProblemLine.FindStringSubmatch(d.Message)
	if parts == nil || parts[3] != d.Code {
		return announcementFound{}, fmt.Errorf("message does not end with its code %s: %q", d.Code, d.Message)
	}
	found := announcementFound{Code: d.Code}
	if parts[1] != "" {
		found.Entry, _ = strconv.Atoi(parts[1])
	}
	if (found.Entry == 0) != strings.HasPrefix(d.Code, "ANN-F") {
		return found, fmt.Errorf("entry label does not match the code's scope: %q", d.Message)
	}
	place := announcementPlaces[d.Code]
	if strings.HasPrefix(d.Code, "ANN-C") {
		place = announcementConditionPlace
	}
	if place != nil {
		at := place.FindStringSubmatch(parts[2])
		if at == nil {
			return found, fmt.Errorf("no place in %q", d.Message)
		}
		for _, group := range at[1:] {
			if group != "" {
				found.At = group
			}
		}
	}
	return found, nil
}

func announcementRuleIDs() map[string]bool {
	ids := map[string]bool{}
	for _, rule := range Rules() {
		if slices.Equal(rule.Kinds, []Kind{Announcements}) {
			ids[rule.ID] = true
		}
	}
	return ids
}

// TestAnnouncementsConformanceCorpus runs every case of Saltbox's corpus and
// compares the problems found with the expected ones as a multiset, as the
// corpus's runner compares sb's.
func TestAnnouncementsConformanceCorpus(t *testing.T) {
	rules := announcementRuleIDs()
	for name, c := range announcementCases(t) {
		t.Run(name, func(t *testing.T) {
			p := announcementCaseProject(t, c)
			want := map[announcementFound]int{}
			for _, expected := range c.Expect {
				if !announcementCodesPending(expected.Code) {
					want[expected]++
				}
			}
			got := map[announcementFound]int{}
			for _, d := range Analyze(p, Rules()) {
				if d.Path != announcementsPath {
					continue
				}
				if !rules[d.RuleID] || d.Code == "" || d.Expected == "" {
					t.Errorf("not an announcements problem with a code and a hint: %+v", d)
					continue
				}
				found, err := announcementFoundIn(d)
				if err != nil {
					t.Error(err)
					continue
				}
				got[found]++
			}
			for found, n := range want {
				if got[found] < n {
					t.Errorf("expected %s, not reported (got %v)", found, got)
				}
			}
			for found, n := range got {
				if want[found] < n {
					t.Errorf("reported %s, not expected (want %v)", found, want)
				}
			}
		})
	}
}

// announcementSchemaCodes are the codes whose rules the JSON Schema states
// (schema/announcements.v1.md, "Problem codes").
var announcementSchemaCodes = map[string]bool{
	"ANN-F003": true, "ANN-F004": true, "ANN-F010": true, "ANN-F011": true,
	"ANN-E001": true, "ANN-E002": true, "ANN-E004": true, "ANN-E010": true, "ANN-E030": true,
	"ANN-C001": true, "ANN-C002": true, "ANN-C003": true, "ANN-C004": true, "ANN-C005": true, "ANN-C006": true,
	"ANN-C010": true, "ANN-C020": true, "ANN-C021": true, "ANN-C022": true, "ANN-C023": true, "ANN-C024": true,
	"ANN-C025": true, "ANN-C026": true, "ANN-C027": true,
}

// announcementJSON is a file's data as PyYAML's SafeLoader constructs it, merge
// keys merged, for the JSON Schema. A timestamp, which PyYAML makes a date,
// is a value of no JSON type, which fails every type keyword.
func announcementJSON(f *announcementsFile, n *Node) any {
	n = f.deref(n)
	switch n.Kind {
	case "mapping":
		object := map[string]any{}
		var merged []map[string]any
		for _, entry := range n.Entries {
			key := f.deref(entry.Key)
			if yamlNodeKind(key) == "scalar" && announcementMergeKey(key) {
				value := f.deref(entry.Value)
				items := []*Node{value}
				if value.Kind == "sequence" {
					items = value.Items
				}
				for _, item := range items {
					if m, ok := announcementJSON(f, item).(map[string]any); ok {
						merged = append(merged, m)
					}
				}
				continue
			}
			object[fmt.Sprint(announcementJSON(f, key))] = announcementJSON(f, entry.Value)
		}
		// Earlier merged mappings win over later ones; the mapping's own keys
		// win over all.
		for i := len(merged) - 1; i >= 0; i-- {
			for k, v := range merged[i] {
				if _, own := object[k]; !own {
					object[k] = v
				}
			}
		}
		return object
	case "sequence":
		array := []any{}
		for _, item := range n.Items {
			array = append(array, announcementJSON(f, item))
		}
		return array
	}
	kind, text := yaml11Value(n)
	switch kind {
	case "null":
		return nil
	case "bool":
		return slices.Contains([]string{"yes", "true", "on"}, strings.ToLower(text))
	case "int":
		value, _ := yaml11Int(text)
		return json.Number(value.String())
	case "float":
		value, err := strconv.ParseFloat(strings.ReplaceAll(text, "_", ""), 64)
		if err != nil {
			return struct{ float string }{text}
		}
		return value
	case "timestamp":
		return struct{ timestamp string }{text}
	}
	return text
}

// TestAnnouncementsSchemaAgreesWithCorpus checks each case's file against the
// frozen JSON Schema, as Saltbox's runner does: the schema rejects the file
// exactly when an expected problem is one whose rule the schema states.
func TestAnnouncementsSchemaAgreesWithCorpus(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(announcementFixtures, "announcements.v1.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	document, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	compiler.UseLoader(denyLoader{})
	if err := compiler.AddResource("urn:announcements", document); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("urn:announcements")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range announcementCases(t) {
		t.Run(name, func(t *testing.T) {
			s, parse := Parse(announcementsPath, []byte(c.File))
			var f *announcementsFile
			if len(parse) == 0 {
				f = loadAnnouncements(s)
			}
			refused := f == nil || len(f.problems) > 0 && slices.ContainsFunc(f.problems, func(p announcementProblem) bool {
				return p.code == announcementYAMLSyntax || p.code == announcementFieldType && !strings.HasPrefix(p.text, "announcements")
			})
			if refused {
				if !slices.ContainsFunc(c.Expect, func(e announcementFound) bool { return e.Code == "ANN-F001" || e.Code == "ANN-F004" }) {
					t.Fatalf("the file doesn't load as YAML, and no ANN-F001 or ANN-F004 is expected")
				}
				return
			}
			var instance any
			if len(s.Documents) > 0 {
				instance = announcementJSON(f, s.Documents[0])
			}
			stated := false
			for _, e := range c.Expect {
				// A merge key's ANN-E004 is the page's: the loader merges it
				// first. A quoted "<<" key stays in the entry.
				if e.Code == "ANN-E004" && e.At == "<<" && !announcementQuotedMerge(instance, e.Entry) {
					continue
				}
				stated = stated || announcementSchemaCodes[e.Code]
			}
			err := schema.Validate(instance)
			var invalid *jsonschema.ValidationError
			switch {
			case err != nil && !errors.As(err, &invalid):
				t.Fatal(err)
			case stated && err == nil:
				t.Errorf("the schema accepts the file, but an expected problem is the schema's: %v", c.Expect)
			case !stated && err != nil:
				t.Errorf("the schema rejects the file: %v", err)
			}
		})
	}
}

func announcementQuotedMerge(instance any, entry int) bool {
	root, _ := instance.(map[string]any)
	entries, _ := root["announcements"].([]any)
	if entry < 1 || entry > len(entries) {
		return false
	}
	m, _ := entries[entry-1].(map[string]any)
	_, ok := m["<<"]
	return ok
}

// yaml11Int is construct_yaml_int's value for text pythonYAMLInt accepts, as
// the runner's PyYAML reads it into the JSON the schema checks.
func yaml11Int(text string) (*big.Int, bool) {
	if !pythonYAMLInt(text) {
		return nil, false
	}
	value := strings.ReplaceAll(text, "_", "")
	sign := int64(1)
	if strings.HasPrefix(value, "-") {
		sign = -1
	}
	value = withoutSign(value)
	parse := func(digits string, base int) *big.Int {
		digits = withoutSign(strings.TrimSpace(digits))
		if len(digits) >= 2 && base != 10 && (digits[1] == 'b' || digits[1] == 'B' || digits[1] == 'o' || digits[1] == 'O' || digits[1] == 'x' || digits[1] == 'X') {
			digits = digits[2:]
		}
		result, _ := new(big.Int).SetString(digits, base)
		return result
	}
	var result *big.Int
	switch {
	case value == "0":
		result = big.NewInt(0)
	case strings.HasPrefix(value, "0b"):
		result = parse(value[2:], 2)
	case strings.HasPrefix(value, "0x"):
		result = parse(value[2:], 16)
	case strings.HasPrefix(value, "0"):
		result = parse(value, 8)
	case strings.Contains(value, ":"):
		result = big.NewInt(0)
		for part := range strings.SplitSeq(value, ":") {
			result.Mul(result, big.NewInt(60))
			result.Add(result, parse(part, 10))
		}
	default:
		result = parse(value, 10)
	}
	if result == nil {
		return nil, false
	}
	return result.Mul(result, big.NewInt(sign)), true
}
