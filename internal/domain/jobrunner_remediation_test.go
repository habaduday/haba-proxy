package domain_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/habaduday/haba-proxy/internal/domain"
	"github.com/habaduday/haba-proxy/internal/infrastructure/command"
	"github.com/habaduday/haba-proxy/internal/infrastructure/jobstore"
)

// failingStore wraps an in-memory store and injects failures on selected
// methods.
type failingStore struct {
	*jobstore.Memory
	mu sync.Mutex

	updateFailures int
	updateCalls    int
	updateErr      error
	failUpdate     func(job domain.Job) bool

	listErr   error
	appendErr error

	getErr error
}

func (s *failingStore) Update(ctx context.Context, job domain.Job) error {
	s.mu.Lock()
	match := s.failUpdate == nil || s.failUpdate(job)
	if match {
		s.updateCalls++
	}
	fail := match && s.updateCalls <= s.updateFailures
	s.mu.Unlock()

	if fail {
		return s.updateErr
	}
	return s.Memory.Update(ctx, job)
}

func (s *failingStore) AppendOutput(ctx context.Context, id string, data []byte) error {
	if s.appendErr != nil {
		return s.appendErr
	}
	return s.Memory.AppendOutput(ctx, id, data)
}

func (s *failingStore) List(ctx context.Context) ([]domain.Job, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.Memory.List(ctx)
}

func (s *failingStore) Get(ctx context.Context, id string) (domain.Job, error) {
	if s.getErr != nil {
		return domain.Job{}, s.getErr
	}
	return s.Memory.Get(ctx, id)
}

func TestJobRunner_Shutdown_WhenOperationActive_ThenCancelsAndWaitsForFinalState(t *testing.T) {
	// Given
	started := make(chan struct{})
	stopped := make(chan struct{})
	op := domain.Operation{
		Name: "long",
		Run: func(ctx context.Context) (domain.Execution, error) {
			close(started)
			<-ctx.Done()
			close(stopped)
			return blockingExecution(ctx, ""), nil
		},
	}
	runner, _ := newTestRunner(t, op)

	job, err := runner.Start(context.Background(), "long")
	require.NoError(t, err)
	<-started

	// When
	err = runner.Shutdown(context.Background())

	// Then
	require.NoError(t, err)
	select {
	case <-stopped:
	default:
		t.Fatal("operation did not receive cancellation")
	}

	got, err := runner.Get(context.Background(), job.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusCanceled, got.Status)
	require.NotNil(t, got.FinishedAt)
}

func TestJobRunner_Shutdown_WhenStartAfterShutdown_ThenRejectsWithoutCreatingJob(t *testing.T) {
	// Given
	op := domain.Operation{
		Name: "quick",
		Run: func(context.Context) (domain.Execution, error) {
			return completedExecution("", 0), nil
		},
	}
	runner, store := newTestRunner(t, op)
	require.NoError(t, runner.Shutdown(context.Background()))

	// When
	_, err := runner.Start(context.Background(), "quick")

	// Then
	require.ErrorIs(t, err, domain.ErrRunnerShutdown)
	jobs, err := store.List(context.Background())
	require.NoError(t, err)
	assert.Empty(t, jobs)
}

func TestJobRunner_Shutdown_WhenQueuedJobExists_ThenQueuedJobDoesNotStart(t *testing.T) {
	// Given
	started := make(chan struct{})
	var queuedRan atomic.Bool

	first := domain.Operation{
		Name:  "first",
		Locks: []string{"apt"},
		Run: func(ctx context.Context) (domain.Execution, error) {
			close(started)
			<-ctx.Done()
			return blockingExecution(ctx, ""), nil
		},
	}
	second := domain.Operation{
		Name:  "second",
		Locks: []string{"apt"},
		Run: func(context.Context) (domain.Execution, error) {
			queuedRan.Store(true)
			return completedExecution("", 0), nil
		},
	}
	runner, _ := newTestRunner(t, first, second)

	firstJob, err := runner.Start(context.Background(), "first")
	require.NoError(t, err)
	<-started

	secondJob, err := runner.Start(context.Background(), "second")
	require.NoError(t, err)

	// When
	require.NoError(t, runner.Shutdown(context.Background()))

	// Then
	assert.False(t, queuedRan.Load())

	gotFirst, err := runner.Get(context.Background(), firstJob.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusCanceled, gotFirst.Status)

	gotSecond, err := runner.Get(context.Background(), secondJob.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusQueued, gotSecond.Status)
}

