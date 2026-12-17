// Command smokebinary exercises a compiled saltbox-lint CLI binary across its
// public CLI, SARIF, rules, explain, highlighting, formatting, fix, and
// scaffold contracts on the native host (including Alpine musl containers).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/saltyorg/saltbox-lint/tools/internal/procrun"
)

var (
	sha64Regex = regexp.MustCompile(`^[a-f0-9]{64}$`)
	ansiRegex  = regexp.MustCompile(`\x1b\[`)
)

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: smokebinary EXECUTABLE VERSION TARGET")
		os.Exit(1)
	}
	exe, err := filepath.Abs(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := smokeBinary(context.Background(), exe, os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func expectedHost(target string) (string, string, error) {
	plat, arch, ok := strings.Cut(target, "-")
	if !ok {
		return "", "", fmt.Errorf("invalid target %q", target)
	}
	goos := plat
	switch plat {
	case "alpine":
		goos = "linux"
	case "win32":
		goos = "windows"
	}
	goarch := arch
	if arch == "x64" {
		goarch = "amd64"
	}
	return goos, goarch, nil
}

func smokeBinary(ctx context.Context, executable, version, target string) error {
	wantOS, wantArch, err := expectedHost(target)
	if err != nil {
		return err
	}
	if runtime.GOOS != wantOS || runtime.GOARCH != wantArch {
		return fmt.Errorf("native runner %s/%s does not match target %s (%s/%s)", runtime.GOOS, runtime.GOARCH, target, wantOS, wantArch)
	}

	dir, err := os.MkdirTemp("", "saltbox-native-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	call := func(args []string, stdin string) (int, string, string, error) {
		var inReader *strings.Reader
		opts := procrun.Options{
			Phase:   "smoke binary",
			Dir:     dir,
			Timeout: 30 * time.Second,
		}
		if stdin != "" {
			inReader = strings.NewReader(stdin)
			opts.Stdin = inReader
		}
		res, runErr := procrun.Run(ctx, executable, args, opts)
		if runErr == nil {
			return 0, res.Stdout, res.Stderr, nil
		}
		var ce *procrun.CommandError
		if errors.As(runErr, &ce) && ce.HasExit {
			return ce.ExitCode, ce.Stdout, ce.Stderr, nil
		}
		return -1, res.Stdout, res.Stderr, runErr
	}

	expect := func(cond bool, format string, args ...any) error {
		if !cond {
			return fmt.Errorf(format, args...)
		}
		return nil
	}

	// 1. Version
	code, stdout, stderr, err := call([]string{"--version"}, "")
	if err != nil {
		return err
	}
	if err := expect(code == 0, "--version exit=%d stderr=%s", code, stderr); err != nil {
		return err
	}
	if err := expect(strings.TrimSpace(stdout) == "saltbox-lint version "+version, "version=%q want %q", strings.TrimSpace(stdout), "saltbox-lint version "+version); err != nil {
		return err
	}

	// 2. Unicode path + JSON diagnostics
	samplePath := filepath.Join(dir, "unicode 😀.yml")
	initialContent := "value: \"{{ value\n }}\"\n"
	if err := os.WriteFile(samplePath, []byte(initialContent), 0o644); err != nil {
		return err
	}
	code, checkOut, stderr, err := call([]string{"check", "--format", "json", samplePath}, "")
	if err != nil {
		return err
	}
	if err := expect(code == 1, "check json exit=%d stderr=%s", code, stderr); err != nil {
		return err
	}
	var checkReport struct {
		Diagnostics []struct {
			RuleID string `json:"rule_id"`
		} `json:"diagnostics"`
	}
	if err := json.Unmarshal([]byte(checkOut), &checkReport); err != nil {
		return fmt.Errorf("decode check json: %w", err)
	}
	checkRuleIDs := make([]string, 0, len(checkReport.Diagnostics))
	for _, d := range checkReport.Diagnostics {
		checkRuleIDs = append(checkRuleIDs, d.RuleID)
	}
	if err := expect(slices.Contains(checkRuleIDs, "jinja-layout"), "expected jinja-layout in %q", checkRuleIDs); err != nil {
		return err
	}

	// 3. SARIF output, fingerprints, determinism, --diff refusal, stdin clean & parse error
	code, sarifOut, stderr, err := call([]string{"check", "--root", dir, "--format", "sarif", "--color", "always", samplePath}, "")
	if err != nil {
		return err
	}
	if err := expect(code == 1 && stderr == "" && !strings.Contains(sarifOut, "\x1b"), "sarif exit=%d stderr=%q", code, stderr); err != nil {
		return err
	}
	var sarifReport struct {
		Version string `json:"version"`
		Runs    []struct {
			ColumnKind string `json:"columnKind"`
			Tool       struct {
				Driver struct {
					Version string `json:"version"`
					Rules   []struct {
						ID string `json:"id"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Results []map[string]any `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(sarifOut), &sarifReport); err != nil {
		return fmt.Errorf("decode sarif: %w", err)
	}
	if err := expect(sarifReport.Version == "2.1.0" && len(sarifReport.Runs) == 1, "unexpected sarif version/runs"); err != nil {
		return err
	}
	sarifRun := sarifReport.Runs[0]
	if err := expect(sarifRun.Tool.Driver.Version == version && sarifRun.ColumnKind == "utf16CodeUnits", "unexpected sarif driver metadata"); err != nil {
		return err
	}
	sarifRuleIDs := make([]string, 0, len(sarifRun.Results))
	for _, r := range sarifRun.Results {
		ruleID, _ := r["ruleId"].(string)
		sarifRuleIDs = append(sarifRuleIDs, ruleID)
		ruleIdx := int(r["ruleIndex"].(float64))
		if err := expect(sarifRun.Tool.Driver.Rules[ruleIdx].ID == ruleID, "sarif ruleIndex mismatch"); err != nil {
			return err
		}
		locs := r["locations"].([]any)
		uri := locs[0].(map[string]any)["physicalLocation"].(map[string]any)["artifactLocation"].(map[string]any)["uri"].(string)
		decoded, err := url.PathUnescape(uri)
		if err != nil || decoded != "unicode 😀.yml" {
			return fmt.Errorf("sarif uri=%q decoded=%q err=%v", uri, decoded, err)
		}
		fp := r["partialFingerprints"].(map[string]any)["saltboxLintContext/v1"].(string)
		if err := expect(sha64Regex.MatchString(fp), "invalid sarif fingerprint %q", fp); err != nil {
			return err
		}
		if _, hasFixes := r["fixes"]; hasFixes {
			return errors.New("sarif result must not include fixes")
		}
	}
	if err := expect(slices.Equal(sarifRuleIDs, checkRuleIDs), "sarif rules %q != json rules %q", sarifRuleIDs, checkRuleIDs); err != nil {
		return err
	}
	_, sarifAgain, _, err := call([]string{"check", "--root", dir, "--format", "sarif", samplePath}, "")
	if err != nil {
		return err
	}
	if err := expect(sarifAgain == sarifOut, "sarif output not deterministic"); err != nil {
		return err
	}

	code, stdout, _, err = call([]string{"check", "--format", "sarif", "--diff", samplePath}, "")
	if err != nil {
		return err
	}
	if err := expect(code == 2 && stdout == "", "sarif --diff must exit 2 with empty stdout"); err != nil {
		return err
	}

	code, stdout, stderr, err = call([]string{"check", "--root", dir, "--format", "sarif", "--stdin-filename", samplePath, "-"}, "value: true\r\n")
	if err != nil {
		return err
	}
	if err := expect(code == 0, "sarif clean stdin exit=%d stderr=%s", code, stderr); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(stdout), &sarifReport); err != nil || len(sarifReport.Runs[0].Results) != 0 {
		return fmt.Errorf("expected empty sarif results for clean stdin")
	}

	code, stdout, stderr, err = call([]string{"check", "--root", dir, "--format", "sarif", "--stdin-filename", samplePath, "-"}, "value: [\n")
	if err != nil {
		return err
	}
	if err := expect(code == 1, "sarif parse error exit=%d stderr=%s", code, stderr); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(stdout), &sarifReport); err != nil || len(sarifReport.Runs[0].Results) == 0 || sarifReport.Runs[0].Results[0]["ruleId"] != "yaml-syntax" {
		return fmt.Errorf("expected yaml-syntax in sarif parse error output")
	}

	// 4. Rules registry & explain
	code, stdout, stderr, err = call([]string{"rules", "--format", "json", "--color", "always"}, "")
	if err != nil {
		return err
	}
	if err := expect(code == 0 && stderr == "" && !strings.Contains(stdout, "\x1b"), "rules exit=%d stderr=%q", code, stderr); err != nil {
		return err
	}
	var registry struct {
		SchemaVersion int `json:"schema_version"`
		Rules         []struct {
			ID      string `json:"id"`
			Fixable bool   `json:"fixable"`
		} `json:"rules"`
	}
	if err := json.Unmarshal([]byte(stdout), &registry); err != nil {
		return err
	}
	if err := expect(registry.SchemaVersion == 1, "rules schema_version=%d", registry.SchemaVersion); err != nil {
		return err
	}
	ruleIDs := make([]string, 0, len(registry.Rules))
	foundJinja := false
	for _, r := range registry.Rules {
		ruleIDs = append(ruleIDs, r.ID)
		if r.ID == "jinja-layout" && r.Fixable {
			foundJinja = true
		}
	}
	sortedIDs := slices.Clone(ruleIDs)
	slices.Sort(sortedIDs)
	if err := expect(foundJinja && slices.Equal(ruleIDs, sortedIDs), "rules registry order or jinja-layout check failed"); err != nil {
		return err
	}

	code, stdout, stderr, err = call([]string{"explain", samplePath, "--format", "json", "--color", "always"}, "")
	if err != nil {
		return err
	}
	if err := expect(code == 0 && stderr == "" && !strings.Contains(stdout, "\x1b"), "explain exit=%d stderr=%q", code, stderr); err != nil {
		return err
	}
	var explained struct {
		SchemaVersion      int      `json:"schema_version"`
		ApplicablePolicies []string `json:"applicable_policies"`
		Source             struct {
			SourceKind string `json:"source_kind"`
			ParseState string `json:"parse_state"`
		} `json:"source"`
		FixDecisions []struct {
			RuleID string `json:"rule_id"`
			State  string `json:"state"`
		} `json:"fix_decisions"`
	}
	if err := json.Unmarshal([]byte(stdout), &explained); err != nil {
		return err
	}
	hasAvail := false
	for _, d := range explained.FixDecisions {
		if d.RuleID == "jinja-layout" && d.State == "available" {
			hasAvail = true
		}
	}
	if err := expect(explained.SchemaVersion == 1 && explained.Source.SourceKind == "generic" && slices.Contains(explained.ApplicablePolicies, "jinja-layout") && hasAvail, "unexpected explain output"); err != nil {
		return err
	}

	code, stdout, stderr, err = call([]string{"explain", "-", "--stdin-filename", samplePath, "--format", "json"}, "value: [\n")
	if err != nil {
		return err
	}
	if err := expect(code == 0, "explain stdin exit=%d stderr=%s", code, stderr); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(stdout), &explained); err != nil || explained.Source.ParseState != "parse-error" {
		return fmt.Errorf("expected parse-error in explain stdin")
	}
	diskBytes, err := os.ReadFile(samplePath)
	if err != nil || string(diskBytes) != initialContent {
		return errors.New("help and explanations must not write source")
	}

	// 5. Embedded Nuri/Oniguruma ANSI highlighting
	code, stdout, stderr, err = call([]string{"check", "--format", "human", "--color", "always", samplePath}, "")
	if err != nil {
		return err
	}
	if err := expect(code == 1 && ansiRegex.MatchString(stdout), "embedded Nuri/Oniguruma highlighting must emit ANSI (exit=%d stderr=%s)", code, stderr); err != nil {
		return err
	}

	// 6. Format byte-span application, Unicode/CRLF preservation & idempotence
	type formatResp struct {
		Status string `json:"status"`
		Edits  []struct {
			Span struct {
				Start int `json:"start"`
				End   int `json:"end"`
			} `json:"span"`
			Text string `json:"text"`
		} `json:"edits"`
	}
	code, stdout, stderr, err = call([]string{"format", "--stdin-filename", samplePath, "-"}, "value: [1,2]\n")
	if err != nil {
		return err
	}
	var plan formatResp
	if err := expect(code == 0, "format exit=%d stderr=%s", code, stderr); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil || plan.Status != "ready" || len(plan.Edits) == 0 {
		return errors.New("expected ready format edits")
	}

	crlfInput := "emoji: ['🌨']\r\nlast: yes"
	code, stdout, stderr, err = call([]string{"format", "--stdin-filename", samplePath, "-"}, crlfInput)
	if err != nil {
		return err
	}
	if err := expect(code == 0, "format crlf exit=%d stderr=%s", code, stderr); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil || plan.Status != "ready" {
		return errors.New("expected ready crlf format")
	}
	outBytes := []byte(crlfInput)
	prev := len(outBytes)
	for i := len(plan.Edits) - 1; i >= 0; i-- {
		e := plan.Edits[i]
		if err := expect(e.Span.Start >= 0 && e.Span.End >= e.Span.Start && e.Span.End <= prev, "edits must be ordered and disjoint"); err != nil {
			return err
		}
		var next []byte
		next = append(next, outBytes[:e.Span.Start]...)
		next = append(next, []byte(e.Text)...)
		next = append(next, outBytes[e.Span.End:]...)
		outBytes = next
		prev = e.Span.Start
	}
	if err := expect(string(outBytes) == "emoji:\r\n  - \"🌨\"\r\nlast: yes", "formatted=%q", string(outBytes)); err != nil {
		return err
	}
	code, stdout, stderr, err = call([]string{"format", "--stdin-filename", samplePath, "-"}, string(outBytes))
	if err != nil {
		return err
	}
	if err := expect(code == 0, "re-format exit=%d stderr=%s", code, stderr); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil || plan.Status != "unchanged" {
		return errors.New("format must be idempotent")
	}
	if afterFormat, err := os.ReadFile(samplePath); err != nil || !bytes.Equal(afterFormat, diskBytes) {
		return errors.New("format must not write source")
	}

	// 7. Stdin clean, missing file, invalid format skip
	code, stdout, stderr, err = call([]string{"check", "--format", "json", "--stdin-filename", samplePath, "-"}, "value: true\r\n")
	if err != nil {
		return err
	}
	if err := expect(code == 0, "stdin check exit=%d stderr=%s", code, stderr); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(stdout), &checkReport); err != nil || len(checkReport.Diagnostics) != 0 {
		return errors.New("expected zero diagnostics for clean stdin")
	}
	if afterStdin, err := os.ReadFile(samplePath); err != nil || !bytes.Equal(afterStdin, diskBytes) {
		return errors.New("stdin must not overwrite disk")
	}
	code, _, _, err = call([]string{"check", filepath.Join(dir, "missing.yml")}, "")
	if err != nil {
		return err
	}
	if err := expect(code == 2, "missing file must exit 2, got %d", code); err != nil {
		return err
	}
	code, stdout, _, err = call([]string{"format", "--stdin-filename", samplePath, "-"}, "v: [\n")
	if err != nil {
		return err
	}
	if err := expect(code == 0, "invalid format exit=%d", code); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil || plan.Status != "skipped" || len(plan.Edits) != 0 {
		return errors.New("invalid YAML format must return skipped")
	}

	// 8. Diff, --fix, and idempotence
	fixable := "# retained 😀\nv: \"{{ a\n | combine(b) }}\"\n"
	if err := os.WriteFile(samplePath, []byte(fixable), 0o644); err != nil {
		return err
	}
	code, stdout, stderr, err = call([]string{"check", "--diff", samplePath}, "")
	if err != nil {
		return err
	}
	if err := expect(code == 1 && strings.Contains(stdout, "combine"), "diff exit=%d stderr=%s", code, stderr); err != nil {
		return err
	}
	if cur, err := os.ReadFile(samplePath); err != nil || string(cur) != fixable {
		return errors.New("diff must not write")
	}
	code, stdout, stderr, err = call([]string{"check", "--fix", "--format", "json", samplePath}, "")
	if err != nil {
		return err
	}
	if err := expect(code == 0, "fix exit=%d stderr=%s", code, stderr); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(stdout), &checkReport); err != nil || len(checkReport.Diagnostics) != 0 {
		return errors.New("expected zero diagnostics after --fix")
	}
	wantFixed := "# retained 😀\nv: \"{{ a\n       | combine(b) }}\"\n"
	validBytes, err := os.ReadFile(samplePath)
	if err != nil || string(validBytes) != wantFixed {
		return fmt.Errorf("fixed=%q want=%q", string(validBytes), wantFixed)
	}
	code, _, stderr, err = call([]string{"check", "--fix", "--format", "json", samplePath}, "")
	if err != nil {
		return err
	}
	if err := expect(code == 0, "second fix exit=%d stderr=%s", code, stderr); err != nil {
		return err
	}
	if afterSecond, err := os.ReadFile(samplePath); err != nil || !bytes.Equal(afterSecond, validBytes) {
		return errors.New("fix must preserve valid bytes")
	}

	// 9. Scaffold role (saltbox & sandbox) + alias directory refusal
	for _, project := range []string{"saltbox", "sandbox"} {
		projRoot := filepath.Join(dir, project+" root 🌨")
		if err := os.MkdirAll(filepath.Join(projRoot, "roles"), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(projRoot, project+".yml"), []byte("---\n[]\n"), 0o644); err != nil {
			return err
		}
		args := []string{
			"scaffold", "role", "native_example",
			"--root", projRoot,
			"--title", "Native fixture 🌨",
			"--url", "https://example.com/fixture",
		}
		if project == "saltbox" {
			args = append(args, "--author", "fixture contributor")
		}
		code, preview, stderr, err := call(args, "")
		if err != nil {
			return err
		}
		if err := expect(code == 0 && stderr == "" && strings.Contains(preview, "Preview only.") &&
			strings.Contains(preview, "roles/native_example/defaults/main.yml") &&
			strings.Contains(preview, "roles/native_example/tasks/main.yml"), "scaffold preview failed: exit=%d stderr=%s", code, stderr); err != nil {
			return err
		}
		_, preview2, _, err := call(args, "")
		if err != nil || preview2 != preview {
			return errors.New("scaffold preview not deterministic")
		}
		rolePath := filepath.Join(projRoot, "roles", "native_example")
		if _, err := os.Stat(rolePath); !errors.Is(err, os.ErrNotExist) {
			return errors.New("preview must not create role")
		}

		writeArgs := append(slices.Clone(args), "--write")
		code, _, stderr, err = call(writeArgs, "")
		if err != nil {
			return err
		}
		if err := expect(code == 0 && strings.Count(stderr, "Created:") == 5, "scaffold write exit=%d stderr=%s", code, stderr); err != nil {
			return err
		}
		defaultsBytes, err := os.ReadFile(filepath.Join(rolePath, "defaults", "main.yml"))
		if err != nil {
			return err
		}
		tasksBytes, err := os.ReadFile(filepath.Join(rolePath, "tasks", "main.yml"))
		if err != nil {
			return err
		}
		if err := expect(strings.Contains(preview, string(defaultsBytes)) && strings.Contains(preview, string(tasksBytes)), "written files must match preview"); err != nil {
			return err
		}
		if project == "sandbox" && !strings.Contains(string(defaultsBytes), "# Author(s): salty\n") {
			return errors.New("sandbox defaults missing salty author")
		}

		checkArgs := []string{"check", "--root", projRoot, "--format", "json", rolePath}
		if project == "sandbox" {
			saltboxDir := filepath.Join(dir, "saltbox checkout 🌨")
			if err := os.MkdirAll(saltboxDir, 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(saltboxDir, "saltbox.yml"), []byte("---\n[]\n"), 0o644); err != nil {
				return err
			}
			checkArgs = append(checkArgs, "--saltbox-root", saltboxDir)
		}
		code, stdout, stderr, err = call(checkArgs, "")
		if err != nil {
			return err
		}
		if err := expect(code == 0, "scaffold check exit=%d stderr=%s", code, stderr); err != nil {
			return err
		}
		var cleanReport struct {
			SchemaVersion int   `json:"schema_version"`
			Diagnostics   []any `json:"diagnostics"`
			Fixes         []any `json:"fixes"`
		}
		if err := json.Unmarshal([]byte(stdout), &cleanReport); err != nil || cleanReport.SchemaVersion != 2 || len(cleanReport.Diagnostics) != 0 || len(cleanReport.Fixes) != 0 {
			return fmt.Errorf("scaffolded role had findings: %s", stdout)
		}

		code, stdout, _, err = call(writeArgs, "")
		if err != nil {
			return err
		}
		if err := expect(code == 2 && stdout == "", "existing role write must exit 2"); err != nil {
			return err
		}
		if d2, err := os.ReadFile(filepath.Join(rolePath, "defaults", "main.yml")); err != nil || !bytes.Equal(d2, defaultsBytes) {
			return errors.New("refused write modified defaults")
		}
		if t2, err := os.ReadFile(filepath.Join(rolePath, "tasks", "main.yml")); err != nil || !bytes.Equal(t2, tasksBytes) {
			return errors.New("refused write modified tasks")
		}

		badName := append(slices.Clone(args), "--write")
		badName[2] = "../escape"
		code, _, _, err = call(badName, "")
		if err != nil {
			return err
		}
		if err := expect(code == 2, "invalid role name must exit 2"); err != nil {
			return err
		}

		aliasRoot := filepath.Join(dir, project+" directory alias root")
		outside := filepath.Join(dir, project+" outside")
		if err := os.MkdirAll(aliasRoot, 0o755); err != nil {
			return err
		}
		if err := os.MkdirAll(outside, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(aliasRoot, project+".yml"), []byte("[]\n"), 0o644); err != nil {
			return err
		}
		if err := createDirLink(outside, filepath.Join(aliasRoot, "roles")); err != nil {
			return err
		}
		aliasArgs := slices.Clone(args)
		aliasArgs[4] = aliasRoot
		code, _, _, err = call(aliasArgs, "")
		if err != nil {
			return err
		}
		if err := expect(code == 2, "directory alias preview must exit 2"); err != nil {
			return err
		}
		code, _, _, err = call(append(aliasArgs, "--write"), "")
		if err != nil {
			return err
		}
		if err := expect(code == 2, "directory alias write must exit 2"); err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(outside, "native_example")); !errors.Is(err, os.ErrNotExist) {
			return errors.New("directory alias created files outside root")
		}
	}

	code, stdout, stderr, err = call([]string{"scaffold", "role", "--help"}, "")
	if err != nil {
		return err
	}
	if err := expect(code == 0 && strings.Contains(stdout, "--write") && strings.Contains(stdout, "never executed"), "scaffold help failed: exit=%d stderr=%s", code, stderr); err != nil {
		return err
	}

	fmt.Printf("PASS native %s: version, registry, explanations, SARIF, Unicode path, diagnostics, WASM highlighting, Unicode/CRLF formatting, stdin, errors, diff, fixes, idempotence and validated role creation\n", target)
	return nil
}
