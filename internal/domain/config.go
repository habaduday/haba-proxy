package domain

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/habaduday/go-lib/config"
)

// Version is the agent version reported by the info endpoint.
const Version = "0.1.0"

// AgentConfig is the configuration of the habapa agent.
//
// It embeds the go-lib logging configuration so that the standard
// LOGGING_LEVEL and LOGGING_ADD_CALLER environment variables keep working.
type AgentConfig struct {
	config.LoggingConfig `env-prefix:"LOGGING_"`

	ListenAddr   string        `env:"HABAPA_LISTEN_ADDR" env-default:"127.0.0.1:7700"`
	APIToken     string        `env:"HABAPA_API_TOKEN"`
	JobRetention time.Duration `env:"HABAPA_JOB_RETENTION" env-default:"1h"`
	JobMax       int           `env:"HABAPA_JOB_MAX" env-default:"1000"`
	OutputLimit  int           `env:"HABAPA_OUTPUT_LIMIT" env-default:"1048576"`
}

// LoadAgentConfig loads the agent configuration from the environment and
// validates it.
func LoadAgentConfig() (*AgentConfig, error) {
	cfg, err := config.LoadInto(&AgentConfig{})
	if err != nil {
		return nil, fmt.Errorf("failed to load agent config: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// Validate checks that the configuration contains usable values.
func (c *AgentConfig) Validate() error {
	if c.APIToken == "" {
		return ErrTokenRequired
	}

	if err := validateLoopbackAddr(c.ListenAddr); err != nil {
		return err
	}

	if c.JobRetention <= 0 {
		return fmt.Errorf("job retention must be positive, got %s", c.JobRetention)
	}

	if c.JobMax <= 0 {
		return fmt.Errorf("job max must be positive, got %d", c.JobMax)
	}

	if c.OutputLimit <= 0 {
		return fmt.Errorf("output limit must be positive, got %d", c.OutputLimit)
	}

	return nil
}

// GoLibConfig returns the go-lib configuration used by the logger and the HTTP
// server. Metrics, tracing and the debug profiler are always disabled and the
// server listens on the agent listen address.
func (c *AgentConfig) GoLibConfig() *config.Config {
	host, port := splitListenAddr(c.ListenAddr)

	return &config.Config{
		App: config.AppConfig{
			Name:    "habapa",
			Version: Version,
		},
		API: config.APIConfig{
			Host: host,
			Port: port,
		},
		Metrics: config.MetricsConfig{
			Enabled: false,
		},
		Logging: c.LoggingConfig,
		Telemetry: config.TelemetryConfig{
			Enabled: false,
		},
		Debug: false,
	}
}

func validateLoopbackAddr(addr string) error {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", addr, err)
	}

	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("invalid listen port in %q", addr)
	}

	if host == "localhost" {
		return nil
	}

	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("listen address %q must be a loopback address", addr)
	}

	return nil
}

// splitListenAddr splits a validated listen address into the host and port
// expected by go-lib's config.APIConfig. "localhost" is normalized to the
// IPv4 loopback address and IPv6 addresses are bracketed so that go-lib's
// "%s:%d" formatting produces a valid address.
func splitListenAddr(addr string) (string, int) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0
	}

	if host == "localhost" {
		host = "127.0.0.1"
	}

	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}

	port, _ := strconv.Atoi(portStr)

	return host, port
}
