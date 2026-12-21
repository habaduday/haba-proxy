package domain_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/habaduday/haba-proxy/internal/domain"
	"github.com/habaduday/haba-proxy/internal/infrastructure/jobstore"
)

func newTestRunner(t *testing.T, ops ...domain.Operation) (*domain.JobRunner, *jobstore.Memory) {
	t.Helper()
	store := jobstore.NewMemory()
	cfg := domain.RunnerConfig{
		JobRetention: time.Hour,
		JobMax:       100,
	}
	runner, err := domain.NewJobRunner(store, domain.NewOperationCatalog(ops...), cfg)
	require.NoError(t, err)
	return runner, store
}

func waitForStatus(t *testing.T, runner *domain.JobRunner, id string, status domain.JobStatus) domain.Job {
	t.Helper()
	var job domain.Job
	require.Eventually(t, func() bool {
		var err error
		job, err = runner.Get(context.Background(), id)
		return err == nil && job.Status == status
	}, 2*time.Second, 10*time.Millisecond)
	return job
}

func TestJobRunner_Start_WhenSuccessfulJob_ThenLifecycleCompletes(t *testing.T) {
	// Given
	op := domain.Operation{
		Name: "write",
		Run: func(_ context.Context, out io.Writer) (domain.OperationResult, error) {
			_, _ = io.WriteString(out, "done")
			code := 0
			return domain.OperationResult{ExitCode: &code}, nil
		},
	}
	runner, _ := newTestRunner(t, op)

	// When
	created, err := runner.Start(context.Background(), "write")

	// Then
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusQueued, created.Status)
	assert.False(t, created.CreatedAt.IsZero())
	assert.Nil(t, created.StartedAt)

	got := waitForStatus(t, runner, created.ID, domain.JobStatusSucceeded)
	require.NotNil(t, got.StartedAt)
	require.NotNil(t, got.FinishedAt)
	require.NotNil(t, got.ExitCode)
	assert.Equal(t, 0, *got.ExitCode)
	assert.Empty(t, got.Error)

	out, err := runner.ReadOutput(context.Background(), created.ID, 0)
	require.NoError(t, err)
	assert.Equal(t, "done", out.Output)
}

func TestJobRunner_Start_WhenOperationFails_ThenStatusFailedWithError(t *testing.T) {
	// Given
	op := domain.Operation{
		Name: "fail",
		Run: func(_ context.Context, _ io.Writer) (domain.OperationResult, error) {
			return domain.OperationResult{}, errors.New("boom")
		},
	}
	runner, _ := newTestRunner(t, op)

	// When
	created, err := runner.Start(context.Background(), "fail")
	require.NoError(t, err)

	// Then
	got := waitForStatus(t, runner, created.ID, domain.JobStatusFailed)
	assert.Contains(t, got.Error, "boom")
}

func TestJobRunner_Start_WhenOperationUnknown_ThenReturnsOperationNotFound(t *testing.T) {
	// Given
	runner, _ := newTestRunner(t)

	// When
	_, err := runner.Start(context.Background(), "missing")

	// Then
	require.ErrorIs(t, err, domain.ErrOperationNotFound)
}

func TestJobRunner_Start_WhenJobsShareLock_ThenSecondWaitsForFirst(t *testing.T) {
	// Given
	release := make(chan struct{})
	firstStarted := make(chan struct{})
	var active atomic.Int32
	var maxActive atomic.Int32

	run := func(_ context.Context, _ io.Writer) (domain.OperationResult, error) {
		current := active.Add(1)
		for {
			prev := maxActive.Load()
			if current <= prev || maxActive.CompareAndSwap(prev, current) {
				break
			}
		}
		defer active.Add(-1)
		select {
		case firstStarted <- struct{}{}:
		default:
		}
		<-release
		return domain.OperationResult{}, nil
	}

	op := domain.Operation{Name: "locked", Locks: []string{"apt"}, Run: run}
	runner, _ := newTestRunner(t, op)

	// When
	first, err := runner.Start(context.Background(), "locked")
	require.NoError(t, err)
	<-firstStarted

	second, err := runner.Start(context.Background(), "locked")
	require.NoError(t, err)

	// The second job must remain queued while the first holds the lock.
	gotSecond, err := runner.Get(context.Background(), second.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusQueued, gotSecond.Status)

	close(release)

	// Then
	waitForStatus(t, runner, first.ID, domain.JobStatusSucceeded)
	waitForStatus(t, runner, second.ID, domain.JobStatusSucceeded)
	assert.Equal(t, int32(1), maxActive.Load())
}

