package chatcompletion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/strategy"
)

const servedModel = "served"

var testLogger = logger.New("ERROR")

var errUnreadableBody = errors.New("connection reset")

type unreadableBody struct{}

func (unreadableBody) Read(p []byte) (int, error) {
	return 0, errUnreadableBody
}

type fakeResolver struct {
	selector string
	path     string
	requests []*strategy.Request
}

func (r *fakeResolver) Strategy(selector string, path string) (strategy.Strategy, error) {
	r.selector, r.path = selector, path
	if selector != servedModel {
		return nil, fmt.Errorf("model %q cannot be served", selector)
	}
	return strategy.Func(func(ctx context.Context, w http.ResponseWriter, req *strategy.Request) {
		r.requests = append(r.requests, req)
		w.WriteHeader(http.StatusAccepted)
	}), nil
}

func serveCompletion(router *Router, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	router.Handler(recorder, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)))
	return recorder
}

func TestHandlerRejectsUnresolvableModel(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantMessage string
	}{
		{
			name:        "model missing from request",
			body:        `{}`,
			wantMessage: "model is required",
		},
		{
			name:        "model the resolver rejects",
			body:        `{"model":"other"}`,
			wantMessage: `model "other" cannot be served`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := serveCompletion(New(&fakeResolver{}, testLogger), tt.body)

			if recorder.Code != http.StatusBadRequest {
				t.Errorf("status %d, want %d", recorder.Code, http.StatusBadRequest)
			}
			if got := recorder.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("content type %q, want %q", got, "application/json")
			}
			var got struct {
				Error struct {
					Message string  `json:"message"`
					Type    string  `json:"type"`
					Param   *string `json:"param"`
				} `json:"error"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
				t.Fatalf("body %s is not JSON: %v", recorder.Body, err)
			}
			if got.Error.Message != tt.wantMessage {
				t.Errorf("message %q, want %q", got.Error.Message, tt.wantMessage)
			}
			if got.Error.Param == nil || *got.Error.Param != modelParam {
				t.Errorf("param %v, want %q", got.Error.Param, modelParam)
			}
		})
	}
}

func TestHandlerWritesBodyErrorsAsJSON(t *testing.T) {
	tests := []struct {
		name        string
		body        io.Reader
		wantMessage string
	}{
		{name: "unreadable body", body: unreadableBody{}, wantMessage: "failed to read request body"},
		{name: "malformed JSON", body: strings.NewReader(`{"model":`), wantMessage: "invalid JSON"},
		{name: "JSON array", body: strings.NewReader(`[{"model":"m"}]`), wantMessage: "invalid JSON"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			New(&fakeResolver{}, testLogger).Handler(recorder, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", tt.body))

			if recorder.Code != http.StatusBadRequest {
				t.Errorf("status %d, want %d", recorder.Code, http.StatusBadRequest)
			}
			if got := recorder.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("content type %q, want %q", got, "application/json")
			}
			var got struct {
				Error struct {
					Message string `json:"message"`
					Type    string `json:"type"`
				} `json:"error"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
				t.Fatalf("body %s is not JSON: %v", recorder.Body, err)
			}
			if got.Error.Message != tt.wantMessage || got.Error.Type != strategy.ErrorTypeInvalidRequest {
				t.Errorf("error %q of type %q, want %q of type %q", got.Error.Message, got.Error.Type, tt.wantMessage, strategy.ErrorTypeInvalidRequest)
			}
		})
	}
}

func TestHandlerPassesRequestToStrategy(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantStream bool
	}{
		{name: "plain", body: `{ "model": "served", "seed": 9007199254740993 }`},
		{name: "stream", body: `{"model":"served","stream":true}`, wantStream: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolver := &fakeResolver{}
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions?beta=true", strings.NewReader(tt.body))
			req.Header["Anthropic-Beta"] = []string{"first", "second"}
			recorder := httptest.NewRecorder()

			New(resolver, testLogger).Handler(recorder, req)

			if recorder.Code != http.StatusAccepted || len(resolver.requests) != 1 {
				t.Fatalf("status %d after %d requests, want %d after 1", recorder.Code, len(resolver.requests), http.StatusAccepted)
			}
			if resolver.path != strategy.ChatCompletionsPath {
				t.Errorf("path %q, want %q", resolver.path, strategy.ChatCompletionsPath)
			}
			want := &strategy.Request{Stream: tt.wantStream, Body: []byte(tt.body), Headers: req.Header, Query: "beta=true", Errors: strategy.OpenAIErrors{}}
			if got := resolver.requests[0]; !reflect.DeepEqual(got, want) {
				t.Errorf("request %+v, want %+v", got, want)
			}
		})
	}
}
