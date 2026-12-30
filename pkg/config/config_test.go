package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const exampleConfig = `
aim: { host: 0.0.0.0, port: 8080, idle_timeout: 300, cors_origins: ['*'] }
middlewares:
  llama-slot-cache: { path: /var/cache/aim/slots, expiration: 1h, max_files: 8 }
templates:
  llama: [--host, "{host}", --port, "{port}", -ngl, 999]
  spec-mtp: [--spec-type, draft-mtp, --spec-draft-n-max, 3]
providers:
  local-big: { type: local }
  local-small: { type: local, idle_timeout: 0 }
  openai: { type: openai, api_key: sk-xxx }
models:
  qwen4-35b:
    type: [chat-completion, anthropic]
    provider: local-big
    bin: llama-server
    middlewares: [llama-slot-cache]
    template: [llama, spec-mtp]
    args: [-hf, org/repo, -np, 2, -c, 256000]
  flux-schnell:
    type: image
    provider: local-big
    bin: sd-server
    health_path: /v1/models
    args: [--listen-ip, "{host}", --listen-port, "{port}", --diffusion-model, /models/flux.gguf]
  loom-glimmer:
    type: chat-completion
    provider: local-big
    model: muse-glimmer-1.5
    bin: loom-serve
    port: 8090
    start_timeout: 120
    args: [--model=/path/glimmer.json, "--listen={host}:{port}"]
  openai/gpt-4: { type: chat-completion, provider: openai, model: gpt-4 }
`

func loadText(t *testing.T, text string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".aim.yaml")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func expectLoadError(t *testing.T, text string, wants ...string) {
	t.Helper()
	_, err := loadText(t, text)
	if err == nil {
		t.Fatalf("config accepted, want error containing %q", wants)
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q, want containing %q", err, want)
		}
	}
}

func localModel(settings string) string {
	return "providers: { gpu: { type: local } }\nmodels:\n  m:\n    provider: gpu\n    " + strings.ReplaceAll(settings, "\n", "\n    ") + "\n"
}

