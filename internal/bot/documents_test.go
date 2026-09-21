package bot

import (
	"context"
	"encoding/json"
	"github.com/k0ry/TeleLamaBot/internal/agent"
	"github.com/k0ry/TeleLamaBot/internal/documents"
	"github.com/k0ry/TeleLamaBot/internal/llm"
	"github.com/k0ry/TeleLamaBot/internal/rag"
	"github.com/k0ry/TeleLamaBot/internal/storage"
	"github.com/k0ry/TeleLamaBot/internal/telegram"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type embedFake struct{}

func (embedFake) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = []float32{1, 0, 0}
	}
	return out, nil
}

type fileFake struct{}

func (fileFake) Download(context.Context, string, int64) ([]byte, error) {
	return []byte("Employees receive 25 vacation days per year."), nil
}

type documentChat struct{}

func (documentChat) Chat(_ context.Context, _ string, msgs []llm.Message, _ []llm.Tool) (llm.Message, llm.Usage, error) {
	last := msgs[len(msgs)-1]
	if last.Role != "tool" {
		return llm.Message{ToolCalls: []llm.ToolCall{{Function: llm.FunctionCall{Name: "search_documents", Arguments: json.RawMessage(`{"query":"vacation days"}`)}}}}, llm.Usage{}, nil
	}
	var result struct {
		Hits []storage.Hit `json:"hits"`
	}
	json.Unmarshal([]byte(last.Content), &result)
	if len(result.Hits) == 0 {
		return llm.Message{Content: `{"mode":"documents","not_found":true}`}, llm.Usage{}, nil
	}
	data, _ := json.Marshal(agent.Answer{Mode: "documents", Answer: "25 days.", Citations: []agent.Citation{{ChunkID: result.Hits[0].ChunkID, Quote: "25 vacation days"}}})
	return llm.Message{Content: string(data)}, llm.Usage{}, nil
}
func TestDocumentEndToEndAndDelete(t *testing.T) {
	s, e := storage.Open(filepath.Join(t.TempDir(), "db.sqlite"), "test", 3)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	service := &rag.Service{Store: s, Embedder: embedFake{}, Parser: documents.Parser{MaxBytes: 10000, MaxChars: 10000}, MaxChunks: 100, BatchSize: 16, K: 5, Hybrid: true, MaxDistance: 1}
	a := &agent.Agent{Client: documentChat{}, RAG: service, K: 5}
	sender := &fakeSender{}
	h := newTestHandler(sender, &fakeLLM{response: "unused"})
	h.EnableDocuments(&DocumentFeatures{RAG: service, Agent: a, Files: fileFake{}, Timeout: time.Minute})
	upload := textUpdate(1, "")
	upload.Message.Chat.Type = "private"
	upload.Message.Document = &telegram.Document{FileID: "file", FileName: "vacation policy.txt"}
	h.Handle(context.Background(), upload)
	if !strings.Contains(sender.last(), "Документ готов") {
		t.Fatal(sender.last())
	}
	question := textUpdate(1, "/documents")
	question.Message.Chat.Type = "private"
	h.Handle(context.Background(), question)
	if !strings.Contains(sender.last(), "vacation policy.txt") {
		t.Fatal(sender.last())
	}
	question.Message.Text = "/delete vacation policy.txt"
	h.Handle(context.Background(), question)
	if !strings.Contains(sender.last(), "удалены") {
		t.Fatal(sender.last())
	}
	upload.Message.Chat.Type = "group"
	h.Handle(context.Background(), upload)
	if !strings.Contains(sender.last(), "личном чате") {
		t.Fatal("group accepted")
	}
}
