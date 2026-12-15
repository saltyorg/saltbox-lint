//go:build linux || darwin

package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The subprocess isolates the controlling terminal and signal handler from the
// test runner while exercising the real command tree and cancellation boundary.
// It reports "started" before running the command, then the terminal mode
// check, on the proof pipe, and ends its terminal output with
// terminalHelperDone.
func TestTerminalInterruptHelper(t *testing.T) {
	if os.Getenv("SALTBOX_LINT_TERMINAL_HELPER") != "1" {
		return
	}
	proof := os.NewFile(3, "terminal-proof")
	ack := os.NewFile(4, "terminal-ack")
	// The parent's Ctrl+C, sent once the query is on the terminal, must end
	// the query: a loaded machine can delay that write past the command's
	// own 250 ms answer timeout, which would quietly continue with the dark
	// theme instead. The whole run takes about 11 s even at 5% of one CPU,
	// so a query still running after a minute has missed Ctrl+C: it times
	// out, and the run fails within about a minute whatever -timeout is.
	backgroundQueryTimeout = time.Minute
	if _, err := fmt.Fprintln(proof, "started"); err != nil {
		os.Exit(3)
	}
	before, beforeErr := unix.IoctlGetTermios(int(os.Stdin.Fd()), terminalGetState)
	ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt)
	start := time.Now()
	code := Run(ctx, []string{"rules", "jinja-layout", "--theme", "auto", "--color", "always"}, Streams{In: os.Stdin, Out: os.Stdout, Err: os.Stderr}, "test")
	stop()
	ranToTimeout := time.Since(start) >= backgroundQueryTimeout
	after, afterErr := unix.IoctlGetTermios(int(os.Stdin.Fd()), terminalGetState)
	proofResult := "restored"
	switch {
	case beforeErr != nil || afterErr != nil:
		proofResult = fmt.Sprintf("terminal ioctl: before=%v after=%v", beforeErr, afterErr)
	case *after != *before:
		proofResult = fmt.Sprintf("terminal mode changed: before=%+v after=%+v", before, after)
	case ranToTimeout:
		// Ctrl+C cancels the command either way; only the time shows that
		// the query ignored it until its timeout.
		proofResult = fmt.Sprintf("the command ran for its query's %v timeout instead of stopping for Ctrl+C", backgroundQueryTimeout)
	}
	if _, err := fmt.Fprintln(os.Stdout, terminalHelperDone); err != nil {
		os.Exit(3)
	}
	if _, err := fmt.Fprintln(proof, proofResult); err != nil {
		os.Exit(3)
	}
	var release [1]byte
	_, _ = io.ReadFull(ack, release[:])
	os.Exit(code)
}

// terminalHelperDone follows everything the helper's command writes to the
// terminal.
const terminalHelperDone = "terminal helper done"

