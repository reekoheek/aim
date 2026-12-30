package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/config"
	"github.com/reekoheek/aim/pkg/lane"
	"github.com/reekoheek/aim/pkg/strategy"
)

const (
	fakeServerEnv            = "AIM_FAKE_PROVIDER_SERVER"
	fakeServerModeServe      = "serve"
	fakeServerOrphanInterval = 100 * time.Millisecond
	fakeListenFlag           = "--listen="
	fakeModelEnv             = "AIM_FAKE_PROVIDER_MODEL"
	waitTimeout              = 10 * time.Second
	pollInterval             = 10 * time.Millisecond
)

var allPaths = []string{
	strategy.ChatCompletionsPath,
	strategy.MessagesPath,
	strategy.CountTokensPath,
	strategy.SystemOnePath,
	strategy.ImageGenerationsPath,
	strategy.ImageEditsPath,
}

var testLogger = logger.New("ERROR")

type fakeReply struct {
	PID  int
	Args []string
	Path string
	Body string
	Env  string
}

func TestMain(m *testing.M) {
	if os.Getenv(fakeServerEnv) != fakeServerModeServe {
		os.Exit(m.Run())
	}
	go exitWhenOrphaned(os.Getppid())
	runFakeServer(os.Args[1:])
}

func exitWhenOrphaned(parent int) {
	for os.Getppid() == parent {
		time.Sleep(fakeServerOrphanInterval)
	}
	os.Exit(0)
}

func runFakeServer(args []string) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("POST /", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.NewEncoder(w).Encode(fakeReply{PID: os.Getpid(), Args: args, Path: r.URL.Path, Body: string(body), Env: os.Getenv(fakeModelEnv)})
	})
	for _, arg := range args {
		if address, ok := strings.CutPrefix(arg, fakeListenFlag); ok {
			http.ListenAndServe(address, mux)
		}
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

func fakeModel(t *testing.T, provider string, types ...string) config.Model {
	t.Helper()
	t.Setenv(fakeServerEnv, fakeServerModeServe)
	port := freePort(t)
	return config.Model{
		Types:        types,
		Provider:     provider,
		Bin:          os.Args[0],
		Args:         []string{fmt.Sprintf("%s127.0.0.1:%d", fakeListenFlag, port)},
		Port:         port,
		HealthPath:   "/health",
		StartTimeout: waitTimeout,
	}
}

func newTestSupervisor(t *testing.T) *lane.Supervisor {
	t.Helper()
	supervisor := lane.NewSupervisor(testLogger)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), waitTimeout)
		defer cancel()
		supervisor.Close(ctx)
	})
	return supervisor
}

