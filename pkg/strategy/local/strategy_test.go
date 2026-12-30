package local

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/reekoheek/aim/pkg/lane"
	"github.com/reekoheek/aim/pkg/middleware"
	"github.com/reekoheek/aim/pkg/middleware/llamaslotcache"
	"github.com/reekoheek/aim/pkg/strategy"
)

func handle(s *Strategy, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	s.Handle(context.Background(), recorder, &strategy.Request{Body: []byte(body)})
	return recorder
}

func TestHandleStartsServerAndForwardsEveryEndpoint(t *testing.T) {
	const multipartType = "multipart/form-data; boundary=b1"
	const multipartBody = "--b1\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\nm\r\n--b1--\r\n"
	const spacedBody = `{ "model": "m", "seed": 9007199254740993 }`
	tests := []struct {
		name        string
		path        string
		model       string
		contentType string
		body        string
		want        string
	}{
		{name: "chat without upstream model keeps the body", path: strategy.ChatCompletionsPath, body: spacedBody, want: spacedBody},
		{name: "chat with upstream model", path: strategy.ChatCompletionsPath, model: "upstream", body: spacedBody, want: `{"model":"upstream","seed":9007199254740993}`},
		{name: "messages", path: strategy.MessagesPath, body: spacedBody, want: spacedBody},
		{name: "count tokens", path: strategy.CountTokensPath, body: spacedBody, want: spacedBody},
		{name: "systemone", path: strategy.SystemOnePath, body: spacedBody, want: spacedBody},
		{name: "image generations", path: strategy.ImageGenerationsPath, model: "upstream", body: `{"model":"m"}`, want: `{"model":"upstream"}`},
		{name: "image edits keep the multipart body", path: strategy.ImageEditsPath, model: "upstream", contentType: multipartType, body: multipartBody, want: multipartBody},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := newFakeSpec(t, "m")
			spec.Model = tt.model
			req := &strategy.Request{Body: []byte(tt.body), ContentType: tt.contentType}
			recorder := httptest.NewRecorder()

			NewStrategy(spec, tt.path, newTestSupervisor(t), testLogger).Handle(context.Background(), recorder, req)

			if recorder.Code != http.StatusOK {
				t.Fatalf("status %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body)
			}
			if got := recorder.Body.String(); got != tt.want {
				t.Errorf("upstream body %q, want %q", got, tt.want)
			}
			if got := recorder.Header().Get("Content-Type"); tt.contentType != "" && got != tt.contentType {
				t.Errorf("upstream content type %q, want %q", got, tt.contentType)
			}
			expectRecorded(t, tt.path)
		})
	}
}

func TestHandleRejectsInvalidBodyBeforeStartingServer(t *testing.T) {
	for _, body := range []string{`{"model":"m"`, `hello`, `[]`, `null`, ``} {
		t.Run(body, func(t *testing.T) {
			supervisor := newTestSupervisor(t)

			recorder := handle(NewStrategy(newFakeSpec(t, "m"), strategy.ChatCompletionsPath, supervisor, testLogger), body)

			if recorder.Code != http.StatusBadRequest {
				t.Errorf("status %d, want %d", recorder.Code, http.StatusBadRequest)
			}
			if supervisor.Lane(testLane) != nil {
				t.Error("started a server for a rejected body")
			}
		})
	}
}

