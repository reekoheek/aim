package legacy

import (
	"fmt"

	"github.com/reekoheek/aim/internal/logger"
	"github.com/reekoheek/aim/pkg/config"
	"github.com/reekoheek/aim/pkg/lane"
	"github.com/reekoheek/aim/pkg/strategy"
	"github.com/reekoheek/aim/pkg/strategy/anthropic"
	"github.com/reekoheek/aim/pkg/strategy/chatcompletion"
	"github.com/reekoheek/aim/pkg/strategy/llamaserver"
	"github.com/reekoheek/aim/pkg/strategy/sdserver"
	"github.com/reekoheek/aim/pkg/strategy/systemone"
)

var suggestedPaths = map[string]string{
	config.ModelTypeChatCompletion: strategy.ChatCompletionsPath,
	config.ModelTypeLlamaServer:    strategy.ChatCompletionsPath,
	config.ModelTypeSystemOne:      strategy.SystemOnePath,
	config.ModelTypeAnthropic:      strategy.MessagesPath,
	config.ModelTypeSDServer:       strategy.ImageGenerationsPath,
}

type Resolver struct {
	cfg        *config.Config
	supervisor *lane.Supervisor
	logger     *logger.Logger
}

func NewResolver(cfg *config.Config, supervisor *lane.Supervisor, l *logger.Logger) *Resolver {
	return &Resolver{cfg: cfg, supervisor: supervisor, logger: l}
}

func (r *Resolver) Strategy(selector string, path string) (strategy.Strategy, error) {
	entry, err := r.cfg.ResolveModel(selector)
	if err != nil {
		return nil, err
	}
	if s := r.strategyFor(selector, entry, path); s != nil {
		return s, nil
	}
	return nil, fmt.Errorf("model %q is type %s, use %s", selector, entry.Type, suggestedPaths[entry.Type])
}

func (r *Resolver) strategyFor(selector string, entry config.ModelEntry, path string) strategy.Strategy {
	switch entry.Type {
	case config.ModelTypeChatCompletion:
		if path == strategy.ChatCompletionsPath {
			return chatcompletion.NewStrategy(r.cfg, r.logger, entry.Provider, entry.Model)
		}
	case config.ModelTypeSystemOne:
		if path == strategy.SystemOnePath {
			return systemone.NewStrategy(r.cfg, r.logger, entry.Provider, entry.Model)
		}
	case config.ModelTypeAnthropic:
		if path == strategy.MessagesPath || path == strategy.CountTokensPath {
			return anthropic.NewStrategy(r.cfg, r.logger, entry.Provider, entry.Model, path)
		}
	case config.ModelTypeSDServer:
		if path == strategy.ImageGenerationsPath || path == strategy.ImageEditsPath {
			return sdserver.NewStrategy(r.cfg, r.logger, r.supervisor, selector, path)
		}
	case config.ModelTypeLlamaServer:
		return r.llamaServerStrategy(selector, path)
	}
	return nil
}

func (r *Resolver) llamaServerStrategy(selector string, path string) strategy.Strategy {
	switch path {
	case strategy.ChatCompletionsPath:
		return llamaserver.NewStrategy(r.cfg, r.logger, r.supervisor, selector)
	case strategy.MessagesPath:
		return llamaserver.NewMessagesStrategy(r.cfg, r.logger, r.supervisor, selector)
	case strategy.CountTokensPath:
		return llamaserver.NewCountTokensStrategy(r.cfg, r.logger, r.supervisor, selector)
	case strategy.SystemOnePath:
		return llamaserver.NewSystemOneStrategy(r.cfg, r.logger, r.supervisor, selector)
	default:
		return nil
	}
}
