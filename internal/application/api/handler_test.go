package api_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/habaduday/haba-proxy/internal/application/api"
	"github.com/habaduday/haba-proxy/internal/application/api/gen"
	"github.com/habaduday/haba-proxy/internal/domain"
	domaintest "github.com/habaduday/haba-proxy/internal/domain/testutil"
)

func newHandlerWithMockService(t *testing.T) (*api.Handler, *domaintest.MockJobService) {
	t.Helper()
	svc := domaintest.NewMockJobService(t)
	return api.NewHandler(zap.NewNop(), svc), svc
}

func sampleJob() domain.Job {
	created := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	started := created.Add(time.Second)
	finished := created.Add(2 * time.Second)
	code := 0
	return domain.Job{
		ID:         "job-1",
		Operation:  domain.EchoOkOperation,
		Status:     domain.JobStatusSucceeded,
		CreatedAt:  created,
		StartedAt:  &started,
		FinishedAt: &finished,
		ExitCode:   &code,
	}
}

func TestHandler_GetInfo_WhenCalled_ThenReportsAgentAndOperations(t *testing.T) {
	// Given
	h, svc := newHandlerWithMockService(t)
	svc.EXPECT().Operations().Return([]string{domain.EchoOkOperation})

	// When
	res, err := h.GetInfo(context.Background())

	// Then
	require.NoError(t, err)
	info, ok := res.(*gen.Info)
	require.True(t, ok)
	assert.Equal(t, domain.Version, info.Version)
	assert.NotEmpty(t, info.Hostname)
	assert.NotEmpty(t, info.Os)
	assert.NotEmpty(t, info.Arch)
	require.Len(t, info.Operations, 1)
	assert.Equal(t, domain.EchoOkOperation, info.Operations[0].Name)
}

func TestHandler_StartEchoOk_WhenCalled_ThenReturnsQueuedJob(t *testing.T) {
	// Given
	h, svc := newHandlerWithMockService(t)
	created := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	svc.EXPECT().Start(context.Background(), domain.EchoOkOperation).Return(domain.Job{
		ID:        "job-1",
		Operation: domain.EchoOkOperation,
		Status:    domain.JobStatusQueued,
		CreatedAt: created,
	}, nil)

	// When
	res, err := h.StartEchoOk(context.Background(), &gen.EchoOkRequest{})

	// Then
	require.NoError(t, err)
	job, ok := res.(*gen.Job)
	require.True(t, ok)
	assert.Equal(t, "job-1", job.ID)
	assert.Equal(t, domain.EchoOkOperation, job.Operation)
	assert.Equal(t, gen.JobStatusQueued, job.Status)
	assert.False(t, job.StartedAt.IsSet())
	assert.False(t, job.FinishedAt.IsSet())
	assert.False(t, job.ExitCode.IsSet())
	assert.False(t, job.Error.IsSet())
}

func TestHandler_GetJob_WhenJobExists_ThenReturnsRecord(t *testing.T) {
	// Given
	h, svc := newHandlerWithMockService(t)
	svc.EXPECT().Get(context.Background(), "job-1").Return(sampleJob(), nil)

	// When
	res, err := h.GetJob(context.Background(), gen.GetJobParams{ID: "job-1"})

	// Then
	require.NoError(t, err)
	job, ok := res.(*gen.Job)
	require.True(t, ok)
	assert.Equal(t, gen.JobStatusSucceeded, job.Status)
	require.True(t, job.StartedAt.IsSet())
	require.True(t, job.FinishedAt.IsSet())
	exitCode, ok := job.ExitCode.Get()
	require.True(t, ok)
	assert.Equal(t, 0, exitCode)
}

func TestHandler_GetJob_WhenNotFound_ThenReturnsNotFoundError(t *testing.T) {
	// Given
	h, svc := newHandlerWithMockService(t)
	svc.EXPECT().Get(context.Background(), "missing").Return(domain.Job{}, domain.ErrJobNotFound)

	// When
	_, err := h.GetJob(context.Background(), gen.GetJobParams{ID: "missing"})

	// Then
	require.ErrorIs(t, err, domain.ErrJobNotFound)
}

