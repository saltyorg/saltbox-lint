package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func docsFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRelativeEncodedReferenceAndRepoLinksResolveOffline(t *testing.T) {
	dir := docsFixture(t)
	writeFixture(t, filepath.Join(dir, "docs", "target (guide).md"), "# Install CLI\n\n# Install CLI\n\n<a id=\"manual\"></a>\n")
	writeFixture(t, filepath.Join(dir, "docs", "source.md"), strings.Join([]string{
		"# Source",
		"[inline](target%20%28guide%29.md#install-cli)",
		"[angle](<target (guide).md#install-cli-1>)",
		"[reference][target] and [target][] and [target] and [`target`][target]",
		"[target]: <target (guide).md#manual>",
		"[repository](https://github.com/saltyorg/saltbox-lint/blob/main/docs/target%20%28guide%29.md#install-cli)",
		"[external](https://invalid.example/not-checked)",
		"[published](https://github.com/saltyorg/saltbox-lint/blob/v0.1.0/no-local-file.md)",
		`<a href="target%20%28guide%29.md#manual">HTML</a>`,
		"```md",
		"[example](missing.md)",
		"```",
		"`[inline example](missing.md)`",
	}, "\n"))
	if errs := checkDocument(dir, "docs/source.md"); len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
}

func TestMissingFilesAnchorsReferencesAndEscapesFail(t *testing.T) {
	dir := docsFixture(t)
	writeFixture(t, filepath.Join(dir, "docs", "target.md"), "# Target\n")
	writeFixture(t, filepath.Join(dir, "docs", "source.md"), strings.Join([]string{
		"[missing](missing.md)",
		"[fragment](target.md#absent)",
		"[unknown][absent]",
		"[`unknown`][absent]",
		"[escape](../../outside.md)",
		"[repository](https://github.com/saltyorg/saltbox-lint/tree/main/absent)",
	}, "\n"))
	errs := checkDocument(dir, "docs/source.md")
	if len(errs) != 6 {
		t.Fatalf("want 6 failures, got %d: %v", len(errs), errs)
	}
	joined := strings.Join(errs, "\n")
	for _, want := range []string{"missing anchor #absent", "path escapes repository", "missing-reference:absent"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing expected failure %q in:\n%s", want, joined)
		}
	}
}

func TestAnchorSubsetAndDuplicateDisambiguation(t *testing.T) {
	got := anchors("# Hello, `world`!\n# Hello, `world`!\n~~~md\n# Hidden\n~~~\n<a id='explicit'></a>\n")
	var keys []string
	for k := range got {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"explicit", "hello-world", "hello-world-1"}) {
		t.Fatalf("unexpected anchors: %q", keys)
	}

	dup := anchors("# Same\n# Same-1\n# Same\n")
	var dupKeys []string
	for k := range dup {
		dupKeys = append(dupKeys, k)
	}
	slices.Sort(dupKeys)
	if !slices.Equal(dupKeys, []string{"same", "same-1", "same-2"}) {
		t.Fatalf("unexpected duplicate anchors: %q", dupKeys)
	}
}

func TestPlatformFreshnessNeverRewritesStaleDoc(t *testing.T) {
	path := filepath.Join(docsFixture(t), "platforms.md")
	writeFixture(t, path, "stale\n")
	expected := platformDocument(map[string][2]string{"win32-arm64": {"windows", "arm64"}}, []string{"win32-arm64"})
	if err := checkPlatforms(path, expected); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("expected stale error, got %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "stale\n" {
		t.Fatalf("checkPlatforms mutated file: %q %v", raw, err)
	}
	if !strings.Contains(expected, "saltbox-lint_VERSION_windows_arm64.zip") ||
		!strings.Contains(expected, "saltbox-lint-VERSION-win32-arm64.vsix") {
		t.Fatalf("unexpected platform document:\n%s", expected)
	}
	writeFixture(t, path, expected)
	if err := checkPlatforms(path, expected); err != nil {
		t.Fatalf("expected fresh platform doc to pass: %v", err)
	}
}

func TestPackagedCLIDocAndVSIXDocLinksResolve(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := docsFixture(t)
	cliDir := filepath.Join(dir, "cli")
	vsixDir := filepath.Join(dir, "vsix")
	for _, name := range []string{"README.md", "LICENSE"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(cliDir, name), string(data))
	}
	for _, name := range []string{"README.md", "CHANGELOG.md", "PRIVACY.md", "SUPPORT.md"} {
		data, err := os.ReadFile(filepath.Join(root, "extension", name))
		if err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(vsixDir, name), string(data))
	}
	lic, err := os.ReadFile(filepath.Join(root, "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(vsixDir, "LICENSE"), string(lic))

	for _, tc := range []struct {
		base  string
		names []string
	}{
		{cliDir, []string{"README.md"}},
		{vsixDir, []string{"README.md", "CHANGELOG.md", "PRIVACY.md", "SUPPORT.md"}},
	} {
		for _, name := range tc.names {
			p := filepath.Join(tc.base, name)
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			replaced := strings.ReplaceAll(string(raw), repositoryPrefix, "https://repository.example/")
			writeFixture(t, p, replaced)
			if errs := checkDocument(tc.base, name); len(errs) != 0 {
				t.Errorf("%s/%s: %v", tc.base, name, errs)
			}
		}
	}
}
