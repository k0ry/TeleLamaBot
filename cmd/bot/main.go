package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/k0ry/TeleLamaBot/internal/bot"
	"github.com/k0ry/TeleLamaBot/internal/config"
	"github.com/k0ry/TeleLamaBot/internal/llm"
	"github.com/k0ry/TeleLamaBot/internal/modelstore"
	"github.com/k0ry/TeleLamaBot/internal/telegram"
	"github.com/k0ry/TeleLamaBot/internal/usage"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "telelamabot:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(".env")
	if err != nil {
		return fmt.Errorf("configuration error: %w", err)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)

	telegramHTTPClient := &http.Client{Timeout: cfg.PollTimeout + 15*time.Second}
	telegramClient := telegram.New(cfg.TelegramToken, telegramHTTPClient)
	llmHTTPClient := &http.Client{Timeout: cfg.LLMRequestTimeout + 5*time.Second}

	var llmClient llm.Client
	switch cfg.LLMProvider {
	case "ollama":
		llmClient = llm.NewOllama(cfg.LLMBaseURL, llmHTTPClient)
	case "vllm":
		llmClient = llm.NewVLLM(cfg.LLMBaseURL, cfg.LLMAPIKey, llmHTTPClient)
	default:
		return fmt.Errorf("unsupported LLM provider %q", cfg.LLMProvider)
	}

	usageStore, usageErr := usage.Open(cfg.UsageDBPath)
	if usageErr != nil {
		logger.Error("usage database unavailable", "error", usageErr)
	} else {
		defer usageStore.Close()
		llmClient = usage.WrapGenerate(llmClient, usageStore, logger)
	}

	store := modelstore.New()
	handler := bot.NewHandler(
		telegramClient,
		llmClient,
		store,
		cfg.DefaultModel,
		cfg.AvailableModels,
		cfg.LLMRequestTimeout,
		logger.With("component", "handler", "provider", cfg.LLMProvider),
	)
	handler.EnableUsage(usageStore, cfg.UsageAdminIDs)
	runner := bot.NewRunner(
		telegramClient,
		handler,
		cfg.PollTimeout,
		cfg.MaxConcurrentRequests,
		logger.With("component", "poller"),
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Info("bot started",
		"provider", cfg.LLMProvider,
		"default_model", cfg.DefaultModel,
		"models", cfg.AvailableModels,
		"max_concurrent_requests", cfg.MaxConcurrentRequests,
	)
	if err := runner.Run(ctx); err != nil {
		return err
	}
	logger.Info("bot stopped")
	return nil
}