func TestHandler_GetJobOutput_WhenOffsetSet_ThenPassesOffset(t *testing.T) {
	// Given
	h, svc := newHandlerWithMockService(t)
	svc.EXPECT().ReadOutput(context.Background(), "job-1", 5).Return(domain.JobOutput{
		Output:    "OK",
		Offset:    7,
		Truncated: true,
	}, nil)

	// When
	res, err := h.GetJobOutput(context.Background(), gen.GetJobOutputParams{
		ID:     "job-1",
		Offset: gen.NewOptInt(5),
	})

	// Then
	require.NoError(t, err)
	out, ok := res.(*gen.JobOutput)
	require.True(t, ok)
	assert.Equal(t, "OK", out.Output)
	assert.Equal(t, 7, out.Offset)
	truncated, ok := out.Truncated.Get()
	require.True(t, ok)
	assert.True(t, truncated)
}

func TestHandler_GetJobOutput_WhenOffsetUnset_ThenReadsFromZero(t *testing.T) {
	// Given
	h, svc := newHandlerWithMockService(t)
	svc.EXPECT().ReadOutput(context.Background(), "job-1", 0).Return(domain.JobOutput{
		Output: "OK\n",
		Offset: 3,
	}, nil)

	// When
	_, err := h.GetJobOutput(context.Background(), gen.GetJobOutputParams{ID: "job-1"})

	// Then
	require.NoError(t, err)
}

func TestHandler_CancelJob_WhenJobCanceled_ThenReturnsCanceledJob(t *testing.T) {
	// Given
	h, svc := newHandlerWithMockService(t)
	now := time.Now()
	svc.EXPECT().Cancel(context.Background(), "job-1").Return(domain.Job{
		ID:         "job-1",
		Operation:  domain.EchoOkOperation,
		Status:     domain.JobStatusCanceled,
		CreatedAt:  now,
		FinishedAt: &now,
	}, nil)

	// When
	res, err := h.CancelJob(context.Background(), gen.CancelJobParams{ID: "job-1"})

	// Then
	require.NoError(t, err)
	job, ok := res.(*gen.Job)
	require.True(t, ok)
	assert.Equal(t, gen.JobStatusCanceled, job.Status)
}

func TestHandler_NewError_WhenDomainError_ThenMapsStatus(t *testing.T) {
	// Given
	h := api.NewHandler(zap.NewNop(), nil)

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantMsg    string
	}{
		{"not found", fmt.Errorf("wrapped: %w", domain.ErrJobNotFound), http.StatusNotFound, "job not found"},
		{"operation not found", domain.ErrOperationNotFound, http.StatusNotFound, "operation not found"},
		{"already finished", domain.ErrJobFinished, http.StatusConflict, "job already finished"},
		{"invalid offset", domain.ErrInvalidOffset, http.StatusUnprocessableEntity, "invalid offset"},
		{"runner shut down", domain.ErrRunnerShutdown, http.StatusServiceUnavailable, "agent is shutting down"},
		{"unauthorized", domain.ErrUnauthorized, http.StatusUnauthorized, "unauthorized"},
		{"unknown", errors.New("db connection refused"), http.StatusInternalServerError, "internal server error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// When
			resp := h.NewError(context.Background(), tt.err)

			// Then
			require.NotNil(t, resp)
			assert.Equal(t, tt.wantStatus, resp.StatusCode)
			assert.Equal(t, tt.wantMsg, resp.Response.Error)
			assert.NotContains(t, resp.Response.Error, "db connection")
		})
	}
}

func TestHandler_NewError_WhenNil_ThenReturnsNil(t *testing.T) {
	// Given
	h := api.NewHandler(zap.NewNop(), nil)

	// When
	resp := h.NewError(context.Background(), nil)

	// Then
	assert.Nil(t, resp)
}
