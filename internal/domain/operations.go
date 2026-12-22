package domain

import (
	"context"
	"io"
)

// EchoOkOperation is the name of the echo_ok operation.
const EchoOkOperation = "echo_ok"

// Execution is a running operation and its combined output stream.
//
// Callers must drain Read before or concurrently with Wait, because a full
// output pipe can prevent the process from exiting. Close abandons the
// execution, stops an active process and releases its resources. Wait reports
// the exit code and any execution error after output has been drained. A nil
// exit code means the exit code is unknown or unavailable. Callers must check
// the returned error before treating a non-nil zero exit code as success.
type Execution interface {
	io.ReadCloser
	Wait() (exitCode *int, err error)
}

// OperationFunc starts an operation and returns its output stream. An
// operation that composes multiple commands must close the active child when
// its stream is closed, and stop starting new commands after cancellation.
type OperationFunc func(ctx context.Context) (Execution, error)

// Operation is a named piece of work the agent can run as a job.
type Operation struct {
	Name  string
	Locks []string
	Run   OperationFunc
}

// CommandExecutor starts local commands for operations.
type CommandExecutor interface {
	Start(ctx context.Context, argv ...string) (Execution, error)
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
		Run: func(ctx context.Context) (Execution, error) {
			return executor.Start(ctx, "echo", "OK")
		},
	}
}

// DefaultOperations returns the catalog of all operations the agent provides.
func DefaultOperations(executor CommandExecutor) *OperationCatalog {
	return NewOperationCatalog(
		NewEchoOkOperation(executor),
	)
}
