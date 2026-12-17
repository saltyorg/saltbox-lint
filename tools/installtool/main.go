// Command installtool installs a single exact-pinned Go tool binary with
// bounded retries for confirmed transient module-download HTTP/2 INTERNAL_ERROR.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/saltyorg/saltbox-lint/tools/internal/procrun"
)

const (
	maxAttempts    = 3
	maxBudget      = 5 * time.Minute
	maxOutputBytes = 4 * 1024 * 1024
)

var (
	targetPattern      = regexp.MustCompile(`^\S+@v\d+\.\d+\.\d+(?:[-+][\w.-]+)?$`)
	downloadingPattern = regexp.MustCompile(`^go: downloading \S+ v\S+$`)
	transientPattern   = regexp.MustCompile(`^(?:go: |.+:\d+(?::\d+)?: )?\S+@v\S+: read "https://[^"\s]+/@v/[^"\s]+\.(?:zip|mod|info)": stream error: stream ID \d+; INTERNAL_ERROR; received from peer$`)
	urlRedactPattern   = regexp.MustCompile(`https?://\S+`)
	secretRedact       = regexp.MustCompile(`(?i)\b(token|password|secret|key)=\S+`)
)

type attemptRecord struct {
	Number int
	Stdout string
	Stderr string
	Err    error
}

type evidenceFiles struct {
	Number int    `json:"number"`
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
}

type failureRecord struct {
	SchemaVersion  int             `json:"schemaVersion"`
	Target         string          `json:"target"`
	Errors         []string        `json:"errors"`
	AttemptOutputs []evidenceFiles `json:"attemptOutputs"`
}

type runFunc func(ctx context.Context, args []string, env []string, timeout time.Duration) (procrun.Result, error)

type installer struct {
	run    runFunc
	stdout io.Writer
	stderr io.Writer
	now    func() time.Time
	budget time.Duration
	env    []string
	gobin  string
}

