package systemone

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/strategy"
)

const (
	modelParam     = "model"
	questionsParam = "questions"
)

type Router struct {
	resolver strategy.Resolver
	logger   *logger.Logger
}

func New(resolver strategy.Resolver, l *logger.Logger) *Router {
	return &Router{resolver: resolver, logger: l}
}

func (r *Router) Handler(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		r.logger.LogError("failed to read request body", err)
		strategy.WriteError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, "failed to read request body")
		return
	}

	var systemOneReq SystemOneRequest
	if err := json.Unmarshal(body, &systemOneReq); err != nil {
		r.logger.LogError("failed to parse request body", err)
		strategy.WriteError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, "invalid JSON")
		return
	}

	if systemOneReq.Model == "" {
		strategy.WriteParamError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, modelParam, "model is required")
		return
	}

	if !systemOneReq.hasQuestions() {
		strategy.WriteParamError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, questionsParam, "questions must be a non-empty object")
		return
	}

	s, err := r.resolver.Strategy(systemOneReq.Model, strategy.SystemOnePath)
	if err != nil {
		r.logger.LogError("failed to resolve model", err, slog.String("model", systemOneReq.Model))
		strategy.WriteParamError(w, http.StatusBadRequest, strategy.ErrorTypeInvalidRequest, modelParam, err.Error())
		return
	}

	strategyReq := &strategy.Request{
		Body:    body,
		Headers: req.Header,
		Query:   req.URL.RawQuery,
		Errors:  strategy.OpenAIErrors{},
	}

	r.logger.LogRequest(req.Method, req.URL.Path, systemOneReq.Model, req.RemoteAddr)

	s.Handle(req.Context(), w, strategyReq)
}

type SystemOneRequest struct {
	Model     string          `json:"model"`
	Questions json.RawMessage `json:"questions"`
}

func (r SystemOneRequest) hasQuestions() bool {
	var questions map[string]json.RawMessage
	return json.Unmarshal(r.Questions, &questions) == nil && len(questions) > 0
}
