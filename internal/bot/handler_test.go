package bot

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/k0ry/TeleLamaBot/internal/llm"
	"github.com/k0ry/TeleLamaBot/internal/modelstore"
	"github.com/k0ry/TeleLamaBot/internal/telegram"
	"github.com/k0ry/TeleLamaBot/internal/usage"
)

type fakeSender struct {
	mu       sync.Mutex
	messages []string
}

func (s *fakeSender) SendMessage(_ context.Context, _ int64, message string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = append(s.messages, message)
	return nil
}

func (s *fakeSender) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.messages) == 0 {
		return ""
	}
	return s.messages[len(s.messages)-1]
}

type fakeLLM struct {
	mu       sync.Mutex
	model    string
	prompt   string
	response string
	err      error
	usage    llm.Usage
	calls    int
}

func (f *fakeLLM) Generate(_ context.Context, model, prompt string) (string, llm.Usage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.model = model
	f.prompt = prompt
	return f.response, f.usage, f.err
}

func TestHandlerUsesOneMessageAndDefaultModel(t *testing.T) {
	sender := &fakeSender{}
	model := &fakeLLM{response: "answer"}
	handler := newTestHandler(sender, model)

	handler.Handle(context.Background(), textUpdate(1, "  hello  "))
	if model.calls != 1 || model.model != "llama3.2" || model.prompt != "hello" {
		t.Fatalf("LLM call = calls:%d model:%q prompt:%q", model.calls, model.model, model.prompt)
	}
	if got := sender.last(); got != "answer" {
		t.Fatalf("message = %q", got)
	}
}

func TestHandlerChangesModelWithoutCallingLLM(t *testing.T) {
	sender := &fakeSender{}
	model := &fakeLLM{response: "answer"}
	handler := newTestHandler(sender, model)

	handler.Handle(context.Background(), textUpdate(1, "/model qwen2.5"))
	if model.calls != 0 {
		t.Fatalf("LLM calls = %d", model.calls)
	}
	if got := sender.last(); got != "Выбрана модель: qwen2.5" {
		t.Fatalf("message = %q", got)
	}
	handler.Handle(context.Background(), textUpdate(1, "hello"))
	if model.model != "qwen2.5" {
		t.Fatalf("model = %q", model.model)
	}
}

func TestHandlerRejectsUnknownCommand(t *testing.T) {
	sender := &fakeSender{}
	model := &fakeLLM{response: "answer"}
	handler := newTestHandler(sender, model)

	handler.Handle(context.Background(), textUpdate(1, "/unknown@my_bot"))
	if model.calls != 0 {
		t.Fatalf("LLM calls = %d", model.calls)
	}
	if !strings.Contains(sender.last(), "Неизвестная команда") {
		t.Fatalf("message = %q", sender.last())
	}
}

func TestSplitMessagePreservesUnicodeAndLimit(t *testing.T) {
	input := strings.Repeat("🙂абв ", 1500)
	parts := SplitMessage(input, telegramMessageLimit)
	if len(parts) < 2 {
		t.Fatalf("parts = %d", len(parts))
	}
	for index, part := range parts {
		if utf8.RuneCountInString(part) > telegramMessageLimit {
			t.Fatalf("part %d has %d runes", index, utf8.RuneCountInString(part))
		}
	}
	if got := strings.Join(parts, ""); got != input {
		t.Fatal("split message does not preserve the original text")
	}
}

func TestSplitMessagePrefersParagraphBoundary(t *testing.T) {
	parts := SplitMessage("1234\n\n56789", 8)
	if len(parts) != 2 || parts[0] != "1234\n\n" || parts[1] != "56789" {
		t.Fatalf("parts = %#v", parts)
	}
}

func newTestHandler(sender Sender, model llm.Client) *Handler {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewHandler(sender, model, modelstore.New(), "llama3.2", []string{"llama3.2", "qwen2.5"}, time.Second, logger)
}

