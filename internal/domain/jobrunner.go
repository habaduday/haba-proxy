package domain

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
	"time"
)

const (
	finalizeAttempts = 3
	finalizeTimeout  = 2 * time.Second
	finalizeBackoff  = 10 * time.Millisecond
)

// RunnerConfig configures the job runner.
type RunnerConfig struct {
	// JobRetention is how long finished jobs are kept.
	JobRetention time.Duration
	// JobMax is the maximum number of jobs kept.
	JobMax int
	// OutputLimit is the maximum number of output bytes retained per job.
	OutputLimit int
	// Now returns the current time. It defaults to time.Now and is used by
	// tests to control time.
	Now func() time.Time
	// OnError receives asynchronous errors that cannot be returned to a
	// caller, such as scheduling and job finalization failures.
	OnError func(error)
}

type runningJob struct {
	cancel context.CancelFunc
	locks  map[string]struct{}
}

// JobRunner runs operations as background jobs, serializing jobs that share
// locks and keeping finished jobs under retention rules.
type JobRunner struct {
	store       JobStore
	catalog     *OperationCatalog
	retention   time.Duration
	maxJobs     int
	outputLimit int
	now         func() time.Time
	onError     func(error)

	baseCtx    context.Context
	baseCancel context.CancelFunc

	mu              sync.Mutex
	shutdown        bool
	running         map[string]*runningJob
	cancelRequested map[string]bool
	finalizing      map[string]bool
	wg              sync.WaitGroup
}

var _ JobService = (*JobRunner)(nil)

// NewJobRunner creates a job runner.
func NewJobRunner(store JobStore, catalog *OperationCatalog, cfg RunnerConfig) (*JobRunner, error) {
	if store == nil {
		return nil, errors.New("job store must not be nil")
	}
	if catalog == nil {
		return nil, errors.New("operation catalog must not be nil")
	}
	if cfg.JobRetention <= 0 {
		return nil, fmt.Errorf("job retention must be positive, got %s", cfg.JobRetention)
	}
	if cfg.JobMax <= 0 {
		return nil, fmt.Errorf("job max must be positive, got %d", cfg.JobMax)
	}
	if cfg.OutputLimit <= 0 {
		return nil, fmt.Errorf("output limit must be positive, got %d", cfg.OutputLimit)
	}

	now := cfg.Now
	if now == nil {
		now = time.Now
	}

	onError := cfg.OnError
	if onError == nil {
		onError = func(error) {}
	}

	baseCtx, baseCancel := context.WithCancel(context.Background())

	return &JobRunner{
		store:           store,
		catalog:         catalog,
		retention:       cfg.JobRetention,
		maxJobs:         cfg.JobMax,
		outputLimit:     cfg.OutputLimit,
		now:             now,
		onError:         onError,
		baseCtx:         baseCtx,
		baseCancel:      baseCancel,
		running:         make(map[string]*runningJob),
		cancelRequested: make(map[string]bool),
		finalizing:      make(map[string]bool),
	}, nil
}

// Start creates a queued job for the operation and schedules it. The returned
// job has the queued status. Unknown operations are rejected with
// ErrOperationNotFound, and calls after Shutdown are rejected with
// ErrRunnerShutdown without creating a job.
func (r *JobRunner) Start(ctx context.Context, operation string) (Job, error) {
	r.mu.Lock()

	if r.shutdown {
		r.mu.Unlock()
		return Job{}, ErrRunnerShutdown
	}

	if _, ok := r.catalog.Get(operation); !ok {
		r.mu.Unlock()
		return Job{}, fmt.Errorf("%w: %s", ErrOperationNotFound, operation)
	}

	id, err := newJobID()
	if err != nil {
		r.mu.Unlock()
		return Job{}, err
	}

	job := Job{
		ID:        id,
		Operation: operation,
		Status:    JobStatusQueued,
		CreatedAt: r.now(),
	}

	if err := r.store.Create(ctx, job); err != nil {
		r.mu.Unlock()
		return Job{}, err
	}

	errs := r.scheduleLocked()
	r.mu.Unlock()

	r.reportErrors(errs)
	return job, nil
}

