package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/saltyorg/saltbox-lint/tools/internal/procrun"
)

const transientStderr = `go: downloading example.com/mod v1.2.3
example.com/mod@v1.2.3: read "https://proxy.golang.org/example.com/mod/@v/v1.2.3.zip": stream error: stream ID 19; INTERNAL_ERROR; received from peer
`

func TestInstallRetriesTransientHTTP2Error(t *testing.T) {
	calls := 0
	var out, errOut bytes.Buffer
	inst := &installer{
		run: func(_ context.Context, args []string, _ []string, _ time.Duration) (procrun.Result, error) {
			calls++
			if calls < 3 {
				return procrun.Result{Stderr: transientStderr, ExitCode: 1}, &procrun.CommandError{
					Command:  "go",
					Args:     args,
					ExitCode: 1,
					HasExit:  true,
					Stderr:   transientStderr,
					Err:      errors.New("exit status 1"),
				}
			}
			return procrun.Result{Stdout: "installed\n"}, nil
		},
		stdout: &out,
		stderr: &errOut,
		now:    time.Now,
		budget: maxBudget,
		gobin:  t.TempDir(),
	}
	code, dir, err := inst.runCLI(t.Context(), "example.com/tool@v1.2.3")
	if err != nil || code != 0 {
		t.Fatalf("expected success after retries, got code=%d err=%v", code, err)
	}
	if calls != 3 {
		t.Fatalf("expected 3 attempts, got %d", calls)
	}
	if dir != "" {
		t.Fatalf("successful install must not retain evidence directory: %s", dir)
	}
	entries, err := os.ReadDir(inst.gobin)
	if err != nil || len(entries) != 0 {
		t.Fatalf("gobin should have no leftover evidence: %v %v", entries, err)
	}
}

func TestInstallDoesNotRetryNonTransientFailureAndRetainsPrivateEvidence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		stdout   string
		stderr   string
		exitCode int
	}{
		{"compile error", "", "main.go:1:1: syntax error\n", 1},
		{"mixed output", "", transientStderr + "checksum mismatch\n", 1},
		{"non-empty stdout", "partial", transientStderr, 1},
		{"exit code 2", "", transientStderr, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			gobin := t.TempDir()
			inst := &installer{
				run: func(_ context.Context, args []string, _ []string, _ time.Duration) (procrun.Result, error) {
					calls++
					return procrun.Result{Stdout: tc.stdout, Stderr: tc.stderr, ExitCode: tc.exitCode}, &procrun.CommandError{
						Command:  "go",
						Args:     args,
						ExitCode: tc.exitCode,
						HasExit:  true,
						Stdout:   tc.stdout,
						Stderr:   tc.stderr,
						Err:      errors.New("failed"),
					}
				},
				stdout: &bytes.Buffer{},
				stderr: &bytes.Buffer{},
				now:    time.Now,
				budget: maxBudget,
				gobin:  gobin,
			}
			code, dir, err := inst.runCLI(t.Context(), "example.com/tool@v1.2.3")
			if err == nil || code != 1 {
				t.Fatalf("expected failure, got code=%d err=%v", code, err)
			}
			if calls != 1 {
				t.Fatalf("non-transient failure must not retry; got %d calls", calls)
			}
			if dir == "" || !strings.HasPrefix(filepath.Base(dir), ".install-evidence-") {
				t.Fatalf("expected private evidence directory, got %q", dir)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "failure.json"))
			if err != nil {
				t.Fatal(err)
			}
			var rec failureRecord
			if err := json.Unmarshal(raw, &rec); err != nil {
				t.Fatal(err)
			}
			if rec.SchemaVersion != 1 || rec.Target != "example.com/tool@v1.2.3" || len(rec.AttemptOutputs) != 1 {
				t.Fatalf("unexpected failure record: %+v", rec)
			}
		})
	}
}

func TestInstallRejectsUnpinnedTargetAndRedactsSecrets(t *testing.T) {
	inst := &installer{now: time.Now, budget: maxBudget, gobin: t.TempDir()}
	for _, bad := range []string{"", "example.com/tool", "example.com/tool@latest", "example.com/tool@main"} {
		if _, err := inst.install(t.Context(), bad); err == nil {
			t.Errorf("expected rejection of %q", bad)
		}
	}
	redacted := redactMessage("GET https://example.com/a?token=abc secret=xyz password=123 key=456")
	if strings.Contains(redacted, "example.com") || strings.Contains(redacted, "abc") || strings.Contains(redacted, "xyz") {
		t.Fatalf("message not redacted: %q", redacted)
	}
}

func TestInstallStopsOnBudgetExhaustionAndCancellation(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	inst := &installer{
		run: func(_ context.Context, _ []string, _ []string, _ time.Duration) (procrun.Result, error) {
			now = now.Add(6 * time.Minute)
			return procrun.Result{}, &procrun.CommandError{ExitCode: 1, HasExit: true, Stderr: transientStderr, Err: errors.New("boom")}
		},
		stdout: &bytes.Buffer{},
		stderr: &bytes.Buffer{},
		now:    func() time.Time { return now },
		budget: maxBudget,
		gobin:  t.TempDir(),
	}
	if _, err := inst.install(t.Context(), "example.com/tool@v1.0.0"); err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("expected budget error, got %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := inst.install(ctx, "example.com/tool@v1.0.0"); err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("expected cancellation error, got %v", err)
	}
}