func TestLoadExample(t *testing.T) {
	want := &Config{
		Aim:            Aim{Host: "0.0.0.0", Port: 8080, IdleTimeout: 5 * time.Minute, CORSOrigins: []string{"*"}},
		LlamaSlotCache: LlamaSlotCache{Path: "/var/cache/aim/slots", Expiration: time.Hour, MaxFiles: 8},
		Providers: map[string]Provider{
			"local-big":   {Type: ProviderTypeLocal, IdleTimeout: 5 * time.Minute},
			"local-small": {Type: ProviderTypeLocal},
			"openai":      {Type: ProviderTypeOpenAI, BaseURL: "https://api.openai.com/v1", APIKey: "sk-xxx"},
		},
		Models: map[string]Model{
			"qwen4-35b": {
				Types:    []string{ModelTypeChatCompletion, ModelTypeAnthropic},
				Provider: "local-big",
				Bin:      "llama-server",
				Args: []string{
					"--host", "{host}", "--port", "{port}", "-ngl", "999",
					"--spec-type", "draft-mtp", "--spec-draft-n-max", "3",
					"-hf", "org/repo", "-np", "2", "-c", "256000",
				},
				Port:          48008,
				HealthPath:    "/health",
				StartTimeout:  30 * time.Second,
				Middlewares:   []string{MiddlewareLlamaSlotCache},
				ParallelSlots: 2,
			},
			"flux-schnell": {
				Types:        []string{ModelTypeImage},
				Provider:     "local-big",
				Bin:          "sd-server",
				Args:         []string{"--listen-ip", "{host}", "--listen-port", "{port}", "--diffusion-model", "/models/flux.gguf"},
				Port:         16411,
				HealthPath:   "/v1/models",
				StartTimeout: 30 * time.Second,
			},
			"loom-glimmer": {
				Types:        []string{ModelTypeChatCompletion},
				Provider:     "local-big",
				Model:        "muse-glimmer-1.5",
				Bin:          "loom-serve",
				Args:         []string{"--model=/path/glimmer.json", "--listen={host}:{port}"},
				Port:         8090,
				HealthPath:   "/health",
				StartTimeout: 2 * time.Minute,
			},
			"openai/gpt-4": {Types: []string{ModelTypeChatCompletion}, Provider: "openai", Model: "gpt-4"},
		},
	}

	got, err := loadText(t, exampleConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestLoadDefaults(t *testing.T) {
	for _, text := range []string{"", "# nothing configured\n", "aim:\nmiddlewares:\nproviders:\nmodels:\n"} {
		t.Run(text, func(t *testing.T) {
			got, err := loadText(t, text)
			if err != nil {
				t.Fatal(err)
			}
			if want := (Aim{Host: "0.0.0.0", Port: 8080, IdleTimeout: 5 * time.Minute}); !reflect.DeepEqual(got.Aim, want) {
				t.Errorf("aim %+v, want %+v", got.Aim, want)
			}
			if got.LlamaSlotCache.Expiration != time.Hour || got.LlamaSlotCache.MaxFiles != 3 || !strings.HasSuffix(got.LlamaSlotCache.Path, filepath.Join("aim", "slots")) {
				t.Errorf("slot cache %+v, want the defaults", got.LlamaSlotCache)
			}
		})
	}
}

func TestLoadZeroMeansUnlimited(t *testing.T) {
	got, err := loadText(t, `
aim: { idle_timeout: 0 }
middlewares: { llama-slot-cache: { expiration: 0, max_files: 0 } }
providers: { inherits: { type: local }, overrides: { type: local, idle_timeout: 60 } }
models: { m: { type: image, provider: inherits, bin: sd, start_timeout: 0, args: ["{port}"] } }
`)
	if err != nil {
		t.Fatal(err)
	}
	if got.Aim.IdleTimeout != 0 || got.Providers["inherits"].IdleTimeout != 0 || got.Models["m"].StartTimeout != 0 {
		t.Errorf("aim %+v, providers %+v, models %+v, want no timeouts", got.Aim, got.Providers, got.Models)
	}
	if got.LlamaSlotCache.Expiration != 0 || got.LlamaSlotCache.MaxFiles != 0 {
		t.Errorf("slot cache %+v, want no limits", got.LlamaSlotCache)
	}
	if got.Providers["overrides"].IdleTimeout != time.Minute {
		t.Errorf("override %v, want %v", got.Providers["overrides"].IdleTimeout, time.Minute)
	}
}

func TestLoadRejectsInvalidSettings(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{"malformed yaml", "aim: [", "parse config"},
		{"unknown section", "ami: {}", "field ami not found"},
		{"unknown aim field", "aim: { prot: 1 }", "field prot not found"},
		{"unknown middleware settings", "middlewares: { other: {} }", "field other not found"},
		{"negative aim port", "aim: { port: -1 }", "aim: port must be between 1 and 65535"},
		{"negative idle timeout", "aim: { idle_timeout: -1 }", "aim: idle_timeout must be >= 0"},
		{"negative max files", "middlewares: { llama-slot-cache: { max_files: -1 } }", "max_files must be >= 0"},
		{"negative expiration", "middlewares: { llama-slot-cache: { expiration: -1h } }", "expiration must be >= 0"},
		{"empty provider type", "providers: { p: { type: } }", `provider "p": type is empty`},
		{"unknown provider type", "providers: { p: { type: azure } }", `unknown type "azure", use one of anthropic, google, llama.cpp, local, openai`},
		{"negative provider idle timeout", "providers: { p: { type: local, idle_timeout: -1 } }", "idle_timeout must be >= 0"},
		{"base_url on local", "providers: { p: { type: local, base_url: http://x/v1 } }", "base_url is not for type local"},
		{"api_key on local", "providers: { p: { type: local, api_key: k } }", "api_key is not for type local"},
		{"idle_timeout on external", "providers: { p: { type: openai, idle_timeout: 0 } }", "idle_timeout is only for type local"},
		{"llama.cpp without base_url", "providers: { p: { type: llama.cpp } }", "type llama.cpp needs a base_url"},
		{"base_url with trailing slash", "providers: { p: { type: openai, base_url: https://x/v1/ } }", "must not end with /"},
		{"base_url without scheme", "providers: { p: { type: openai, base_url: localhost:8080/v1 } }", "must be an http or https URL"},
		{"model without type", localModel("bin: x"), `model "m": type is empty`},
		{"model with empty type list", localModel("type: []"), `model "m": type is empty`},
		{"unknown model type", localModel("type: chat"), `unknown type "chat"`},
		{"duplicate model type", localModel("type: [image, image]"), `type "image" is listed twice`},
		{"model without provider", "models: { m: { type: image } }", "provider is empty"},
		{"missing provider", "models: { m: { type: image, provider: p } }", `provider "p" not found`},
		{"local without bin", localModel(`type: image` + "\n" + `args: ["{port}"]`), "bin is empty"},
		{"local without port placeholder", localModel("type: image\nbin: x\nargs: [--port, 80]"), `args need "{port}"`},
		{"health path without slash", localModel("type: image\nbin: x\nhealth_path: health\nargs: [\"{port}\"]"), "must start with /"},
		{"negative start timeout", localModel("type: image\nbin: x\nstart_timeout: -1\nargs: [\"{port}\"]"), "start_timeout must be >= 0"},
		{"model port out of range", localModel("type: image\nbin: x\nport: 70000\nargs: [\"{port}\"]"), "port must be between 1 and 65535"},
		{"model port zero", localModel("type: image\nbin: x\nport: 0\nargs: [\"{port}\"]"), "port must be between 1 and 65535"},
		{"missing template", localModel("type: image\nbin: x\ntemplate: t"), `template "t" not found`},
		{"duplicate template", localModel("type: image\nbin: x\ntemplate: [t, t]"), `template "t" is listed twice`},
		{"missing middleware", localModel("type: image\nbin: x\nmiddlewares: [cache]\nargs: [\"{port}\"]"), `middleware "cache" not found`},
		{"duplicate middleware", localModel("type: image\nbin: x\nmiddlewares: [a, a]\nargs: [\"{port}\"]"), `middleware "a" is listed twice`},
		{"empty middleware", localModel("type: image\nbin: x\nmiddlewares: [null]\nargs: [\"{port}\"]"), "list item is empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expectLoadError(t, tt.text, tt.want)
		})
	}
}

