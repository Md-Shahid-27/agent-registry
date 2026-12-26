// Package bootstrap composes the Kratos Agent Registry application,
// storage backend, middleware, and transports.
package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"syscall"

	"github.com/Md-Shahid-27/agent-registry/internal/biz"
	"github.com/Md-Shahid-27/agent-registry/internal/config"
	"github.com/Md-Shahid-27/agent-registry/internal/data"
	"github.com/Md-Shahid-27/agent-registry/internal/data/cache"
	"github.com/Md-Shahid-27/agent-registry/internal/data/persistence"
	"github.com/Md-Shahid-27/agent-registry/internal/data/repository"
	domreg "github.com/Md-Shahid-27/agent-registry/internal/domain/registry"
	"github.com/Md-Shahid-27/agent-registry/internal/middleware"
	"github.com/Md-Shahid-27/agent-registry/internal/server"
	"github.com/Md-Shahid-27/agent-registry/internal/service"
	registrysvc "github.com/Md-Shahid-27/agent-registry/internal/service/registry"
	"github.com/Md-Shahid-27/agent-registry/internal/transport/compat"
	"github.com/Md-Shahid-27/agent-registry/internal/transport/socket"
	v1transport "github.com/Md-Shahid-27/agent-registry/internal/transport/v1"
	"github.com/go-kratos/kratos/v2"
	"github.com/go-kratos/kratos/v2/log"
	"github.com/go-kratos/kratos/v2/transport"
)

const serviceName = "agent-registry"

// slogAdapter bridges Go stdlib slog to the Kratos log.Logger interface.
type slogAdapter struct {
	logger *slog.Logger
}

func (a *slogAdapter) Log(level log.Level, keyvals ...any) error {
	if len(keyvals) == 0 {
		return nil
	}
	attrs := make([]any, 0, len(keyvals))
	attrs = append(attrs, keyvals...)
	switch level {
	case log.LevelDebug:
		a.logger.Debug("registry", attrs...)
	case log.LevelWarn:
		a.logger.Warn("registry", attrs...)
	case log.LevelError, log.LevelFatal:
		a.logger.Error("registry", attrs...)
	default:
		a.logger.Info("registry", attrs...)
	}
	return nil
}

// NewLogger constructs an explicit structured logger from config without
// mutating package-global logger state.
func NewLogger(cfg config.LogConfig) (*slog.Logger, log.Logger) {
	level := slog.LevelInfo
	switch strings.ToLower(cfg.Level) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	var handler slog.Handler
	if strings.EqualFold(cfg.Format, "text") {
		handler = slog.NewTextHandler(os.Stderr, opts)
	} else {
		handler = slog.NewJSONHandler(os.Stderr, opts)
	}
	slogger := slog.New(handler)
	return slogger, &slogAdapter{logger: slogger}
}

// App bundles the wired Kratos application and cleanup hook for resources.
type App struct {
	Kratos *kratos.App
	close  func()
}

// Close releases underlying storage pools and listeners.
func (a *App) Close() {
	if a.close != nil {
		a.close()
	}
}

