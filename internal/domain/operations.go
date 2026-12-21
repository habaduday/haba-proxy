package domain

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// EchoOkOperation is the name of the echo_ok operation.
const EchoOkOperation = "echo_ok"

// OperationResult is the outcome of an operation run.
type OperationResult struct {
	ExitCode  *int
	Truncated bool
}

// OperationFunc runs an operation and writes its output to output.
type OperationFunc func(ctx context.Context, output io.Writer) (OperationResult, error)

// Operation is a named piece of work the agent can run as a job.
type Operation struct {
	Name  string
	Locks []string
	Run   OperationFunc
}

// CommandResult is the outcome of a local command execution.
type CommandResult struct {
	Output    string
	ExitCode  *int
	Truncated bool
}

// CommandExecutor runs local commands for operations.
type CommandExecutor interface {
	Run(ctx context.Context, sink io.Writer, argv ...string) (CommandResult, error)
}

// OperationCatalog maps operation names to their definitions.
type OperationCatalog struct {
	operations map[string]Operation
	order      []string
}

// NewOperationCatalog creates a catalog from the given operations.
func NewOperationCatalog(operations ...Operation) *OperationCatalog {
	catalog := &OperationCatalog{
		operations: make(map[string]Operation, len(operations)),
		order:      make([]string, 0, len(operations)),
	}

	for _, op := range operations {
		if _, exists := catalog.operations[op.Name]; exists {
			continue
		}

		op.Locks = append([]string(nil), op.Locks...)
		catalog.operations[op.Name] = op
		catalog.order = append(catalog.order, op.Name)
	}

	return catalog
}

// Get returns the operation with the given name.
func (c *OperationCatalog) Get(name string) (Operation, bool) {
	op, ok := c.operations[name]
	return op, ok
}

// Names returns the operation names in registration order.
func (c *OperationCatalog) Names() []string {
	return append([]string(nil), c.order...)
}

// NewEchoOkOperation returns the echo_ok operation: it runs echo with the
// single argument OK through the executor and declares no locks.
func NewEchoOkOperation(executor CommandExecutor) Operation {
	return Operation{
		Name: EchoOkOperation,
		Run: func(ctx context.Context, output io.Writer) (OperationResult, error) {
			res, err := executor.Run(ctx, output, "echo", "OK")
			result := OperationResult{
				ExitCode:  res.ExitCode,
				Truncated: res.Truncated,
			}

			if err != nil {
				return result, err
			}

			if res.ExitCode == nil {
				return result, errors.New("echo_ok exited without an exit code")
			}

			if *res.ExitCode != 0 {
				return result, fmt.Errorf("echo_ok exited with code %d", *res.ExitCode)
			}

			return result, nil
		},
	}
}

// DefaultOperations returns the catalog of all operations the agent provides.
func DefaultOperations(executor CommandExecutor) *OperationCatalog {
	return NewOperationCatalog(
		NewEchoOkOperation(executor),
	)
}
