package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func repoConfig(t *testing.T) (string, config) {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	return root, cfg
}

func TestRenderCheckSummaryIncludesVerifiedPackagesAndArtifactLinks(t *testing.T) {
	_, cfg := repoConfig(t)
	sha := strings.Repeat("a", 40)
	pkgs := make([]any, 0, len(cfg.targets))
	for target := range cfg.targets {
		pkgs = append(pkgs, map[string]any{
			"target":   target,
			"filename": "saltbox-lint-0.4.0-" + target + ".vsix",
			"sha256":   strings.Repeat("b", 64),
		})
	}
	md, err := cfg.renderSummary("check", summaryContext{
		JobStatus:  "success",
		Commit:     sha,
		RunID:      "42",
		Attempt:    "1",
		Repository: "saltyorg/saltbox-lint",
		ServerURL:  "https://github.com",
		Steps: map[string]any{
			"checkout":             map[string]any{"outcome": "success"},
			"go_setup":             map[string]any{"outcome": "success"},
			"node_setup":           map[string]any{"outcome": "success"},
			"npm_setup":            map[string]any{"outcome": "success"},
			"workflow_lint":        map[string]any{"outcome": "success"},
			"build_package":        map[string]any{"outcome": "success"},
			"source_rebuild":       map[string]any{"outcome": "success"},
			"test_fixtures":        map[string]any{"outcome": "success"},
			"vulnerability_upload": map[string]any{"outcome": "success", "outputs": map[string]any{"artifact-url": "https://github.com/saltyorg/saltbox-lint/actions/runs/42/artifacts/101"}},
			"release_upload":       map[string]any{"outcome": "success", "outputs": map[string]any{"artifact-url": "https://github.com/saltyorg/saltbox-lint/actions/runs/42/artifacts/102"}},
		},
		PackageMetadata: map[string]any{
			"commit":   sha,
			"packages": pkgs,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## Build and package passed",
		"| Setup | Passed |",
		"Verified 6 CLI archives and 8 platform VSIX packages.",
		"[Download packages](https://github.com/saltyorg/saltbox-lint/actions/runs/42/artifacts/102)",
		"[Vulnerability evidence](https://github.com/saltyorg/saltbox-lint/actions/runs/42/artifacts/101)",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q in:\n%s", want, md)
		}
	}
}

func TestAcceptanceSummaryFailsWhenEditorSucceededWithoutValidCheckpoint(t *testing.T) {
	root, cfg := repoConfig(t)
	sha := strings.Repeat("c", 40)
	stepsJSON, _ := json.Marshal(map[string]any{
		"checkout":            map[string]any{"outcome": "success"},
		"node_setup":          map[string]any{"outcome": "success"},
		"npm_setup":           map[string]any{"outcome": "success"},
		"download_artifacts":  map[string]any{"outcome": "success"},
		"download_fixtures":   map[string]any{"outcome": "success"},
		"package_tests":       map[string]any{"outcome": "success"},
		"editor_dependencies": map[string]any{"outcome": "success"},
		"editor_tests":        map[string]any{"outcome": "success"},
		"alpine":              map[string]any{"outcome": "success"},
	})
	var out bytes.Buffer
	md, err := writeSummary(root, cfg, "acceptance", map[string]string{
		"CI_SUMMARY_JOB_STATUS":   "success",
		"CI_SUMMARY_TARGET":       "linux-x64",
		"GITHUB_SHA":              sha,
		"GITHUB_RUN_ID":           "99",
		"GITHUB_RUN_ATTEMPT":      "1",
		"GITHUB_REPOSITORY":       "saltyorg/saltbox-lint",
		"CI_SUMMARY_STEPS":        string(stepsJSON),
		"CI_SUMMARY_HOST_RESULTS": filepath.Join(t.TempDir(), "missing.json"),
	}, &out)
	if err == nil {
		t.Fatal("expected error when editor_tests succeeded without valid checkpoint")
	}
	if !strings.Contains(md, "## Installed package acceptance incomplete on Linux amd64") {
		t.Fatalf("unexpected title in:\n%s", md)
	}
}

func TestAcceptanceSummaryValidatesCompleteHostCheckpoint(t *testing.T) {
	root, cfg := repoConfig(t)
	sha := strings.Repeat("d", 40)
	var profiles []map[string]any
	for _, v := range cfg.matrix.Versions {
		for _, m := range cfg.matrix.Modes {
			profiles = append(profiles, map[string]any{"version": v, "mode": m, "status": "passed"})
		}
	}
	resultsPath := filepath.Join(t.TempDir(), "results.json")
	payload, _ := json.Marshal(map[string]any{
		"schemaVersion": 1,
		"target":        "darwin-arm64",
		"commit":        sha,
		"runId":         "55",
		"attempt":       "2",
		"versions":      cfg.matrix.Versions,
		"modes":         cfg.matrix.Modes,
		"status":        "passed",
		"profiles":      profiles,
	})
	if err := os.WriteFile(resultsPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	stepsJSON, _ := json.Marshal(map[string]any{
		"checkout":            map[string]any{"outcome": "success"},
		"node_setup":          map[string]any{"outcome": "success"},
		"npm_setup":           map[string]any{"outcome": "success"},
		"download_artifacts":  map[string]any{"outcome": "success"},
		"download_fixtures":   map[string]any{"outcome": "success"},
		"package_tests":       map[string]any{"outcome": "success"},
		"editor_dependencies": map[string]any{"outcome": "skipped"},
		"editor_tests":        map[string]any{"outcome": "success"},
		"alpine":              map[string]any{"outcome": "skipped"},
	})
	summaryFile := filepath.Join(t.TempDir(), "summary.md")
	md, err := writeSummary(root, cfg, "acceptance", map[string]string{
		"CI_SUMMARY_JOB_STATUS":   "success",
		"CI_SUMMARY_TARGET":       "darwin-arm64",
		"GITHUB_SHA":              sha,
		"GITHUB_RUN_ID":           "55",
		"GITHUB_RUN_ATTEMPT":      "2",
		"GITHUB_REPOSITORY":       "saltyorg/saltbox-lint",
		"CI_SUMMARY_STEPS":        string(stepsJSON),
		"CI_SUMMARY_HOST_RESULTS": resultsPath,
		"GITHUB_STEP_SUMMARY":     summaryFile,
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(md, "## Installed package acceptance passed on macOS arm64") {
		t.Fatalf("unexpected summary:\n%s", md)
	}
	written, err := os.ReadFile(summaryFile)
	if err != nil || string(written) != md {
		t.Fatalf("summary file mismatch: %v", err)
	}
}

func TestReadEvidenceRejectsSymlinkAndOversizedFile(t *testing.T) {
	dir := t.TempDir()
	realFile := filepath.Join(dir, "real.json")
	if err := os.WriteFile(realFile, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(realFile, link); err == nil {
		if _, err := readEvidence(link); err == nil {
			t.Fatal("symlink evidence must be rejected")
		}
	}
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, bytes.Repeat([]byte(" "), evidenceLimit+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readEvidence(big); err == nil {
		t.Fatal("oversized evidence must be rejected")
	}
}