func newUsageHandler(t *testing.T, sender Sender, model *fakeLLM, admins []int64) (*Handler, *usage.Store) {
	t.Helper()
	store, err := usage.Open(filepath.Join(t.TempDir(), "usage.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := newTestHandler(sender, usage.WrapGenerate(model, store, logger))
	handler.EnableUsage(store, admins)
	return handler, store
}

func textUpdate(userID int64, text string) telegram.Update {
	return telegram.Update{
		UpdateID: 10,
		Message: &telegram.Message{
			From: &telegram.User{ID: userID},
			Chat: telegram.Chat{ID: 20, Type: "private"},
			Text: text,
		},
	}
}

func TestUsageCommandPersonalAndNoTaskForCommands(t *testing.T) {
	sender := &fakeSender{}
	model := &fakeLLM{response: "answer", usage: llm.Usage{InputTokens: 8200, OutputTokens: 10}}
	handler, store := newUsageHandler(t, sender, model, nil)

	handler.Handle(context.Background(), textUpdate(1, "hello"))
	n, err := store.TaskCount(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("tasks=%d %v", n, err)
	}
	handler.Handle(context.Background(), textUpdate(1, "/usage"))
	if !strings.Contains(sender.last(), "Задачи") {
		t.Fatalf("summary = %q", sender.last())
	}
	handler.Handle(context.Background(), textUpdate(1, "/start"))
	handler.Handle(context.Background(), textUpdate(1, "/usage show"))
	n, err = store.TaskCount(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("commands created tasks n=%d %v", n, err)
	}
	if !strings.Contains(sender.last(), "Задачи") {
		t.Fatalf("show = %q", sender.last())
	}
}

func TestUsageEmptyAndUnavailable(t *testing.T) {
	sender := &fakeSender{}
	handler, _ := newUsageHandler(t, sender, &fakeLLM{response: "answer"}, nil)
	handler.Handle(context.Background(), textUpdate(1, "/usage"))
	if sender.last() != usageEmpty {
		t.Fatalf("empty = %q", sender.last())
	}
	bare := newTestHandler(sender, &fakeLLM{response: "answer"})
	bare.Handle(context.Background(), textUpdate(1, "/usage"))
	if sender.last() != usageUnavailable {
		t.Fatalf("unavailable = %q", sender.last())
	}
}

func TestUsageGroupRefused(t *testing.T) {
	sender := &fakeSender{}
	handler, _ := newUsageHandler(t, sender, &fakeLLM{response: "answer"}, nil)
	update := textUpdate(1, "/usage")
	update.Message.Chat.Type = "group"
	handler.Handle(context.Background(), update)
	if sender.last() != usagePrivateOnly {
		t.Fatalf("group = %q", sender.last())
	}
}

func TestUsageIsolatesUsersAndAdminAll(t *testing.T) {
	sender := &fakeSender{}
	model := &fakeLLM{response: "answer", usage: llm.Usage{InputTokens: 100, OutputTokens: 5}}
	handler, _ := newUsageHandler(t, sender, model, []int64{99})
	handler.Handle(context.Background(), textUpdate(1, "hello"))
	handler.Handle(context.Background(), textUpdate(2, "hello"))
	handler.Handle(context.Background(), textUpdate(1, "/usage"))
	personal := sender.last()
	if !strings.Contains(personal, "Задачи") || !strings.HasSuffix(strings.Split(personal, "\n")[0], "1") {
		t.Fatalf("user1 summary = %q", personal)
	}
	handler.Handle(context.Background(), textUpdate(1, "/usage all"))
	if sender.last() != usageDenied {
		t.Fatalf("non-admin all = %q", sender.last())
	}
	handler.Handle(context.Background(), textUpdate(99, "/usage all"))
	all := sender.last()
	if !strings.Contains(all, "Задачи") || !strings.HasSuffix(strings.Split(all, "\n")[0], "2") {
		t.Fatalf("admin all = %q", all)
	}
}

func TestUsageEmptyAdminListDeniesAll(t *testing.T) {
	sender := &fakeSender{}
	handler, _ := newUsageHandler(t, sender, &fakeLLM{response: "answer"}, nil)
	handler.Handle(context.Background(), textUpdate(1, "/usage all"))
	if sender.last() != usageDenied {
		t.Fatalf("empty admins = %q", sender.last())
	}
}

func TestUsageTimelineOwnerAndStranger(t *testing.T) {
	sender := &fakeSender{}
	model := &fakeLLM{response: "answer", usage: llm.Usage{InputTokens: 8200, OutputTokens: 10}}
	handler, _ := newUsageHandler(t, sender, model, []int64{99})
	handler.Handle(context.Background(), textUpdate(1, "hello"))
	handler.Handle(context.Background(), textUpdate(1, "/usage 1"))
	if !strings.Contains(sender.last(), "Задача #1") || !strings.Contains(sender.last(), "LLM") {
		t.Fatalf("owner timeline = %q", sender.last())
	}
	handler.Handle(context.Background(), textUpdate(2, "/usage 1"))
	if sender.last() != usageNotFound || containsDigit(sender.last()) {
		t.Fatalf("stranger = %q", sender.last())
	}
	handler.Handle(context.Background(), textUpdate(99, "/usage show 1"))
	if !strings.Contains(sender.last(), "Задача #1") {
		t.Fatalf("admin timeline = %q", sender.last())
	}
	handler.Handle(context.Background(), textUpdate(1, "/usage nope"))
	if sender.last() != usageHelp {
		t.Fatalf("help = %q", sender.last())
	}
}

func TestStartMentionsUsageNotAll(t *testing.T) {
	sender := &fakeSender{}
	handler := newTestHandler(sender, &fakeLLM{response: "answer"})
	handler.Handle(context.Background(), textUpdate(1, "/start"))
	if !strings.Contains(sender.last(), "/usage") || strings.Contains(sender.last(), "/usage all") {
		t.Fatalf("start = %q", sender.last())
	}
}
