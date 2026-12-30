package local

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"time"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/lane"
	"github.com/reekoheek/aim/pkg/middleware"
	"github.com/reekoheek/aim/pkg/process"
	"github.com/reekoheek/aim/pkg/strategy"
	"github.com/reekoheek/aim/pkg/strategy/forwarder"
)

const stopTimeout = 30 * time.Second

type Spec struct {
	Selector     string
	Lane         lane.Spec
	Bin          string
	Args         []string
	Env          []string
	Port         int
	HealthPath   string
	StartTimeout time.Duration
	Model        string
	Middlewares  []middleware.Factory
}

type server struct {
	process     *process.Process
	model       string
	middlewares []middleware.Middleware
}

func prepareServer(spec Spec, l *logger.Logger) (*server, error) {
	args := slices.Clone(spec.Args)
	middlewares := make([]middleware.Middleware, 0, len(spec.Middlewares))
	for _, newMiddleware := range spec.Middlewares {
		m := newMiddleware()
		middlewareArgs, err := m.Prepare()
		if err != nil {
			l.LogError("failed to prepare middleware", err, slog.String("selector", spec.Selector))
			return nil, fmt.Errorf("%w: %w", lane.ErrStartFailed, err)
		}
		middlewares = append(middlewares, m)
		args = append(args, middlewareArgs...)
	}
	return &server{
		process: process.New(process.Spec{
			Name:         filepath.Base(spec.Bin),
			Selector:     spec.Selector,
			Bin:          spec.Bin,
			Host:         process.DefaultHost,
			Port:         spec.Port,
			Args:         args,
			Env:          spec.Env,
			HealthPath:   spec.HealthPath,
			StartTimeout: spec.StartTimeout,
			StopTimeout:  stopTimeout,
		}, l),
		model:       spec.Model,
		middlewares: middlewares,
	}, nil
}

func (s *server) Start(ctx context.Context) error {
	if err := s.process.Start(ctx); err != nil {
		return err
	}
	for _, m := range s.middlewares {
		m.Started(s.process.URL(), s.process.Done())
	}
	return nil
}

func (s *server) Stop(ctx context.Context) {
	for _, m := range s.middlewares {
		m.Stopping(ctx)
	}
	s.process.Stop(ctx)
}

func (s *server) Exited() bool {
	return s.process.Exited()
}

func (s *server) upstream(path string, f *forwarder.Forwarder) strategy.Strategy {
	var next strategy.Strategy = strategy.Func(func(ctx context.Context, w http.ResponseWriter, req *strategy.Request) {
		if s.model != "" && hasJSONBody(path) {
			renamed, err := req.WithModel(s.model)
			if err != nil {
				req.WriteError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, err.Error())
				return
			}
			req = renamed
		}
		f.Forward(ctx, w, req, s.process.URL()+path, nil)
	})
	for i := len(s.middlewares) - 1; i >= 0; i-- {
		next = s.middlewares[i].Wrap(path, next)
	}
	return next
}

func hasJSONBody(path string) bool {
	return path != strategy.ImageEditsPath
}
