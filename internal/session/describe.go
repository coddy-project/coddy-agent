package session

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/prompts"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
)

// DescribeMaxTokens is the output cap of the naming call: a title is a short
// phrase and tags are one line, so neither route lets the model write an essay
// for a label.
//
// The cap is not the length of the answer a model is asked for. On an
// OpenAI-shaped provider max_tokens also pays for the reasoning tokens the
// backend hides, and a reasoning model spends a hundred or several hundred of
// them before it writes a word: at 96 a chat on such a model came back with
// finish_reason=length and an empty answer, so the title fell back to the
// first words of the message and the tags were lost. A reasoning model asks
// for 150 to 450 of them on a first message, so the cap keeps room for that
// and still bounds the answer itself - the prompt asks for one phrase and one
// line of tags, and a model that ignores it writes no essay either.
const DescribeMaxTokens = 512

// DescribeTokenLimit preserves a selected model's smaller output cap.
func DescribeTokenLimit(cfg *config.Config, model string) int {
	if entry := cfg.FindChatModel(model); entry != nil && entry.MaxTokens > 0 && entry.MaxTokens < DescribeMaxTokens {
		return entry.MaxTokens
	}
	return DescribeMaxTokens
}

// DescribeRequestedModel applies the first prompt's configured model overrides,
// with turn-only settings taking precedence over the session setting.
func DescribeRequestedModel(cfg *config.Config, model, text string) string {
	if line, err := ParseSettingsCommands(text); err == nil {
		if line.Session.Model != nil && cfg.FindChatModel(*line.Session.Model) != nil {
			model = *line.Session.Model
		}
		for _, change := range line.Turns {
			if change.Model != nil && cfg.FindChatModel(*change.Model) != nil {
				model = *change.Model
			}
		}
	}
	return strings.TrimSpace(model)
}

// DescribeFirstPrompt generates a title and tags with the selected model. It
// returns an error rather than sending the user's text to a different provider
// when the selected model cannot handle the request.
func DescribeFirstPrompt(ctx context.Context, cfg *config.Config, model, cwd, text string) (string, []string, error) {
	raw := strings.TrimSpace(text)
	text, ok := DescribePromptText(raw)
	if !ok || text == "" {
		return "", nil, nil
	}
	if cfg == nil {
		return "", nil, fmt.Errorf("config unavailable")
	}
	model = DescribeRequestedModel(cfg, model, raw)
	if cfg.ModelRunsACPAgent(model) {
		return "", nil, fmt.Errorf("model %q requires an agent session and cannot describe a prompt", model)
	}
	rm, err := cfg.ResolveLLM(model)
	if err != nil {
		return "", nil, err
	}
	provider, err := llm.NewProvider(describeProviderInput(cfg, rm, model))
	if err != nil {
		return "", nil, err
	}
	return CompletePromptDescription(ctx, cfg, provider, text, func() []skills.SkillSummary {
		if cwd == "" {
			return nil
		}
		loader := skills.NewLoader(cfg.Skills.SearchDirs())
		loaded, err := loader.LoadAll(cwd, cfg.Paths.Home, cfg.Skills.ManagedDir(cfg.Paths.Home))
		if err != nil {
			slog.DebugContext(ctx, "describe skill catalog", "cwd", cwd, "error", err)
		}
		return skills.ListSkills(loaded)
	})
}

func describeProviderInput(cfg *config.Config, rm *config.ResolvedLLM, model string) llm.ProviderInput {
	in := llm.ProviderInput{
		Name: rm.ProviderName, Type: rm.ProviderType, Model: rm.Model,
		Mode: rm.Mode, Region: rm.Region, KimiIdentity: rm.KimiIdentity, KimiMetadata: rm.KimiMetadata,
		Responses: rm.Responses,
		APIKey:    rm.APIKey, BaseURL: rm.BaseURL, UserAgent: rm.UserAgent, CacheTTL: rm.CacheTTL,
		ProxyURL: rm.ProxyURL,
		AuthPath: rm.AuthPath, NoCLILogin: rm.NoCLILogin,
		MaxTokens: DescribeTokenLimit(cfg, model), Temperature: rm.Temperature,
		DisableStream: !rm.Stream, Timeout: time.Duration(rm.TimeoutMS) * time.Millisecond,
	}
	if rm.Stream {
		in.StreamIdleTimeout = cfg.Agent.EffectiveLLMStreamIdleTimeout()
	}
	return llm.WithAgentResilience(in, cfg.Agent.EffectiveLLMRetryMax(), cfg.Agent.LLMRetryBaseMS, cfg.Agent.LLMMinIntervalMS)
}

// CompletePromptDescription uses a provider and a lazy workspace skill catalog
// supplied by the caller. Text should already have its settings commands removed.
func CompletePromptDescription(ctx context.Context, cfg *config.Config, provider llm.Provider, text string, catalog func() []skills.SkillSummary) (string, []string, error) {
	commands := describeInvokedCommands(cfg, text, catalog)
	words := describeFallbackWords(text, commands)
	resp, err := provider.Complete(ctx, []llm.Message{
		{Role: llm.RoleSystem, Content: prompts.WithIdentity(describeSystemPrompt(commands))},
		{Role: llm.RoleUser, Content: text},
	}, nil)
	if err != nil {
		return "", nil, err
	}
	phraseLines, tags := describeSplitTagsLine(resp.Content)
	short := describePickPhraseFromLLM(describeDropCommandEchoes(phraseLines, commands), words)
	return short, tags, nil
}