// The helper's progress is read from what it writes: its start and mode
// check on the proof pipe, and the query and cancellation on the terminal.
// Starting a race-instrumented test binary on a loaded runner has no useful
// time bound, so nothing here waits on a fixed clock. The helper's early
// exit closes the proof pipe, and its query gives up a minute after it
// starts. The test binary's own deadline, less time to report what had been
// seen, ends a run that would otherwise hang.
func TestTerminalQueryPreservesInterruptAndRestoresMode(t *testing.T) {
	master, slave := openTestPTY(t)
	fd := int(master.Fd())
	before, err := unix.IoctlGetTermios(int(slave.Fd()), terminalGetState)
	if err != nil {
		t.Fatal(err)
	}
	if before.Lflag&unix.ISIG == 0 || before.Cc[unix.VINTR] != 3 {
		t.Fatalf("unexpected PTY interrupt mode: %+v", before)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "-test.run=^TestTerminalInterruptHelper$")
	command.Env = append(withoutEnvironment(withoutEnvironment(os.Environ(), "NO_COLOR"), "TERM"), "TERM=xterm-256color", "SALTBOX_LINT_TERMINAL_HELPER=1")
	command.Stdin, command.Stdout, command.Stderr = slave, slave, slave
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	proofRead, proofWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = proofRead.Close() }()
	defer func() { _ = proofWrite.Close() }()
	ackRead, ackWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ackRead.Close() }()
	defer func() { _ = ackWrite.Close() }()
	command.ExtraFiles = []*os.File{proofWrite, ackRead}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	_ = proofWrite.Close()
	_ = ackRead.Close()
	defer func() {
		if command.ProcessState == nil {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	}()
	var output bytes.Buffer
	var proof bytes.Buffer
	sent := false
	phase := func() string {
		switch {
		case !strings.HasPrefix(proof.String(), "started\n"):
			return "helper not started"
		case !sent:
			return "helper started, no background query on the terminal"
		case !strings.Contains(output.String(), "context canceled"):
			return "Ctrl+C sent, command not cancelled"
		case strings.Count(proof.String(), "\n") < 2:
			return "command cancelled, no terminal mode result"
		default:
			return "terminal mode result, no end of terminal output"
		}
	}
	waitMilliseconds := -1
	reportBy, bounded := t.Deadline()
	reportBy = reportBy.Add(-15 * time.Second)
	// The helper ends its terminal output, then writes its mode result.
	for strings.Count(proof.String(), "\n") < 2 || !strings.Contains(output.String(), terminalHelperDone) {
		if bounded {
			remaining := time.Until(reportBy)
			if remaining <= 0 {
				t.Fatalf("%s by the test deadline: sent=%t output=%q proof=%q", phase(), sent, output.String(), proof.String())
			}
			waitMilliseconds = int((remaining + time.Millisecond - 1) / time.Millisecond)
		}
		pollFDs := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}, {Fd: int32(proofRead.Fd()), Events: unix.POLLIN}}
		ready, err := unix.Poll(pollFDs, waitMilliseconds)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			t.Fatalf("poll (%s): %v: output=%q proof=%q", phase(), err, output.String(), proof.String())
		}
		if ready == 0 {
			continue
		}
		for i, name := range []string{"terminal", "proof pipe"} {
			if pollFDs[i].Revents&(unix.POLLERR|unix.POLLNVAL) != 0 {
				t.Fatalf("%s poll events %#x (%s): output=%q proof=%q", name, pollFDs[i].Revents, phase(), output.String(), proof.String())
			}
		}
		if pollFDs[0].Revents&(unix.POLLIN|unix.POLLHUP) != 0 {
			var chunk [4096]byte
			n, err := unix.Read(fd, chunk[:])
			if err != nil {
				t.Fatalf("read the terminal (%s): %v: output=%q proof=%q", phase(), err, output.String(), proof.String())
			}
			if n == 0 {
				t.Fatalf("terminal closed (%s): output=%q proof=%q", phase(), output.String(), proof.String())
			}
			output.Write(chunk[:n])
			if !sent && bytes.Contains(output.Bytes(), []byte("\x1b]11;?")) {
				if _, err := unix.Write(fd, []byte{3}); err != nil {
					t.Fatalf("write Ctrl+C (%s): %v: output=%q proof=%q", phase(), err, output.String(), proof.String())
				}
				sent = true
			}
		}
		if pollFDs[1].Revents&(unix.POLLIN|unix.POLLHUP) != 0 {
			var chunk [4096]byte
			n, err := unix.Read(int(proofRead.Fd()), chunk[:])
			if err != nil {
				t.Fatalf("read the proof pipe (%s): %v: output=%q proof=%q", phase(), err, output.String(), proof.String())
			}
			if n == 0 {
				t.Fatalf("terminal proof pipe closed (%s): output=%q proof=%q", phase(), output.String(), proof.String())
			}
			proof.Write(chunk[:n])
		}
	}
	commandOutput, _, _ := strings.Cut(output.String(), terminalHelperDone)
	if !sent || !strings.Contains(commandOutput, "context canceled") || strings.Contains(commandOutput, "Good example:") || proof.String() != "started\nrestored\n" {
		t.Fatalf("sent=%t output=%q proof=%q", sent, output.String(), proof.String())
	}
	after, err := unix.IoctlGetTermios(int(slave.Fd()), terminalGetState)
	if err != nil {
		t.Fatal(err)
	}
	if *after != *before {
		t.Fatalf("terminal mode changed: before=%+v after=%+v", before, after)
	}
	if _, err := ackWrite.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	err = command.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("exit=%v output=%q proof=%q", err, output.String(), proof.String())
	}
}

func TestBackgroundQueryStopsBeforeInspectingOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := queryBackground(ctx, nil, backgroundQueryTimeout); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