// Get returns the current state of a job.
func (r *JobRunner) Get(ctx context.Context, id string) (Job, error) {
	return r.store.Get(ctx, id)
}

// ReadOutput returns job output starting at offset.
func (r *JobRunner) ReadOutput(ctx context.Context, id string, offset int) (JobOutput, error) {
	return r.store.ReadOutput(ctx, id, offset)
}

// Cancel requests cancellation of a queued or running job. A queued job is
// marked canceled immediately. A running job records the request and cancels
// the operation context; its terminal canceled status is published only after
// the operation returns. Finished or already-canceling jobs are rejected with
// ErrJobFinished.
func (r *JobRunner) Cancel(ctx context.Context, id string) (Job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	job, err := r.store.Get(ctx, id)
	if err != nil {
		return Job{}, err
	}

	if job.Status.IsFinished() || r.cancelRequested[id] || r.finalizing[id] {
		return Job{}, ErrJobFinished
	}

	if job.Status == JobStatusRunning {
		r.cancelRequested[id] = true
		if rj, ok := r.running[id]; ok {
			rj.cancel()
		}
		return job, nil
	}

	finishedAt := r.now()
	job.Status = JobStatusCanceled
	job.FinishedAt = &finishedAt

	if err := r.store.Update(ctx, job); err != nil {
		return Job{}, err
	}

	return job, nil
}

// Shutdown stops accepting new jobs, cancels all active operations and waits
// for their goroutines to finish finalizing their job records. It returns an
// error if the supplied context expires before the runner is idle.
func (r *JobRunner) Shutdown(ctx context.Context) error {
	r.mu.Lock()
	if !r.shutdown {
		r.shutdown = true
		r.baseCancel()
		for _, rj := range r.running {
			rj.cancel()
		}
	}
	r.mu.Unlock()

	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("job runner shutdown: %w", ctx.Err())
	}
}

// Operations returns the names of the operations in the catalog.
func (r *JobRunner) Operations() []string {
	return r.catalog.Names()
}

// scheduleLocked starts queued jobs that share no lock with running jobs.
// The caller must hold r.mu. It returns errors that could not be returned to
// a caller, to be reported after the lock is released.
func (r *JobRunner) scheduleLocked() []error {
	if r.shutdown {
		return nil
	}

	ctx := context.Background()

	jobs, err := r.store.List(ctx)
	if err != nil {
		return []error{fmt.Errorf("failed to list jobs for scheduling: %w", err)}
	}

	queued := make([]Job, 0, len(jobs))
	for _, job := range jobs {
		if job.Status == JobStatusQueued {
			queued = append(queued, job)
		}
	}

	sort.SliceStable(queued, func(i, j int) bool {
		if !queued[i].CreatedAt.Equal(queued[j].CreatedAt) {
			return queued[i].CreatedAt.Before(queued[j].CreatedAt)
		}
		return queued[i].ID < queued[j].ID
	})

	runningLocks := make(map[string]struct{})
	for _, rj := range r.running {
		for lock := range rj.locks {
			runningLocks[lock] = struct{}{}
		}
	}

	var errs []error
	for _, job := range queued {
		if r.shutdown {
			return errs
		}

		op, ok := r.catalog.Get(job.Operation)
		if !ok {
			finishedAt := r.now()
			job.Status = JobStatusFailed
			job.Error = fmt.Sprintf("operation %q not found", job.Operation)
			job.FinishedAt = &finishedAt
			if err := r.store.Update(ctx, job); err != nil {
				errs = append(errs, fmt.Errorf("failed to finalize job %s with missing operation: %w", job.ID, err))
			}
			continue
		}

		locks := lockSet(op.Locks)
		if locksConflict(locks, runningLocks) {
			continue
		}

		startedAt := r.now()
		job.Status = JobStatusRunning
		job.StartedAt = &startedAt
		if err := r.store.Update(ctx, job); err != nil {
			errs = append(errs, fmt.Errorf("failed to mark job %s running: %w", job.ID, err))
			continue
		}

		jobCtx, cancel := context.WithCancel(r.baseCtx)
		r.running[job.ID] = &runningJob{
			cancel: cancel,
			locks:  locks,
		}
		for lock := range locks {
			runningLocks[lock] = struct{}{}
		}

		r.wg.Add(1)
		go func(jobID string, op Operation) {
			defer r.wg.Done()
			r.execute(jobCtx, jobID, op)
		}(job.ID, op)
	}

	return errs
}

