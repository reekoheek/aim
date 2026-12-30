package systemone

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

const validQuestions = `{"is_angry":{"type":"noul","instructions":"Is the customer angry?"}}`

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

func serveSystemOne(router *Router, body io.Reader) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	router.Handler(recorder, httptest.NewRequest(http.MethodPost, strategy.SystemOnePath, body))
	return recorder
}

func TestHandlerRejectsInvalidRequest(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantParam   string
		wantMessage string
	}{
		{
			name:        "model missing from request",
			body:        `{"questions":` + validQuestions + `}`,
			wantParam:   modelParam,
			wantMessage: "model is required",
		},
		{
			name:        "questions missing",
			body:        `{"model":"served","state":"hi"}`,
			wantParam:   questionsParam,
			wantMessage: "questions must be a non-empty object",
		},
		{
			name:        "questions null",
			body:        `{"model":"served","questions":null}`,
			wantParam:   questionsParam,
			wantMessage: "questions must be a non-empty object",
		},
		{
			name:        "questions empty object",
			body:        `{"model":"served","questions":{}}`,
			wantParam:   questionsParam,
			wantMessage: "questions must be a non-empty object",
		},
		{
			name:        "questions array",
			body:        `{"model":"served","questions":[` + validQuestions + `]}`,
			wantParam:   questionsParam,
			wantMessage: "questions must be a non-empty object",
		},
		{
			name:        "questions string",
			body:        `{"model":"served","questions":"is_angry"}`,
			wantParam:   questionsParam,
			wantMessage: "questions must be a non-empty object",
		},
		{
			name:        "model the resolver rejects",
			body:        `{"model":"other","questions":` + validQuestions + `}`,
			wantParam:   modelParam,
			wantMessage: `model "other" cannot be served`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolver := &fakeResolver{}
			recorder := serveSystemOne(New(resolver, testLogger), strings.NewReader(tt.body))

			if tt.wantParam == questionsParam && resolver.selector != "" {
				t.Errorf("resolved model %q before the questions were checked", resolver.selector)
			}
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
			if got.Error.Message != tt.wantMessage || got.Error.Type != strategy.ErrorTypeInvalidRequest {
				t.Errorf("error %q of type %q, want %q of type %q", got.Error.Message, got.Error.Type, tt.wantMessage, strategy.ErrorTypeInvalidRequest)
			}
			if got.Error.Param == nil || *got.Error.Param != tt.wantParam {
				t.Errorf("param %v, want %q", got.Error.Param, tt.wantParam)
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
			recorder := serveSystemOne(New(&fakeResolver{}, testLogger), tt.body)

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
	resolver := &fakeResolver{}
	body := `{ "model": "served", "stream": true, "questions": ` + validQuestions + ` }`
	req := httptest.NewRequest(http.MethodPost, strategy.SystemOnePath+"?beta=true", strings.NewReader(body))
	req.Header.Set("X-Session-Affinity", "session")
	recorder := httptest.NewRecorder()

	New(resolver, testLogger).Handler(recorder, req)

	if recorder.Code != http.StatusAccepted || len(resolver.requests) != 1 {
		t.Fatalf("status %d after %d requests, want %d after 1", recorder.Code, len(resolver.requests), http.StatusAccepted)
	}
	if resolver.path != strategy.SystemOnePath {
		t.Errorf("path %q, want %q", resolver.path, strategy.SystemOnePath)
	}
	want := &strategy.Request{Body: []byte(body), Headers: req.Header, Query: "beta=true", Errors: strategy.OpenAIErrors{}}
	if got := resolver.requests[0]; !reflect.DeepEqual(got, want) {
		t.Errorf("request %+v, want %+v", got, want)
	}
}
