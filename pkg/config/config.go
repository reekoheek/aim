package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	ModelTypeChatCompletion = "chat-completion"
	ModelTypeAnthropic      = "anthropic"
	ModelTypeSystemOne      = "systemone"
	ModelTypeImage          = "image"
)

const (
	ProviderTypeLocal     = "local"
	ProviderTypeOpenAI    = "openai"
	ProviderTypeAnthropic = "anthropic"
	ProviderTypeGoogle    = "google"
	ProviderTypeLlamaCpp  = "llama.cpp"
)

const MiddlewareLlamaSlotCache = "llama-slot-cache"

const (
	defaultHost           = "0.0.0.0"
	defaultPort           = 8080
	defaultIdleTimeout    = 5 * time.Minute
	defaultStartTimeout   = 30 * time.Second
	defaultHealthPath     = "/health"
	defaultSlotExpiration = time.Hour
	defaultSlotMaxFiles   = 3
	firstSelectorPort     = 10000
	selectorPortRange     = 55536
	maxPort               = 65535
	anyCORSOrigin         = "*"
)

var modelTypes = []string{ModelTypeChatCompletion, ModelTypeAnthropic, ModelTypeSystemOne, ModelTypeImage}

var modelTypesByProvider = map[string][]string{
	ProviderTypeLocal:     modelTypes,
	ProviderTypeOpenAI:    {ModelTypeChatCompletion},
	ProviderTypeGoogle:    {ModelTypeChatCompletion},
	ProviderTypeAnthropic: {ModelTypeAnthropic},
	ProviderTypeLlamaCpp:  {ModelTypeChatCompletion, ModelTypeAnthropic, ModelTypeSystemOne},
}

var defaultBaseURLs = map[string]string{
	ProviderTypeOpenAI:    "https://api.openai.com/v1",
	ProviderTypeAnthropic: "https://api.anthropic.com/v1",
	ProviderTypeGoogle:    "https://generativelanguage.googleapis.com/v1beta/openai",
}

type Config struct {
	Aim            Aim
	LlamaSlotCache LlamaSlotCache
	Providers      map[string]Provider
	Models         map[string]Model
}

type Aim struct {
	Host        string
	Port        int
	IdleTimeout time.Duration
	CORSOrigins []string
}

type LlamaSlotCache struct {
	Path       string
	Expiration time.Duration
	MaxFiles   int
}

type Provider struct {
	Type        string
	BaseURL     string
	APIKey      string
	IdleTimeout time.Duration
}

type Model struct {
	Types         []string
	Provider      string
	Model         string
	Bin           string
	Args          []string
	Env           []string
	Port          int
	HealthPath    string
	StartTimeout  time.Duration
	Middlewares   []string
	ParallelSlots int
}

func (c *Config) UsesMiddleware(name string) bool {
	for _, model := range c.Models {
		if slices.Contains(model.Middlewares, name) {
			return true
		}
	}
	return false
}

type document struct {
	Aim         aimDocument                 `yaml:"aim"`
	Middlewares middlewaresDocument         `yaml:"middlewares"`
	Templates   map[string]textList         `yaml:"templates"`
	Providers   map[string]providerDocument `yaml:"providers"`
	Models      map[string]modelDocument    `yaml:"models"`
}

type aimDocument struct {
	Host        string   `yaml:"host"`
	Port        *int     `yaml:"port"`
	IdleTimeout *int     `yaml:"idle_timeout"`
	CORSOrigins []string `yaml:"cors_origins"`
}

type middlewaresDocument struct {
	LlamaSlotCache llamaSlotCacheDocument `yaml:"llama-slot-cache"`
}

type llamaSlotCacheDocument struct {
	Path       string    `yaml:"path"`
	Expiration *duration `yaml:"expiration"`
	MaxFiles   *int      `yaml:"max_files"`
}

type providerDocument struct {
	Type        string `yaml:"type"`
	BaseURL     string `yaml:"base_url"`
	APIKey      string `yaml:"api_key"`
	IdleTimeout *int   `yaml:"idle_timeout"`
}

