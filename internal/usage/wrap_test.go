package usage

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/k0ry/TeleLamaBot/internal/llm"
)

type stubGenerate struct {
	text  string
	usage llm.Usage
	err   error
}

func (s stubGenerate) Generate(context.Context, string, string) (string, llm.Usage, error) {
	return s.text, s.usage, s.err
}

type stubChat struct {
	msg   llm.Message
	usage llm.Usage
}

func (s stubChat) Chat(context.Context, string, []llm.Message, []llm.Tool) (llm.Message, llm.Usage, error) {
	return s.msg, s.usage, nil
}

func TestWrapGenerateRecordsWhenTaskPresent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	inner := stubGenerate{text: "ok", usage: llm.Usage{InputTokens: 8, OutputTokens: 2}}
	client := WrapGenerate(inner, s, logger)
	ctx, task, err := s.StartTask(context.Background(), 1, "m", "generate")
	if err != nil {
		t.Fatal(err)
	}
	ctx = WithTurn(ctx, 1)
	ctx = WithPurpose(ctx, "generate")
	text, tokens, err := client.Generate(ctx, "m", "hello")
	if err != nil || text != "ok" || tokens.InputTokens != 8 {
		t.Fatalf("%q %+v %v", text, tokens, err)
	}
	task.Finish("done")
	var n, latency int
	if err := s.db.QueryRow(`SELECT COUNT(*), latency_ms FROM llm_calls`).Scan(&n, &latency); err != nil || n != 1 || latency < 0 {
		t.Fatalf("llm_calls n=%d latency=%d err=%v", n, latency, err)
	}
	_, _, err = client.Generate(context.Background(), "m", "no-task")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM llm_calls`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("unexpected extra row n=%d", n)
	}
}

func TestWrapGenerateSucceedsWhenStoreClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, _, err := s.StartTask(context.Background(), 1, "m", "generate")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := WrapGenerate(stubGenerate{text: "still-ok", usage: llm.Usage{InputTokens: 1}}, s, logger)
	text, _, err := client.Generate(ctx, "m", "hello")
	if err != nil || text != "still-ok" {
		t.Fatalf("%q %v", text, err)
	}
}

func TestWrapChatPassthroughWithoutRecorder(t *testing.T) {
	var inner llm.ChatClient = &stubChat{msg: llm.Message{Content: "x"}}
	if WrapChat(inner, nil, nil) != inner {
		t.Fatal("expected passthrough")
	}
}