func (r *JobRunner) execute(ctx context.Context, id string, op Operation) {
	output := newJobOutputWriter(r.store, id, r.outputLimit)
	execution, runErr := op.Run(ctx)
	if runErr == nil {
		if execution == nil {
			runErr = errors.New("operation returned a nil execution")
		} else {
			_, copyErr := io.Copy(output, execution)
			_ = execution.Close()
			output.exitCode, runErr = execution.Wait()
			if copyErr != nil {
				runErr = copyErr
			}
		}
	}

	r.mu.Lock()
	r.finalizing[id] = true
	canceled := r.cancelRequested[id] || ctx.Err() != nil
	r.mu.Unlock()

	finalizeErr := r.finalizeJob(id, output.exitCode, runErr, canceled)

	r.mu.Lock()
	if rj, ok := r.running[id]; ok {
		rj.cancel()
		delete(r.running, id)
	}
	delete(r.cancelRequested, id)
	delete(r.finalizing, id)
	scheduleErrs := r.scheduleLocked()
	r.mu.Unlock()

	r.reportErrors(scheduleErrs)
	r.reportError(finalizeErr)
}

// finalizeJob retries transient store failures with a bounded, context-aware
// policy. The job's locks are released by the caller on every path.
func (r *JobRunner) finalizeJob(id string, exitCode *int, runErr error, canceled bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), finalizeTimeout)
	defer cancel()

	lastErr := error(nil)
	for attempt := 1; attempt <= finalizeAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return r.abandonUnfinalizedJob(id, wrapFinalizeError(id, err, lastErr))
		}

		done, err := r.tryFinalizeJob(ctx, id, exitCode, runErr, canceled)
		if done {
			return nil
		}
		if errors.Is(err, ErrJobNotFound) {
			return fmt.Errorf("failed to finalize job %s: %w", id, err)
		}
		lastErr = err

		if attempt < finalizeAttempts {
			timer := time.NewTimer(finalizeBackoff * time.Duration(attempt))
			select {
			case <-ctx.Done():
				timer.Stop()
				return r.abandonUnfinalizedJob(id, wrapFinalizeError(id, ctx.Err(), lastErr))
			case <-timer.C:
			}
		}
	}

	return r.abandonUnfinalizedJob(
		id,
		fmt.Errorf("failed to finalize job %s after %d attempts: %w", id, finalizeAttempts, lastErr),
	)
}

// tryFinalizeJob attempts one finalization pass. It reports done=true when the
// job is already in a terminal state or was successfully updated.
func (r *JobRunner) tryFinalizeJob(
	ctx context.Context,
	id string,
	exitCode *int,
	runErr error,
	canceled bool,
) (bool, error) {
	job, err := r.store.Get(ctx, id)
	if err != nil {
		return false, err
	}
	if job.Status.IsFinished() {
		return true, nil
	}

	job.FinishedAt = ptr(r.now())
	job.ExitCode = exitCode

	switch {
	case canceled:
		job.Status = JobStatusCanceled
		job.Error = ""
	case runErr != nil:
		job.Status = JobStatusFailed
		job.Error = runErr.Error()
	case exitCode == nil:
		job.Status = JobStatusFailed
		job.Error = "operation exited without an exit code"
	case *exitCode != 0:
		job.Status = JobStatusFailed
		job.Error = fmt.Sprintf("operation exited with code %d", *exitCode)
	default:
		job.Status = JobStatusSucceeded
	}

	if err := r.store.Update(ctx, job); err != nil {
		return false, err
	}
	return true, nil
}

func wrapFinalizeError(id string, err, lastErr error) error {
	if lastErr != nil {
		return fmt.Errorf("failed to finalize job %s: %w (last error: %v)", id, err, lastErr)
	}
	return fmt.Errorf("failed to finalize job %s: %w", id, err)
}

