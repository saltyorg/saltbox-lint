//go:build linux

package integration_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPinnedToolMakeRecipesForwardPinsAndDestinations(t *testing.T) {
	source, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	makefile, err := os.ReadFile(filepath.Join(source, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "Makefile"), makefile)

	// Build the real installtool binary once so the fake go wrapper only
	// intercepts `go install` while `go run ./tools/installtool` runs the real tool.
	installToolBin := filepath.Join(root, "installtool-bin")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", installToolBin, "./tools/installtool")
	build.Dir = source
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build installtool: %v\n%s", err, out)
	}

	stateFile := filepath.Join(root, "attempts.jsonl")
	counterDir := filepath.Join(root, "counters")
	if err := os.MkdirAll(counterDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Fake `go` executable: routes `go run ./tools/installtool <target>` to the
	// compiled real installer, and simulates one transient HTTP/2 INTERNAL_ERROR
	// followed by a successful binary install for each `go install <target>`.
	goShim := filepath.Join(root, "fixture-bin", "go")
	shimScript := `#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "run" && "${2:-}" == "./tools/installtool" ]]; then
  shift 2
  exec "` + installToolBin + `" "$@"
fi
if [[ "${1:-}" == "install" ]]; then
  target="$2"
  key="$(printf '%s' "$target" | tr '/@:' '___')"
  count_file="` + counterDir + `/$key"
  attempt=1
  if [[ -f "$count_file" ]]; then
    attempt=$(( $(cat "$count_file") + 1 ))
  fi
  printf '%d' "$attempt" > "$count_file"
  printf '{"target":"%s","attempt":%d,"args":["install","%s"],"gobin":"%s"}\n' "$target" "$attempt" "$target" "$GOBIN" >> "` + stateFile + `"
  if [[ "$attempt" -eq 1 ]]; then
    printf 'go: downloading %s\n' "${target/@/ }" >&2
    printf '%s: read "https://proxy.golang.org/%s/@v/v0.0.0.zip": stream error: stream ID 7; INTERNAL_ERROR; received from peer\n' "$target" "${target%@*}" >&2
    exit 1
  fi
  mkdir -p "$GOBIN"
  pkg="${target%@*}"
  bin="${pkg##*/}"
  if [[ "$bin" == "v2" ]]; then
    parent="${pkg%/v2}"
    bin="${parent##*/}"
  fi
  printf 'installed fixture\n' > "$GOBIN/$bin"
  chmod +x "$GOBIN/$bin"
  exit 0
fi
echo "unexpected go args: $*" >&2
exit 2
`
	writeFile(t, goShim, []byte(shimScript))
	if err := os.Chmod(goShim, 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), "make", "tools")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(goShim)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make tools failed: %v\n%s", err, out)
	}

	data, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	type receipt struct {
		Target  string   `json:"target"`
		Attempt int      `json:"attempt"`
		Args    []string `json:"args"`
		Gobin   string   `json:"gobin"`
	}
	var records []receipt
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var rec receipt
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("parse %q: %v", line, err)
		}
		records = append(records, rec)
	}
	want := []struct{ target, directory, binary string }{
		{"github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0", "golangci-lint-v2.14.0", "golangci-lint"},
		{"github.com/goreleaser/goreleaser/v2@v2.18.1", "goreleaser-v2.18.1", "goreleaser"},
		{"golang.org/x/vuln/cmd/govulncheck@v1.8.0", "govulncheck-v1.8.0", "govulncheck"},
	}
	if len(records) != 6 {
		t.Fatalf("got %d invocations, want two owned invocations for each of three tools", len(records))
	}
	for _, tool := range want {
		destination := filepath.Join(root, "bin", "tools", tool.directory)
		var matching []receipt
		for _, rec := range records {
			if rec.Target == tool.target {
				matching = append(matching, rec)
			}
		}
		if len(matching) != 2 {
			t.Fatalf("tool %s has %d invocations, want two", tool.target, len(matching))
		}
		for attempt, rec := range matching {
			if rec.Target != tool.target || rec.Attempt != attempt+1 || len(rec.Args) != 2 || rec.Args[0] != "install" || rec.Args[1] != tool.target || filepath.Clean(rec.Gobin) != destination {
				t.Fatalf("tool %s attempt %d: %+v", tool.target, attempt+1, rec)
			}
		}
		if contents, err := os.ReadFile(filepath.Join(destination, tool.binary)); err != nil || string(contents) != "installed fixture\n" {
			t.Fatalf("tool %s installed bytes=%q error=%v", tool.target, contents, err)
		}
	}
}
