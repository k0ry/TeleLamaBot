package bot

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/k0ry/TeleLamaBot/internal/modelstore"
	"github.com/k0ry/TeleLamaBot/internal/telegram"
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
	calls    int
}

func (f *fakeLLM) Generate(_ context.Context, model, prompt string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.model = model
	f.prompt = prompt
	return f.response, nil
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

func newTestHandler(sender Sender, model *fakeLLM) *Handler {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewHandler(sender, model, modelstore.New(), "llama3.2", []string{"llama3.2", "qwen2.5"}, time.Second, logger)
}

func textUpdate(userID int64, text string) telegram.Update {
	return telegram.Update{
		UpdateID: 10,
		Message: &telegram.Message{
			From: &telegram.User{ID: userID},
			Chat: telegram.Chat{ID: 20},
			Text: text,
		},
	}
}
