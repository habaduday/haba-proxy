package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/habaduday/haba-proxy/internal/application/api"
	"github.com/habaduday/haba-proxy/internal/domain"
	domaintest "github.com/habaduday/haba-proxy/internal/domain/testutil"
)

func newTestRouter(t *testing.T) (http.Handler, *domaintest.MockJobService) {
	t.Helper()
	svc := domaintest.NewMockJobService(t)
	router, err := api.NewRouter(zap.NewNop(), svc, "secret-token")
	require.NoError(t, err)
	return router, svc
}

func TestRouter_WhenOperationWithoutToken_ThenReturns401JSONError(t *testing.T) {
	// Given
	router, _ := newTestRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/operations/echo_ok", nil)
	rec := httptest.NewRecorder()

	// When
	router.ServeHTTP(rec, req)

	// Then
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	var body map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.NotEmpty(t, body["error"])
}

func TestRouter_WhenWrongToken_ThenReturns401(t *testing.T) {
	// Given
	router, _ := newTestRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/info", nil)
	req.Header.Set("Authorization", "Bearer wrong")
	rec := httptest.NewRecorder()

	// When
	router.ServeHTTP(rec, req)

	// Then
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestRouter_WhenStartEchoOkWithToken_ThenReturns202AndQueuedJob(t *testing.T) {
	// Given
	router, svc := newTestRouter(t)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	svc.EXPECT().Start(context.Background(), domain.EchoOkOperation).Return(domain.Job{
		ID:        "job-1",
		Operation: domain.EchoOkOperation,
		Status:    domain.JobStatusQueued,
		CreatedAt: now,
	}, nil)

	req := httptest.NewRequest(http.MethodPost, "/operations/echo_ok", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec := httptest.NewRecorder()

	// When
	router.ServeHTTP(rec, req)

	// Then
	require.Equal(t, http.StatusAccepted, rec.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "job-1", body["id"])
	assert.Equal(t, "queued", body["status"])
	assert.Equal(t, domain.EchoOkOperation, body["operation"])
}

func TestRouter_WhenMalformedStartBody_ThenReturns422(t *testing.T) {
	// Given
	router, _ := newTestRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/operations/echo_ok", strings.NewReader(`{"unexpected":1}`))
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	// When
	router.ServeHTTP(rec, req)

	// Then
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	var body map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.NotEmpty(t, body["error"])
}

func TestRouter_WhenInvalidOffsetQuery_ThenReturns422(t *testing.T) {
	// Given
	router, _ := newTestRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/jobs/job-1/output?offset=-5", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec := httptest.NewRecorder()

	// When
	router.ServeHTTP(rec, req)

	// Then
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
}

func TestRouter_WhenGetJobUnknown_ThenReturns404(t *testing.T) {
	// Given
	router, svc := newTestRouter(t)
	svc.EXPECT().Get(context.Background(), "missing").Return(domain.Job{}, domain.ErrJobNotFound)

	req := httptest.NewRequest(http.MethodGet, "/jobs/missing", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec := httptest.NewRecorder()

	// When
	router.ServeHTTP(rec, req)

	// Then
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestRouter_WhenCancelFinishedJob_ThenReturns409(t *testing.T) {
	// Given
	router, svc := newTestRouter(t)
	svc.EXPECT().Cancel(context.Background(), "job-1").Return(domain.Job{}, domain.ErrJobFinished)

	req := httptest.NewRequest(http.MethodPost, "/jobs/job-1/cancel", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec := httptest.NewRecorder()

	// When
	router.ServeHTTP(rec, req)

	// Then
	require.Equal(t, http.StatusConflict, rec.Code)
}

func TestRouter_WhenUnknownRouteWithValidToken_ThenReturns404(t *testing.T) {
	// Given
	router, _ := newTestRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/nope", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec := httptest.NewRecorder()

	// When
	router.ServeHTTP(rec, req)

	// Then
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestRouter_WhenWrongMethod_ThenReturns405JSONError(t *testing.T) {
	// Given
	router, _ := newTestRouter(t)
	req := httptest.NewRequest(http.MethodDelete, "/ping", nil)
	rec := httptest.NewRecorder()

	// When
	router.ServeHTTP(rec, req)

	// Then
	require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	var body map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.NotEmpty(t, body["error"])
}

func TestRouter_WhenGetJobOutputOffsetBeyondEnd_ThenReturns422(t *testing.T) {
	// Given
	router, svc := newTestRouter(t)
	svc.EXPECT().ReadOutput(context.Background(), "job-1", 99).Return(domain.JobOutput{}, domain.ErrInvalidOffset)

	req := httptest.NewRequest(http.MethodGet, "/jobs/job-1/output?offset=99", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec := httptest.NewRecorder()

	// When
	router.ServeHTTP(rec, req)

	// Then
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
}

func TestRouter_WhenInternalError_ThenReturnsGeneric500(t *testing.T) {
	// Given
	router, svc := newTestRouter(t)
	svc.EXPECT().Get(context.Background(), "job-1").Return(domain.Job{}, errors.New("database exploded"))

	req := httptest.NewRequest(http.MethodGet, "/jobs/job-1", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec := httptest.NewRecorder()

	// When
	router.ServeHTTP(rec, req)

	// Then
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	var body map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "internal server error", body["error"])
	assert.NotContains(t, body["error"], "database")
}
