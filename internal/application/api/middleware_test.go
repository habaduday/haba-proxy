package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/habaduday/haba-proxy/internal/application/api"
)

func TestExtractBearerToken_WhenCaseInsensitiveBearer_ThenExtractsToken(t *testing.T) {
	// Given
	header := http.Header{}
	header.Set("Authorization", "bEaReR secret-token")

	// When
	token, ok := api.ExtractBearerToken(header)

	// Then
	require.True(t, ok)
	assert.Equal(t, "secret-token", token)
}

func TestExtractBearerToken_WhenMissingOrWrongScheme_ThenReturnsFalse(t *testing.T) {
	// Given
	missing := http.Header{}
	wrong := http.Header{}
	wrong.Set("Authorization", "Basic dXNlcjpwYXNz")

	// When
	_, okMissing := api.ExtractBearerToken(missing)
	_, okWrong := api.ExtractBearerToken(wrong)

	// Then
	assert.False(t, okMissing)
	assert.False(t, okWrong)
}

func TestDocsAuthMiddleware_WhenDocsWithoutToken_ThenReturns401JSON(t *testing.T) {
	// Given
	security := api.NewSecurityHandler("secret-token")
	mw := api.DocsAuthMiddleware(security)
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	handler := mw(next)
	req := httptest.NewRequest(http.MethodGet, "/docs/openapi.json", nil)
	rec := httptest.NewRecorder()

	// When
	handler.ServeHTTP(rec, req)

	// Then
	assert.False(t, called)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	var body map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "unauthorized", body["error"])
}

func TestDocsAuthMiddleware_WhenDocsWithValidToken_ThenCallsNext(t *testing.T) {
	// Given
	security := api.NewSecurityHandler("secret-token")
	mw := api.DocsAuthMiddleware(security)
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	handler := mw(next)
	req := httptest.NewRequest(http.MethodGet, "/docs", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec := httptest.NewRecorder()

	// When
	handler.ServeHTTP(rec, req)

	// Then
	assert.True(t, called)
	require.Equal(t, http.StatusOK, rec.Code)
}

func TestDocsAuthMiddleware_WhenNonDocsPath_ThenPassesThrough(t *testing.T) {
	// Given
	security := api.NewSecurityHandler("secret-token")
	mw := api.DocsAuthMiddleware(security)
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	handler := mw(next)
	req := httptest.NewRequest(http.MethodGet, "/docsomething", nil)
	rec := httptest.NewRecorder()

	// When
	handler.ServeHTTP(rec, req)

	// Then
	assert.True(t, called)
	require.Equal(t, http.StatusOK, rec.Code)
}