func defaultInstaller() *installer {
	gobin := os.Getenv("GOBIN")
	if gobin == "" {
		gobin = "bin/tools"
	}
	return &installer{
		run: func(ctx context.Context, args []string, env []string, timeout time.Duration) (procrun.Result, error) {
			return procrun.Run(ctx, "go", args, procrun.Options{
				Phase:          "pinned Go tool installation",
				Env:            env,
				Timeout:        timeout,
				MaxOutputBytes: maxOutputBytes,
			})
		},
		stdout: os.Stdout,
		stderr: os.Stderr,
		now:    time.Now,
		budget: maxBudget,
		env:    os.Environ(),
		gobin:  gobin,
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	target := ""
	if len(os.Args) == 2 {
		target = os.Args[1]
	}
	inst := defaultInstaller()
	code, _, err := inst.runCLI(ctx, target)
	if err != nil {
		fmt.Fprintln(os.Stderr, redactMessage(err.Error()))
	}
	os.Exit(code)
}

func isTransientDownload(err error) bool {
	var ce *procrun.CommandError
	if !errors.As(err, &ce) {
		return false
	}
	if !ce.HasExit || ce.ExitCode != 1 || ce.Stdout != "" {
		return false
	}
	var errLines []string
	for _, raw := range strings.Split(strings.ReplaceAll(ce.Stderr, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || downloadingPattern.MatchString(line) {
			continue
		}
		errLines = append(errLines, line)
	}
	if len(errLines) == 0 {
		return false
	}
	for _, line := range errLines {
		if !transientPattern.MatchString(line) {
			return false
		}
	}
	return true
}

func redactMessage(msg string) string {
	msg = urlRedactPattern.ReplaceAllString(msg, "[redacted URL]")
	msg = secretRedact.ReplaceAllString(msg, "$1=[redacted]")
	return msg
}

func (inst *installer) remaining(ctx context.Context, deadline time.Time, last *time.Time) (time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return 0, fmt.Errorf("tool installation cancelled: %w", err)
	}
	now := inst.now()
	if now.Before(*last) {
		return 0, errors.New("tool installation clock is not monotonic")
	}
	*last = now
	rem := deadline.Sub(now)
	if rem <= 0 {
		return 0, errors.New("tool installation exhausted its overall budget")
	}
	return rem, nil
}

func (inst *installer) install(ctx context.Context, target string) ([]attemptRecord, error) {
	if !targetPattern.MatchString(target) {
		return nil, errors.New("tool installation requires one exact pinned version")
	}
	if inst.budget <= 0 || inst.budget > maxBudget {
		return nil, fmt.Errorf("tool installation budget must be within %s", maxBudget)
	}
	started := inst.now()
	deadline := started.Add(inst.budget)
	last := started

	var attempts []attemptRecord
	var errs []error

	for number := 1; number <= maxAttempts; number++ {
		rem, err := inst.remaining(ctx, deadline, &last)
		if err != nil {
			errs = append(errs, err)
			return attempts, errors.Join(errs...)
		}
		res, runErr := inst.run(ctx, []string{"install", target}, inst.env, rem)
		if runErr != nil {
			var ce *procrun.CommandError
			stdout, stderr := res.Stdout, res.Stderr
			if errors.As(runErr, &ce) {
				if stdout == "" {
					stdout = ce.Stdout
				}
				if stderr == "" {
					stderr = ce.Stderr
				}
			}
			attempts = append(attempts, attemptRecord{Number: number, Stdout: stdout, Stderr: stderr, Err: runErr})
			errs = append(errs, runErr)
			if stdout != "" && inst.stdout != nil {
				_, _ = io.WriteString(inst.stdout, stdout)
			}
			if stderr != "" && inst.stderr != nil {
				_, _ = io.WriteString(inst.stderr, stderr)
			}
			if _, err := inst.remaining(ctx, deadline, &last); err != nil {
				errs = append(errs, err)
				return attempts, errors.Join(errs...)
			}
			if number == maxAttempts || !isTransientDownload(runErr) {
				return attempts, errors.Join(errs...)
			}
			continue
		}

		attempts = append(attempts, attemptRecord{Number: number, Stdout: res.Stdout, Stderr: res.Stderr})
		if res.Stdout != "" && inst.stdout != nil {
			_, _ = io.WriteString(inst.stdout, res.Stdout)
		}
		if res.Stderr != "" && inst.stderr != nil {
			_, _ = io.WriteString(inst.stderr, res.Stderr)
		}
		return attempts, nil
	}
	return attempts, errors.New("tool installation did not settle")
}

func (inst *installer) runCLI(ctx context.Context, target string) (int, string, error) {
	attempts, err := inst.install(ctx, target)
	if err == nil {
		return 0, "", nil
	}
	dir, recErr := inst.writeEvidence(target, attempts, err)
	if recErr != nil {
		return 1, "", errors.Join(err, fmt.Errorf("retain failure evidence: %w", recErr))
	}
	return 1, dir, err
}

func (inst *installer) writeEvidence(target string, attempts []attemptRecord, failure error) (string, error) {
	base, err := filepath.Abs(inst.gobin)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(base, ".install-evidence-")
	if err != nil {
		return "", err
	}
	var files []evidenceFiles
	for _, a := range attempts {
		outPath := filepath.Join(dir, fmt.Sprintf("%d.stdout.log", a.Number))
		errPath := filepath.Join(dir, fmt.Sprintf("%d.stderr.log", a.Number))
		if err := os.WriteFile(outPath, []byte(a.Stdout), 0o600); err != nil {
			return dir, err
		}
		if err := os.WriteFile(errPath, []byte(a.Stderr), 0o600); err != nil {
			return dir, err
		}
		files = append(files, evidenceFiles{Number: a.Number, Stdout: outPath, Stderr: errPath})
	}
	rec := failureRecord{
		SchemaVersion:  1,
		Target:         target,
		Errors:         []string{redactMessage(failure.Error())},
		AttemptOutputs: files,
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return dir, err
	}
	data = append(data, '\n')
	if err := os.WriteFile(filepath.Join(dir, "failure.json"), data, 0o600); err != nil {
		return dir, err
	}
	return dir, nil
}
