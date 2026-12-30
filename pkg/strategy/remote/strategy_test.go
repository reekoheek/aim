package remote

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/strategy"
)

var testLogger = logger.New("ERROR")

type upstreamRequest struct {
	path    string
	query   string
	body    string
	headers http.Header
}

func newUpstream(t *testing.T) (string, <-chan upstreamRequest) {
	t.Helper()
	received := make(chan upstreamRequest, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- upstreamRequest{path: r.URL.Path, query: r.URL.RawQuery, body: string(body), headers: r.Header.Clone()}
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(upstream.Close)
	return upstream.URL, received
}

func TestHandleSendsProviderCredentials(t *testing.T) {
	clientHeaders := http.Header{
		"Authorization":            {"Bearer sk-client"},
		"X-Api-Key":                {"sk-client"},
		"Anthropic-Version":        {"2023-06-01"},
		"Anthropic-Beta":           {"first", "second"},
		"X-Claude-Code-Session-Id": {"cc"},
	}
	tests := []struct {
		name              string
		path              string
		apiKey            string
		wantPath          string
		wantAuthorization []string
		wantAPIKey        []string
	}{
		{name: "chat", path: strategy.ChatCompletionsPath, apiKey: "sk-p", wantPath: "/api/v2/chat/completions", wantAuthorization: []string{"Bearer sk-p"}},
		{name: "systemone", path: strategy.SystemOnePath, apiKey: "sk-p", wantPath: "/api/v2/systemone", wantAuthorization: []string{"Bearer sk-p"}},
		{name: "messages", path: strategy.MessagesPath, apiKey: "sk-p", wantPath: "/api/v2/messages", wantAPIKey: []string{"sk-p"}},
		{name: "count tokens", path: strategy.CountTokensPath, apiKey: "sk-p", wantPath: "/api/v2/messages/count_tokens", wantAPIKey: []string{"sk-p"}},
		{name: "chat without key", path: strategy.ChatCompletionsPath, wantPath: "/api/v2/chat/completions"},
		{name: "messages without key", path: strategy.MessagesPath, wantPath: "/api/v2/messages"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, received := newUpstream(t)
			req := &strategy.Request{Body: []byte(`{}`), Headers: clientHeaders.Clone(), Query: "beta=true"}
			recorder := httptest.NewRecorder()

			NewStrategy(Spec{BaseURL: url + "/api/v2", APIKey: tt.apiKey}, tt.path, testLogger).Handle(context.Background(), recorder, req)

			if recorder.Code != http.StatusAccepted {
				t.Fatalf("status %d, want %d: %s", recorder.Code, http.StatusAccepted, recorder.Body)
			}
			got := <-received
			if got.path != tt.wantPath || got.query != "beta=true" {
				t.Errorf("target %s?%s, want %s?beta=true", got.path, got.query, tt.wantPath)
			}
			for name, want := range map[string][]string{
				"Authorization":            tt.wantAuthorization,
				"X-Api-Key":                tt.wantAPIKey,
				"Anthropic-Version":        {"2023-06-01"},
				"Anthropic-Beta":           {"first", "second"},
				"X-Claude-Code-Session-Id": {"cc"},
			} {
				if values := got.headers.Values(name); !slices.Equal(values, want) {
					t.Errorf("%s %q, want %q", name, values, want)
				}
			}
			if !reflect.DeepEqual(req.Headers, clientHeaders) {
				t.Errorf("client headers changed to %v", req.Headers)
			}
		})
	}
}

func TestHandleWritesUpstreamModel(t *testing.T) {
	const body = `{ "model": "alias", "seed": 9007199254740993 }`
	tests := []struct {
		name  string
		model string
		want  string
	}{
		{name: "model is replaced", model: "upstream", want: `{"model":"upstream","seed":9007199254740993}`},
		{name: "body is kept without a model", want: body},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, received := newUpstream(t)

			NewStrategy(Spec{BaseURL: url, Model: tt.model}, strategy.ChatCompletionsPath, testLogger).Handle(context.Background(), httptest.NewRecorder(), &strategy.Request{Body: []byte(body)})

			if got := <-received; got.body != tt.want {
				t.Errorf("upstream body %s, want %s", got.body, tt.want)
			}
		})
	}
}

func TestHandleRejectsInvalidBody(t *testing.T) {
	const openAIError = `{"error":{"message":"request body must be a JSON object","type":"invalid_request_error","param":null,"code":null}}`
	const anthropicError = `{"type":"error","error":{"type":"invalid_request_error","message":"request body must be a JSON object"}}`
	tests := []struct {
		name   string
		model  string
		body   string
		errors strategy.ErrorWriter
		want   string
	}{
		{name: "not JSON", model: "upstream", body: "hello", want: openAIError},
		{name: "JSON null", body: "null", want: openAIError},
		{name: "Anthropic shape", model: "upstream", body: "[]", errors: strategy.AnthropicErrors{}, want: anthropicError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, received := newUpstream(t)
			recorder := httptest.NewRecorder()

			NewStrategy(Spec{BaseURL: url, Model: tt.model}, strategy.MessagesPath, testLogger).Handle(context.Background(), recorder, &strategy.Request{Body: []byte(tt.body), Errors: tt.errors})

			if recorder.Code != http.StatusBadRequest || recorder.Body.String() != tt.want {
				t.Errorf("status %d body %s, want %d %s", recorder.Code, recorder.Body, http.StatusBadRequest, tt.want)
			}
			if len(received) != 0 {
				t.Error("rejected body reached the upstream")
			}
		})
	}
}
