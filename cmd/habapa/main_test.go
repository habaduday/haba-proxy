package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-faster/jx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/habaduday/go-lib/config"

	"github.com/habaduday/haba-proxy/internal/application/api"
	"github.com/habaduday/haba-proxy/internal/application/api/gen"
	"github.com/habaduday/haba-proxy/internal/domain"
	domaintest "github.com/habaduday/haba-proxy/internal/domain/testutil"
)

const testToken = "secret-token"

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())
	return port
}

func testGoLibConfig(port int) *config.Config {
	return &config.Config{
		App:       config.AppConfig{Name: "habapa", Version: domain.Version},
		API:       config.APIConfig{Host: "127.0.0.1", Port: port},
		Metrics:   config.MetricsConfig{Enabled: false},
		Telemetry: config.TelemetryConfig{Enabled: false},
		Logging:   config.LoggingConfig{Level: "info"},
	}
}

func startHTTPServer(t *testing.T, goLibCfg *config.Config, service domain.JobService) string {
	t.Helper()

	router, err := api.NewRouter(zap.NewNop(), service, testToken)
	require.NoError(t, err)
	srv, err := newHTTPServer(goLibCfg, zap.NewNop(), router, api.NewSecurityHandler(testToken))
	require.NoError(t, err)

	stop := make(chan error, 1)
	go func() {
		stop <- srv.Run()
	}()

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		<-stop //nolint:errcheck // wait for the server goroutine to exit
	})

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", goLibCfg.API.Port)
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", goLibCfg.API.Port), 50*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 2*time.Second, 10*time.Millisecond)

	return baseURL
}

func doRequest(t *testing.T, method, url, token, contentType, body string) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	require.NoError(t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, data
}

func TestHTTPServer_WhenPingWithoutToken_ThenMatchesOpenAPISchema(t *testing.T) {
	// Given
	service := domaintest.NewMockJobService(t)
	baseURL := startHTTPServer(t, testGoLibConfig(freePort(t)), service)

	// When
	resp, body := doRequest(t, http.MethodGet, baseURL+"/ping", "", "", "")

	// Then
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var ping gen.PingResponse
	require.NoError(t, ping.Decode(jx.DecodeBytes(body)))
	assert.Equal(t, "available", ping.Status)
	assert.Equal(t, "habapa", ping.Service)
	assert.Equal(t, domain.Version, ping.Version)
	assert.NotEmpty(t, ping.Hostname)
}

func TestHTTPServer_WhenDocsRequestedWithoutOrWithWrongToken_ThenReturns401JSON(t *testing.T) {
	// Given
	service := domaintest.NewMockJobService(t)
	baseURL := startHTTPServer(t, testGoLibConfig(freePort(t)), service)

	tests := []struct {
		name  string
		path  string
		token string
	}{
		{"docs without token", "/docs", ""},
		{"docs with wrong token", "/docs", "wrong"},
		{"spec without token", "/docs/openapi.json", ""},
		{"spec with wrong token", "/docs/openapi.json", "wrong"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// When
			resp, body := doRequest(t, http.MethodGet, baseURL+tt.path, tt.token, "", "")

			// Then
			require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
			var errBody map[string]string
			require.NoError(t, json.Unmarshal(body, &errBody))
			assert.Equal(t, "unauthorized", errBody["error"])
		})
	}
}

func TestHTTPServer_WhenDocsRequestedWithToken_ThenReturns200(t *testing.T) {
	// Given
	service := domaintest.NewMockJobService(t)
	baseURL := startHTTPServer(t, testGoLibConfig(freePort(t)), service)

	// When
	docsResp, _ := doRequest(t, http.MethodGet, baseURL+"/docs", testToken, "", "")
	specResp, specBody := doRequest(t, http.MethodGet, baseURL+"/docs/openapi.json", testToken, "", "")

	// Then
	require.Equal(t, http.StatusOK, docsResp.StatusCode)
	require.Equal(t, http.StatusOK, specResp.StatusCode)
	var spec map[string]any
	require.NoError(t, json.Unmarshal(specBody, &spec))
	assert.Contains(t, spec, "openapi")
}

func TestHTTPServer_WhenAuthenticatedOperationAndJobRoutes_ThenTheyWork(t *testing.T) {
	// Given
	service := domaintest.NewMockJobService(t)
	created := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	job := domain.Job{
		ID:        "job-1",
		Operation: domain.EchoOkOperation,
		Status:    domain.JobStatusQueued,
		CreatedAt: created,
	}
	service.EXPECT().Start(mock.Anything, domain.EchoOkOperation).Return(job, nil)
	service.EXPECT().Get(mock.Anything, "job-1").Return(job, nil)

	baseURL := startHTTPServer(t, testGoLibConfig(freePort(t)), service)

	// When
	startResp, startBody := doRequest(t, http.MethodPost, baseURL+"/operations/echo_ok", testToken, "", "")
	getResp, getBody := doRequest(t, http.MethodGet, baseURL+"/jobs/job-1", testToken, "", "")

	// Then
	require.Equal(t, http.StatusAccepted, startResp.StatusCode)
	var started map[string]any
	require.NoError(t, json.Unmarshal(startBody, &started))
	assert.Equal(t, "job-1", started["id"])
	assert.Equal(t, "queued", started["status"])

	require.Equal(t, http.StatusOK, getResp.StatusCode)
	var fetched map[string]any
	require.NoError(t, json.Unmarshal(getBody, &fetched))
	assert.Equal(t, "job-1", fetched["id"])
}

func TestRunContext_WhenContextCanceled_ThenStopsServer(t *testing.T) {
	// Given
	port := freePort(t)
	cfg := &domain.AgentConfig{
		ListenAddr:   fmt.Sprintf("127.0.0.1:%d", port),
		APIToken:     testToken,
		JobRetention: time.Hour,
		JobMax:       10,
		OutputLimit:  1024,
	}
	goLibCfg := cfg.GoLibConfig()
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() {
		done <- runContext(ctx, cfg, goLibCfg, zap.NewNop())
	}()

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 50*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 2*time.Second, 10*time.Millisecond)

	resp, _ := doRequest(t, http.MethodGet, baseURL+"/ping", "", "", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)

	// When
	cancel()

	// Then
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("agent did not stop after context cancellation")
	}

	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 50*time.Millisecond)
		if err != nil {
			return true
		}
		_ = conn.Close()
		return false
	}, 2*time.Second, 10*time.Millisecond)
}
