package command_test

import (
	"context"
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

func TestExecutor_Run_WhenSimpleCommand_ThenSucceeds(t *testing.T) {
	// Given
	runner := command.New(command.Options{})
	ctx := context.Background()

	// When
	res, err := runner.Run(ctx, nil, "echo", "OK")

	// Then
	require.NoError(t, err)
	require.NotNil(t, res.ExitCode)
	assert.Equal(t, 0, *res.ExitCode)
	assert.Equal(t, "OK\n", res.Output)
	assert.False(t, res.Truncated)
}

func TestExecutor_Run_WhenNonZeroExit_ThenReportsExitCodeAndOutput(t *testing.T) {
	// Given
	runner := command.New(command.Options{})
	ctx := context.Background()

	// When
	res, err := runner.Run(ctx, nil, "sh", "-c", "echo boom; exit 3")

	// Then
	require.NoError(t, err)
	require.NotNil(t, res.ExitCode)
	assert.Equal(t, 3, *res.ExitCode)
	assert.Equal(t, "boom\n", res.Output)
}

func TestExecutor_Run_WhenShellSyntaxArgument_ThenPassedUnchanged(t *testing.T) {
	// Given
	runner := command.New(command.Options{})
	ctx := context.Background()
	arg := "a;b|c$(echo nope)&&d"

	// When
	res, err := runner.Run(ctx, nil, "printf", "%s", arg)

	// Then
	require.NoError(t, err)
	require.NotNil(t, res.ExitCode)
	assert.Equal(t, 0, *res.ExitCode)
	assert.Equal(t, arg, res.Output)
}

func TestExecutor_Run_WhenProgramMissing_ThenReturnsErrorNamingProgram(t *testing.T) {
	// Given
	runner := command.New(command.Options{})
	ctx := context.Background()

	// When
	res, err := runner.Run(ctx, nil, "habapa-definitely-missing-program")

	// Then
	require.Error(t, err)
	assert.ErrorIs(t, err, exec.ErrNotFound)
	assert.Contains(t, err.Error(), "habapa-definitely-missing-program")
	assert.Nil(t, res.ExitCode)
}

func TestExecutor_Run_WhenOutputExceedsLimit_ThenKeepsPrefixAndMarksTruncated(t *testing.T) {
	// Given
	runner := command.New(command.Options{OutputLimit: 10})
	ctx := context.Background()

	// When
	res, err := runner.Run(ctx, nil, "sh", "-c", "printf '0123456789abcdef'")

	// Then
	require.NoError(t, err)
	require.NotNil(t, res.ExitCode)
	assert.Equal(t, 0, *res.ExitCode)
	assert.True(t, res.Truncated)
	assert.Equal(t, "0123456789", res.Output)
}

func TestExecutor_Run_WhenCanceled_ThenStopsChildProcess(t *testing.T) {
	// Given
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	runner := command.New(command.Options{})
	ctx, cancel := context.WithCancel(context.Background())

	// When
	resultCh := make(chan error, 1)
	go func() {
		_, err := runner.Run(ctx, nil, "sh", "-c", "sleep 30 & echo $! > "+pidFile+"; wait")
		resultCh <- err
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

	cancel()
	err = <-resultCh

	// Then
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	require.Eventually(t, func() bool {
		return syscall.Kill(childPID, 0) == syscall.ESRCH
	}, 2*time.Second, 20*time.Millisecond)
}

func TestExecutor_Run_WhenTimeoutExceeded_ThenReturnsTimeoutError(t *testing.T) {
	// Given
	runner := command.New(command.Options{Timeout: 100 * time.Millisecond})
	ctx := context.Background()

	// When
	start := time.Now()
	res, err := runner.Run(ctx, nil, "sleep", "5")

	// Then
	require.Error(t, err)
	assert.ErrorIs(t, err, command.ErrTimeout)
	assert.Less(t, time.Since(start), 2*time.Second)
	assert.Nil(t, res.ExitCode)
}

func TestExecutor_Run_WhenOutputOnBothStreams_ThenCombined(t *testing.T) {
	// Given
	runner := command.New(command.Options{})
	ctx := context.Background()

	// When
	res, err := runner.Run(ctx, nil, "sh", "-c", "echo out; echo err >&2")

	// Then
	require.NoError(t, err)
	assert.Equal(t, "out\nerr\n", res.Output)
}