func TestJobRunner_Shutdown_WhenContextExpires_ThenReturnsError(t *testing.T) {
	// Given
	started := make(chan struct{})
	release := make(chan struct{})
	op := domain.Operation{
		Name: "stubborn",
		Run: func(context.Context) (domain.Execution, error) {
			close(started)
			<-release
			return completedExecution("", 0), nil
		},
	}
	runner, _ := newTestRunner(t, op)
	_, err := runner.Start(context.Background(), "stubborn")
	require.NoError(t, err)
	<-started

	// When
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err = runner.Shutdown(ctx)

	// Then
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)

	close(release)
	require.NoError(t, runner.Shutdown(context.Background()))
}

func TestJobRunner_StartAndShutdown_WhenConcurrent_ThenNoDeadlock(t *testing.T) {
	// Given
	op := domain.Operation{
		Name: "quick",
		Run: func(ctx context.Context) (domain.Execution, error) {
			return blockingExecution(ctx, ""), nil
		},
	}
	runner, _ := newTestRunner(t, op)

	// When
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = runner.Start(context.Background(), "quick")
		}()
	}

	shutdownErr := make(chan error, 1)
	go func() {
		shutdownErr <- runner.Shutdown(context.Background())
	}()

	// Then
	wg.Wait()
	require.NoError(t, <-shutdownErr)
}

func TestJobRunner_Execute_WhenFinalUpdateFailsTransiently_ThenRetriesAndSucceeds(t *testing.T) {
	// Given
	op := domain.Operation{
		Name: "quick",
		Run: func(context.Context) (domain.Execution, error) {
			return completedExecution("", 0), nil
		},
	}
	store := &failingStore{
		Memory:         jobstore.NewMemory(),
		updateFailures: 1,
		updateErr:      errors.New("transient store failure"),
		failUpdate: func(job domain.Job) bool {
			return job.Status.IsFinished()
		},
	}

	var reported []error
	var reportedMu sync.Mutex
	runner, err := domain.NewJobRunner(store, domain.NewOperationCatalog(op), domain.RunnerConfig{
		JobRetention: time.Hour,
		JobMax:       10,
		OutputLimit:  1024,
		OnError: func(err error) {
			reportedMu.Lock()
			reported = append(reported, err)
			reportedMu.Unlock()
		},
	})
	require.NoError(t, err)

	// When
	job, err := runner.Start(context.Background(), "quick")
	require.NoError(t, err)
	got := waitForStatus(t, runner, job.ID, domain.JobStatusSucceeded)

	// Then
	assert.Equal(t, domain.JobStatusSucceeded, got.Status)
	reportedMu.Lock()
	assert.Empty(t, reported)
	reportedMu.Unlock()
}

