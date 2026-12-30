package legacy

import (
	"fmt"
	"testing"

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

var allPaths = []string{
	strategy.ChatCompletionsPath,
	strategy.MessagesPath,
	strategy.CountTokensPath,
	strategy.SystemOnePath,
	strategy.ImageGenerationsPath,
	strategy.ImageEditsPath,
}

var testLogger = logger.New("ERROR")

func newTestResolver() *Resolver {
	cfg := &config.Config{
		Models: map[string]config.ModelEntry{
			"chat":    {Type: config.ModelTypeChatCompletion, Provider: "p", Model: "upstream-chat"},
			"decider": {Type: config.ModelTypeSystemOne, Provider: "p", Model: "upstream-decider"},
			"claude":  {Type: config.ModelTypeAnthropic, Provider: "p", Model: "upstream-claude"},
			"flux":    {Type: config.ModelTypeSDServer},
			"local":   {Type: config.ModelTypeLlamaServer},
			"orphan":  {Type: config.ModelTypeChatCompletion, Provider: "gone", Model: "upstream-chat"},
			"unknown": {Type: "provider"},
		},
		Providers: map[string]config.ProviderEntry{"p": {BaseURL: "http://127.0.0.1:1"}},
	}
	return NewResolver(cfg, lane.NewSupervisor(testLogger), testLogger)
}

func TestStrategyPerModelTypeAndPath(t *testing.T) {
	tests := []struct {
		selector  string
		served    map[string]strategy.Strategy
		wantError string
	}{
		{
			selector:  "chat",
			served:    map[string]strategy.Strategy{strategy.ChatCompletionsPath: &chatcompletion.Strategy{}},
			wantError: `model "chat" is type chat-completion, use /v1/chat/completions`,
		},
		{
			selector:  "decider",
			served:    map[string]strategy.Strategy{strategy.SystemOnePath: &systemone.Strategy{}},
			wantError: `model "decider" is type systemone, use /v1/systemone`,
		},
		{
			selector: "claude",
			served: map[string]strategy.Strategy{
				strategy.MessagesPath:    &anthropic.Strategy{},
				strategy.CountTokensPath: &anthropic.Strategy{},
			},
			wantError: `model "claude" is type anthropic, use /v1/messages`,
		},
		{
			selector: "flux",
			served: map[string]strategy.Strategy{
				strategy.ImageGenerationsPath: &sdserver.Strategy{},
				strategy.ImageEditsPath:       &sdserver.Strategy{},
			},
			wantError: `model "flux" is type sd-server, use /v1/images/generations`,
		},
		{
			selector: "local",
			served: map[string]strategy.Strategy{
				strategy.ChatCompletionsPath: &llamaserver.Strategy{},
				strategy.MessagesPath:        &llamaserver.Strategy{},
				strategy.CountTokensPath:     &llamaserver.SlotlessStrategy{},
				strategy.SystemOnePath:       &llamaserver.SlotlessStrategy{},
			},
			wantError: `model "local" is type llama-server, use /v1/chat/completions`,
		},
	}

	for _, tt := range tests {
		for _, path := range allPaths {
			t.Run(tt.selector+path, func(t *testing.T) {
				got, err := newTestResolver().Strategy(tt.selector, path)
				want, served := tt.served[path]
				if !served {
					if err == nil || err.Error() != tt.wantError {
						t.Errorf("error %v, want %q", err, tt.wantError)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if gotType, wantType := fmt.Sprintf("%T", got), fmt.Sprintf("%T", want); gotType != wantType {
					t.Errorf("strategy %s, want %s", gotType, wantType)
				}
			})
		}
	}
}

func TestStrategyRejectsUnresolvableModel(t *testing.T) {
	tests := []struct {
		selector string
		want     string
	}{
		{selector: "missing", want: `model "missing" not found in config`},
		{selector: "orphan", want: `provider "gone" not found in config`},
		{selector: "unknown", want: `model "unknown" has unsupported type "provider"`},
	}

	for _, tt := range tests {
		t.Run(tt.selector, func(t *testing.T) {
			if _, err := newTestResolver().Strategy(tt.selector, strategy.ChatCompletionsPath); err == nil || err.Error() != tt.want {
				t.Errorf("error %v, want %q", err, tt.want)
			}
		})
	}
}
