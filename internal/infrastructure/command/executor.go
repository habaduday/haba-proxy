// Package command provides a local command executor that runs argument lists
// without a shell, bounds captured output, enforces a timeout and stops the
// whole process group on timeout or cancellation.
package command

import (
	"bytes"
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

	// DefaultOutputLimit is used when no output limit is configured.
	DefaultOutputLimit = 1048576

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
	// OutputLimit is the maximum number of output bytes kept. A non-positive
	// value selects DefaultOutputLimit.
	OutputLimit int
}

// Result describes the outcome of a command.
type Result = domain.CommandResult

// Executor runs local commands.
type Executor struct {
	timeout     time.Duration
	outputLimit int
}

// New creates an Executor with the given options.
func New(opts Options) *Executor {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	outputLimit := opts.OutputLimit
	if outputLimit <= 0 {
		outputLimit = DefaultOutputLimit
	}

	return &Executor{
		timeout:     timeout,
		outputLimit: outputLimit,
	}
}

// Run executes the argument list argv without invoking a shell. argv[0] is
// the program and the remaining elements are passed as arguments unchanged.
//
// When sink is non-nil, the kept output is also written to it as it is
// captured, so a caller can expose output incrementally while the command
// runs. A sink write failure stops the whole process group and is returned as
// the command error.
func (e *Executor) Run(ctx context.Context, sink io.Writer, argv ...string) (Result, error) {
	if len(argv) == 0 {
		return Result{}, errors.New("command argument list is empty")
	}

	program, err := lookPath(argv[0])
	if err != nil {
		return Result{}, err
	}

	runCtx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	buf := newBoundedBuffer(e.outputLimit, sink)

	// #nosec G204 -- the program and arguments come from the fixed operation
	// catalog, never from client input; no shell is involved.
	cmd := exec.CommandContext(runCtx, program, argv[1:]...)
	cmd.Env = []string{"PATH=" + StandardPath}
	cmd.Stdout = buf
	cmd.Stderr = buf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = waitDelay

	var stopped atomic.Bool
	cmd.Cancel = func() error {
		stopped.Store(true)
		stopProcessGroup(cmd.Process.Pid)
		return nil
	}

	if err := cmd.Start(); err != nil {
		return buf.result(nil), fmt.Errorf("failed to start program %q: %w", argv[0], err)
	}

	waitDone := make(chan struct{})
	var watcher sync.WaitGroup
	watcher.Add(1)
	go func() {
		defer watcher.Done()
		select {
		case <-buf.failed:
			stopProcessGroup(cmd.Process.Pid)
		case <-waitDone:
		}
	}()

	waitErr := cmd.Wait()
	close(waitDone)
	watcher.Wait()

	if sinkErr := buf.sinkError(); sinkErr != nil {
		stopProcessGroup(cmd.Process.Pid)
		return buf.result(nil), fmt.Errorf("command output delivery failed: %w", sinkErr)
	}

	if stopped.Load() {
		result := buf.result(nil)
		if err := ctx.Err(); err != nil {
			return result, fmt.Errorf("command canceled: %w", err)
		}

		return result, fmt.Errorf("%w: %w", ErrTimeout, context.DeadlineExceeded)
	}

	if waitErr == nil {
		code := 0
		return buf.result(&code), nil
	}

	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		code := exitErr.ExitCode()
		if code < 0 {
			return buf.result(&code), fmt.Errorf("%w: %w", ErrAbnormalTermination, waitErr)
		}
		return buf.result(&code), nil
	}

	return buf.result(nil), fmt.Errorf("command failed: %w", waitErr)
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

type boundedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
	sink      io.Writer
	sinkErr   error
	failed    chan struct{}
	failOnce  sync.Once
}

func newBoundedBuffer(limit int, sink io.Writer) *boundedBuffer {
	return &boundedBuffer{
		limit:  limit,
		sink:   sink,
		failed: make(chan struct{}),
	}
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	remaining := b.limit - b.buf.Len()
	kept := p
	if len(kept) > remaining {
		if remaining < 0 {
			remaining = 0
		}
		kept = kept[:remaining]
	}

	if len(kept) > 0 {
		_, _ = b.buf.Write(kept)
		if b.sink != nil {
			n, err := b.sink.Write(kept)
			if err != nil {
				b.recordSinkError(err)
				return 0, err
			}
			if n < len(kept) {
				b.recordSinkError(io.ErrShortWrite)
				return 0, io.ErrShortWrite
			}
		}
	}

	if len(p) > remaining {
		wasTruncated := b.truncated
		b.truncated = true
		if !wasTruncated {
			if observer, ok := b.sink.(domain.TruncationObserver); ok {
				if err := observer.MarkTruncated(); err != nil {
					b.recordSinkError(err)
					return 0, err
				}
			}
		}
	}

	return len(p), nil
}

func (b *boundedBuffer) recordSinkError(err error) {
	if b.sinkErr == nil {
		b.sinkErr = err
	}
	b.failOnce.Do(func() {
		close(b.failed)
	})
}

func (b *boundedBuffer) sinkError() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sinkErr
}

func (b *boundedBuffer) result(exitCode *int) Result {
	b.mu.Lock()
	defer b.mu.Unlock()

	return Result{
		Output:    b.buf.String(),
		ExitCode:  exitCode,
		Truncated: b.truncated,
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
