package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLoadValidConfiguration(t *testing.T) {
	setRequiredEnvironment(t)
	t.Setenv("TELEGRAM_POLL_TIMEOUT", "5s")
	t.Setenv("LLM_REQUEST_TIMEOUT", "2m")
	t.Setenv("MAX_CONCURRENT_REQUESTS", "3")
	t.Setenv("LOG_LEVEL", "debug")

	cfg, err := Load(filepath.Join(t.TempDir(), "missing.env"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.TelegramToken != "telegram-token" || cfg.LLMProvider != "ollama" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if !reflect.DeepEqual(cfg.AvailableModels, []string{"llama3.2", "qwen2.5"}) {
		t.Fatalf("AvailableModels = %#v", cfg.AvailableModels)
	}
	if cfg.PollTimeout != 5*time.Second || cfg.LLMRequestTimeout != 2*time.Minute {
		t.Fatalf("unexpected timeouts: %v, %v", cfg.PollTimeout, cfg.LLMRequestTimeout)
	}
	if cfg.MaxConcurrentRequests != 3 || cfg.LogLevel != slog.LevelDebug {
		t.Fatalf("unexpected concurrency or log level: %+v", cfg)
	}
	if cfg.UsageDBPath != "data/usage.sqlite" || len(cfg.UsageAdminIDs) != 0 {
		t.Fatalf("unexpected usage defaults: %+v", cfg)
	}
}

func TestLoadUsageSettings(t *testing.T) {
	setRequiredEnvironment(t)
	t.Setenv("USAGE_DB_PATH", "tmp/usage.sqlite")
	t.Setenv("USAGE_ADMIN_IDS", "111, 222")
	cfg, err := Load(filepath.Join(t.TempDir(), "missing.env"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.UsageDBPath != "tmp/usage.sqlite" {
		t.Fatalf("UsageDBPath = %q", cfg.UsageDBPath)
	}
	if !reflect.DeepEqual(cfg.UsageAdminIDs, []int64{111, 222}) {
		t.Fatalf("UsageAdminIDs = %#v", cfg.UsageAdminIDs)
	}
}

func TestLoadRejectsInvalidUsageAdminIDs(t *testing.T) {
	setRequiredEnvironment(t)
	for _, value := range []string{"abc", "1,x", "1,"} {
		t.Setenv("USAGE_ADMIN_IDS", value)
		_, err := Load(filepath.Join(t.TempDir(), "missing.env"))
		if err == nil || !strings.Contains(err.Error(), "USAGE_ADMIN_IDS") {
			t.Fatalf("USAGE_ADMIN_IDS=%q error = %v", value, err)
		}
	}
}

func TestLoadDotEnvDoesNotOverrideEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("TELELAMABOT_TEST_VALUE='from file'\n# comment\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TELELAMABOT_TEST_VALUE", "from environment")
	if err := loadDotEnv(path); err != nil {
		t.Fatalf("loadDotEnv() error = %v", err)
	}
	if got := os.Getenv("TELELAMABOT_TEST_VALUE"); got != "from environment" {
		t.Fatalf("value = %q", got)
	}
}

func TestLoadDotEnvReadsQuotedValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	key := "TELELAMABOT_QUOTED_TEST_VALUE"
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(key) })
	if err := os.WriteFile(path, []byte(key+"=\"hello\\nworld\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadDotEnv(path); err != nil {
		t.Fatalf("loadDotEnv() error = %v", err)
	}
	if got := os.Getenv(key); got != "hello\nworld" {
		t.Fatalf("value = %q", got)
	}
}

func TestLoadRejectsDuplicateModels(t *testing.T) {
	setRequiredEnvironment(t)
	t.Setenv("LLM_MODELS", "llama3.2,llama3.2")
	_, err := Load(filepath.Join(t.TempDir(), "missing.env"))
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("Load() error = %v", err)
	}
}

func TestLoadRequiresDefaultInModelList(t *testing.T) {
	setRequiredEnvironment(t)
	t.Setenv("LLM_DEFAULT_MODEL", "mistral")
	_, err := Load(filepath.Join(t.TempDir(), "missing.env"))
	if err == nil || !strings.Contains(err.Error(), "must be present") {
		t.Fatalf("Load() error = %v", err)
	}
}

func TestLoadRejectsInvalidBaseURL(t *testing.T) {
	setRequiredEnvironment(t)
	t.Setenv("LLM_BASE_URL", "localhost:11434")
	_, err := Load(filepath.Join(t.TempDir(), "missing.env"))
	if err == nil || !strings.Contains(err.Error(), "valid http or https URL") {
		t.Fatalf("Load() error = %v", err)
	}
}

func setRequiredEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("TELEGRAM_BOT_TOKEN", "telegram-token")
	t.Setenv("LLM_PROVIDER", "ollama")
	t.Setenv("LLM_BASE_URL", "http://127.0.0.1:11434")
	t.Setenv("LLM_API_KEY", "")
	t.Setenv("LLM_DEFAULT_MODEL", "llama3.2")
	t.Setenv("LLM_MODELS", "llama3.2, qwen2.5")
	t.Setenv("TELEGRAM_POLL_TIMEOUT", "")
	t.Setenv("LLM_REQUEST_TIMEOUT", "")
	t.Setenv("MAX_CONCURRENT_REQUESTS", "")
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("USAGE_DB_PATH", "")
	t.Setenv("USAGE_ADMIN_IDS", "")
}