func send(t *testing.T, resolver *Resolver, selector string, path string, session string) fakeReply {
	t.Helper()
	s, err := resolver.Strategy(selector, path)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	s.Handle(context.Background(), recorder, &strategy.Request{
		Body:    []byte(`{"model":"` + selector + `"}`),
		Headers: http.Header{"X-Session-Affinity": {session}},
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("%s %s: status %d: %s", selector, path, recorder.Code, recorder.Body)
	}
	var reply fakeReply
	if err := json.Unmarshal(recorder.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

func TestLocalModelServesEveryTypeFromOneProcess(t *testing.T) {
	model := fakeModel(t, "gpu", config.ModelTypeChatCompletion, config.ModelTypeAnthropic, config.ModelTypeSystemOne, config.ModelTypeImage)
	model.Model = "upstream"
	resolver := New(&config.Config{
		Providers: map[string]config.Provider{"gpu": {Type: config.ProviderTypeLocal}},
		Models:    map[string]config.Model{"m": model},
	}, newTestSupervisor(t), testLogger)

	first := send(t, resolver, "m", allPaths[0], "")
	for _, path := range allPaths {
		reply := send(t, resolver, "m", path, "")
		if reply.PID != first.PID || reply.Path != path {
			t.Errorf("%s answered by process %d on %s, want process %d", path, reply.PID, reply.Path, first.PID)
		}
		if renamed := reply.Body == `{"model":"upstream"}`; renamed == (path == strategy.ImageEditsPath) {
			t.Errorf("%s received body %s", path, reply.Body)
		}
	}
}

func TestLocalModelEnvironment(t *testing.T) {
	t.Setenv(fakeModelEnv, "inherited")
	first := fakeModel(t, "gpu", config.ModelTypeChatCompletion)
	first.Env = []string{fakeModelEnv + "=first"}
	second := fakeModel(t, "gpu", config.ModelTypeChatCompletion)
	resolver := New(&config.Config{
		Providers: map[string]config.Provider{"gpu": {Type: config.ProviderTypeLocal}},
		Models:    map[string]config.Model{"first": first, "second": second},
	}, newTestSupervisor(t), testLogger)

	for selector, want := range map[string]string{"first": "first", "second": "inherited"} {
		if got := send(t, resolver, selector, strategy.ChatCompletionsPath, "").Env; got != want {
			t.Errorf("%s received %q, want %q", selector, got, want)
		}
	}
}

func TestLocalProviderRunsOneModelAtATime(t *testing.T) {
	tests := []struct {
		name           string
		secondProvider string
		wantKept       bool
	}{
		{name: "same provider swaps", secondProvider: "gpu", wantKept: false},
		{name: "different providers run together", secondProvider: "cpu", wantKept: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resolver := New(&config.Config{
				Providers: map[string]config.Provider{"gpu": {Type: config.ProviderTypeLocal}, "cpu": {Type: config.ProviderTypeLocal}},
				Models: map[string]config.Model{
					"a": fakeModel(t, "gpu", config.ModelTypeChatCompletion),
					"b": fakeModel(t, tt.secondProvider, config.ModelTypeSystemOne),
				},
			}, newTestSupervisor(t), testLogger)

			first := send(t, resolver, "a", strategy.ChatCompletionsPath, "")
			send(t, resolver, "b", strategy.SystemOnePath, "")
			again := send(t, resolver, "a", strategy.ChatCompletionsPath, "")

			if kept := again.PID == first.PID; kept != tt.wantKept {
				t.Errorf("first model kept running %v, want %v", kept, tt.wantKept)
			}
		})
	}
}

func TestLocalProviderIdleTimeout(t *testing.T) {
	supervisor := newTestSupervisor(t)
	resolver := New(&config.Config{
		Providers: map[string]config.Provider{
			"short": {Type: config.ProviderTypeLocal, IdleTimeout: 50 * time.Millisecond},
			"never": {Type: config.ProviderTypeLocal},
		},
		Models: map[string]config.Model{
			"a": fakeModel(t, "never", config.ModelTypeChatCompletion),
			"b": fakeModel(t, "short", config.ModelTypeChatCompletion),
		},
	}, supervisor, testLogger)
	send(t, resolver, "a", strategy.ChatCompletionsPath, "")
	send(t, resolver, "b", strategy.ChatCompletionsPath, "")

	deadline := time.After(waitTimeout)
	for supervisor.Lane("short").Process() != nil {
		select {
		case <-deadline:
			t.Fatal("idle model still running")
		case <-time.After(pollInterval):
		}
	}
	if supervisor.Lane("never").Process() == nil {
		t.Error("model without idle timeout was stopped")
	}
}

func TestLocalModelWithSlotCache(t *testing.T) {
	model := fakeModel(t, "gpu", config.ModelTypeChatCompletion, config.ModelTypeSystemOne)
	model.Middlewares = []string{config.MiddlewareLlamaSlotCache}
	model.ParallelSlots = 2
	dir := t.TempDir()
	resolver := New(&config.Config{
		LlamaSlotCache: config.LlamaSlotCache{Path: dir, Expiration: time.Hour, MaxFiles: 3},
		Providers:      map[string]config.Provider{"gpu": {Type: config.ProviderTypeLocal}},
		Models:         map[string]config.Model{"m": model},
	}, newTestSupervisor(t), testLogger)

	for _, step := range []struct {
		path    string
		session string
		want    string
	}{
		{strategy.ChatCompletionsPath, "a", `{"cache_prompt":true,"id_slot":0,"model":"m"}`},
		{strategy.ChatCompletionsPath, "b", `{"cache_prompt":true,"id_slot":1,"model":"m"}`},
		{strategy.ChatCompletionsPath, "a", `{"cache_prompt":true,"id_slot":0,"model":"m"}`},
		{strategy.SystemOnePath, "c", `{"model":"m"}`},
	} {
		reply := send(t, resolver, "m", step.path, step.session)
		if reply.Body != step.want {
			t.Errorf("%s session %s: body %s, want %s", step.path, step.session, reply.Body, step.want)
		}
		if want := []string{"--slot-save-path", dir}; !slices.Equal(reply.Args[1:], want) {
			t.Errorf("args %q, want ending with %q", reply.Args, want)
		}
	}
}

func TestExternalProviders(t *testing.T) {
	tests := []struct {
		providerType string
		modelType    string
		paths        []string
		wantHeader   string
		wantKey      string
	}{
		{config.ProviderTypeOpenAI, config.ModelTypeChatCompletion, []string{"/chat/completions"}, "Authorization", "Bearer sk"},
		{config.ProviderTypeGoogle, config.ModelTypeChatCompletion, []string{"/chat/completions"}, "Authorization", "Bearer sk"},
		{config.ProviderTypeAnthropic, config.ModelTypeAnthropic, []string{"/messages", "/messages/count_tokens"}, "X-Api-Key", "sk"},
		{config.ProviderTypeLlamaCpp, config.ModelTypeChatCompletion, []string{"/chat/completions"}, "Authorization", "Bearer sk"},
		{config.ProviderTypeLlamaCpp, config.ModelTypeAnthropic, []string{"/messages", "/messages/count_tokens"}, "X-Api-Key", "sk"},
		{config.ProviderTypeLlamaCpp, config.ModelTypeSystemOne, []string{"/systemone"}, "Authorization", "Bearer sk"},
	}

	for _, tt := range tests {
		t.Run(tt.providerType+" "+tt.modelType, func(t *testing.T) {
			var key string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				key = r.Header.Get(tt.wantHeader)
				body, _ := io.ReadAll(r.Body)
				json.NewEncoder(w).Encode(fakeReply{Path: r.URL.Path, Body: string(body)})
			}))
			t.Cleanup(upstream.Close)
			resolver := New(&config.Config{
				Providers: map[string]config.Provider{"p": {Type: tt.providerType, BaseURL: upstream.URL + "/base", APIKey: "sk"}},
				Models:    map[string]config.Model{"m": {Types: []string{tt.modelType}, Provider: "p", Model: "upstream"}},
			}, newTestSupervisor(t), testLogger)

			for _, path := range tt.paths {
				reply := send(t, resolver, "m", "/v1"+path, "")
				if reply.Path != "/base"+path || reply.Body != `{"model":"upstream"}` || key != tt.wantKey {
					t.Errorf("upstream got %s %s with key %q, want /base%s with key %q", reply.Path, reply.Body, key, path, tt.wantKey)
				}
			}
			for _, path := range allPaths {
				if _, err := resolver.Strategy("m", path); (err == nil) != slices.Contains(tt.paths, strings.TrimPrefix(path, "/v1")) {
					t.Errorf("%s: error %v", path, err)
				}
			}
		})
	}
}

func TestStrategyErrors(t *testing.T) {
	resolver := New(&config.Config{
		Providers: map[string]config.Provider{"p": {Type: config.ProviderTypeLlamaCpp}},
		Models:    map[string]config.Model{"m": {Types: []string{config.ModelTypeChatCompletion, config.ModelTypeAnthropic}, Provider: "p"}},
	}, newTestSupervisor(t), testLogger)
	tests := []struct {
		selector string
		path     string
		want     string
	}{
		{"missing", strategy.ChatCompletionsPath, `model "missing" not found in config`},
		{"m", strategy.SystemOnePath, `model "m" does not serve /v1/systemone, use /v1/chat/completions, /v1/messages, /v1/messages/count_tokens`},
	}

	for _, tt := range tests {
		t.Run(tt.selector, func(t *testing.T) {
			if _, err := resolver.Strategy(tt.selector, tt.path); err == nil || err.Error() != tt.want {
				t.Errorf("error %v, want %q", err, tt.want)
			}
		})
	}
}
