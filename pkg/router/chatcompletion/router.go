package chatcompletion

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/strategy"
)

const modelParam = "model"

type Router struct {
	resolver strategy.Resolver
	logger   *logger.Logger
}

func New(resolver strategy.Resolver, l *logger.Logger) *Router {
	return &Router{resolver: resolver, logger: l}
}

func (r *Router) Handler(w http.ResponseWriter, req *http.Request) {
	r.handleCompletion(w, req)
}

func (r *Router) handleCompletion(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		r.logger.LogError("failed to read request body", err)
		strategy.WriteError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, "failed to read request body")
		return
	}

	var completionReq CompletionRequest
	if err := json.Unmarshal(body, &completionReq); err != nil {
		r.logger.LogError("failed to parse request body", err)
		strategy.WriteError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, "invalid JSON")
		return
	}

	if completionReq.Model == "" {
		strategy.WriteParamError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, modelParam, "model is required")
		return
	}

	s, err := r.resolver.Strategy(completionReq.Model, strategy.ChatCompletionsPath)
	if err != nil {
		r.logger.LogError("failed to resolve model", err, slog.String("model", completionReq.Model))
		strategy.WriteParamError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, modelParam, err.Error())
		return
	}

	strategyReq := &strategy.Request{
		Stream:  completionReq.Stream,
		Body:    body,
		Headers: req.Header,
		Query:   req.URL.RawQuery,
		Errors:  strategy.OpenAIErrors{},
	}

	r.logger.LogRequest(req.Method, req.URL.Path, completionReq.Model, req.RemoteAddr)
	r.logger.Info("request metadata",
		slog.String("session", strategyReq.SessionID()),
		slog.Bool("stream", completionReq.Stream),
	)

	s.Handle(req.Context(), w, strategyReq)
}

type CompletionRequest struct {
	Model  string `json:"model"`
	Stream bool   `json:"stream"`
}
