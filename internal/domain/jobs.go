package domain

import (
	"context"
	"time"
)

// JobStatus is the lifecycle status of a job.
type JobStatus string

const (
	// JobStatusQueued means the job has been created and is waiting to start.
	JobStatusQueued JobStatus = "queued"
	// JobStatusRunning means the job's operation is running.
	JobStatusRunning JobStatus = "running"
	// JobStatusSucceeded means the operation finished without error.
	JobStatusSucceeded JobStatus = "succeeded"
	// JobStatusFailed means the operation returned an error.
	JobStatusFailed JobStatus = "failed"
	// JobStatusCanceled means the job was canceled before completion.
	JobStatusCanceled JobStatus = "canceled"
)

// IsFinished reports whether the status is terminal.
func (s JobStatus) IsFinished() bool {
	return s == JobStatusSucceeded || s == JobStatusFailed || s == JobStatusCanceled
}

// Job describes a background operation execution.
type Job struct {
	ID         string
	Operation  string
	Status     JobStatus
	CreatedAt  time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time
	ExitCode   *int
	Error      string
	Truncated  bool
}

// JobOutput is a chunk of captured job output starting at a byte offset.
type JobOutput struct {
	Output    string
	Offset    int
	Truncated bool
}

// TruncationObserver is implemented by output sinks that need to be notified
// as soon as the output limit is reached.
type TruncationObserver interface {
	MarkTruncated() error
}

// JobStore persists jobs and their output.
//
// SetTruncated records that the output of a job was truncated so that
// incremental output reads can report truncation while the job is still
// running. Implementations must preserve the truncation flag across Update
// calls.
type JobStore interface {
	Create(ctx context.Context, job Job) error
	Get(ctx context.Context, id string) (Job, error)
	List(ctx context.Context) ([]Job, error)
	Update(ctx context.Context, job Job) error
	Delete(ctx context.Context, id string) error
	AppendOutput(ctx context.Context, id string, data []byte) error
	SetTruncated(ctx context.Context, id string) error
	ReadOutput(ctx context.Context, id string, offset int) (JobOutput, error)
}

// JobService is the job management API used by the HTTP layer.
type JobService interface {
	Start(ctx context.Context, operation string) (Job, error)
	Get(ctx context.Context, id string) (Job, error)
	ReadOutput(ctx context.Context, id string, offset int) (JobOutput, error)
	Cancel(ctx context.Context, id string) (Job, error)
	Operations() []string
}
