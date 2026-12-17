package procrun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const defaultMaxOutputBytes = 16 * 1024 * 1024

// Options configures a bounded, owned subprocess execution.
type Options struct {
	Phase          string
	Dir            string
	Env            []string
	Timeout        time.Duration
	MaxOutputBytes int
	InheritStdio   bool
	Stdin          io.Reader
}

// Result holds the captured output and exit status of a completed command.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// CommandError records a failed command along with any captured output.
type CommandError struct {
	Phase    string
	Command  string
	Args     []string
	ExitCode int
	HasExit  bool
	Stdout   string
	Stderr   string
	Err      error
}

func (e *CommandError) Error() string {
	msg := fmt.Sprintf("%s: %v", e.Command, e.Err)
	if e.Phase != "" {
		msg = fmt.Sprintf("%s: %s", e.Phase, msg)
	}
	if s := strings.TrimSpace(e.Stderr); s != "" {
		return msg + "\n" + s
	}
	return msg
}

func (e *CommandError) Unwrap() error { return e.Err }

type boundedBuffer struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	limit    int
	exceeded bool
	onLimit  func()
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 {
		return b.buf.Write(p)
	}
	rem := b.limit - b.buf.Len()
	if len(p) > rem {
		if rem > 0 {
			_, _ = b.buf.Write(p[:rem])
		}
		if !b.exceeded {
			b.exceeded = true
			if b.onLimit != nil {
				b.onLimit()
			}
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *boundedBuffer) Exceeded() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.exceeded
}

// Run executes command with owned process-tree cleanup and optional output capture.
// When opts.InheritStdio is true, stdout and stderr inherit the parent streams.
// Non-zero exit codes return a *CommandError (with HasExit=true and ExitCode set).
func Run(ctx context.Context, command string, args []string, opts Options) (Result, error) {
	var runCtx context.Context
	var cancel context.CancelFunc
	if opts.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, opts.Timeout)
	} else {
		runCtx, cancel = context.WithCancel(ctx)
	}
	defer cancel()

	cmd := exec.CommandContext(runCtx, command, args...)
	cmd.Dir = opts.Dir
	if opts.Env != nil {
		cmd.Env = opts.Env
	}
	cmd.Stdin = opts.Stdin
	cmd.WaitDelay = 5 * time.Second

	maxBytes := opts.MaxOutputBytes
	if maxBytes == 0 {
		maxBytes = defaultMaxOutputBytes
	}

	var outBuf, errBuf *boundedBuffer
	if opts.InheritStdio {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	} else {
		var overflowOnce sync.Once
		onOverflow := func() {
			overflowOnce.Do(cancel)
		}
		outBuf = &boundedBuffer{limit: maxBytes, onLimit: onOverflow}
		errBuf = &boundedBuffer{limit: maxBytes, onLimit: onOverflow}
		cmd.Stdout = outBuf
		cmd.Stderr = errBuf
	}

	prepareCommand(cmd)

	if err := cmd.Start(); err != nil {
		return Result{}, &CommandError{
			Phase:   opts.Phase,
			Command: command,
			Args:    args,
			Err:     err,
		}
	}

	cleanup := attachProcess(cmd, runCtx)
	waitErr := cmd.Wait()
	cleanup()

	var res Result
	if outBuf != nil {
		res.Stdout = outBuf.String()
		res.Stderr = errBuf.String()
	}

	if outBuf != nil && (outBuf.Exceeded() || errBuf.Exceeded()) {
		return res, &CommandError{
			Phase:   opts.Phase,
			Command: command,
			Args:    args,
			Stdout:  res.Stdout,
			Stderr:  res.Stderr,
			Err:     fmt.Errorf("output exceeded %d bytes", maxBytes),
		}
	}

	if waitErr != nil {
		ce := &CommandError{
			Phase:   opts.Phase,
			Command: command,
			Args:    args,
			Stdout:  res.Stdout,
			Stderr:  res.Stderr,
			Err:     waitErr,
		}
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			ce.ExitCode = exitErr.ExitCode()
			ce.HasExit = true
			res.ExitCode = exitErr.ExitCode()
		}
		return res, ce
	}

	return res, nil
}
