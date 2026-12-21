package domain_test

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/habaduday/haba-proxy/internal/domain"
)

func unsetEnv(t *testing.T, keys ...string) {
	t.Helper()

	for _, key := range keys {
		value, ok := os.LookupEnv(key)
		require.NoError(t, os.Unsetenv(key))
		t.Cleanup(func() {
			if ok {
				_ = os.Setenv(key, value)
				return
			}
			_ = os.Unsetenv(key)
		})
	}
}

func TestLoadAgentConfig_WhenOnlyTokenSet_ThenDefaultsApplied(t *testing.T) {
	// Given
	unsetEnv(t,
		"HABAPA_LISTEN_ADDR",
		"HABAPA_JOB_RETENTION",
		"HABAPA_JOB_MAX",
		"HABAPA_OUTPUT_LIMIT",
	)
	t.Setenv("HABAPA_API_TOKEN", "secret-token")

	// When
	cfg, err := domain.LoadAgentConfig()

	// Then
	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.Equal(t, "127.0.0.1:7700", cfg.ListenAddr)
	assert.Equal(t, "secret-token", cfg.APIToken)
	assert.Equal(t, time.Hour, cfg.JobRetention)
	assert.Equal(t, 1000, cfg.JobMax)
	assert.Equal(t, 1048576, cfg.OutputLimit)
}

func TestLoadAgentConfig_WhenOverridesSet_ThenOverridesApplied(t *testing.T) {
	// Given
	t.Setenv("HABAPA_API_TOKEN", "secret-token")
	t.Setenv("HABAPA_LISTEN_ADDR", "127.0.0.1:9000")
	t.Setenv("HABAPA_JOB_RETENTION", "30m")
	t.Setenv("HABAPA_JOB_MAX", "42")
	t.Setenv("HABAPA_OUTPUT_LIMIT", "512")
	t.Setenv("LOGGING_LEVEL", "debug")

	// When
	cfg, err := domain.LoadAgentConfig()

	// Then
	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.Equal(t, "127.0.0.1:9000", cfg.ListenAddr)
	assert.Equal(t, 30*time.Minute, cfg.JobRetention)
	assert.Equal(t, 42, cfg.JobMax)
	assert.Equal(t, 512, cfg.OutputLimit)
	assert.Equal(t, "debug", cfg.Level)
}

func TestLoadAgentConfig_WhenTokenMissing_ThenReturnsError(t *testing.T) {
	// Given
	unsetEnv(t, "HABAPA_API_TOKEN")

	// When
	cfg, err := domain.LoadAgentConfig()

	// Then
	require.Error(t, err)
	assert.ErrorIs(t, err, domain.ErrTokenRequired)
	assert.Nil(t, cfg)
}

func TestLoadAgentConfig_WhenTokenPresent_ThenLoadsSuccessfully(t *testing.T) {
	// Given
	t.Setenv("HABAPA_API_TOKEN", "token")

	// When
	cfg, err := domain.LoadAgentConfig()

	// Then
	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.Equal(t, "token", cfg.APIToken)
}

func TestAgentConfig_GoLibConfig_WhenLoaded_ThenSafeDefaultsApplied(t *testing.T) {
	// Given
	t.Setenv("HABAPA_API_TOKEN", "token")

	cfg, err := domain.LoadAgentConfig()
	require.NoError(t, err)

	// When
	goLibCfg := cfg.GoLibConfig()

	// Then
	assert.False(t, goLibCfg.Metrics.Enabled)
	assert.False(t, goLibCfg.Telemetry.Enabled)
	assert.False(t, goLibCfg.Debug)
	assert.Equal(t, "127.0.0.1", goLibCfg.API.Host)
	assert.Equal(t, 7700, goLibCfg.API.Port)
}

func TestAgentConfig_Validate_WhenListenAddrIsNotLoopback_ThenReturnsError(t *testing.T) {
	// Given
	cfg := &domain.AgentConfig{
		ListenAddr:   "0.0.0.0:7700",
		APIToken:     "token",
		JobRetention: time.Hour,
		JobMax:       10,
		OutputLimit:  1024,
	}

	// When
	err := cfg.Validate()

	// Then
	require.Error(t, err)
	assert.NotErrorIs(t, err, domain.ErrTokenRequired)
}

func TestAgentConfig_Validate_WhenTokenEmpty_ThenReturnsTokenRequired(t *testing.T) {
	// Given
	cfg := &domain.AgentConfig{
		ListenAddr:   "127.0.0.1:7700",
		JobRetention: time.Hour,
		JobMax:       10,
		OutputLimit:  1024,
	}

	// When
	err := cfg.Validate()

	// Then
	require.Error(t, err)
	assert.ErrorIs(t, err, domain.ErrTokenRequired)
}
