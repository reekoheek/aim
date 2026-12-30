package llamaserver

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/config"
	"github.com/reekoheek/aim/pkg/lane"
	"github.com/reekoheek/aim/pkg/middleware"
	"github.com/reekoheek/aim/pkg/middleware/llamaslotcache"
	"github.com/reekoheek/aim/pkg/process"
	"github.com/reekoheek/aim/pkg/strategy"
	"github.com/reekoheek/aim/pkg/strategy/forwarder"
)

const (
	processName      = "llama.cpp server"
	healthPath       = "/health"
	configFileNotice = "using config file"
	minParallelSlots = 1
)

type Server struct {
	process        *process.Process
	port           int
	host           string
	flags          map[string]any
	parallelSlots  int
	slotContext    int
	selector       string
	middlewares    []middleware.Middleware
	middlewareArgs []string
}

func NewServer(selector string, entry *config.LlamaCppEntry, middlewares []middleware.Middleware, middlewareArgs []string, l *logger.Logger) *Server {
	s := &Server{
		port:           entry.Port,
		host:           process.DefaultHost,
		flags:          entry.Flags,
		parallelSlots:  parallelSlots(entry),
		slotContext:    entry.Ctx,
		selector:       selector,
		middlewares:    middlewares,
		middlewareArgs: middlewareArgs,
	}
	s.process = process.New(process.Spec{
		Name:          processName,
		Selector:      selector,
		Bin:           entry.Bin,
		Host:          s.host,
		Port:          s.port,
		Args:          s.args(),
		HealthPath:    healthPath,
		StartTimeout:  entry.StartTimeout,
		StopTimeout:   entry.StopTimeout,
		MutedLogLines: []string{configFileNotice},
	}, l)
	return s
}

func SlotCacheSettings(server config.ServerConfig) llamaslotcache.Settings {
	return llamaslotcache.Settings{
		Dir:        server.SaveSlotPath,
		Expiration: server.SlotExpiration,
		MaxFiles:   server.SlotMaxFiles,
	}
}

func middlewareFactories(selector string, entry *config.LlamaCppEntry, server config.ServerConfig, l *logger.Logger) []middleware.Factory {
	if server.SaveSlotPath == "" || entry.Slots == 0 {
		return nil
	}
	return []middleware.Factory{func() middleware.Middleware {
		return llamaslotcache.New(selector, parallelSlots(entry), SlotCacheSettings(server), l)
	}}
}

func prepareServer(selector string, entry *config.LlamaCppEntry, server config.ServerConfig, l *logger.Logger) (*Server, error) {
	var middlewares []middleware.Middleware
	var middlewareArgs []string
	for _, newMiddleware := range middlewareFactories(selector, entry, server, l) {
		m := newMiddleware()
		args, err := m.Prepare()
		if err != nil {
			l.LogError("failed to prepare middleware", err, slog.String("selector", selector))
			return nil, fmt.Errorf("%w: %w", lane.ErrStartFailed, err)
		}
		middlewares = append(middlewares, m)
		middlewareArgs = append(middlewareArgs, args...)
	}
	return NewServer(selector, entry, middlewares, middlewareArgs, l), nil
}

func parallelSlots(entry *config.LlamaCppEntry) int {
	return max(entry.Slots, minParallelSlots)
}

func runServer(ctx context.Context, supervisor *lane.Supervisor, cfg *config.Config, l *logger.Logger, selector string) (*lane.Lease[*Server], error) {
	entry, err := cfg.GetLlamaCppEntry(selector)
	if err != nil {
		return nil, err
	}
	spec := lane.Spec{Name: entry.Lane, IdleTimeout: cfg.Server.IdleTimeoutDuration()}
	return lane.Run(ctx, supervisor, spec, selector, func() (*Server, error) {
		return prepareServer(selector, entry, cfg.DefaultServer(), l)
	})
}

func (s *Server) Start(ctx context.Context) error {
	if err := s.process.Start(ctx); err != nil {
		return err
	}

	for _, m := range s.middlewares {
		m.Started(s.URL(), s.process.Done())
	}
	return nil
}

func (s *Server) Stop(ctx context.Context) {
	for _, m := range s.middlewares {
		m.Stopping(ctx)
	}
	s.process.Stop(ctx)
}

func (s *Server) Exited() bool {
	return s.process.Exited()
}

func (s *Server) URL() string {
	return s.process.URL()
}

func (s *Server) upstream(path string, f *forwarder.Forwarder) strategy.Strategy {
	var next strategy.Strategy = strategy.Func(func(ctx context.Context, w http.ResponseWriter, req *strategy.Request) {
		f.Forward(ctx, w, req, s.URL()+path, nil)
	})
	for i := len(s.middlewares) - 1; i >= 0; i-- {
		next = s.middlewares[i].Wrap(path, next)
	}
	return next
}

func (s *Server) Selector() string {
	return s.selector
}

func (s *Server) GetFlags() map[string]any {
	return s.flags
}

func (s *Server) args() []string {
	args := append([]string{
		"--offline",
		"--no-cors-credentials",
		"--cors-origins", "localhost",
		"--no-ui",
	}, process.FlagArgs(s.flags)...)
	args = append(args, s.slotArgs()...)
	args = append(args,
		"--host", s.host,
		"--port", strconv.Itoa(s.port),
		"--log-colors", "off",
	)
	return append(args, s.middlewareArgs...)
}

func (s *Server) slotArgs() []string {
	args := []string{"-np", strconv.Itoa(s.parallelSlots)}
	if s.slotContext > 0 {
		args = append(args, "-c", strconv.Itoa(s.slotContext*s.parallelSlots))
	}
	return args
}
