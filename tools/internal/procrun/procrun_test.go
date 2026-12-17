package procrun

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRunCapturesStdoutAndExitCode(t *testing.T) {
	res, err := Run(t.Context(), "go", []string{"env", "GOOS"}, Options{Phase: "go env"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.TrimSpace(res.Stdout) == "" {
		t.Fatal("expected non-empty GOOS output")
	}
}

func TestRunRetainsExitCodeAndOutputOnFailure(t *testing.T) {
	_, err := Run(t.Context(), "go", []string{"version", "-nonexistent-flag-xyz"}, Options{Phase: "invalid flag"})
	if err == nil {
		t.Fatal("expected command failure")
	}
	var ce *CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *CommandError, got %T", err)
	}
	if !ce.HasExit || ce.ExitCode == 0 {
		t.Fatalf("expected non-zero exit code, got hasExit=%v code=%d", ce.HasExit, ce.ExitCode)
	}
	if ce.Stderr == "" {
		t.Fatal("expected stderr output on failure")
	}
}

func TestRunEnforcesMaxOutputBytes(t *testing.T) {
	_, err := Run(t.Context(), "go", []string{"env"}, Options{
		Phase:          "bounded env",
		MaxOutputBytes: 16,
		Timeout:        10 * time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("expected output limit error, got %v", err)
	}
}

func TestRunMissingExecutable(t *testing.T) {
	_, err := Run(t.Context(), "saltbox-nonexistent-binary-xyz-123", nil, Options{Phase: "missing"})
	if err == nil {
		t.Fatal("expected error for missing binary")
	}
	if !errors.Is(err, os.ErrNotExist) && !strings.Contains(err.Error(), "executable file not found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunHonorsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Run(ctx, "go", []string{"env"}, Options{Phase: "cancelled"})
	if err == nil {
		t.Fatal("expected cancellation error")
	}
}
