package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// check --fix rewrites the conformance corpus's literal patterns
// (invalid-literal-pattern.yml, classified by the real regex checker) to
// folder and file in a Saltbox checkout: only each key's _match goes, every
// other byte stays, and a second run changes nothing.
func TestCheckFixesAnnouncementLiteralPatterns(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("..", "lint", "testdata", "announcements", "cases", "invalid-literal-pattern.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var corpusCase struct {
		File string `yaml:"file"`
	}
	if err := yaml.Unmarshal(fixture, &corpusCase); err != nil {
		t.Fatal(err)
	}
	before := corpusCase.File
	after := before
	for _, pair := range [][2]string{
		{`folder_match: "{appdata}/sonarr-uhd"`, `folder: "{appdata}/sonarr-uhd"`},
		{`file_match: "/srv/a/b"`, `file: "/srv/a/b"`},
		{`folder_match: "{appdata}"`, `folder: "{appdata}"`},
		{`folder_match: "/srv/a#b&c~d]e}f"`, `folder: "/srv/a#b&c~d]e}f"`},
		{`file_match: "/srv/café"`, `file: "/srv/café"`},
	} {
		if strings.Count(after, pair[0]) != 1 {
			t.Fatalf("the fixture doesn't hold %q once", pair[0])
		}
		after = strings.Replace(after, pair[0], pair[1], 1)
	}

	root := t.TempDir()
	schema, err := os.ReadFile(filepath.Join("..", "lint", "testdata", "role-metadata", "saltbox_role.v1.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"saltbox.yml":                        "- hosts: localhost\n",
		"schema/saltbox_role.v1.schema.json": string(schema),
		"announcements.yml":                  before,
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)

	var result struct {
		Diagnostics []struct {
			RuleID  string `json:"rule_id"`
			Message string `json:"message"`
		} `json:"diagnostics"`
	}
	code, out, stderr := invoke(t, "", "check", "announcements.yml", "--format", "json")
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("%d %q %q: %v", code, out, stderr, err)
	}
	if code != 1 || stderr != "" || len(result.Diagnostics) != 5 {
		t.Fatalf("before: %d %q %q, want five ANN-C040", code, out, stderr)
	}
	for _, d := range result.Diagnostics {
		if d.RuleID != "announcements-conditions" || !strings.HasSuffix(d.Message, " [ANN-C040]") {
			t.Fatalf("before: %q, want only ANN-C040", out)
		}
	}

	for run := range 2 {
		code, out, stderr = invoke(t, "", "check", "announcements.yml", "--fix", "--format", "json")
		if code != 0 || stderr != "" || strings.TrimSpace(out) != `{"schema_version":2,"diagnostics":[],"fixes":[]}` {
			t.Fatalf("run %d: %d %q %q", run+1, code, out, stderr)
		}
		data, err := os.ReadFile(filepath.Join(root, "announcements.yml"))
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != after {
			t.Fatalf("run %d wrote\n%s\nwant\n%s", run+1, data, after)
		}
	}
}
