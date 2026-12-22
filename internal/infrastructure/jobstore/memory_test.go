package jobstore_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/habaduday/haba-proxy/internal/domain"
	"github.com/habaduday/haba-proxy/internal/infrastructure/jobstore"
)

func TestMemory_CreateAndGet_WhenJobStored_ThenReturnsCopy(t *testing.T) {
	// Given
	store := jobstore.NewMemory()
	ctx := context.Background()
	now := time.Now()
	src := domain.Job{
		ID:        "job-1",
		Operation: "echo_ok",
		Status:    domain.JobStatusQueued,
		CreatedAt: now,
	}

	// When
	err := store.Create(ctx, src)
	require.NoError(t, err)
	got, err := store.Get(ctx, "job-1")

	// Then
	require.NoError(t, err)
	assert.Equal(t, src.ID, got.ID)
	assert.Equal(t, src.Operation, got.Operation)
	assert.Equal(t, domain.JobStatusQueued, got.Status)
	assert.True(t, got.CreatedAt.Equal(now))

	src.Status = domain.JobStatusFailed
	got2, err := store.Get(ctx, "job-1")
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusQueued, got2.Status)
}

func TestMemory_Create_WhenDuplicateID_ThenReturnsError(t *testing.T) {
	// Given
	store := jobstore.NewMemory()
	ctx := context.Background()
	job := domain.Job{ID: "dup", Operation: "echo_ok", Status: domain.JobStatusQueued}
	require.NoError(t, store.Create(ctx, job))

	// When
	err := store.Create(ctx, job)

	// Then
	require.Error(t, err)
}

func TestMemory_Get_WhenUnknown_ThenReturnsNotFound(t *testing.T) {
	// Given
	store := jobstore.NewMemory()

	// When
	_, err := store.Get(context.Background(), "missing")

	// Then
	require.ErrorIs(t, err, domain.ErrJobNotFound)
}

func TestMemory_Update_WhenJobExists_ThenStoresMetadataAndKeepsOutput(t *testing.T) {
	// Given
	store := jobstore.NewMemory()
	ctx := context.Background()
	job := domain.Job{ID: "job-1", Operation: "echo_ok", Status: domain.JobStatusQueued}
	require.NoError(t, store.Create(ctx, job))
	require.NoError(t, store.AppendOutput(ctx, "job-1", []byte("hello")))

	job.Status = domain.JobStatusRunning
	code := 0
	job.ExitCode = &code

	// When
	err := store.Update(ctx, job)
	require.NoError(t, err)
	got, err := store.Get(ctx, "job-1")

	// Then
	require.NoError(t, err)
	assert.Equal(t, domain.JobStatusRunning, got.Status)
	require.NotNil(t, got.ExitCode)
	assert.Equal(t, 0, *got.ExitCode)

	out, err := store.ReadOutput(ctx, "job-1", 0)
	require.NoError(t, err)
	assert.Equal(t, "hello", out.Output)
}

func TestMemory_Update_WhenUnknown_ThenReturnsNotFound(t *testing.T) {
	// Given
	store := jobstore.NewMemory()

	// When
	err := store.Update(context.Background(), domain.Job{ID: "missing"})

	// Then
	require.ErrorIs(t, err, domain.ErrJobNotFound)
}

func TestMemory_AppendOutputAndReadOutput_WhenReadingOffsets_ThenReturnsRemainder(t *testing.T) {
	// Given
	store := jobstore.NewMemory()
	ctx := context.Background()
	require.NoError(t, store.Create(ctx, domain.Job{ID: "job-1", Operation: "echo_ok"}))
	require.NoError(t, store.AppendOutput(ctx, "job-1", []byte("hello ")))

	// When
	first, err := store.ReadOutput(ctx, "job-1", 0)
	require.NoError(t, err)

	require.NoError(t, store.AppendOutput(ctx, "job-1", []byte("world")))
	second, err := store.ReadOutput(ctx, "job-1", first.Offset)

	// Then
	require.NoError(t, err)
	assert.Equal(t, "hello ", first.Output)
	assert.Equal(t, 6, first.Offset)
	assert.Equal(t, "world", second.Output)
	assert.Equal(t, 11, second.Offset)
}

