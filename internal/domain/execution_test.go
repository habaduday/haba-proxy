package domain_test

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/habaduday/haba-proxy/internal/domain"
)

type fakeExecution struct {
	reader   *io.PipeReader
	writer   *io.PipeWriter
	exitCode *int
	waitErr  error

	closeOnce sync.Once
	waitOnce  sync.Once
	done      chan struct{}
	closed    chan struct{}
}

func newFakeExecution(output string, exitCode *int, waitErr error) *fakeExecution {
	reader, writer := io.Pipe()
	execution := &fakeExecution{
		reader:   reader,
		writer:   writer,
		exitCode: exitCode,
		waitErr:  waitErr,
		done:     make(chan struct{}),
		closed:   make(chan struct{}),
	}

	go func() {
		_, _ = io.WriteString(writer, output)
		_ = writer.Close()
	}()

	return execution
}

func completedExecution(output string, exitCode int) *fakeExecution {
	return newFakeExecution(output, &exitCode, nil)
}

func (e *fakeExecution) Read(p []byte) (int, error) {
	return e.reader.Read(p)
}

func (e *fakeExecution) Close() error {
	e.closeOnce.Do(func() {
		close(e.closed)
		_ = e.reader.Close()
		_ = e.writer.Close()
		_, _ = e.Wait()
	})
	return nil
}

func (e *fakeExecution) Wait() (*int, error) {
	e.waitOnce.Do(func() {
		close(e.done)
	})
	<-e.done
	return e.exitCode, e.waitErr
}

func blockingExecution(ctx context.Context, output string) *fakeExecution {
	reader, writer := io.Pipe()
	execution := &fakeExecution{
		reader: reader,
		writer: writer,
		done:   make(chan struct{}),
		closed: make(chan struct{}),
	}

	go func() {
		_, _ = io.WriteString(writer, output)
		<-ctx.Done()
		execution.waitErr = ctx.Err()
		_ = writer.Close()
	}()

	return execution
}

func gatedExecution(started chan struct{}, release chan struct{}) *fakeExecution {
	reader, writer := io.Pipe()
	exitCode := 0
	execution := &fakeExecution{
		reader:   reader,
		writer:   writer,
		exitCode: &exitCode,
		done:     make(chan struct{}),
		closed:   make(chan struct{}),
	}

	go func() {
		close(started)
		<-release
		_ = writer.Close()
	}()

	return execution
}

func startRunner(store domain.JobStore, outputLimit int, ops ...domain.Operation) (*domain.JobRunner, error) {
	return domain.NewJobRunner(
		store,
		domain.NewOperationCatalog(ops...),
		domain.RunnerConfig{JobRetention: time.Hour, JobMax: 100, OutputLimit: outputLimit},
	)
}

func operationExecution(output string, exitCode int) func(context.Context) (domain.Execution, error) {
	return func(context.Context) (domain.Execution, error) {
		return completedExecution(output, exitCode), nil
	}
}

func operationError(err error) func(context.Context) (domain.Execution, error) {
	return func(context.Context) (domain.Execution, error) {
		return nil, err
	}
}

type compositeExecution struct {
	reader     *io.PipeReader
	writer     *io.PipeWriter
	executions []domain.Execution
	done       chan struct{}
	closeOnce  sync.Once
}

func newCompositeExecution(executions ...domain.Execution) *compositeExecution {
	reader, writer := io.Pipe()
	composite := &compositeExecution{
		reader:     reader,
		writer:     writer,
		executions: executions,
		done:       make(chan struct{}),
	}

	go func() {
		defer close(composite.done)
		defer writer.Close()
		for _, execution := range executions {
			if _, err := io.Copy(writer, execution); err != nil {
				return
			}
			if _, err := execution.Wait(); err != nil {
				return
			}
		}
	}()

	return composite
}

func (e *compositeExecution) Read(p []byte) (int, error) {
	return e.reader.Read(p)
}

func (e *compositeExecution) Close() error {
	e.closeOnce.Do(func() {
		_ = e.reader.Close()
		for _, execution := range e.executions {
			_ = execution.Close()
		}
		_ = e.writer.Close()
	})
	<-e.done
	return nil
}

func (e *compositeExecution) Wait() (*int, error) {
	<-e.done
	code := 0
	return &code, nil
}