func TestJobRunner_Execute_WhenFinalUpdateAlwaysFails_ThenReportsErrorAndReleasesLocks(t *testing.T) {
	// Given
	started := make(chan struct{})
	release := make(chan struct{})
	var secondRan atomic.Bool

	first := domain.Operation{
		Name:  "first",
		Locks: []string{"apt"},
		Run: func(context.Context) (domain.Execution, error) {
			close(started)
			<-release
			return completedExecution("", 0), nil
		},
	}
	second := domain.Operation{
		Name:  "second",
		Locks: []string{"apt"},
		Run: func(context.Context) (domain.Execution, error) {
			secondRan.Store(true)
			return completedExecution("", 0), nil
		},
	}
	store := &failingStore{
		Memory:         jobstore.NewMemory(),
		updateFailures: 1 << 30,
		updateErr:      errors.New("persistent store failure"),
		failUpdate: func(job domain.Job) bool {
			return job.Status.IsFinished()
		},
	}

	reported := make(chan error, 4)
	runner, err := domain.NewJobRunner(store, domain.NewOperationCatalog(first, second), domain.RunnerConfig{
		JobRetention: time.Hour,
		JobMax:       10,
		OutputLimit:  1024,
		OnError: func(err error) {
			select {
			case reported <- err:
			default:
			}
		},
	})
	require.NoError(t, err)

	firstJob, err := runner.Start(context.Background(), "first")
	require.NoError(t, err)
	<-started

	_, err = runner.Start(context.Background(), "second")
	require.NoError(t, err)

	// When
	close(release)

	// Then: the first job's finalization fails, the error is reported, and
	// the lock is released so the second job can run.
	select {
	case err := <-reported:
		assert.Error(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("finalization failure was not reported")
	}

	require.Eventually(t, secondRan.Load, 2*time.Second, 10*time.Millisecond)

	_, err = runner.Get(context.Background(), firstJob.ID)
	require.ErrorIs(t, err, domain.ErrJobNotFound)
}

func TestJobRunner_Execute_WhenOutputStoreFails_ThenClosesExecutionAndReportsOriginalError(t *testing.T) {
	// Given
	storeErr := errors.New("output store failed")
	execution := completedExecution("output", 0)
	op := domain.Operation{
		Name: "write",
		Run: func(context.Context) (domain.Execution, error) {
			return execution, nil
		},
	}
	runner, err := startRunner(&failingStore{Memory: jobstore.NewMemory(), appendErr: storeErr}, 1024, op)
	require.NoError(t, err)

	// When
	job, err := runner.Start(context.Background(), "write")
	require.NoError(t, err)
	got := waitForStatus(t, runner, job.ID, domain.JobStatusFailed)

	// Then
	assert.Contains(t, got.Error, storeErr.Error())
	select {
	case <-execution.closed:
	default:
		t.Fatal("execution was not closed after output store failure")
	}
	select {
	case <-execution.done:
	default:
		t.Fatal("execution was not reaped after output store failure")
	}
}

func TestJobRunner_ReadOutput_WhenRunningJobExceedsLimit_ThenTruncatedReportedImmediately(t *testing.T) {
	// Given
	executor := command.New(command.Options{Timeout: 30 * time.Second})
	op := domain.Operation{
		Name: "chatty",
		Run: func(ctx context.Context) (domain.Execution, error) {
			return executor.Start(ctx, "sh", "-c", "printf '0123456789'; sleep 30")
		},
	}
	runner, err := startRunner(jobstore.NewMemory(), 5, op)
	require.NoError(t, err)

	// When
	job, err := runner.Start(context.Background(), "chatty")
	require.NoError(t, err)

	// Then: once the limit is reached, an output request reports truncation
	// while the job is still running.
	var out domain.JobOutput
	require.Eventually(t, func() bool {
		var readErr error
		out, readErr = runner.ReadOutput(context.Background(), job.ID, 0)
		return readErr == nil && out.Offset == 5
	}, 2*time.Second, 10*time.Millisecond)

	assert.Equal(t, "01234", out.Output)
	assert.Equal(t, 5, out.Offset)
	assert.True(t, out.Truncated)

	running, err := runner.Get(context.Background(), job.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusRunning, running.Status)

	// Cancel the job and verify truncation remains recorded after completion.
	_, err = runner.Cancel(context.Background(), job.ID)
	require.NoError(t, err)
	waitForStatus(t, runner, job.ID, domain.JobStatusCanceled)

	finalOut, err := runner.ReadOutput(context.Background(), job.ID, 0)
	require.NoError(t, err)
	assert.Equal(t, "01234", finalOut.Output)
	assert.Equal(t, 5, finalOut.Offset)
	assert.True(t, finalOut.Truncated)

	finalJob, err := runner.Get(context.Background(), job.ID)
	require.NoError(t, err)
	assert.True(t, finalJob.Truncated)
}

func TestJobRunner_Cancel_WhenQueuedTwice_ThenSecondReturnsJobFinished(t *testing.T) {
	// Given
	release := make(chan struct{})
	started := make(chan struct{})
	first := domain.Operation{
		Name:  "first",
		Locks: []string{"apt"},
		Run: func(context.Context) (domain.Execution, error) {
			close(started)
			<-release
			return completedExecution("", 0), nil
		},
	}
	second := domain.Operation{
		Name:  "second",
		Locks: []string{"apt"},
		Run: func(context.Context) (domain.Execution, error) {
			return completedExecution("", 0), nil
		},
	}
	runner, _ := newTestRunner(t, first, second)

	firstJob, err := runner.Start(context.Background(), "first")
	require.NoError(t, err)
	<-started

	queued, err := runner.Start(context.Background(), "second")
	require.NoError(t, err)

	// When
	_, err = runner.Cancel(context.Background(), queued.ID)
	require.NoError(t, err)
	_, secondCancelErr := runner.Cancel(context.Background(), queued.ID)

	// Then
	require.ErrorIs(t, secondCancelErr, domain.ErrJobFinished)

	close(release)
	waitForStatus(t, runner, firstJob.ID, domain.JobStatusSucceeded)
}

func TestJobRunner_Start_WhenSchedulerListFails_ThenReportsError(t *testing.T) {
	// Given
	op := domain.Operation{
		Name: "quick",
		Run: func(context.Context) (domain.Execution, error) {
			return completedExecution("", 0), nil
		},
	}
	store := &failingStore{
		Memory:  jobstore.NewMemory(),
		listErr: errors.New("list failed"),
	}

	reported := make(chan error, 1)
	runner, err := domain.NewJobRunner(store, domain.NewOperationCatalog(op), domain.RunnerConfig{
		JobRetention: time.Hour,
		JobMax:       10,
		OutputLimit:  1024,
		OnError: func(err error) {
			select {
			case reported <- err:
			default:
			}
		},
	})
	require.NoError(t, err)

	// When
	_, err = runner.Start(context.Background(), "quick")

	// Then
	require.NoError(t, err)
	select {
	case err := <-reported:
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "list failed")
	case <-time.After(2 * time.Second):
		t.Fatal("scheduling error was not reported")
	}
}

