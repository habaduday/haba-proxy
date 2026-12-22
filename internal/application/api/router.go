//go:generate go tool ogen --config .ogen.yml --target gen --package gen --clean ../../../docs/openapi/openapi.yml
package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"go.uber.org/zap"

	"github.com/ogen-go/ogen/ogenerrors"

	"github.com/habaduday/haba-proxy/internal/application/api/gen"
	"github.com/habaduday/haba-proxy/internal/domain"
)

// NewRouter builds the generated API server wrapped as an http.Handler.
func NewRouter(logger *zap.Logger, service domain.JobService, token string) (http.Handler, error) {
	if logger == nil {
		logger = zap.NewNop()
	}

	handler := NewHandler(logger, service)
	security := NewSecurityHandler(token)

	srv, err := gen.NewServer(
		handler,
		security,
		gen.WithErrorHandler(errorHandler(logger)),
		gen.WithNotFound(notFoundHandler),
		gen.WithMethodNotAllowed(methodNotAllowedHandler),
	)
	if err != nil {
		return nil, err
	}

	fn := func(w http.ResponseWriter, r *http.Request) {
		if route, ok := srv.FindRoute(r.Method, r.URL.Path); ok {
			r.Pattern = route.PathPattern()
		}
		srv.ServeHTTP(w, r)
	}

	return http.HandlerFunc(fn), nil
}

func notFoundHandler(w http.ResponseWriter, _ *http.Request) {
	WriteError(w, http.StatusNotFound, "not found")
}

func methodNotAllowedHandler(w http.ResponseWriter, _ *http.Request, _ string) {
	WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
}

// errorHandler maps request decoding failures to 422 responses with the
// common error format, and everything else to a generic 500 response.
func errorHandler(logger *zap.Logger) ogenerrors.ErrorHandler {
	return func(_ context.Context, w http.ResponseWriter, _ *http.Request, err error) {
		var (
			paramsErr  *ogenerrors.DecodeParamsError
			requestErr *ogenerrors.DecodeRequestError
		)

		switch {
		case errors.As(err, &paramsErr), errors.As(err, &requestErr):
			WriteError(w, http.StatusUnprocessableEntity, "invalid request")
		default:
			logger.Error("internal server error", zap.Error(err))
			WriteError(w, http.StatusInternalServerError, "internal server error")
		}
	}
}

// WriteError writes an error response in the common JSON format.
func WriteError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Error string `json:"error"`
	}{Error: message})
}