func TestJobRunner_Start_WhenJobHasNoLock_ThenRunsAlongsideLockedJob(t *testing.T) {
	// Given
	release := make(chan struct{})
	lockedStarted := make(chan struct{})
	lockedOp := domain.Operation{
		Name:  "locked",
		Locks: []string{"apt"},
		Run: func(_ context.Context, _ io.Writer) (domain.OperationResult, error) {
			close(lockedStarted)
			<-release
			return domain.OperationResult{}, nil
		},
	}
	freeOp := domain.Operation{
		Name: "free",
		Run: func(_ context.Context, out io.Writer) (domain.OperationResult, error) {
			_, _ = io.WriteString(out, "free")
			return domain.OperationResult{}, nil
		},
	}
	runner, _ := newTestRunner(t, lockedOp, freeOp)

	// When
	locked, err := runner.Start(context.Background(), "locked")
	require.NoError(t, err)
	<-lockedStarted

	free, err := runner.Start(context.Background(), "free")
	require.NoError(t, err)

	// Then: the free job finishes even though the locked job is still running.
	waitForStatus(t, runner, free.ID, domain.JobStatusSucceeded)
	lockedJob, err := runner.Get(context.Background(), locked.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusRunning, lockedJob.Status)

	close(release)
	waitForStatus(t, runner, locked.ID, domain.JobStatusSucceeded)
}

func TestJobRunner_Cancel_WhenRunning_ThenMarksCanceledOnlyAfterOperationExits(t *testing.T) {
	// Given
	started := make(chan struct{})
	releaseExit := make(chan struct{})
	op := domain.Operation{
		Name: "long",
		Run: func(ctx context.Context, _ io.Writer) (domain.OperationResult, error) {
			close(started)
			<-ctx.Done()
			<-releaseExit
			return domain.OperationResult{}, ctx.Err()
		},
	}
	runner, _ := newTestRunner(t, op)

	job, err := runner.Start(context.Background(), "long")
	require.NoError(t, err)
	<-started

	// When
	canceled, err := runner.Cancel(context.Background(), job.ID)

	// Then: the cancel call records the request without presenting the job
	// as finished.
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusRunning, canceled.Status)
	assert.False(t, canceled.Status.IsFinished())
	assert.Nil(t, canceled.FinishedAt)

	running, err := runner.Get(context.Background(), job.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusRunning, running.Status)
	assert.Nil(t, running.FinishedAt)

	_, err = runner.Cancel(context.Background(), job.ID)
	require.ErrorIs(t, err, domain.ErrJobFinished)

	close(releaseExit)

	got := waitForStatus(t, runner, job.ID, domain.JobStatusCanceled)
	require.NotNil(t, got.FinishedAt)
	assert.Empty(t, got.Error)
}

func TestJobRunner_Cancel_WhenConflictingJobQueued_ThenQueuedJobWaitsForCanceledOperationExit(t *testing.T) {
	// Given
	started := make(chan struct{})
	releaseExit := make(chan struct{})
	var secondRan atomic.Bool

	first := domain.Operation{
		Name:  "first",
		Locks: []string{"apt"},
		Run: func(ctx context.Context, _ io.Writer) (domain.OperationResult, error) {
			close(started)
			<-ctx.Done()
			<-releaseExit
			return domain.OperationResult{}, ctx.Err()
		},
	}
	second := domain.Operation{
		Name:  "second",
		Locks: []string{"apt"},
		Run: func(_ context.Context, _ io.Writer) (domain.OperationResult, error) {
			secondRan.Store(true)
			return domain.OperationResult{}, nil
		},
	}
	runner, _ := newTestRunner(t, first, second)

	firstJob, err := runner.Start(context.Background(), "first")
	require.NoError(t, err)
	<-started

	secondJob, err := runner.Start(context.Background(), "second")
	require.NoError(t, err)

	// When
	_, err = runner.Cancel(context.Background(), firstJob.ID)
	require.NoError(t, err)

	// Then: while the canceled operation is still exiting, the conflicting
	// job stays queued.
	gotSecond, err := runner.Get(context.Background(), secondJob.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusQueued, gotSecond.Status)

	close(releaseExit)

	waitForStatus(t, runner, firstJob.ID, domain.JobStatusCanceled)
	waitForStatus(t, runner, secondJob.ID, domain.JobStatusSucceeded)
	assert.True(t, secondRan.Load())
}

