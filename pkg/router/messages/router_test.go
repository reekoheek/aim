package messages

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

type endpoint struct {
	name    string
	path    string
	handler func(r *Router) http.HandlerFunc
}

var endpoints = []endpoint{
	{name: "messages", path: strategy.MessagesPath, handler: func(r *Router) http.HandlerFunc { return r.Handler }},
	{name: "count tokens", path: strategy.CountTokensPath, handler: func(r *Router) http.HandlerFunc { return r.CountTokensHandler }},
}

type anthropicError struct {
	Type  string `json:"type"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeAnthropicError(t *testing.T, recorder *httptest.ResponseRecorder) anthropicError {
	t.Helper()
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("content type %q, want %q", got, "application/json")
	}
	var got anthropicError
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %s is not JSON: %v", recorder.Body, err)
	}
	if got.Type != "error" {
		t.Errorf("envelope type %q, want %q", got.Type, "error")
	}
	return got
}

func TestHandlerRejectsInvalidRequest(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantMessage string
	}{
		{name: "model missing from request", body: `{"max_tokens":16}`, wantMessage: "model is required"},
		{name: "model the resolver rejects", body: `{"model":"other"}`, wantMessage: `model "other" cannot be served`},
		{name: "unreadable body", wantMessage: "failed to read request body"},
		{name: "malformed JSON", body: `{"model":`, wantMessage: "invalid JSON"},
		{name: "JSON array", body: `[{"model":"served"}]`, wantMessage: "invalid JSON"},
	}

	for _, e := range endpoints {
		for _, tt := range tests {
			t.Run(e.name+"/"+tt.name, func(t *testing.T) {
				var body io.Reader = strings.NewReader(tt.body)
				if tt.body == "" {
					body = unreadableBody{}
				}
				recorder := httptest.NewRecorder()
				e.handler(New(&fakeResolver{}, testLogger))(recorder, httptest.NewRequest(http.MethodPost, e.path, body))

				if recorder.Code != http.StatusBadRequest {
					t.Errorf("status %d, want %d", recorder.Code, http.StatusBadRequest)
				}
				got := decodeAnthropicError(t, recorder)
				if got.Error.Message != tt.wantMessage || got.Error.Type != strategy.ErrorTypeInvalidRequest {
					t.Errorf("error %q of type %q, want %q of type %q", got.Error.Message, got.Error.Type, tt.wantMessage, strategy.ErrorTypeInvalidRequest)
				}
			})
		}
	}
}

func TestHandlerPassesRequestToStrategy(t *testing.T) {
	for _, e := range endpoints {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s stream %v", e.name, stream), func(t *testing.T) {
				resolver := &fakeResolver{}
				body := fmt.Sprintf(`{ "model": "served", "stream": %v }`, stream)
				req := httptest.NewRequest(http.MethodPost, e.path+"?beta=true", strings.NewReader(body))
				req.Header.Set("Anthropic-Version", "2023-06-01")
				recorder := httptest.NewRecorder()

				e.handler(New(resolver, testLogger))(recorder, req)

				if recorder.Code != http.StatusAccepted || len(resolver.requests) != 1 {
					t.Fatalf("status %d after %d requests, want %d after 1", recorder.Code, len(resolver.requests), http.StatusAccepted)
				}
				if resolver.path != e.path {
					t.Errorf("path %q, want %q", resolver.path, e.path)
				}
				want := &strategy.Request{Stream: stream, Body: []byte(body), Headers: req.Header, Query: "beta=true", Errors: strategy.AnthropicErrors{}}
				if got := resolver.requests[0]; !reflect.DeepEqual(got, want) {
					t.Errorf("request %+v, want %+v", got, want)
				}
			})
		}
	}
}
