package local

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/lane"
	"github.com/reekoheek/aim/pkg/middleware"
	"github.com/reekoheek/aim/pkg/strategy"
)

const (
	fakeServerEnv            = "AIM_FAKE_LOCAL_SERVER"
	fakeServerLogEnv         = "AIM_FAKE_LOCAL_SERVER_LOG"
	fakeServerModeServe      = "serve"
	fakeServerOrphanInterval = 100 * time.Millisecond
	fakeHealthPath           = "/ready"
	fakeListenFlag           = "--listen="
	fakeInterruptRecord      = "interrupt"
	testLane                 = "gpu"
	startWithin              = 10 * time.Second
	closeWithin              = 10 * time.Second
)

var testLogger = logger.New("ERROR")

func TestMain(m *testing.M) {
	if os.Getenv(fakeServerEnv) != fakeServerModeServe {
		os.Exit(m.Run())
	}
	go exitWhenOrphaned(os.Getppid())
	go exitOnInterrupt()
	runFakeServer(os.Args[1:])
}

func exitWhenOrphaned(parent int) {
	for os.Getppid() == parent {
		time.Sleep(fakeServerOrphanInterval)
	}
	os.Exit(0)
}

func exitOnInterrupt() {
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	<-interrupted
	recordReceived(fakeInterruptRecord)
	os.Exit(0)
}

func runFakeServer(args []string) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+fakeHealthPath, func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("POST /slots/{id}", func(w http.ResponseWriter, r *http.Request) {
		recordReceived(r.URL.Query().Get("action") + " " + r.PathValue("id"))
		fmt.Fprint(w, `{}`)
	})
	mux.HandleFunc("POST /", func(w http.ResponseWriter, r *http.Request) {
		recordReceived(r.URL.Path)
		w.Header().Set("Content-Type", r.Header.Get("Content-Type"))
		io.Copy(w, r.Body)
	})
	http.ListenAndServe(flagValue(args, fakeListenFlag), mux)
}

func flagValue(args []string, prefix string) string {
	for _, arg := range args {
		if value, ok := strings.CutPrefix(arg, prefix); ok {
			return value
		}
	}
	return ""
}

func recordReceived(record string) {
	log, err := os.OpenFile(os.Getenv(fakeServerLogEnv), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer log.Close()
	fmt.Fprintln(log, record)
}

func recordedByFake(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(os.Getenv(fakeServerLogEnv))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func expectRecorded(t *testing.T, want ...string) {
	t.Helper()
	if got := recordedByFake(t); !slices.Equal(got, want) {
		t.Errorf("server received %q, want %q", got, want)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func newFakeSpec(t *testing.T, selector string) Spec {
	t.Helper()
	t.Setenv(fakeServerEnv, fakeServerModeServe)
	t.Setenv(fakeServerLogEnv, filepath.Join(t.TempDir(), "received.log"))
	return Spec{
		Selector:     selector,
		Lane:         lane.Spec{Name: testLane},
		Bin:          os.Args[0],
		Args:         []string{fakeListenFlag + "{host}:{port}"},
		Port:         freePort(t),
		HealthPath:   fakeHealthPath,
		StartTimeout: startWithin,
	}
}

func closeSupervisor(supervisor *lane.Supervisor) {
	ctx, cancel := context.WithTimeout(context.Background(), closeWithin)
	defer cancel()
	supervisor.Close(ctx)
}

func newTestSupervisor(t *testing.T) *lane.Supervisor {
	t.Helper()
	supervisor := lane.NewSupervisor(testLogger)
	t.Cleanup(func() { closeSupervisor(supervisor) })
	return supervisor
}

type fakeMiddleware struct {
	name       string
	args       []string
	prepareErr error
	events     *[]string
}

func (m *fakeMiddleware) factory() middleware.Factory {
	return func() middleware.Middleware { return m }
}

func (m *fakeMiddleware) record(event string) {
	*m.events = append(*m.events, m.name+" "+event)
}

func (m *fakeMiddleware) Prepare() ([]string, error) {
	m.record("prepare")
	return m.args, m.prepareErr
}

func (m *fakeMiddleware) Started(url string, exited <-chan struct{}) {
	resp, err := http.Get(url + fakeHealthPath)
	if err != nil {
		m.record("started before ready")
		return
	}
	resp.Body.Close()
	m.record("started")
}

func (m *fakeMiddleware) Stopping(ctx context.Context) {
	m.record("stopping")
}

func (m *fakeMiddleware) Wrap(path string, next strategy.Strategy) strategy.Strategy {
	return strategy.Func(func(ctx context.Context, w http.ResponseWriter, req *strategy.Request) {
		var body struct {
			Model string `json:"model"`
		}
		json.Unmarshal(req.Body, &body)
		m.record("handle " + body.Model)
		next.Handle(ctx, w, req)
	})
}

func TestResolvedArgs(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{name: "standalone placeholders", args: []string{"--host", "{host}", "--port", "{port}"}, want: []string{"--host", "127.0.0.1", "--port", "8090"}},
		{name: "placeholders inside a value", args: []string{"--listen={host}:{port}"}, want: []string{"--listen=127.0.0.1:8090"}},
		{name: "everything else is literal", args: []string{"{model}", "{}", "~/m.gguf", "$HOME", `{"a":1}`}, want: []string{"{model}", "{}", "~/m.gguf", "$HOME", `{"a":1}`}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := slices.Clone(tt.args)
			if got := (Spec{Port: 8090, Args: tt.args}).resolvedArgs(); !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if !slices.Equal(tt.args, original) {
				t.Errorf("configured args changed to %q", tt.args)
			}
		})
	}
}

func TestMiddlewareLifecycle(t *testing.T) {
	var events []string
	first := &fakeMiddleware{name: "first", events: &events}
	second := &fakeMiddleware{name: "second", events: &events}
	spec := newFakeSpec(t, "m")
	spec.Model = "upstream"
	spec.Args = nil
	first.args = []string{"--first"}
	second.args = []string{fmt.Sprintf("%s127.0.0.1:%d", fakeListenFlag, spec.Port)}
	spec.Middlewares = []middleware.Factory{first.factory(), second.factory()}
	supervisor := newTestSupervisor(t)

	recorder := handle(NewStrategy(spec, strategy.ChatCompletionsPath, supervisor, testLogger), `{"model":"m"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body)
	}
	if got, want := recorder.Body.String(), `{"model":"upstream"}`; got != want {
		t.Errorf("upstream body %s, want %s", got, want)
	}
	closeSupervisor(supervisor)

	want := []string{
		"first prepare", "second prepare",
		"first started", "second started",
		"first handle m", "second handle m",
		"first stopping", "second stopping",
	}
	if !slices.Equal(events, want) {
		t.Errorf("events %q, want %q", events, want)
	}
}

func TestPrepareServerWrapsMiddlewareFailure(t *testing.T) {
	var events []string
	errPrepare := errors.New("fake prepare failure")
	broken := &fakeMiddleware{name: "broken", prepareErr: errPrepare, events: &events}

	_, err := prepareServer(Spec{Middlewares: []middleware.Factory{broken.factory()}}, testLogger)

	if !errors.Is(err, lane.ErrStartFailed) || !errors.Is(err, errPrepare) {
		t.Errorf("error %v, want %v wrapping %v", err, lane.ErrStartFailed, errPrepare)
	}
}
