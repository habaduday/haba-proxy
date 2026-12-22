package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"runtime"

	"go.uber.org/zap"

	"github.com/ogen-go/ogen/ogenerrors"

	"github.com/habaduday/haba-proxy/internal/application/api/gen"
	"github.com/habaduday/haba-proxy/internal/domain"
)

var _ gen.Handler = (*Handler)(nil)

// Handler implements the generated API handler on top of the job service.
type Handler struct {
	gen.UnimplementedHandler

	logger  *zap.Logger
	service domain.JobService
}

// NewHandler creates an API handler.
func NewHandler(logger *zap.Logger, service domain.JobService) *Handler {
	if logger == nil {
		logger = zap.NewNop()
	}

	return &Handler{
		logger:  logger,
		service: service,
	}
}

// GetInfo reports the agent version, host, OS, architecture and operation
// catalog.
func (h *Handler) GetInfo(_ context.Context) (gen.GetInfoRes, error) {
	hostname, err := os.Hostname()
	if err != nil {
		hostname = ""
	}

	names := h.service.Operations()
	operations := make([]gen.Operation, 0, len(names))
	for _, name := range names {
		operations = append(operations, gen.Operation{Name: name})
	}

	return &gen.Info{
		Version:    domain.Version,
		Hostname:   hostname,
		Os:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		Operations: operations,
	}, nil
}

// StartEchoOk starts the echo_ok operation as a job.
func (h *Handler) StartEchoOk(
	ctx context.Context,
	_ *gen.EchoOkRequest,
) (gen.StartEchoOkRes, error) {
	job, err := h.service.Start(ctx, domain.EchoOkOperation)
	if err != nil {
		return nil, err
	}

	return toGenJob(job), nil
}

// GetJob returns the current record of a job.
func (h *Handler) GetJob(ctx context.Context, params gen.GetJobParams) (gen.GetJobRes, error) {
	job, err := h.service.Get(ctx, params.ID)
	if err != nil {
		return nil, err
	}

	return toGenJob(job), nil
}

// GetJobOutput returns job output starting at the requested offset.
func (h *Handler) GetJobOutput(
	ctx context.Context,
	params gen.GetJobOutputParams,
) (gen.GetJobOutputRes, error) {
	offset, _ := params.Offset.Get()

	out, err := h.service.ReadOutput(ctx, params.ID, offset)
	if err != nil {
		return nil, err
	}

	resp := &gen.JobOutput{
		Output: out.Output,
		Offset: out.Offset,
	}
	if out.Truncated {
		resp.Truncated = gen.NewOptBool(true)
	}

	return resp, nil
}

// CancelJob cancels a queued or running job.
func (h *Handler) CancelJob(
	ctx context.Context,
	params gen.CancelJobParams,
) (gen.CancelJobRes, error) {
	job, err := h.service.Cancel(ctx, params.ID)
	if err != nil {
		return nil, err
	}

	return toGenJob(job), nil
}

// NewError maps domain errors to HTTP error responses. Unexpected errors are
// logged with details and reported with a generic message.
func (h *Handler) NewError(_ context.Context, err error) *gen.ErrorStatusCode {
	if err == nil {
		return nil
	}

	var securityErr *ogenerrors.SecurityError
	switch {
	case errors.As(err, &securityErr), errors.Is(err, domain.ErrUnauthorized):
		return newErrorResponse(http.StatusUnauthorized, "unauthorized")
	case errors.Is(err, domain.ErrJobNotFound):
		return newErrorResponse(http.StatusNotFound, "job not found")
	case errors.Is(err, domain.ErrOperationNotFound):
		return newErrorResponse(http.StatusNotFound, "operation not found")
	case errors.Is(err, domain.ErrJobFinished):
		return newErrorResponse(http.StatusConflict, "job already finished")
	case errors.Is(err, domain.ErrInvalidOffset):
		return newErrorResponse(http.StatusUnprocessableEntity, "invalid offset")
	case errors.Is(err, domain.ErrRunnerShutdown):
		return newErrorResponse(http.StatusServiceUnavailable, "agent is shutting down")
	default:
		h.logger.Error("internal server error", zap.Error(err))
		return newErrorResponse(http.StatusInternalServerError, "internal server error")
	}
}

func newErrorResponse(status int, message string) *gen.ErrorStatusCode {
	return &gen.ErrorStatusCode{
		StatusCode: status,
		Response:   gen.Error{Error: message},
	}
}

func toGenJob(job domain.Job) *gen.Job {
	res := &gen.Job{
		ID:        job.ID,
		Operation: job.Operation,
		Status:    gen.JobStatus(job.Status),
		CreatedAt: job.CreatedAt,
	}

	if job.StartedAt != nil {
		res.StartedAt = gen.NewOptNilDateTime(*job.StartedAt)
	}
	if job.FinishedAt != nil {
		res.FinishedAt = gen.NewOptNilDateTime(*job.FinishedAt)
	}
	if job.ExitCode != nil {
		res.ExitCode = gen.NewOptNilInt(*job.ExitCode)
	}
	if job.Error != "" {
		res.Error = gen.NewOptNilString(job.Error)
	}
	if job.Truncated {
		res.Truncated = gen.NewOptBool(true)
	}

	return res
}