func TestJobRunner_Cancel_WhenQueued_ThenMarksCanceledWithoutRunning(t *testing.T) {
	// Given: a locked job occupies the lock so the second stays queued.
	release := make(chan struct{})
	started := make(chan struct{})
	var ran atomic.Bool

	first := domain.Operation{
		Name:  "first",
		Locks: []string{"apt"},
		Run: func(_ context.Context, _ io.Writer) (domain.OperationResult, error) {
			close(started)
			<-release
			return domain.OperationResult{}, nil
		},
	}
	second := domain.Operation{
		Name:  "second",
		Locks: []string{"apt"},
		Run: func(_ context.Context, _ io.Writer) (domain.OperationResult, error) {
			ran.Store(true)
			return domain.OperationResult{}, nil
		},
	}
	runner, _ := newTestRunner(t, first, second)

	running, err := runner.Start(context.Background(), "first")
	require.NoError(t, err)
	<-started

	queued, err := runner.Start(context.Background(), "second")
	require.NoError(t, err)

	// When
	canceled, err := runner.Cancel(context.Background(), queued.ID)

	// Then
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusCanceled, canceled.Status)

	close(release)
	waitForStatus(t, runner, running.ID, domain.JobStatusSucceeded)
	assert.False(t, ran.Load())

	got, err := runner.Get(context.Background(), queued.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusCanceled, got.Status)
}

func TestJobRunner_Cancel_WhenFinished_ThenReturnsJobFinished(t *testing.T) {
	// Given
	op := domain.Operation{
		Name: "quick",
		Run: func(_ context.Context, _ io.Writer) (domain.OperationResult, error) {
			return domain.OperationResult{}, nil
		},
	}
	runner, _ := newTestRunner(t, op)
	job, err := runner.Start(context.Background(), "quick")
	require.NoError(t, err)
	waitForStatus(t, runner, job.ID, domain.JobStatusSucceeded)

	// When
	_, err = runner.Cancel(context.Background(), job.ID)

	// Then
	require.ErrorIs(t, err, domain.ErrJobFinished)
}

func TestJobRunner_Cancel_WhenUnknown_ThenReturnsNotFound(t *testing.T) {
	// Given
	runner, _ := newTestRunner(t)

	// When
	_, err := runner.Cancel(context.Background(), "missing")

	// Then
	require.ErrorIs(t, err, domain.ErrJobNotFound)
}

func TestJobRunner_Sweep_WhenFinishedJobExpired_ThenRemovesIt(t *testing.T) {
	// Given
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	current := now
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return current
	}

	op := domain.Operation{
		Name: "quick",
		Run: func(_ context.Context, _ io.Writer) (domain.OperationResult, error) {
			return domain.OperationResult{}, nil
		},
	}
	store := jobstore.NewMemory()
	runner, err := domain.NewJobRunner(store, domain.NewOperationCatalog(op), domain.RunnerConfig{
		JobRetention: time.Hour,
		JobMax:       100,
		Now:          clock,
	})
	require.NoError(t, err)

	job, err := runner.Start(context.Background(), "quick")
	require.NoError(t, err)
	waitForStatus(t, runner, job.ID, domain.JobStatusSucceeded)

	// When: advance past retention and sweep.
	clockMu.Lock()
	current = now.Add(2 * time.Hour)
	clockMu.Unlock()
	require.NoError(t, runner.Sweep(context.Background()))

	// Then
	_, err = runner.Get(context.Background(), job.ID)
	require.ErrorIs(t, err, domain.ErrJobNotFound)
}

