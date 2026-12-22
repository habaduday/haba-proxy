package command_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/habaduday/haba-proxy/internal/infrastructure/command"
)

func runCommand(t *testing.T, ctx context.Context, executor *command.Executor, argv ...string) (string, *int, error) {
	t.Helper()
	execution, err := executor.Start(ctx, argv...)
	if err != nil {
		return "", nil, err
	}

	output, readErr := io.ReadAll(execution)
	require.NoError(t, readErr)
	exitCode, waitErr := execution.Wait()
	require.NoError(t, execution.Close())
	return string(output), exitCode, waitErr
}

func TestExecutor_Start_WhenSimpleCommand_ThenStreamsOutputAndSucceeds(t *testing.T) {
	// Given
	executor := command.New(command.Options{})

	// When
	output, exitCode, err := runCommand(t, context.Background(), executor, "echo", "OK")

	// Then
	require.NoError(t, err)
	require.NotNil(t, exitCode)
	assert.Equal(t, 0, *exitCode)
	assert.Equal(t, "OK\n", output)
}

func TestExecutor_Start_WhenNonZeroExit_ThenReportsExitCodeAndOutput(t *testing.T) {
	// Given
	executor := command.New(command.Options{})

	// When
	output, exitCode, err := runCommand(t, context.Background(), executor, "sh", "-c", "echo boom; exit 3")

	// Then
	require.NoError(t, err)
	require.NotNil(t, exitCode)
	assert.Equal(t, 3, *exitCode)
	assert.Equal(t, "boom\n", output)
}

func TestExecutor_Start_WhenShellSyntaxArgument_ThenPassedUnchanged(t *testing.T) {
	// Given
	executor := command.New(command.Options{})
	arg := "a;b|c$(echo nope)&&d"

	// When
	output, exitCode, err := runCommand(t, context.Background(), executor, "printf", "%s", arg)

	// Then
	require.NoError(t, err)
	require.NotNil(t, exitCode)
	assert.Equal(t, 0, *exitCode)
	assert.Equal(t, arg, output)
}

func TestExecutor_Start_WhenProgramMissing_ThenReturnsErrorNamingProgram(t *testing.T) {
	// Given
	executor := command.New(command.Options{})

	// When
	execution, err := executor.Start(context.Background(), "habapa-definitely-missing-program")

	// Then
	assert.Nil(t, execution)
	require.Error(t, err)
	assert.ErrorIs(t, err, exec.ErrNotFound)
	assert.Contains(t, err.Error(), "habapa-definitely-missing-program")
}

func TestExecutor_Start_WhenCanceled_ThenStopsChildProcess(t *testing.T) {
	// Given
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	executor := command.New(command.Options{})
	ctx, cancel := context.WithCancel(context.Background())
	execution, err := executor.Start(ctx, "sh", "-c", "sleep 30 & echo $! > "+pidFile+"; wait")
	require.NoError(t, err)

	// Read output while waiting for the child to start.
	outputDone := make(chan error, 1)
	go func() {
		_, readErr := io.Copy(io.Discard, execution)
		outputDone <- readErr
	}()

	require.Eventually(t, func() bool {
		data, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		_, err = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil
	}, 2*time.Second, 20*time.Millisecond)

	pidData, err := os.ReadFile(pidFile)
	require.NoError(t, err)
	childPID, err := strconv.Atoi(strings.TrimSpace(string(pidData)))
	require.NoError(t, err)

	// When
	cancel()
	require.NoError(t, <-outputDone)
	_, waitErr := execution.Wait()

	// Then
	require.Error(t, waitErr)
	assert.ErrorIs(t, waitErr, context.Canceled)
	require.NoError(t, execution.Close())
	require.Eventually(t, func() bool {
		return syscall.Kill(childPID, 0) == syscall.ESRCH
	}, 2*time.Second, 20*time.Millisecond)
}