func TestMemory_ReadOutput_WhenOffsetBeyondEnd_ThenReturnsInvalidOffset(t *testing.T) {
	// Given
	store := jobstore.NewMemory()
	ctx := context.Background()
	require.NoError(t, store.Create(ctx, domain.Job{ID: "job-1", Operation: "echo_ok"}))
	require.NoError(t, store.AppendOutput(ctx, "job-1", []byte("abc")))

	// When
	_, err := store.ReadOutput(ctx, "job-1", 4)

	// Then
	require.ErrorIs(t, err, domain.ErrInvalidOffset)
}

func TestMemory_ReadOutput_WhenOffsetAtEnd_ThenReturnsEmptyChunk(t *testing.T) {
	// Given
	store := jobstore.NewMemory()
	ctx := context.Background()
	require.NoError(t, store.Create(ctx, domain.Job{ID: "job-1", Operation: "echo_ok"}))
	require.NoError(t, store.AppendOutput(ctx, "job-1", []byte("abc")))

	// When
	out, err := store.ReadOutput(ctx, "job-1", 3)

	// Then
	require.NoError(t, err)
	assert.Empty(t, out.Output)
	assert.Equal(t, 3, out.Offset)
}

func TestMemory_SetTruncated_WhenCalled_ThenReadOutputReportsTruncated(t *testing.T) {
	// Given
	store := jobstore.NewMemory()
	ctx := context.Background()
	require.NoError(t, store.Create(ctx, domain.Job{ID: "job-1", Operation: "echo_ok"}))
	require.NoError(t, store.AppendOutput(ctx, "job-1", []byte("abc")))

	// When
	require.NoError(t, store.SetTruncated(ctx, "job-1"))
	out, err := store.ReadOutput(ctx, "job-1", 0)
	job, getErr := store.Get(ctx, "job-1")

	// Then
	require.NoError(t, err)
	require.NoError(t, getErr)
	assert.True(t, out.Truncated)
	assert.True(t, job.Truncated)
}

func TestMemory_Update_WhenPreviouslyTruncated_ThenFlagIsPreserved(t *testing.T) {
	// Given
	store := jobstore.NewMemory()
	ctx := context.Background()
	require.NoError(t, store.Create(ctx, domain.Job{ID: "job-1", Operation: "echo_ok", Status: domain.JobStatusRunning}))
	require.NoError(t, store.SetTruncated(ctx, "job-1"))

	// When
	require.NoError(t, store.Update(ctx, domain.Job{
		ID:        "job-1",
		Operation: "echo_ok",
		Status:    domain.JobStatusSucceeded,
	}))
	job, err := store.Get(ctx, "job-1")

	// Then
	require.NoError(t, err)
	assert.True(t, job.Truncated)
	assert.Equal(t, domain.JobStatusSucceeded, job.Status)
}

func TestMemory_SetTruncated_WhenUnknownJob_ThenReturnsNotFound(t *testing.T) {
	// Given
	store := jobstore.NewMemory()

	// When
	err := store.SetTruncated(context.Background(), "missing")

	// Then
	require.ErrorIs(t, err, domain.ErrJobNotFound)
}

func TestMemory_ReadOutput_WhenUnknownJob_ThenReturnsNotFound(t *testing.T) {
	// Given
	store := jobstore.NewMemory()

	// When
	_, err := store.ReadOutput(context.Background(), "missing", 0)

	// Then
	require.ErrorIs(t, err, domain.ErrJobNotFound)
}

func TestMemory_Delete_WhenJobExists_ThenRemovesJobAndOutput(t *testing.T) {
	// Given
	store := jobstore.NewMemory()
	ctx := context.Background()
	require.NoError(t, store.Create(ctx, domain.Job{ID: "job-1", Operation: "echo_ok"}))
	require.NoError(t, store.AppendOutput(ctx, "job-1", []byte("data")))

	// When
	err := store.Delete(ctx, "job-1")

	// Then
	require.NoError(t, err)
	_, err = store.Get(ctx, "job-1")
	assert.ErrorIs(t, err, domain.ErrJobNotFound)
}

func TestMemory_List_WhenJobsExist_ThenReturnsAll(t *testing.T) {
	// Given
	store := jobstore.NewMemory()
	ctx := context.Background()
	require.NoError(t, store.Create(ctx, domain.Job{ID: "a", Operation: "echo_ok", Status: domain.JobStatusQueued}))
	require.NoError(t, store.Create(ctx, domain.Job{ID: "b", Operation: "echo_ok", Status: domain.JobStatusSucceeded}))

	// When
	jobs, err := store.List(ctx)

	// Then
	require.NoError(t, err)
	assert.Len(t, jobs, 2)
}