func TestHandleReportsStartFailure(t *testing.T) {
	var events []string
	broken := &fakeMiddleware{name: "broken", prepareErr: errors.New("fake prepare failure"), events: &events}
	tests := []struct {
		name             string
		breakSpec        func(spec *Spec)
		wantMessage      string
		wantRunningAlive bool
	}{
		{
			name:        "missing binary",
			breakSpec:   func(spec *Spec) { spec.Bin = filepath.Join("missing", "fake-server") },
			wantMessage: "fake-server binary",
		},
		{
			name:        "health path never answers ok",
			breakSpec:   func(spec *Spec) { spec.HealthPath, spec.StartTimeout = "/v1/other", 600*time.Millisecond },
			wantMessage: "did not become ready",
		},
		{
			name:             "middleware failure keeps the running model",
			breakSpec:        func(spec *Spec) { spec.Middlewares = []middleware.Factory{broken.factory()} },
			wantMessage:      "fake prepare failure",
			wantRunningAlive: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			supervisor := newTestSupervisor(t)
			running := NewStrategy(newFakeSpec(t, "running"), strategy.ChatCompletionsPath, supervisor, testLogger)
			if recorder := handle(running, `{}`); recorder.Code != http.StatusOK {
				t.Fatalf("status %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body)
			}
			process := supervisor.Lane(testLane).Process()
			spec := newFakeSpec(t, "broken")
			tt.breakSpec(&spec)

			recorder := handle(NewStrategy(spec, strategy.ChatCompletionsPath, supervisor, testLogger), `{}`)

			if recorder.Code != http.StatusServiceUnavailable {
				t.Errorf("status %d, want %d", recorder.Code, http.StatusServiceUnavailable)
			}
			if body := recorder.Body.String(); !strings.Contains(body, lane.ErrStartFailed.Error()) || !strings.Contains(body, tt.wantMessage) {
				t.Errorf("body %s, want containing %q", body, tt.wantMessage)
			}
			if alive := !process.Exited(); alive != tt.wantRunningAlive {
				t.Errorf("running model alive %v, want %v", alive, tt.wantRunningAlive)
			}
		})
	}
}

func TestHandleSwapsModelsOnSamePort(t *testing.T) {
	supervisor := newTestSupervisor(t)
	first := newFakeSpec(t, "a")
	second := first
	second.Selector, second.Model = "b", "upstream-b"

	for _, step := range []struct {
		spec Spec
		want string
	}{
		{spec: first, want: `{"model":"m"}`},
		{spec: second, want: `{"model":"upstream-b"}`},
		{spec: first, want: `{"model":"m"}`},
	} {
		recorder := handle(NewStrategy(step.spec, strategy.ChatCompletionsPath, supervisor, testLogger), `{"model":"m"}`)
		if got := recorder.Body.String(); recorder.Code != http.StatusOK || got != step.want {
			t.Fatalf("%s: status %d body %s, want %d %s", step.spec.Selector, recorder.Code, got, http.StatusOK, step.want)
		}
	}
	expectRecorded(t,
		strategy.ChatCompletionsPath, fakeInterruptRecord,
		strategy.ChatCompletionsPath, fakeInterruptRecord,
		strategy.ChatCompletionsPath,
	)
}

func TestSlotIsSavedBeforeProcessStops(t *testing.T) {
	spec := newFakeSpec(t, "m")
	settings := llamaslotcache.Settings{Dir: t.TempDir(), Expiration: time.Hour}
	spec.Middlewares = []middleware.Factory{func() middleware.Middleware {
		return llamaslotcache.New(spec.Selector, 1, settings, testLogger)
	}}
	supervisor := newTestSupervisor(t)

	recorder := handle(NewStrategy(spec, strategy.ChatCompletionsPath, supervisor, testLogger), `{"model":"m"}`)
	if got, want := recorder.Body.String(), `{"cache_prompt":true,"id_slot":0,"model":"m"}`; got != want {
		t.Errorf("upstream body %s, want %s", got, want)
	}
	closeSupervisor(supervisor)

	expectRecorded(t, strategy.ChatCompletionsPath, "save 0", fakeInterruptRecord)
}

func TestHandleWritesErrorsWithRequestErrorWriter(t *testing.T) {
	spec := newFakeSpec(t, "m")
	spec.Bin = filepath.Join("missing", "fake-server")
	recorder := httptest.NewRecorder()

	NewStrategy(spec, strategy.MessagesPath, newTestSupervisor(t), testLogger).Handle(context.Background(), recorder, &strategy.Request{Body: []byte(`{}`), Errors: strategy.AnthropicErrors{}})

	if want := `{"type":"error","error":{"type":"api_error"`; !strings.HasPrefix(recorder.Body.String(), want) {
		t.Errorf("body %s, want starting with %s", recorder.Body, want)
	}
}
