package command_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/habaduday/haba-proxy/internal/infrastructure/command"
)

type failingWriter struct {
	err error
}

func (w failingWriter) Write(_ []byte) (int, error) {
	return 0, w.err
}

type truncationObserver struct {
	marked chan struct{}
}

func (o *truncationObserver) Write(p []byte) (int, error) {
	return len(p), nil
}

func (o *truncationObserver) MarkTruncated() error {
	select {
	case <-o.marked:
	default:
		close(o.marked)
	}
	return nil
}

func TestExecutor_Run_WhenSinkWriteFails_ThenReturnsSinkErrorAndStopsCommand(t *testing.T) {
	// Given
	runner := command.New(command.Options{Timeout: 30 * time.Second})
	ctx := context.Background()
	sinkErr := errors.New("sink failure")

	// When
	start := time.Now()
	res, err := runner.Run(ctx, failingWriter{err: sinkErr}, "sh", "-c", "echo hello; sleep 30")

	// Then
	require.Error(t, err)
	assert.ErrorIs(t, err, sinkErr)
	assert.Less(t, time.Since(start), 2*time.Second)
	assert.Nil(t, res.ExitCode)
}

func TestExecutor_Run_WhenSinkAcceptsRetainedPrefixOnly_ThenSucceeds(t *testing.T) {
	// Given
	runner := command.New(command.Options{OutputLimit: 5})
	ctx := context.Background()
	var received []byte
	sink := writerFunc(func(p []byte) (int, error) {
		received = append(received, p...)
		return len(p), nil
	})

	// When
	res, err := runner.Run(ctx, sink, "sh", "-c", "printf '0123456789abcdef'")

	// Then
	require.NoError(t, err)
	require.NotNil(t, res.ExitCode)
	assert.Equal(t, 0, *res.ExitCode)
	assert.True(t, res.Truncated)
	assert.Equal(t, "01234", res.Output)
	assert.Equal(t, "01234", string(received))
}

func TestExecutor_Run_WhenTruncated_ThenObserverIsNotifiedWhileCommandRuns(t *testing.T) {
	// Given
	runner := command.New(command.Options{OutputLimit: 5, Timeout: 30 * time.Second})
	ctx := context.Background()
	observer := &truncationObserver{marked: make(chan struct{})}

	// When
	resultCh := make(chan error, 1)
	go func() {
		_, err := runner.Run(ctx, observer, "sh", "-c", "printf '0123456789'; sleep 0.3")
		resultCh <- err
	}()

	// Then: the observer is notified before the command exits.
	select {
	case <-observer.marked:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("truncation observer was not notified while command was running")
	}
	require.NoError(t, <-resultCh)
}

func TestExecutor_Run_WhenProcessKilledBySignal_ThenReturnsAbnormalTerminationError(t *testing.T) {
	// Given
	runner := command.New(command.Options{Timeout: 30 * time.Second})
	ctx := context.Background()

	// When: the shell kills itself with SIGKILL, bypassing the executor's
	// cancellation path.
	res, err := runner.Run(ctx, nil, "sh", "-c", "kill -9 $$")

	// Then
	require.Error(t, err)
	assert.ErrorIs(t, err, command.ErrAbnormalTermination)
	require.NotNil(t, res.ExitCode)
	assert.Negative(t, *res.ExitCode)
}

func TestExecutor_Run_WhenProcessKilledBySignal_ThenOutputIsRetained(t *testing.T) {
	// Given
	runner := command.New(command.Options{Timeout: 30 * time.Second})
	ctx := context.Background()

	// When
	res, err := runner.Run(ctx, nil, "sh", "-c", "echo before; kill -TERM $$")

	// Then
	require.Error(t, err)
	assert.ErrorIs(t, err, command.ErrAbnormalTermination)
	assert.Contains(t, res.Output, "before")
}

type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) {
	return f(p)
}
