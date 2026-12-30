package llamaslotcache

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/middleware"
	"github.com/reekoheek/aim/pkg/strategy"
)

var _ middleware.Middleware = (*Middleware)(nil)

type recordingStrategy struct {
	bodies []string
}

func (s *recordingStrategy) Handle(ctx context.Context, w http.ResponseWriter, req *strategy.Request) {
	s.bodies = append(s.bodies, string(req.Body))
}

func newStartedMiddleware(t *testing.T, exited <-chan struct{}) (*Middleware, *fakeSlotServer) {
	t.Helper()
	dir := t.TempDir()
	fake := &fakeSlotServer{dir: dir}
	httpServer := httptest.NewServer(fake)
	t.Cleanup(httpServer.Close)

	m := New("m", 1, Settings{Dir: dir, Expiration: time.Hour}, logger.New("ERROR"))
	if _, err := m.Prepare(); err != nil {
		t.Fatal(err)
	}
	m.Started(httpServer.URL, exited)
	return m, fake
}

func sessionRequest(body string) *strategy.Request {
	return &strategy.Request{Body: []byte(body), Headers: http.Header{"X-Session-Affinity": {"a"}}}
}

func TestPrepareCreatesDirAndPassesItToServer(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache", "slots")

	args, err := New("m", 1, Settings{Dir: dir}, logger.New("ERROR")).Prepare()
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"--slot-save-path", dir}; !slices.Equal(args, want) {
		t.Errorf("args %q, want %q", args, want)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Errorf("%q is not a directory: %v", dir, err)
	}
}

func TestPrepareRejectsUnusableDir(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := New("m", 1, Settings{Dir: filepath.Join(blocker, "slots")}, logger.New("ERROR")).Prepare(); err == nil {
		t.Error("Prepare accepted a directory below a regular file")
	}
}

func TestWrapPinsSlotOnlyForInferencePaths(t *testing.T) {
	const body = `{"model":"m"}`
	const pinnedBody = `{"cache_prompt":true,"id_slot":0,"model":"m"}`
	tests := []struct {
		path      string
		wantBody  string
		wantSaved bool
	}{
		{path: strategy.ChatCompletionsPath, wantBody: pinnedBody, wantSaved: true},
		{path: strategy.MessagesPath, wantBody: pinnedBody, wantSaved: true},
		{path: strategy.CountTokensPath, wantBody: body},
		{path: strategy.SystemOnePath, wantBody: body},
		{path: strategy.ImageEditsPath, wantBody: body},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			m, fake := newStartedMiddleware(t, runningProcess())
			next := &recordingStrategy{}
			req := sessionRequest(body)

			m.Wrap(tt.path, next).Handle(context.Background(), httptest.NewRecorder(), req)
			m.Stopping(context.Background())

			if !slices.Equal(next.bodies, []string{tt.wantBody}) {
				t.Errorf("upstream bodies %q, want %q", next.bodies, tt.wantBody)
			}
			if string(req.Body) != body {
				t.Errorf("client request body changed to %s", req.Body)
			}
			if saved := len(fake.recorded()) == 1; saved != tt.wantSaved {
				t.Errorf("slot actions %q, want saved %v", fake.recorded(), tt.wantSaved)
			}
		})
	}
}

func TestWrapRejectsRequestsThatCannotUseSlot(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		stopped    bool
		wantStatus int
	}{
		{name: "body is not a JSON object", body: `hello`, wantStatus: http.StatusBadRequest},
		{name: "server exited while waiting for a slot", body: `{}`, stopped: true, wantStatus: http.StatusServiceUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exited := make(chan struct{})
			m, _ := newStartedMiddleware(t, exited)
			if tt.stopped {
				m.Stopping(context.Background())
				close(exited)
			}
			next := &recordingStrategy{}
			recorder := httptest.NewRecorder()

			m.Wrap(strategy.ChatCompletionsPath, next).Handle(context.Background(), recorder, sessionRequest(tt.body))

			if recorder.Code != tt.wantStatus || !strings.Contains(recorder.Body.String(), `"error"`) {
				t.Errorf("status %d body %s, want %d with an error", recorder.Code, recorder.Body, tt.wantStatus)
			}
			if next.bodies != nil {
				t.Errorf("forwarded %q although no slot was available", next.bodies)
			}
		})
	}
}

func TestMiddlewareBeforeStarted(t *testing.T) {
	m := New("m", 1, Settings{Dir: t.TempDir()}, logger.New("ERROR"))
	next := &recordingStrategy{}

	if got := m.Wrap(strategy.ChatCompletionsPath, next); got != strategy.Strategy(next) {
		t.Errorf("Wrap returned %v, want the next strategy", got)
	}
	m.Stopping(context.Background())
}