func TestLoadRejectsOldFormat(t *testing.T) {
	for _, text := range []string{
		"server: { port: 8080 }",
		"aim: { save_slot_path: /x }",
		"templates: { t: { -ngl: 999 } }",
		"providers: { p: { base_url: https://x } }",
		localModel("type: llama-server"),
		localModel("type: sd-server"),
		localModel("type: image\nflags: { -ngl: 999 }"),
		localModel("type: image\nslots: 2"),
		localModel("type: image\nctx: 4096"),
		localModel("type: image\nlane: cpu"),
		localModel("type: image\nstop_timeout: 1"),
		localModel("type: image\nurl: http://x"),
	} {
		t.Run(text, func(t *testing.T) {
			if _, err := loadText(t, text); err == nil {
				t.Error("old format accepted")
			}
		})
	}
}

func TestLoadModelTypesPerProvider(t *testing.T) {
	supported := map[string][]string{
		ProviderTypeLocal:     {ModelTypeChatCompletion, ModelTypeAnthropic, ModelTypeSystemOne, ModelTypeImage},
		ProviderTypeOpenAI:    {ModelTypeChatCompletion},
		ProviderTypeGoogle:    {ModelTypeChatCompletion},
		ProviderTypeAnthropic: {ModelTypeAnthropic},
		ProviderTypeLlamaCpp:  {ModelTypeChatCompletion, ModelTypeAnthropic, ModelTypeSystemOne},
	}
	for providerType, types := range supported {
		for _, modelType := range modelTypes {
			t.Run(providerType+" "+modelType, func(t *testing.T) {
				provider, model := "type: "+providerType, "type: "+modelType+", provider: p"
				if providerType == ProviderTypeLlamaCpp {
					provider += ", base_url: http://host/v1"
				}
				if providerType == ProviderTypeLocal {
					model += `, bin: x, args: ["{port}"]`
				}
				_, err := loadText(t, "providers: { p: { "+provider+" } }\nmodels: { m: { "+model+" } }")

				wantOK := strings.Contains(strings.Join(types, " "), modelType)
				if (err == nil) != wantOK {
					t.Errorf("error %v, want accepted %v", err, wantOK)
				}
				if err != nil && !strings.Contains(err.Error(), "does not support type "+modelType) {
					t.Errorf("error %q does not name the unsupported type", err)
				}
			})
		}
	}
}

func TestLoadRejectsLocalFieldsOnExternalProvider(t *testing.T) {
	for _, field := range []string{
		"bin: x", "args: [a]", "template: t", "middlewares: [llama-slot-cache]", "port: 1", "health_path: /x", "start_timeout: 0",
	} {
		t.Run(field, func(t *testing.T) {
			name, _, _ := strings.Cut(field, ":")
			expectLoadError(t,
				"providers: { p: { type: openai } }\nmodels: { m: { type: chat-completion, provider: p, "+field+" } }",
				`model "m": `+name+" is only for providers of type local")
		})
	}
}

