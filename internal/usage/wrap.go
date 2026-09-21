package usage

import (
	"context"
	"log/slog"
	"time"

	"github.com/k0ry/TeleLamaBot/internal/llm"
)

type generateClient struct {
	inner  llm.Client
	rec    *Store
	logger *slog.Logger
}

type chatClient struct {
	inner  llm.ChatClient
	rec    *Store
	logger *slog.Logger
}

func WrapGenerate(inner llm.Client, rec *Store, logger *slog.Logger) llm.Client {
	if rec == nil {
		return inner
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &generateClient{inner: inner, rec: rec, logger: logger}
}

func WrapChat(inner llm.ChatClient, rec *Store, logger *slog.Logger) llm.ChatClient {
	if rec == nil {
		return inner
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &chatClient{inner: inner, rec: rec, logger: logger}
}

func (c *generateClient) Generate(ctx context.Context, model, prompt string) (string, llm.Usage, error) {
	started := time.Now()
	text, tokens, err := c.inner.Generate(ctx, model, prompt)
	c.record(ctx, model, purposeFrom(ctx, "generate"), tokens, time.Since(started))
	return text, tokens, err
}

func (c *chatClient) Chat(ctx context.Context, model string, messages []llm.Message, tools []llm.Tool) (llm.Message, llm.Usage, error) {
	started := time.Now()
	msg, tokens, err := c.inner.Chat(ctx, model, messages, tools)
	c.record(ctx, model, purposeFrom(ctx, "chat"), tokens, time.Since(started))
	return msg, tokens, err
}

func (c *generateClient) record(ctx context.Context, model, _ string, tokens llm.Usage, latency time.Duration) {
	if err := c.rec.RecordLLM(ctx, model, tokens.InputTokens, tokens.OutputTokens, tokens.CachedTokens, tokens.ReasoningTokens, latency); err != nil {
		taskID, _ := taskIDFrom(ctx)
		c.logger.Error("usage record failed", "error", err, "task_id", taskID)
	}
}

func (c *chatClient) record(ctx context.Context, model, _ string, tokens llm.Usage, latency time.Duration) {
	if err := c.rec.RecordLLM(ctx, model, tokens.InputTokens, tokens.OutputTokens, tokens.CachedTokens, tokens.ReasoningTokens, latency); err != nil {
		taskID, _ := taskIDFrom(ctx)
		c.logger.Error("usage record failed", "error", err, "task_id", taskID)
	}
}
