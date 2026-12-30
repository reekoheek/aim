package remote

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/strategy"
	"github.com/reekoheek/aim/pkg/strategy/forwarder"
)

const (
	apiKeyHeader        = "X-Api-Key"
	authorizationHeader = "Authorization"
	bearerPrefix        = "Bearer "
	pathVersionPrefix   = "/v1"
)

var client = &http.Client{}

type Spec struct {
	BaseURL string
	APIKey  string
	Model   string
}

type Strategy struct {
	spec      Spec
	path      string
	forwarder *forwarder.Forwarder
	logger    *logger.Logger
}

func NewStrategy(spec Spec, path string, l *logger.Logger) *Strategy {
	return &Strategy{
		spec:      spec,
		path:      path,
		forwarder: forwarder.New(client, l),
		logger:    l,
	}
}

func (s *Strategy) Handle(ctx context.Context, w http.ResponseWriter, req *strategy.Request) {
	upstream, err := s.upstreamRequest(req)
	if err != nil {
		s.logger.LogError("invalid request body", err, slog.String("base_url", s.spec.BaseURL))
		req.WriteError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, err.Error())
		return
	}
	targetURL := s.spec.BaseURL + strings.TrimPrefix(s.path, pathVersionPrefix)
	s.forwarder.Forward(ctx, w, upstream, targetURL, s.credentials())
}

func (s *Strategy) upstreamRequest(req *strategy.Request) (*strategy.Request, error) {
	upstream := *req
	upstream.Headers = withoutClientCredentials(req.Headers)
	if s.spec.Model == "" {
		_, err := req.BodyFields()
		return &upstream, err
	}
	return upstream.WithModel(s.spec.Model)
}

func withoutClientCredentials(headers http.Header) http.Header {
	stripped := headers.Clone()
	stripped.Del(authorizationHeader)
	stripped.Del(apiKeyHeader)
	return stripped
}

func (s *Strategy) credentials() map[string]string {
	if s.spec.APIKey == "" {
		return nil
	}
	if s.path == strategy.MessagesPath || s.path == strategy.CountTokensPath {
		return map[string]string{apiKeyHeader: s.spec.APIKey}
	}
	return map[string]string{authorizationHeader: bearerPrefix + s.spec.APIKey}
}
