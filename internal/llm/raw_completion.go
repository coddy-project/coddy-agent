package llm

import (
	"context"
	"fmt"

	"github.com/openai/openai-go"
)

type RawCompleter interface {
	CompleteRaw(context.Context, string, []string) (*Response, error)
}

func AsRawCompleter(provider Provider) (RawCompleter, bool) {
	completer, ok := provider.(RawCompleter)
	return completer, ok
}

func (p *resilientProvider) CompleteRaw(ctx context.Context, prompt string, stop []string) (*Response, error) {
	completer, ok := AsRawCompleter(p.inner)
	if !ok {
		return nil, fmt.Errorf("provider does not support raw completion")
	}
	return p.callWithRetry(ctx, func(ctx context.Context, _ *attemptClock) (*Response, error) {
		return completer.CompleteRaw(ctx, prompt, stop)
	})
}

func (p *openAIProvider) CompleteRaw(ctx context.Context, prompt string, stop []string) (*Response, error) {
	params := openai.CompletionNewParams{
		Model:  openai.CompletionNewParamsModel(p.model),
		Prompt: openai.CompletionNewParamsPromptUnion{OfString: openai.String(prompt)},
	}
	if p.maxTokens > 0 {
		params.MaxTokens = openai.Int(int64(p.maxTokens))
	}
	if p.tempSet {
		params.Temperature = openai.Float(p.temp)
	}
	if len(stop) > 0 {
		params.Stop = openai.CompletionNewParamsStopUnion{OfStringArray: stop}
	}
	response, err := p.client.Completions.New(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("openai raw completion: %w", err)
	}
	out := &Response{UsageKnown: true}
	if len(response.Choices) > 0 {
		out.Content = response.Choices[0].Text
	}
	out.InputTokens = int(response.Usage.PromptTokens)
	out.OutputTokens = int(response.Usage.CompletionTokens)
	return out, nil
}
