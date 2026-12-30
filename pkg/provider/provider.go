package provider

import (
	"fmt"
	"strings"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/config"
	"github.com/reekoheek/aim/pkg/lane"
	"github.com/reekoheek/aim/pkg/middleware"
	"github.com/reekoheek/aim/pkg/middleware/llamaslotcache"
	"github.com/reekoheek/aim/pkg/strategy"
	"github.com/reekoheek/aim/pkg/strategy/local"
	"github.com/reekoheek/aim/pkg/strategy/remote"
)

var pathsByModelType = map[string][]string{
	config.ModelTypeChatCompletion: {strategy.ChatCompletionsPath},
	config.ModelTypeAnthropic:      {strategy.MessagesPath, strategy.CountTokensPath},
	config.ModelTypeSystemOne:      {strategy.SystemOnePath},
	config.ModelTypeImage:          {strategy.ImageGenerationsPath, strategy.ImageEditsPath},
}

type servedModel struct {
	paths      []string
	strategies map[string]strategy.Strategy
}

type Resolver struct {
	models map[string]servedModel
}

func New(cfg *config.Config, supervisor *lane.Supervisor, l *logger.Logger) *Resolver {
	models := make(map[string]servedModel, len(cfg.Models))
	for selector, model := range cfg.Models {
		newStrategy := strategyFactory(cfg, selector, supervisor, l)
		served := servedModel{strategies: make(map[string]strategy.Strategy)}
		for _, modelType := range model.Types {
			for _, path := range pathsByModelType[modelType] {
				served.paths = append(served.paths, path)
				served.strategies[path] = newStrategy(path)
			}
		}
		models[selector] = served
	}
	return &Resolver{models: models}
}

func (r *Resolver) Strategy(selector string, path string) (strategy.Strategy, error) {
	model, ok := r.models[selector]
	if !ok {
		return nil, fmt.Errorf("model %q not found in config", selector)
	}
	s, ok := model.strategies[path]
	if !ok {
		return nil, fmt.Errorf("model %q does not serve %s, use %s", selector, path, strings.Join(model.paths, ", "))
	}
	return s, nil
}

func strategyFactory(cfg *config.Config, selector string, supervisor *lane.Supervisor, l *logger.Logger) func(path string) strategy.Strategy {
	model := cfg.Models[selector]
	provider := cfg.Providers[model.Provider]
	if provider.Type == config.ProviderTypeLocal {
		spec := localSpec(cfg, selector, l)
		return func(path string) strategy.Strategy {
			return local.NewStrategy(spec, path, supervisor, l)
		}
	}
	spec := remote.Spec{BaseURL: provider.BaseURL, APIKey: provider.APIKey, Model: model.Model}
	return func(path string) strategy.Strategy {
		return remote.NewStrategy(spec, path, l)
	}
}

func localSpec(cfg *config.Config, selector string, l *logger.Logger) local.Spec {
	model := cfg.Models[selector]
	return local.Spec{
		Selector:     selector,
		Lane:         lane.Spec{Name: model.Provider, IdleTimeout: cfg.Providers[model.Provider].IdleTimeout},
		Bin:          model.Bin,
		Args:         model.Args,
		Env:          model.Env,
		Port:         model.Port,
		HealthPath:   model.HealthPath,
		StartTimeout: model.StartTimeout,
		Model:        model.Model,
		Middlewares:  middlewareFactories(cfg, selector, l),
	}
}

func middlewareFactories(cfg *config.Config, selector string, l *logger.Logger) []middleware.Factory {
	model := cfg.Models[selector]
	var factories []middleware.Factory
	for _, name := range model.Middlewares {
		switch name {
		case config.MiddlewareLlamaSlotCache:
			factories = append(factories, func() middleware.Middleware {
				return llamaslotcache.New(selector, model.ParallelSlots, SlotCacheSettings(cfg), l)
			})
		}
	}
	return factories
}

func SlotCacheSettings(cfg *config.Config) llamaslotcache.Settings {
	return llamaslotcache.Settings{
		Dir:        cfg.LlamaSlotCache.Path,
		Expiration: cfg.LlamaSlotCache.Expiration,
		MaxFiles:   cfg.LlamaSlotCache.MaxFiles,
	}
}
