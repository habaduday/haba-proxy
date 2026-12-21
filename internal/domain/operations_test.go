package domain_test

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/habaduday/haba-proxy/internal/domain"
)

type stubExecutor struct {
	result domain.CommandResult
	err    error
	argv   []string
}

func (s *stubExecutor) Run(_ context.Context, sink io.Writer, argv ...string) (domain.CommandResult, error) {
	s.argv = append([]string(nil), argv...)
	if sink != nil {
		_, _ = io.WriteString(sink, s.result.Output)
	}
	return s.result, s.err
}

func TestNewEchoOkOperation_WhenExecutorSucceeds_ThenReturnsZeroExitCode(t *testing.T) {
	// Given
	code := 0
	executor := &stubExecutor{result: domain.CommandResult{Output: "OK\n", ExitCode: &code}}
	op := domain.NewEchoOkOperation(executor)

	// When
	res, err := op.Run(context.Background(), io.Discard)

	// Then
	require.NoError(t, err)
	require.NotNil(t, res.ExitCode)
	assert.Equal(t, 0, *res.ExitCode)
	assert.Equal(t, []string{"echo", "OK"}, executor.argv)
	assert.Empty(t, op.Locks)
}

func TestNewEchoOkOperation_WhenExitCodeNegative_ThenReturnsError(t *testing.T) {
	// Given: a process terminated by a signal yields a negative exit code.
	code := -1
	executor := &stubExecutor{result: domain.CommandResult{Output: "partial", ExitCode: &code}}
	op := domain.NewEchoOkOperation(executor)

	// When
	_, err := op.Run(context.Background(), io.Discard)

	// Then
	require.Error(t, err)
}

func TestNewEchoOkOperation_WhenExitCodeNil_ThenReturnsError(t *testing.T) {
	// Given
	executor := &stubExecutor{result: domain.CommandResult{Output: "partial"}}
	op := domain.NewEchoOkOperation(executor)

	// When
	_, err := op.Run(context.Background(), io.Discard)

	// Then
	require.Error(t, err)
}

func TestNewEchoOkOperation_WhenExecutorFails_ThenReturnsError(t *testing.T) {
	// Given
	code := 0
	executor := &stubExecutor{
		result: domain.CommandResult{Output: "partial", ExitCode: &code},
		err:    errors.New("command timed out"),
	}
	op := domain.NewEchoOkOperation(executor)

	// When
	_, err := op.Run(context.Background(), io.Discard)

	// Then
	require.Error(t, err)
}

func TestOperationCatalog_WhenDuplicateRegistered_ThenKeepsFirst(t *testing.T) {
	// Given
	first := domain.Operation{Name: "dup", Locks: []string{"a"}}
	second := domain.Operation{Name: "dup", Locks: []string{"b"}}

	// When
	catalog := domain.NewOperationCatalog(first, second)
	op, ok := catalog.Get("dup")

	// Then
	require.True(t, ok)
	assert.Equal(t, []string{"a"}, op.Locks)
	assert.Equal(t, []string{"dup"}, catalog.Names())
}