func TestLoadDefaultBaseURLs(t *testing.T) {
	got, err := loadText(t, `
providers:
  openai: { type: openai }
  anthropic: { type: anthropic }
  google: { type: google }
  custom: { type: openai, base_url: http://host:1/api/v2 }
`)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"openai":    "https://api.openai.com/v1",
		"anthropic": "https://api.anthropic.com/v1",
		"google":    "https://generativelanguage.googleapis.com/v1beta/openai",
		"custom":    "http://host:1/api/v2",
	} {
		if got := got.Providers[name].BaseURL; got != want {
			t.Errorf("%s base_url %q, want %q", name, got, want)
		}
	}
}

func TestLoadPortConflicts(t *testing.T) {
	const body = `
aim: { port: 9000 }
providers: { gpu: { type: local }, cpu: { type: local } }
models:
  a: { type: image, provider: gpu, bin: x, args: ["{port}"], port: PORT_A }
  b: { type: image, provider: PROVIDER_B, bin: x, args: ["{port}"], port: PORT_B }
`
	tests := []struct {
		name      string
		portA     string
		providerB string
		portB     string
		want      string
	}{
		{name: "different ports", portA: "9001", providerB: "cpu", portB: "9002"},
		{name: "same provider may reuse a port", portA: "9001", providerB: "gpu", portB: "9001"},
		{name: "different providers", portA: "9001", providerB: "cpu", portB: "9001", want: `models "a" and "b" share port 9001`},
		{name: "automatic port", portA: "10098", providerB: "cpu", portB: "", want: `share port 10098`},
		{name: "port of aim", portA: "9000", providerB: "cpu", portB: "9001", want: "port 9000 is the port of aim itself"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text := strings.NewReplacer("PORT_A", tt.portA, "PROVIDER_B", tt.providerB, "PORT_B", tt.portB).Replace(body)
			if tt.want != "" {
				expectLoadError(t, text, tt.want)
				return
			}
			if _, err := loadText(t, text); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestTemplatedArgsDoNotLeakBetweenModels(t *testing.T) {
	got, err := loadText(t, `
templates: { base: ["{port}", a, b] }
providers: { gpu: { type: local } }
models:
  first: { type: image, provider: gpu, bin: x, template: base, args: [first] }
  second: { type: image, provider: gpu, bin: x, template: base, args: [second] }
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, selector := range []string{"first", "second"} {
		if want := []string{"{port}", "a", "b", selector}; !reflect.DeepEqual(got.Models[selector].Args, want) {
			t.Errorf("%s args %q, want %q", selector, got.Models[selector].Args, want)
		}
	}
}

func TestLoadCORSOrigins(t *testing.T) {
	tests := []struct {
		origin string
		valid  bool
	}{
		{"*", true},
		{"http://localhost:3000", true},
		{"https://example.com", true},
		{"http://localhost:3000/", false},
		{"https://example.com/app", false},
		{"localhost:3000", false},
		{"ftp://example.com", false},
		{"https://example.com?x=1", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.origin, func(t *testing.T) {
			text := `aim: { cors_origins: ["` + tt.origin + `"] }`
			if !tt.valid {
				expectLoadError(t, text, `aim: cors_origins entry "`+tt.origin+`"`)
				return
			}
			got, err := loadText(t, text)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Aim.CORSOrigins, []string{tt.origin}) {
				t.Errorf("origins %q, want %q", got.Aim.CORSOrigins, tt.origin)
			}
		})
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml")); err == nil || !strings.Contains(err.Error(), "read config") {
		t.Errorf("error %v, want a read error", err)
	}
}

func TestFindConfig(t *testing.T) {
	tests := []struct {
		name  string
		files []string
		want  string
	}{
		{name: "yaml", files: []string{".aim.yaml"}, want: ".aim.yaml"},
		{name: "yml", files: []string{".aim.yml"}, want: ".aim.yml"},
		{name: "yaml before yml", files: []string{".aim.yml", ".aim.yaml"}, want: ".aim.yaml"},
		{name: "missing"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, file := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, file), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := FindConfig(dir)
			if tt.want == "" {
				if err == nil {
					t.Errorf("found %q, want an error", got)
				}
				return
			}
			if err != nil || got != filepath.Join(dir, tt.want) {
				t.Errorf("got %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestUsesMiddleware(t *testing.T) {
	tests := []struct {
		name   string
		models map[string]Model
		want   bool
	}{
		{name: "no models"},
		{name: "unused", models: map[string]Model{"a": {}}},
		{name: "used by one model", models: map[string]Model{"a": {}, "b": {Middlewares: []string{MiddlewareLlamaSlotCache}}}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (&Config{Models: tt.models}).UsesMiddleware(MiddlewareLlamaSlotCache); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}