func TestExecutor_Start_WhenTimeoutExceeded_ThenReturnsTimeoutError(t *testing.T) {
	// Given
	executor := command.New(command.Options{Timeout: 100 * time.Millisecond})

	// When
	start := time.Now()
	output, exitCode, err := runCommand(t, context.Background(), executor, "sleep", "5")

	// Then
	require.Error(t, err)
	assert.ErrorIs(t, err, command.ErrTimeout)
	assert.Less(t, time.Since(start), 2*time.Second)
	assert.Nil(t, exitCode)
	assert.Empty(t, output)
}

func TestExecutor_Start_WhenOutputOnBothStreams_ThenCombined(t *testing.T) {
	// Given
	executor := command.New(command.Options{})

	// When
	output, exitCode, err := runCommand(t, context.Background(), executor, "sh", "-c", "echo out; echo err >&2")

	// Then
	require.NoError(t, err)
	require.NotNil(t, exitCode)
	assert.Equal(t, 0, *exitCode)
	assert.Equal(t, "out\nerr\n", output)
}

func TestExecutor_Start_WhenProcessRuns_ThenOutputIsAvailableBeforeCompletion(t *testing.T) {
	// Given
	executor := command.New(command.Options{Timeout: 30 * time.Second})
	execution, err := executor.Start(context.Background(), "sh", "-c", "printf ready; sleep 30")
	require.NoError(t, err)

	// When
	output := make([]byte, len("ready"))
	_, err = io.ReadFull(execution, output)

	// Then
	require.NoError(t, err)
	assert.Equal(t, "ready", string(output))
	require.NoError(t, execution.Close())
	_, waitErr := execution.Wait()
	assert.ErrorIs(t, waitErr, context.Canceled)
}

func TestExecutor_Start_WhenClosedBeforeCompletion_ThenStopsChildProcess(t *testing.T) {
	// Given
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	executor := command.New(command.Options{Timeout: 30 * time.Second})
	execution, err := executor.Start(context.Background(), "sh", "-c", "sleep 30 & echo $! > "+pidFile+"; wait")
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		data, err := os.ReadFile(pidFile)
		return err == nil && len(data) > 0
	}, 2*time.Second, 20*time.Millisecond)
	pidData, err := os.ReadFile(pidFile)
	require.NoError(t, err)
	childPID, err := strconv.Atoi(strings.TrimSpace(string(pidData)))
	require.NoError(t, err)

	// When
	require.NoError(t, execution.Close())
	_, waitErr := execution.Wait()

	// Then
	assert.ErrorIs(t, waitErr, context.Canceled)
	require.Eventually(t, func() bool {
		return syscall.Kill(childPID, 0) == syscall.ESRCH
	}, 2*time.Second, 20*time.Millisecond)
}

func TestExecutor_Start_WhenProcessKilledBySignal_ThenReturnsAbnormalTerminationError(t *testing.T) {
	// Given
	executor := command.New(command.Options{Timeout: 30 * time.Second})

	// When
	output, exitCode, err := runCommand(t, context.Background(), executor, "sh", "-c", "echo before; kill -TERM $$")

	// Then
	require.Error(t, err)
	assert.ErrorIs(t, err, command.ErrAbnormalTermination)
	require.NotNil(t, exitCode)
	assert.Negative(t, *exitCode)
	assert.Contains(t, output, "before")
}

func TestExecutor_Start_WhenCalledTwiceAfterCompletion_ThenReturnsSameResult(t *testing.T) {
	// Given
	executor := command.New(command.Options{})
	execution, err := executor.Start(context.Background(), "echo", "OK")
	require.NoError(t, err)
	_, err = io.Copy(io.Discard, execution)
	require.NoError(t, err)
	firstCode, firstErr := execution.Wait()

	// When
	secondCode, secondErr := execution.Wait()
	require.NoError(t, execution.Close())
	require.NoError(t, execution.Close())

	// Then
	assert.Equal(t, firstCode, secondCode)
	assert.Equal(t, firstErr, secondErr)
}
