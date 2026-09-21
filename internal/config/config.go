package config

import (
	"bufio"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const maxEnvLineSize = 1024 * 1024

type Config struct {
	TelegramToken string

	LLMProvider     string
	LLMBaseURL      string
	LLMAPIKey       string
	DefaultModel    string
	AvailableModels []string

	PollTimeout           time.Duration
	LLMRequestTimeout     time.Duration
	MaxConcurrentRequests int
	LogLevel              slog.Level

	UsageDBPath   string
	UsageAdminIDs []int64
}

func Load(dotEnvPath string) (Config, error) {
	if err := loadDotEnv(dotEnvPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("load .env: %w", err)
	}

	pollTimeout, err := durationEnv("TELEGRAM_POLL_TIMEOUT", 30*time.Second)
	if err != nil {
		return Config{}, err
	}
	requestTimeout, err := durationEnv("LLM_REQUEST_TIMEOUT", 90*time.Second)
	if err != nil {
		return Config{}, err
	}
	maxConcurrent, err := intEnv("MAX_CONCURRENT_REQUESTS", 5)
	if err != nil {
		return Config{}, err
	}
	logLevel, err := parseLogLevel(envOrDefault("LOG_LEVEL", "info"))
	if err != nil {
		return Config{}, err
	}
	adminIDs, err := parseAdminIDs(os.Getenv("USAGE_ADMIN_IDS"))
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		TelegramToken:         strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		LLMProvider:           strings.ToLower(strings.TrimSpace(os.Getenv("LLM_PROVIDER"))),
		LLMBaseURL:            strings.TrimRight(strings.TrimSpace(os.Getenv("LLM_BASE_URL")), "/"),
		LLMAPIKey:             strings.TrimSpace(os.Getenv("LLM_API_KEY")),
		DefaultModel:          strings.TrimSpace(os.Getenv("LLM_DEFAULT_MODEL")),
		AvailableModels:       splitModels(os.Getenv("LLM_MODELS")),
		PollTimeout:           pollTimeout,
		LLMRequestTimeout:     requestTimeout,
		MaxConcurrentRequests: maxConcurrent,
		LogLevel:              logLevel,
		UsageDBPath:           envOrDefault("USAGE_DB_PATH", "data/usage.sqlite"),
		UsageAdminIDs:         adminIDs,
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	for name, value := range map[string]string{
		"TELEGRAM_BOT_TOKEN": c.TelegramToken,
		"LLM_PROVIDER":       c.LLMProvider,
		"LLM_BASE_URL":       c.LLMBaseURL,
		"LLM_DEFAULT_MODEL":  c.DefaultModel,
	} {
		if value == "" {
			return fmt.Errorf("%s is required", name)
		}
	}
	if c.LLMProvider != "ollama" && c.LLMProvider != "vllm" {
		return fmt.Errorf("LLM_PROVIDER must be ollama or vllm")
	}
	parsedURL, err := url.ParseRequestURI(c.LLMBaseURL)
	if err != nil || parsedURL.Host == "" || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		return fmt.Errorf("LLM_BASE_URL must be a valid http or https URL")
	}
	if parsedURL.RawQuery != "" || parsedURL.Fragment != "" || parsedURL.User != nil {
		return fmt.Errorf("LLM_BASE_URL must not contain credentials, query, or fragment")
	}
	if len(c.AvailableModels) == 0 {
		return fmt.Errorf("LLM_MODELS must contain at least one model")
	}
	seen := make(map[string]struct{}, len(c.AvailableModels))
	defaultFound := false
	for _, model := range c.AvailableModels {
		if model == "" {
			return fmt.Errorf("LLM_MODELS must not contain empty model names")
		}
		if _, ok := seen[model]; ok {
			return fmt.Errorf("LLM_MODELS contains duplicate model %q", model)
		}
		seen[model] = struct{}{}
		defaultFound = defaultFound || model == c.DefaultModel
	}
	if !defaultFound {
		return fmt.Errorf("LLM_DEFAULT_MODEL must be present in LLM_MODELS")
	}
	if c.PollTimeout < time.Second || c.PollTimeout > 50*time.Second {
		return fmt.Errorf("TELEGRAM_POLL_TIMEOUT must be between 1s and 50s")
	}
	if c.LLMRequestTimeout <= 0 {
		return fmt.Errorf("LLM_REQUEST_TIMEOUT must be positive")
	}
	if c.MaxConcurrentRequests < 1 {
		return fmt.Errorf("MAX_CONCURRENT_REQUESTS must be at least 1")
	}
	return nil
}

func loadDotEnv(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), maxEnvLineSize)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if !ok || !validEnvKey(key) {
			return fmt.Errorf("invalid entry on line %d", lineNumber)
		}
		unquoted, err := unquoteEnvValue(value)
		if err != nil {
			return fmt.Errorf("invalid value on line %d: %w", lineNumber, err)
		}
		if _, exists := os.LookupEnv(key); !exists {
			if err := os.Setenv(key, unquoted); err != nil {
				return fmt.Errorf("set %s: %w", key, err)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read file: %w", err)
	}
	return nil
}

func validEnvKey(key string) bool {
	if key == "" {
		return false
	}
	for i, r := range key {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '_' || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

func unquoteEnvValue(value string) (string, error) {
	if len(value) < 2 {
		return value, nil
	}
	if value[0] == '\'' || value[0] == '"' {
		if value[len(value)-1] != value[0] {
			return "", fmt.Errorf("unclosed quote")
		}
		if value[0] == '\'' {
			return value[1 : len(value)-1], nil
		}
		unquoted, err := strconv.Unquote(value)
		if err != nil {
			return "", err
		}
		return unquoted, nil
	}
	return value, nil
}

func splitModels(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	models := make([]string, 0, len(parts))
	for _, part := range parts {
		models = append(models, strings.TrimSpace(part))
	}
	return models
}

func durationEnv(name string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be a valid duration: %w", name, err)
	}
	return duration, nil
}

func intEnv(name string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	number, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", name, err)
	}
	return number, nil
}

func envOrDefault(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func parseAdminIDs(value string) ([]int64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	parts := strings.Split(value, ",")
	ids := make([]int64, 0, len(parts))
	seen := make(map[int64]struct{}, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("USAGE_ADMIN_IDS contains an empty id")
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id == 0 {
			return nil, fmt.Errorf("USAGE_ADMIN_IDS must be comma-separated Telegram user ids")
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, nil
}

func parseLogLevel(value string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("LOG_LEVEL must be debug, info, warn, or error")
	}
}
