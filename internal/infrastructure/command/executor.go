// Package command provides a local command executor that streams argument-list
// execution without a shell, enforces a timeout and stops the whole process
// group on timeout, cancellation or abandonment.
package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/habaduday/haba-proxy/internal/domain"
)

const (
	// StandardPath is the fixed PATH used to resolve programs and passed to
	// every command, so command behavior does not depend on the environment
	// the agent was started in.
	StandardPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

	// DefaultTimeout is used when no timeout is configured.
	DefaultTimeout = 10 * time.Minute

	waitDelay = 2 * time.Second
)

// ErrTimeout is returned when a command runs longer than its timeout.
var ErrTimeout = errors.New("command timed out")

// ErrAbnormalTermination is returned when a process is terminated by a signal
// instead of exiting normally.
var ErrAbnormalTermination = errors.New("command terminated abnormally")

// Options configures an Executor.
type Options struct {
	// Timeout is the maximum duration of a single command. A non-positive
	// value selects DefaultTimeout.
	Timeout time.Duration
}

// Executor runs local commands.
type Executor struct {
	timeout time.Duration
}

// New creates an Executor with the given options.
func New(opts Options) *Executor {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	return &Executor{timeout: timeout}
}

// Start executes argv without invoking a shell and returns its combined output
// stream. The caller must drain the stream before or concurrently with Wait.
// Closing an unfinished execution stops its process group and reaps it.
func (e *Executor) Start(ctx context.Context, argv ...string) (domain.Execution, error) {
	if len(argv) == 0 {
		return nil, errors.New("command argument list is empty")
	}

	program, err := lookPath(argv[0])
	if err != nil {
		return nil, err
	}

	runCtx, cancel := context.WithTimeout(ctx, e.timeout)

	// #nosec G204 -- the program and arguments come from the fixed operation
	// catalog, never from client input; no shell is involved.
	cmd := exec.CommandContext(runCtx, program, argv[1:]...)
	cmd.Env = []string{"PATH=" + StandardPath}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = waitDelay

	stop := func() {
		stopProcessGroup(cmd.Process.Pid)
	}
	cmd.Cancel = func() error {
		stop()
		return nil
	}

	// An explicit child pipe preserves the combined stdout/stderr stream and
	// does not create the hidden output-copy goroutines used by exec.Cmd for
	// arbitrary io.Writers. The parent never writes to this pipe.
	outputReader, outputWriter, err := os.Pipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("failed to create output pipe for program %q: %w", argv[0], err)
	}
	cmd.Stdout = outputWriter
	cmd.Stderr = outputWriter

	if err := cmd.Start(); err != nil {
		cancel()
		_ = outputReader.Close()
		_ = outputWriter.Close()
		return nil, fmt.Errorf("failed to start program %q: %w", argv[0], err)
	}
	if err := outputWriter.Close(); err != nil {
		stopProcessGroup(cmd.Process.Pid)
		_ = outputReader.Close()
		_ = cmd.Wait()
		cancel()
		return nil, fmt.Errorf("failed to close command output pipe: %w", err)
	}

	return newExecution(runCtx, cancel, cmd, outputReader, stop), nil
}

type execution struct {
	ctx    context.Context
	cancel context.CancelFunc
	cmd    *exec.Cmd
	reader *os.File
	stop   func()
	eof    atomic.Bool

	closeOnce sync.Once
	waitOnce  sync.Once
	closeDone chan struct{}
	waitDone  chan struct{}
	exitCode  *int
	waitErr   error
	closeErr  error
}

func newExecution(
	ctx context.Context,
	cancel context.CancelFunc,
	cmd *exec.Cmd,
	reader *os.File,
	stop func(),
) *execution {
	return &execution{
		ctx:       ctx,
		cancel:    cancel,
		cmd:       cmd,
		reader:    reader,
		stop:      stop,
		closeDone: make(chan struct{}),
		waitDone:  make(chan struct{}),
	}
}

func (e *execution) Read(p []byte) (int, error) {
	n, err := e.reader.Read(p)
	if errors.Is(err, io.EOF) {
		e.eof.Store(true)
	}
	return n, err
}

// Close stops an active execution, closes the stream and reaps the process.
// It is safe to call before or after Wait, and more than once.
func (e *execution) Close() error {
	e.closeOnce.Do(func() {
		if !e.eof.Load() {
			e.cancel()
			e.stop()
		}
		readerErr := e.reader.Close()
		_, _ = e.Wait()
		e.closeErr = readerErr
		close(e.closeDone)
	})
	<-e.closeDone
	return e.closeErr
}

// Wait waits for the process and its output cleanup. Call it after draining
// the stream, or concurrently with a separate output reader. A nil exit code
// means the exit code is unknown or unavailable.
func (e *execution) Wait() (*int, error) {
	e.waitOnce.Do(func() {
		defer close(e.waitDone)
		defer e.cancel()

		waitErr := e.cmd.Wait()

		if err := e.ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				e.waitErr = fmt.Errorf("%w: %w", ErrTimeout, context.DeadlineExceeded)
			} else {
				e.waitErr = fmt.Errorf("command canceled: %w", err)
			}
			return
		}

		if waitErr == nil {
			code := 0
			e.exitCode = &code
			return
		}

		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			code := exitErr.ExitCode()
			e.exitCode = &code
			if code < 0 {
				e.waitErr = fmt.Errorf("%w: %w", ErrAbnormalTermination, waitErr)
			}
			return
		}

		e.waitErr = fmt.Errorf("command failed: %w", waitErr)
	})

	<-e.waitDone
	return cloneInt(e.exitCode), e.waitErr
}

// stopProcessGroup kills the whole process group of pid and waits until no
// process remains in the group.
func stopProcessGroup(pid int) {
	if pid <= 0 {
		return
	}

	_ = syscall.Kill(-pid, syscall.SIGKILL)

	deadline := time.Now().Add(waitDelay)
	for {
		err := syscall.Kill(-pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// lookPath resolves program using the fixed standard PATH, ignoring the
// environment the agent was started in.
func lookPath(program string) (string, error) {
	if program == "" {
		return "", errors.New("program name is empty")
	}

	if strings.ContainsRune(program, os.PathSeparator) {
		return program, nil
	}

	for _, dir := range filepath.SplitList(StandardPath) {
		if dir == "" {
			dir = "."
		}

		candidate := filepath.Join(dir, program)
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		if info.Mode()&0o111 == 0 {
			continue
		}

		return candidate, nil
	}

	return "", fmt.Errorf("program %q: %w", program, exec.ErrNotFound)
}

func cloneInt(value *int) *int {
	if value == nil {
		return nil
	}
	clone := *value
	return &clone
}
