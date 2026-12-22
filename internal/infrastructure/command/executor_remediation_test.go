package command_test

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/habaduday/haba-proxy/internal/infrastructure/command"
)

func TestExecutor_Start_WhenLargeOutput_ThenStreamsWithoutBuffering(t *testing.T) {
	// Given
	executor := command.New(command.Options{Timeout: 30 * time.Second})
	execution, err := executor.Start(context.Background(), "sh", "-c", "printf '0123456789abcdef'; sleep 30")
	require.NoError(t, err)

	// When: read the complete prefix while the command is still running.
	output := make([]byte, 16)
	_, err = io.ReadFull(execution, output)

	// Then
	require.NoError(t, err)
	assert.Equal(t, "0123456789abcdef", string(output))
	require.NoError(t, execution.Close())
	_, waitErr := execution.Wait()
	assert.ErrorIs(t, waitErr, context.Canceled)
}
