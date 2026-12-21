// Package jobstore provides in-memory job storage for the agent.
package jobstore

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/habaduday/haba-proxy/internal/domain"
)

type entry struct {
	job    domain.Job
	output []byte
}

// Memory is an in-memory, concurrency-safe implementation of domain.JobStore.
type Memory struct {
	mu      sync.RWMutex
	entries map[string]*entry
}

var _ domain.JobStore = (*Memory)(nil)

// NewMemory creates an empty in-memory job store.
func NewMemory() *Memory {
	return &Memory{
		entries: make(map[string]*entry),
	}
}

// Create stores a new job. It returns an error when the identifier is already
// present.
func (m *Memory) Create(_ context.Context, job domain.Job) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.entries[job.ID]; exists {
		return fmt.Errorf("job %q already exists", job.ID)
	}

	m.entries[job.ID] = &entry{job: job}
	return nil
}

// Get returns a copy of the job with the given identifier.
func (m *Memory) Get(_ context.Context, id string) (domain.Job, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	e, ok := m.entries[id]
	if !ok {
		return domain.Job{}, domain.ErrJobNotFound
	}

	job := e.job
	job.StartedAt = cloneTime(e.job.StartedAt)
	job.FinishedAt = cloneTime(e.job.FinishedAt)
	job.ExitCode = cloneInt(e.job.ExitCode)

	return job, nil
}

// List returns copies of all jobs.
func (m *Memory) List(_ context.Context) ([]domain.Job, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	jobs := make([]domain.Job, 0, len(m.entries))
	for _, e := range m.entries {
		job := e.job
		job.StartedAt = cloneTime(e.job.StartedAt)
		job.FinishedAt = cloneTime(e.job.FinishedAt)
		job.ExitCode = cloneInt(e.job.ExitCode)
		jobs = append(jobs, job)
	}

	return jobs, nil
}

// Update replaces the stored metadata of an existing job, keeping its output.
// A truncation flag recorded earlier is never cleared by an update.
func (m *Memory) Update(_ context.Context, job domain.Job) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.entries[job.ID]
	if !ok {
		return domain.ErrJobNotFound
	}

	if e.job.Truncated {
		job.Truncated = true
	}

	e.job = job
	return nil
}

// Delete removes a job and its output.
func (m *Memory) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.entries[id]; !ok {
		return domain.ErrJobNotFound
	}

	delete(m.entries, id)
	return nil
}

// AppendOutput appends captured output to a job.
func (m *Memory) AppendOutput(_ context.Context, id string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.entries[id]
	if !ok {
		return domain.ErrJobNotFound
	}

	e.output = append(e.output, data...)
	return nil
}

// SetTruncated records that the job's output was truncated.
func (m *Memory) SetTruncated(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.entries[id]
	if !ok {
		return domain.ErrJobNotFound
	}

	e.job.Truncated = true
	return nil
}

// ReadOutput returns output starting at offset. An offset equal to the current
// output size returns an empty chunk. An offset beyond the end is rejected with
// domain.ErrInvalidOffset.
func (m *Memory) ReadOutput(_ context.Context, id string, offset int) (domain.JobOutput, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	e, ok := m.entries[id]
	if !ok {
		return domain.JobOutput{}, domain.ErrJobNotFound
	}

	if offset < 0 || offset > len(e.output) {
		return domain.JobOutput{}, domain.ErrInvalidOffset
	}

	chunk := append([]byte(nil), e.output[offset:]...)
	return domain.JobOutput{
		Output:    string(chunk),
		Offset:    len(e.output),
		Truncated: e.job.Truncated,
	}, nil
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func cloneInt(v *int) *int {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}