func TestJobRunner_Execute_WhenCanceledAndFinalUpdateFails_ThenReportsErrorAndReleasesLocks(t *testing.T) {
	// Given
	started := make(chan struct{})
	var secondRan atomic.Bool

	first := domain.Operation{
		Name:  "first",
		Locks: []string{"apt"},
		Run: func(ctx context.Context) (domain.Execution, error) {
			close(started)
			<-ctx.Done()
			return blockingExecution(ctx, ""), nil
		},
	}
	second := domain.Operation{
		Name:  "second",
		Locks: []string{"apt"},
		Run: func(context.Context) (domain.Execution, error) {
			secondRan.Store(true)
			return completedExecution("", 0), nil
		},
	}
	store := &failingStore{
		Memory:         jobstore.NewMemory(),
		updateFailures: 1 << 30,
		updateErr:      errors.New("persistent store failure"),
		failUpdate: func(job domain.Job) bool {
			return job.Status.IsFinished()
		},
	}

	reported := make(chan error, 4)
	runner, err := domain.NewJobRunner(store, domain.NewOperationCatalog(first, second), domain.RunnerConfig{
		JobRetention: time.Hour,
		JobMax:       10,
		OutputLimit:  1024,
		OnError: func(err error) {
			select {
			case reported <- err:
			default:
			}
		},
	})
	require.NoError(t, err)

	firstJob, err := runner.Start(context.Background(), "first")
	require.NoError(t, err)
	<-started

	_, err = runner.Start(context.Background(), "second")
	require.NoError(t, err)

	// When
	_, err = runner.Cancel(context.Background(), firstJob.ID)
	require.NoError(t, err)

	// Then: finalization fails, the error is reported, and the lock is
	// released so the second job can run.
	select {
	case err := <-reported:
		assert.Error(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("finalization failure was not reported")
	}

	require.Eventually(t, secondRan.Load, 2*time.Second, 10*time.Millisecond)

	_, err = runner.Get(context.Background(), firstJob.ID)
	require.ErrorIs(t, err, domain.ErrJobNotFound)
}

func TestJobRunner_Start_WhenCommandKilledBySignal_ThenJobFailed(t *testing.T) {
	// Given
	executor := command.New(command.Options{Timeout: 30 * time.Second})
	op := domain.Operation{
		Name: "killed",
		Run: func(ctx context.Context) (domain.Execution, error) {
			return executor.Start(ctx, "sh", "-c", "kill -9 $$")
		},
	}
	runner, _ := newTestRunner(t, op)

	// When
	job, err := runner.Start(context.Background(), "killed")
	require.NoError(t, err)

	// Then
	got := waitForStatus(t, runner, job.ID, domain.JobStatusFailed)
	assert.Contains(t, got.Error, command.ErrAbnormalTermination.Error())
}
