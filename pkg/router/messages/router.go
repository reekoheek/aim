package messages

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/strategy"
)

type Router struct {
	resolver strategy.Resolver
	logger   *logger.Logger
	errors   strategy.AnthropicErrors
}

func New(resolver strategy.Resolver, l *logger.Logger) *Router {
	return &Router{resolver: resolver, logger: l}
}

func (r *Router) Handler(w http.ResponseWriter, req *http.Request) {
	r.handle(w, req, strategy.MessagesPath)
}

func (r *Router) CountTokensHandler(w http.ResponseWriter, req *http.Request) {
	r.handle(w, req, strategy.CountTokensPath)
}

func (r *Router) handle(w http.ResponseWriter, req *http.Request, path string) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		r.logger.LogError("failed to read request body", err)
		r.errors.WriteError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, "failed to read request body")
		return
	}

	var messagesReq MessagesRequest
	if err := json.Unmarshal(body, &messagesReq); err != nil {
		r.logger.LogError("failed to parse request body", err)
		r.errors.WriteError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, "invalid JSON")
		return
	}

	if messagesReq.Model == "" {
		r.errors.WriteError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, "model is required")
		return
	}

	s, err := r.resolver.Strategy(messagesReq.Model, path)
	if err != nil {
		r.logger.LogError("failed to resolve model", err, slog.String("model", messagesReq.Model))
		r.errors.WriteError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, err.Error())
		return
	}

	strategyReq := &strategy.Request{
		Stream:  messagesReq.Stream,
		Body:    body,
		Headers: req.Header,
		Query:   req.URL.RawQuery,
		Errors:  r.errors,
	}

	r.logger.LogRequest(req.Method, req.URL.Path, messagesReq.Model, req.RemoteAddr)
	r.logger.Info("request metadata",
		slog.String("session", strategyReq.SessionID()),
		slog.Bool("stream", messagesReq.Stream),
	)

	s.Handle(req.Context(), w, strategyReq)
}

type MessagesRequest struct {
	Model  string `json:"model"`
	Stream bool   `json:"stream"`
}
