package local

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/lane"
	"github.com/reekoheek/aim/pkg/middleware"
	"github.com/reekoheek/aim/pkg/process"
	"github.com/reekoheek/aim/pkg/strategy"
	"github.com/reekoheek/aim/pkg/strategy/forwarder"
)

const (
	hostPlaceholder = "{host}"
	portPlaceholder = "{port}"
	stopTimeout     = 30 * time.Second
)

type Spec struct {
	Selector     string
	Lane         lane.Spec
	Bin          string
	Args         []string
	Port         int
	HealthPath   string
	StartTimeout time.Duration
	Model        string
	Middlewares  []middleware.Factory
}

func (s Spec) resolvedArgs() []string {
	replacer := strings.NewReplacer(
		hostPlaceholder, process.DefaultHost,
		portPlaceholder, strconv.Itoa(s.Port),
	)
	args := make([]string, len(s.Args))
	for i, arg := range s.Args {
		args[i] = replacer.Replace(arg)
	}
	return args
}

type server struct {
	process     *process.Process
	model       string
	middlewares []middleware.Middleware
}

func prepareServer(spec Spec, l *logger.Logger) (*server, error) {
	args := spec.resolvedArgs()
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