func TestJobRunner_Sweep_WhenOverMax_ThenRemovesOldestFinishedOnly(t *testing.T) {
	// Given
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	store := jobstore.NewMemory()
	ctx := context.Background()

	mk := func(id string, status domain.JobStatus, finishedAt time.Time) domain.Job {
		job := domain.Job{ID: id, Operation: "x", Status: status, CreatedAt: base}
		if finishedAt.IsZero() == false {
			f := finishedAt
			job.FinishedAt = &f
		}
		return job
	}

	require.NoError(t, store.Create(ctx, mk("s1", domain.JobStatusSucceeded, base.Add(1*time.Minute))))
	require.NoError(t, store.Create(ctx, mk("s2", domain.JobStatusSucceeded, base.Add(2*time.Minute))))
	require.NoError(t, store.Create(ctx, mk("s3", domain.JobStatusFailed, base.Add(3*time.Minute))))
	require.NoError(t, store.Create(ctx, mk("q1", domain.JobStatusQueued, time.Time{})))
	require.NoError(t, store.Create(ctx, mk("r1", domain.JobStatusRunning, time.Time{})))

	runner, err := domain.NewJobRunner(store, domain.NewOperationCatalog(), domain.RunnerConfig{
		JobRetention: 24 * time.Hour,
		JobMax:       3,
		Now:          func() time.Time { return base.Add(10 * time.Minute) },
	})
	require.NoError(t, err)

	// When
	require.NoError(t, runner.Sweep(ctx))

	// Then: 5 jobs, max 3, so two oldest finished (s1, s2) are removed.
	for _, id := range []string{"s1", "s2"} {
		_, err := store.Get(ctx, id)
		assert.ErrorIs(t, err, domain.ErrJobNotFound, "job %s should be removed", id)
	}
	for _, id := range []string{"s3", "q1", "r1"} {
		_, err := store.Get(ctx, id)
		assert.NoError(t, err, "job %s should remain", id)
	}
}

func TestJobRunner_Sweep_WhenRunningAndQueuedExceedMax_ThenNeverRemovesThem(t *testing.T) {
	// Given
	store := jobstore.NewMemory()
	ctx := context.Background()
	base := time.Now()

	for i := range 5 {
		require.NoError(t, store.Create(ctx, domain.Job{
			ID:        fmt.Sprintf("q%d", i),
			Operation: "x",
			Status:    domain.JobStatusQueued,
			CreatedAt: base,
		}))
	}

	runner, err := domain.NewJobRunner(store, domain.NewOperationCatalog(), domain.RunnerConfig{
		JobRetention: time.Hour,
		JobMax:       2,
	})
	require.NoError(t, err)

	// When
	require.NoError(t, runner.Sweep(ctx))

	// Then
	jobs, err := store.List(ctx)
	require.NoError(t, err)
	assert.Len(t, jobs, 5)
}

func TestJobRunner_Operations_WhenEchoOkRegistered_ThenReported(t *testing.T) {
	// Given
	executor := &fakeExecutor{output: "OK\n"}
	runner, err := domain.NewJobRunner(
		jobstore.NewMemory(),
		domain.DefaultOperations(executor),
		domain.RunnerConfig{JobRetention: time.Hour, JobMax: 10},
	)
	require.NoError(t, err)

	// When
	names := runner.Operations()

	// Then
	assert.Contains(t, names, domain.EchoOkOperation)
}

type fakeExecutor struct {
	output string
	err    error
}

func (f *fakeExecutor) Run(_ context.Context, sink io.Writer, argv ...string) (domain.CommandResult, error) {
	if sink != nil {
		_, _ = io.WriteString(sink, f.output)
	}
	code := 0
	if f.err != nil {
		code = 1
	}
	return domain.CommandResult{
		Output:   strings.TrimSpace(f.output),
		ExitCode: &code,
	}, f.err
}