func ptr[T any](v T) *T {
	return &v
}

// abandonUnfinalizedJob removes a job that could not be finalized so that it
// is not left presented as running indefinitely. It uses a fresh context
// because the finalization context may already have expired. The original
// finalization error is always returned.
func (r *JobRunner) abandonUnfinalizedJob(id string, finalizeErr error) error {
	ctx, cancel := context.WithTimeout(context.Background(), finalizeTimeout)
	defer cancel()

	if err := r.store.Delete(ctx, id); err != nil && !errors.Is(err, ErrJobNotFound) {
		return errors.Join(finalizeErr, fmt.Errorf("failed to remove unfinalized job %s: %w", id, err))
	}
	return finalizeErr
}

// Sweep removes finished jobs older than the retention period and, when the
// maximum number of jobs is exceeded, removes the oldest finished jobs first.
// Queued and running jobs are never removed.
func (r *JobRunner) Sweep(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	jobs, err := r.store.List(ctx)
	if err != nil {
		return err
	}

	now := r.now()
	remaining := make([]Job, 0, len(jobs))

	for _, job := range jobs {
		if job.Status.IsFinished() && job.FinishedAt != nil && now.Sub(*job.FinishedAt) > r.retention {
			if err := r.store.Delete(ctx, job.ID); err != nil {
				return err
			}
			continue
		}
		remaining = append(remaining, job)
	}

	if len(remaining) <= r.maxJobs {
		return nil
	}

	finished := make([]Job, 0, len(remaining))
	for _, job := range remaining {
		if job.Status.IsFinished() {
			finished = append(finished, job)
		}
	}

	sort.SliceStable(finished, func(i, j int) bool {
		return finishedTime(finished[i]).Before(finishedTime(finished[j]))
	})

	toRemove := len(remaining) - r.maxJobs
	for _, job := range finished {
		if toRemove <= 0 {
			break
		}
		if err := r.store.Delete(ctx, job.ID); err != nil {
			return err
		}
		toRemove--
	}

	return nil
}

// RunRetentionSweep runs Sweep periodically until ctx is canceled.
func (r *JobRunner) RunRetentionSweep(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := r.Sweep(ctx); err != nil {
				r.reportError(fmt.Errorf("retention sweep failed: %w", err))
			}
		}
	}
}

func (r *JobRunner) reportError(err error) {
	if err == nil || r.onError == nil {
		return
	}
	r.onError(err)
}

func (r *JobRunner) reportErrors(errs []error) {
	for _, err := range errs {
		r.reportError(err)
	}
}

func finishedTime(job Job) time.Time {
	if job.FinishedAt != nil {
		return *job.FinishedAt
	}
	return job.CreatedAt
}

func lockSet(locks []string) map[string]struct{} {
	set := make(map[string]struct{}, len(locks))
	for _, lock := range locks {
		set[lock] = struct{}{}
	}
	return set
}

func locksConflict(a, b map[string]struct{}) bool {
	for lock := range a {
		if _, ok := b[lock]; ok {
			return true
		}
	}
	return false
}

type jobOutputWriter struct {
	store     JobStore
	id        string
	remaining int
	truncated bool
	exitCode  *int
}

func newJobOutputWriter(store JobStore, id string, limit int) *jobOutputWriter {
	return &jobOutputWriter{store: store, id: id, remaining: limit}
}

func (w *jobOutputWriter) Write(p []byte) (int, error) {
	kept := p
	if len(kept) > w.remaining {
		kept = kept[:w.remaining]
	}

	if len(kept) > 0 {
		if err := w.store.AppendOutput(context.Background(), w.id, kept); err != nil {
			return 0, err
		}
		w.remaining -= len(kept)
	}

	if len(kept) < len(p) && !w.truncated {
		if err := w.store.SetTruncated(context.Background(), w.id); err != nil {
			return 0, err
		}
		w.truncated = true
	}

	return len(p), nil
}

func newJobID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("failed to generate job id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}