type modelDocument struct {
	Type         oneOrMany `yaml:"type"`
	Provider     string    `yaml:"provider"`
	Model        string    `yaml:"model"`
	Bin          string    `yaml:"bin"`
	Middlewares  textList  `yaml:"middlewares"`
	Template     oneOrMany `yaml:"template"`
	Args         textList  `yaml:"args"`
	Env          textMap   `yaml:"env"`
	Port         *int      `yaml:"port"`
	HealthPath   string    `yaml:"health_path"`
	StartTimeout *int      `yaml:"start_timeout"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}

	var doc document
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}

	cfg, err := doc.resolve()
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return cfg, nil
}

func (d document) resolve() (*Config, error) {
	aim, err := d.Aim.resolve()
	if err != nil {
		return nil, err
	}
	slotCache, err := d.Middlewares.LlamaSlotCache.resolve()
	if err != nil {
		return nil, err
	}
	cfg := &Config{
		Aim:            aim,
		LlamaSlotCache: slotCache,
		Providers:      make(map[string]Provider, len(d.Providers)),
		Models:         make(map[string]Model, len(d.Models)),
	}
	for _, name := range sortedKeys(d.Providers) {
		provider, err := d.Providers[name].resolve(aim.IdleTimeout)
		if err != nil {
			return nil, fmt.Errorf("provider %q: %w", name, err)
		}
		cfg.Providers[name] = provider
	}
	for _, selector := range sortedKeys(d.Models) {
		model, err := d.resolveModel(cfg, selector)
		if err != nil {
			return nil, fmt.Errorf("model %q: %w", selector, err)
		}
		cfg.Models[selector] = model
	}
	if err := cfg.rejectPortConflicts(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (a aimDocument) resolve() (Aim, error) {
	port, err := portOr("port", a.Port, defaultPort)
	if err != nil {
		return Aim{}, fmt.Errorf("aim: %w", err)
	}
	idleTimeout, err := secondsOr("idle_timeout", a.IdleTimeout, defaultIdleTimeout)
	if err != nil {
		return Aim{}, fmt.Errorf("aim: %w", err)
	}
	if err := validateCORSOrigins(a.CORSOrigins); err != nil {
		return Aim{}, fmt.Errorf("aim: %w", err)
	}
	return Aim{
		Host:        cmp.Or(a.Host, defaultHost),
		Port:        port,
		IdleTimeout: idleTimeout,
		CORSOrigins: a.CORSOrigins,
	}, nil
}

func (c llamaSlotCacheDocument) resolve() (LlamaSlotCache, error) {
	resolved := LlamaSlotCache{
		Path:       cmp.Or(c.Path, defaultSlotPath()),
		Expiration: defaultSlotExpiration,
		MaxFiles:   defaultSlotMaxFiles,
	}
	if c.Expiration != nil {
		resolved.Expiration = time.Duration(*c.Expiration)
	}
	if c.MaxFiles != nil {
		resolved.MaxFiles = *c.MaxFiles
	}
	if resolved.Expiration < 0 {
		return LlamaSlotCache{}, fmt.Errorf("middleware %q: expiration must be >= 0", MiddlewareLlamaSlotCache)
	}
	if resolved.MaxFiles < 0 {
		return LlamaSlotCache{}, fmt.Errorf("middleware %q: max_files must be >= 0", MiddlewareLlamaSlotCache)
	}
	return resolved, nil
}

func defaultSlotPath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "aim", "slots")
}

func (p providerDocument) resolve(defaultIdle time.Duration) (Provider, error) {
	if p.Type == "" {
		return Provider{}, errors.New("type is empty")
	}
	if _, ok := modelTypesByProvider[p.Type]; !ok {
		return Provider{}, fmt.Errorf("unknown type %q, use one of %s", p.Type, strings.Join(sortedKeys(modelTypesByProvider), ", "))
	}
	if p.Type == ProviderTypeLocal {
		return p.resolveLocal(defaultIdle)
	}
	return p.resolveExternal()
}

func (p providerDocument) resolveLocal(defaultIdle time.Duration) (Provider, error) {
	if p.BaseURL != "" {
		return Provider{}, fmt.Errorf("base_url is not for type %s", ProviderTypeLocal)
	}
	if p.APIKey != "" {
		return Provider{}, fmt.Errorf("api_key is not for type %s", ProviderTypeLocal)
	}
	idleTimeout, err := secondsOr("idle_timeout", p.IdleTimeout, defaultIdle)
	if err != nil {
		return Provider{}, err
	}
	return Provider{Type: p.Type, IdleTimeout: idleTimeout}, nil
}

func (p providerDocument) resolveExternal() (Provider, error) {
	if p.IdleTimeout != nil {
		return Provider{}, fmt.Errorf("idle_timeout is only for type %s", ProviderTypeLocal)
	}
	baseURL := cmp.Or(p.BaseURL, defaultBaseURLs[p.Type])
	if baseURL == "" {
		return Provider{}, fmt.Errorf("type %s needs a base_url such as http://192.168.1.2:8080/v1", p.Type)
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return Provider{}, fmt.Errorf("base_url %q must be an http or https URL", baseURL)
	}
	if strings.HasSuffix(baseURL, "/") {
		return Provider{}, fmt.Errorf("base_url %q must not end with /", baseURL)
	}
	return Provider{Type: p.Type, BaseURL: baseURL, APIKey: p.APIKey}, nil
}

func (d document) resolveModel(cfg *Config, selector string) (Model, error) {
	m := d.Models[selector]
	if err := validateModelTypes(m.Type); err != nil {
		return Model{}, err
	}
	if m.Provider == "" {
		return Model{}, errors.New("provider is empty")
	}
	provider, ok := cfg.Providers[m.Provider]
	if !ok {
		return Model{}, fmt.Errorf("provider %q not found", m.Provider)
	}
	for _, modelType := range m.Type {
		if supported := modelTypesByProvider[provider.Type]; !slices.Contains(supported, modelType) {
			return Model{}, fmt.Errorf("provider %q of type %s does not support type %s, only %s", m.Provider, provider.Type, modelType, strings.Join(supported, ", "))
		}
	}

	model := Model{Types: m.Type, Provider: m.Provider, Model: m.Model}
	if provider.Type != ProviderTypeLocal {
		return model, m.rejectLocalFields()
	}
	return d.resolveLocalModel(cfg, selector, model)
}

func validateModelTypes(types []string) error {
	if len(types) == 0 {
		return fmt.Errorf("type is empty, use one of %s", strings.Join(modelTypes, ", "))
	}
	for _, modelType := range types {
		if !slices.Contains(modelTypes, modelType) {
			return fmt.Errorf("unknown type %q, use one of %s", modelType, strings.Join(modelTypes, ", "))
		}
	}
	return rejectDuplicates("type", types)
}

func (m modelDocument) rejectLocalFields() error {
	for _, field := range []struct {
		name string
		used bool
	}{
		{"bin", m.Bin != ""},
		{"args", len(m.Args) > 0},
		{"env", len(m.Env) > 0},
		{"template", len(m.Template) > 0},
		{"middlewares", len(m.Middlewares) > 0},
		{"port", m.Port != nil},
		{"health_path", m.HealthPath != ""},
		{"start_timeout", m.StartTimeout != nil},
	} {
		if field.used {
			return fmt.Errorf("%s is only for providers of type %s", field.name, ProviderTypeLocal)
		}
	}
	return nil
}

func (d document) resolveLocalModel(cfg *Config, selector string, model Model) (Model, error) {
	m := d.Models[selector]
	if m.Bin == "" {
		return Model{}, errors.New("bin is empty")
	}
	port, err := portOr("port", m.Port, portFromSelector(selector))
	if err != nil {
		return Model{}, err
	}
	templated, err := d.templatedArgs(m)
	if err != nil {
		return Model{}, err
	}
	variables := serverVariables(port)
	env, err := variables.expandEnv(m.Env)
	if err != nil {
		return Model{}, err
	}
	args, err := variables.overriddenBy(env).expandArgs(templated)
	if err != nil {
		return Model{}, err
	}
	healthPath := cmp.Or(m.HealthPath, defaultHealthPath)
	if !strings.HasPrefix(healthPath, "/") {
		return Model{}, fmt.Errorf("health_path %q must start with /", healthPath)
	}
	startTimeout, err := secondsOr("start_timeout", m.StartTimeout, defaultStartTimeout)
	if err != nil {
		return Model{}, err
	}

	model.Bin = m.Bin
	model.Args = args
	model.Env = assignments(env)
	model.Port = port
	model.HealthPath = healthPath
	model.StartTimeout = startTimeout
	model.Middlewares = m.Middlewares
	return withMiddlewareSettings(model, cfg.LlamaSlotCache)
}

func withMiddlewareSettings(model Model, slotCache LlamaSlotCache) (Model, error) {
	if err := rejectDuplicates("middleware", model.Middlewares); err != nil {
		return Model{}, err
	}
	for _, name := range model.Middlewares {
		if name != MiddlewareLlamaSlotCache {
			return Model{}, fmt.Errorf("middleware %q not found, use %s", name, MiddlewareLlamaSlotCache)
		}
		slots, err := slotCacheParallelSlots(model, slotCache)
		if err != nil {
			return Model{}, fmt.Errorf("middleware %q: %w", name, err)
		}
		model.ParallelSlots = slots
	}
	return model, nil
}

func (d document) templatedArgs(m modelDocument) ([]string, error) {
	if err := rejectDuplicates("template", m.Template); err != nil {
		return nil, err
	}
	var args []string
	for _, name := range m.Template {
		template, ok := d.Templates[name]
		if !ok {
			return nil, fmt.Errorf("template %q not found", name)
		}
		args = append(args, template...)
	}
	return append(args, m.Args...), nil
}

func (c *Config) rejectPortConflicts() error {
	owners := make(map[int]string)
	for _, selector := range sortedKeys(c.Models) {
		model := c.Models[selector]
		if c.Providers[model.Provider].Type != ProviderTypeLocal {
			continue
		}
		if model.Port == c.Aim.Port {
			return fmt.Errorf("model %q: port %d is the port of aim itself, set another port", selector, model.Port)
		}
		owner, taken := owners[model.Port]
		if !taken {
			owners[model.Port] = selector
			continue
		}
		if ownerProvider := c.Models[owner].Provider; ownerProvider != model.Provider {
			return fmt.Errorf("models %q and %q share port %d but providers %q and %q run at the same time, set another port", owner, selector, model.Port, ownerProvider, model.Provider)
		}
	}
	return nil
}

func rejectDuplicates(field string, names []string) error {
	for i, name := range names {
		if slices.Contains(names[:i], name) {
			return fmt.Errorf("%s %q is listed twice", field, name)
		}
	}
	return nil
}

func secondsOr(field string, seconds *int, fallback time.Duration) (time.Duration, error) {
	if seconds == nil {
		return fallback, nil
	}
	if *seconds < 0 {
		return 0, fmt.Errorf("%s must be >= 0", field)
	}
	return time.Duration(*seconds) * time.Second, nil
}

func portOr(field string, port *int, fallback int) (int, error) {
	if port == nil {
		return fallback, nil
	}
	if *port < 1 || *port > maxPort {
		return 0, fmt.Errorf("%s must be between 1 and %d", field, maxPort)
	}
	return *port, nil
}

func sortedKeys[V any](entries map[string]V) []string {
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func validateCORSOrigins(origins []string) error {
	for _, origin := range origins {
		if origin == anyCORSOrigin {
			continue
		}
		parsed, err := url.Parse(origin)
		isOrigin := err == nil &&
			(parsed.Scheme == "http" || parsed.Scheme == "https") &&
			parsed.Host != "" &&
			parsed.User == nil &&
			parsed.Path == "" &&
			!parsed.ForceQuery && parsed.RawQuery == "" &&
			parsed.Fragment == ""
		if !isOrigin {
			return fmt.Errorf("cors_origins entry %q must be %q or scheme://host[:port] such as http://localhost:3000", origin, anyCORSOrigin)
		}
	}
	return nil
}

func portFromSelector(selector string) int {
	var hash uint32
	for _, b := range selector {
		hash = 31*hash + uint32(b)
	}
	return firstSelectorPort + int(hash%selectorPortRange)
}

func FindConfig(dir string) (string, error) {
	path := filepath.Join(dir, ".aim.yaml")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if _, err := os.Stat(filepath.Join(dir, ".aim.yml")); err == nil {
		return filepath.Join(dir, ".aim.yml"), nil
	}
	return "", fmt.Errorf("config file .aim.yaml not found in %s", dir)
}
