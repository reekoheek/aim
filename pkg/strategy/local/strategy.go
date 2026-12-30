package local

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/lane"
	"github.com/reekoheek/aim/pkg/strategy"
	"github.com/reekoheek/aim/pkg/strategy/forwarder"
)

type Strategy struct {
	spec       Spec
	path       string
	supervisor *lane.Supervisor
	forwarder  *forwarder.Forwarder
	logger     *logger.Logger
}

func NewStrategy(spec Spec, path string, supervisor *lane.Supervisor, l *logger.Logger) *Strategy {
	return &Strategy{
		spec:       spec,
		path:       path,
		supervisor: supervisor,
		forwarder:  forwarder.New(client, l),
		logger:     l,
	}
}

func (s *Strategy) Handle(ctx context.Context, w http.ResponseWriter, req *strategy.Request) {
	if hasJSONBody(s.path) {
		if _, err := req.BodyFields(); err != nil {
			s.logger.LogError("invalid request body", err, slog.String("selector", s.spec.Selector))
			req.WriteError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, err.Error())
			return
		}
	}

	lease, err := lane.Run(ctx, s.supervisor, s.spec.Lane, s.spec.Selector, func() (*server, error) {
		return prepareServer(s.spec, s.logger)
	})
	if err != nil {
		s.logger.LogError("failed to run local server", err, slog.String("selector", s.spec.Selector))
		req.WriteError(w, runErrorStatus(err), strategy.ErrorTypeServer, err.Error())
		return
	}
	defer lease.Release()

	lease.Process.upstream(s.path, s.forwarder).Handle(ctx, w, req)
}

func runErrorStatus(err error) int {
	if errors.Is(err, lane.ErrStartFailed) {
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}
