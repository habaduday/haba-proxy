package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"

	"github.com/habaduday/go-lib/closer"
	"github.com/habaduday/go-lib/config"
	"github.com/habaduday/go-lib/http/restapi"
	"github.com/habaduday/go-lib/observability"

	"github.com/habaduday/haba-proxy/docs"
	"github.com/habaduday/haba-proxy/internal/application/api"
	"github.com/habaduday/haba-proxy/internal/domain"
	"github.com/habaduday/haba-proxy/internal/infrastructure/command"
	"github.com/habaduday/haba-proxy/internal/infrastructure/jobstore"
)

const (
	sweepInterval   = time.Minute
	shutdownTimeout = 5 * time.Second
)

func main() {
	cfg, err := domain.LoadAgentConfig()
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}

	goLibCfg := cfg.GoLibConfig()

	logger, err := observability.InitLogger(goLibCfg)
	if err != nil {
		log.Fatalf("failed to initialize logger: %v", err)
	}

	if err := run(cfg, goLibCfg, logger); err != nil {
		logger.Error("agent exited with errors", zap.Error(err))
		_ = logger.Sync()
		os.Exit(1)
	}
	_ = logger.Sync()
}

func run(cfg *domain.AgentConfig, goLibCfg *config.Config, logger *zap.Logger) error {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	return runContext(ctx, cfg, goLibCfg, logger)
}

func runContext(ctx context.Context, cfg *domain.AgentConfig, goLibCfg *config.Config, logger *zap.Logger) (runErr error) {
	logger.Info("starting habapa agent...")

	c := closer.New(shutdownTimeout)
	defer func() {
		logger.Info("shutting down habapa agent...")
		if err := c.Close(); err != nil {
			logger.Error("agent stopped with errors", zap.Error(err))
			runErr = errors.Join(runErr, fmt.Errorf("shutdown: %w", err))
		}
		logger.Info("habapa agent stopped")
	}()

	// ---- Setup services ----

	executor := command.New(command.Options{})
	catalog := domain.DefaultOperations(executor)

	runner, err := domain.NewJobRunner(jobstore.NewMemory(), catalog, domain.RunnerConfig{
		JobRetention: cfg.JobRetention,
		JobMax:       cfg.JobMax,
		OutputLimit:  cfg.OutputLimit,
		OnError: func(err error) {
			logger.Error("job runner error", zap.Error(err))
		},
	})
	if err != nil {
		return fmt.Errorf("failed to create job runner: %w", err)
	}

	router, err := api.NewRouter(logger, runner, cfg.APIToken)
	if err != nil {
		return fmt.Errorf("failed to create api router: %w", err)
	}

	// ---- Setup server ----

	srv, err := newHTTPServer(goLibCfg, logger, router, api.NewSecurityHandler(cfg.APIToken))
	if err != nil {
		return err
	}

	c.Add(srv.Shutdown)
	c.Add(runner.Shutdown)

	// ---- Run ----

	sweepCtx, sweepCancel := context.WithCancel(ctx)
	defer sweepCancel()

	go runner.RunRetentionSweep(sweepCtx, sweepInterval)

	stop := make(chan error, 1)
	go func() {
		stop <- srv.Run()
		close(stop)
	}()

	select {
	case <-ctx.Done():
		return nil
	case err := <-stop:
		return err
	}
}

func newHTTPServer(
	goLibCfg *config.Config,
	logger *zap.Logger,
	router http.Handler,
	security *api.SecurityHandler,
) (*restapi.Server, error) {
	srv, err := restapi.New(
		goLibCfg,
		restapi.WithLogger(logger),
		restapi.WithOpenAPI(bytes.NewReader(docs.OpenapiYML)),
		restapi.WithMiddlewares(api.DocsAuthMiddleware(security)),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create server: %w", err)
	}

	if err := srv.Mount(restapi.SubRoute{Prefix: "/", Handler: router}); err != nil {
		return nil, fmt.Errorf("failed to mount routes: %w", err)
	}

	return srv, nil
}
