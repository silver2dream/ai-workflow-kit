package provider

import (
	"fmt"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
)

// FromConfig gives the providers of a project's configuration
// (providers.<name>), by their names. A provider of an API awkit does not
// speak is refused, naming its key: config.Validate refuses it first.
func FromConfig(cfg *config.Config) (map[string]Provider, error) {
	out := map[string]Provider{}
	for name, p := range cfg.Providers {
		if p.API != config.ProviderOpenAI {
			return nil, fmt.Errorf("providers.%s.api: %q is no API awkit speaks (it speaks %s)", name, p.API, config.ProviderOpenAI)
		}
		o := &OpenAI{ID: name, BaseURL: p.BaseURL, KeyEnv: p.KeyEnv, Model: p.Model}
		if pr := p.USDPerMillion; pr != nil {
			o.Prices = &Prices{Input: pr.Input, Output: pr.Output, Cached: pr.Cached}
		}
		out[name] = o
	}
	return out, nil
}

// Named is the provider a role names: "" and "claude" are the Claude CLI,
// "agy" the agy CLI, "codex" the Codex CLI; another is one of the
// configuration's providers.
func Named(cfg *config.Config, name string) (Provider, error) {
	switch name {
	case "", config.ClaudeProvider:
		return Claude{}, nil
	case config.AgyProvider:
		return Agy{}, nil
	case config.CodexProvider:
		return Codex{}, nil
	}
	all, err := FromConfig(cfg)
	if err != nil {
		return nil, err
	}
	p, ok := all[name]
	if !ok {
		return nil, fmt.Errorf("no provider %q: name one of providers in %s, claude for the Claude CLI, agy for the agy CLI, or codex for the Codex CLI", name, "the configuration")
	}
	return p, nil
}