// Build wires configuration, repository, model catalog, application service,
// Kratos transports, and graceful shutdown hooks.
func Build(ctx context.Context, cfg config.Config, version string) (*App, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	networkTLS, err := cfg.Server.NetworkTLS()
	if err != nil {
		return nil, err
	}
	slogger, klogger := NewLogger(cfg.Log)

	var (
		repo     domreg.Repository
		brainSvc *service.BrainService
		cleanups []func()
	)
	runCleanups := func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}

	switch cfg.Storage.Driver {
	case "postgres":
		pool, err := persistence.OpenPool(ctx, cfg.Storage.DatabaseURL, persistence.PoolOptions{
			MaxConns:          cfg.Storage.MaxConns,
			MinConns:          cfg.Storage.MinConns,
			MaxConnLifetime:   cfg.Storage.MaxConnLifetime,
			MaxConnIdleTime:   cfg.Storage.MaxConnIdleTime,
			HealthCheckPeriod: cfg.Storage.HealthCheckPeriod,
			ConnectTimeout:    cfg.Storage.ConnectTimeout,
		})
		if err != nil {
			return nil, err
		}
		cleanups = append(cleanups, pool.Close)
		repo = repository.NewPostgresRepository(pool)

		gormDB, closeGORM, err := data.OpenGORM(
			cfg.Storage.DatabaseURL,
			cfg.Storage.MaxConns,
			cfg.Storage.MinConns,
			cfg.Storage.MaxConnLifetime,
			cfg.Storage.MaxConnIdleTime,
		)
		if err != nil {
			runCleanups()
			return nil, err
		}
		cleanups = append(cleanups, closeGORM)
		brainSvc = service.NewBrainService(biz.NewBrainUsecase(data.NewBrainRepo(gormDB)))
	case "memory":
		slogger.Warn("using in-memory registry storage; data will not persist across restarts")
		repo = repository.NewMemoryRepository()
	default:
		return nil, fmt.Errorf("unsupported storage driver: %q", cfg.Storage.Driver)
	}

	catalog := cache.NewModelCatalog(cfg.Catalog.Models, cfg.Catalog.AllowUnrestricted)
	svc, err := registrysvc.New(repo, catalog, registrysvc.WithLogger(slogger))
	if err != nil {
		runCleanups()
		return nil, err
	}

	compatSvc := compat.New(svc)
	v1Svc := v1transport.New(svc)

	unixPath, err := socket.ResolvePath(cfg.Server.UnixSocket)
	if err != nil {
		runCleanups()
		return nil, err
	}
	unixLis, err := socket.Listen(unixPath)
	if err != nil {
		runCleanups()
		return nil, err
	}

	metrics := new(middleware.Metrics)
	unixGRPC := server.NewGRPCServer(cfg.Server, unixLis, nil, compatSvc, v1Svc, klogger, metrics)
	server.RegisterBrainGRPC(unixGRPC, brainSvc)
	servers := []transport.Server{unixGRPC}

	if cfg.Server.GRPC.Enabled {
		tcpLis, err := net.Listen("tcp", cfg.Server.GRPC.Addr)
		if err != nil {
			_ = unixLis.Close()
			runCleanups()
			return nil, fmt.Errorf("listen tcp grpc %s: %w", cfg.Server.GRPC.Addr, err)
		}
		tcpGRPC := server.NewGRPCServer(cfg.Server, tcpLis, networkTLS, compatSvc, v1Svc, klogger, metrics)
		server.RegisterBrainGRPC(tcpGRPC, brainSvc)
		servers = append(servers, tcpGRPC)
	}

	if cfg.Server.HTTP.Enabled {
		httpSrv := server.NewHTTPServer(cfg.Server, networkTLS, v1Svc, svc.Ready, klogger, metrics)
		server.RegisterBrainHTTP(httpSrv, brainSvc)
		servers = append(servers, httpSrv)
	}

	kapp := kratos.New(
		kratos.Name(serviceName),
		kratos.Version(version),
		kratos.Logger(klogger),
		kratos.Server(servers...),
		kratos.Signal(os.Interrupt, syscall.SIGTERM),
		kratos.StopTimeout(cfg.Server.StopTimeout),
	)

	slogger.Info("agent-registry configured",
		"storage_driver", cfg.Storage.Driver,
		"unix_socket", unixPath,
		"grpc_tcp_enabled", cfg.Server.GRPC.Enabled,
		"http_enabled", cfg.Server.HTTP.Enabled,
		"model_catalog_size", len(catalog.List()),
	)

	return &App{
		Kratos: kapp,
		close:  runCleanups,
	}, nil
}

// Run loads configuration, builds the Kratos application, and blocks until
// graceful shutdown completes.
func Run(version string) error {
	cfgPath := os.Getenv("AGENT_REGISTRY_CONFIG")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	app, err := Build(context.Background(), cfg, version)
	if err != nil {
		return err
	}
	defer app.Close()
	return app.Kratos.Run()
}
