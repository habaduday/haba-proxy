package domain

import "errors"

var (
	// ErrJobNotFound is returned when a job with the given identifier does not exist.
	ErrJobNotFound = errors.New("job not found")
	// ErrJobFinished is returned when an operation requires a job that has not finished yet.
	ErrJobFinished = errors.New("job already finished")
	// ErrInvalidOffset is returned when a job output read offset is beyond the captured output.
	ErrInvalidOffset = errors.New("invalid offset")
	// ErrUnauthorized is returned when a request does not carry a valid API token.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrTokenRequired is returned when the agent is configured without an API token.
	ErrTokenRequired = errors.New("API token is required")
	// ErrOperationNotFound is returned when a job is requested for an operation not in the catalog.
	ErrOperationNotFound = errors.New("operation not found")
	// ErrRunnerShutdown is returned when new work is submitted after the runner has shut down.
	ErrRunnerShutdown = errors.New("job runner is shut down")
)
