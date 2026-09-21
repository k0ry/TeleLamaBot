package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/k0ry/TeleLamaBot/internal/llm"
	"github.com/k0ry/TeleLamaBot/internal/storage"
	"github.com/k0ry/TeleLamaBot/internal/usage"
)

type searchStub struct {
	user  int64
	query string
	hits  []storage.Hit
}

func (s *searchStub) Search(_ context.Context, user int64, q string, _ int) ([]storage.Hit, error) {
	s.user = user
	s.query = q
	return s.hits, nil
}

type chatFunc func(context.Context, string, []llm.Message, []llm.Tool) (llm.Message, error)

func (f chatFunc) Chat(ctx context.Context, m string, msgs []llm.Message, tools []llm.Tool) (llm.Message, llm.Usage, error) {
	msg, err := f(ctx, m, msgs, tools)
	return msg, llm.Usage{}, err
}
func TestAgentToolSourcesAndHistory(t *testing.T) {
	search := &searchStub{hits: []storage.Hit{{ChunkID: 7, Filename: "policy.pdf", PageStart: 2, PageEnd: 2, Text: "Employees receive 25 vacation days."}}}
	count := 0
	client := chatFunc(func(_ context.Context, _ string, m []llm.Message, tools []llm.Tool) (llm.Message, error) {
		count++
		if count%2 == 1 {
			return llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{Function: llm.FunctionCall{Name: "search_documents", Arguments: json.RawMessage(`{"query":"vacation days"}`)}}}}, nil
		}
		return llm.Message{Content: `{"mode":"documents","answer":"25 days.","citations":[{"chunk_id":7,"quote":"25 vacation days"}]}`}, nil
	})
	a := &Agent{Client: client, RAG: search, K: 5}
	out, e := a.Reply(context.Background(), 42, "test", "How much vacation?")
	if e != nil || !strings.Contains(out, "policy.pdf, стр. 2") || search.user != 42 || count != 2 {
		t.Fatalf("%q %v count=%d", out, e, count)
	}
	if len(a.messages(42)) != 2 || len(a.messages(99)) != 0 {
		t.Fatal("history isolation")
	}
	a.Reset(42)
	if len(a.messages(42)) != 0 {
		t.Fatal("reset")
	}
}
func TestSourceValidationAndNoAnswer(t *testing.T) {
	evidence := map[int64]storage.Hit{1: {Text: "Valid evidence exists", Filename: "one.txt"}}
	for _, citation := range []Citation{{ChunkID: 2, Quote: "Valid evidence"}, {ChunkID: 1, Quote: "invented quote"}} {
		if _, ok := render(Answer{Mode: "documents", Answer: "claim", Citations: []Citation{citation}}, evidence, true); ok {
			t.Fatal("invalid evidence accepted")
		}
	}
	out, ok := render(Answer{Mode: "documents", NotFound: true}, nil, true)
	if !ok || out != NotFound {
		t.Fatalf("%q %v", out, ok)
	}
	if _, ok := render(Answer{Mode: "documents", Answer: "claim"}, nil, false); ok {
		t.Fatal("unsearched document answer accepted")
	}
}
func TestAgentRejectsForeignToolArgument(t *testing.T) {
	a := &Agent{K: 5, Client: chatFunc(func(context.Context, string, []llm.Message, []llm.Tool) (llm.Message, error) {
		return llm.Message{ToolCalls: []llm.ToolCall{{Function: llm.FunctionCall{Name: "search_documents", Arguments: json.RawMessage(`{"query":"secret","user_id":99}`)}}}}, nil
	}), RAG: &searchStub{}}
	if _, e := a.Reply(context.Background(), 1, "test", "secret"); e == nil {
		t.Fatal("user_id accepted from LLM")
	}
}
func TestRerankValidation(t *testing.T) {
	hits := []storage.Hit{{ChunkID: 1}, {ChunkID: 2}}
	for _, ids := range []string{"[2,1]", "[99,1]", "[1,1]"} {
		t.Run(ids, func(t *testing.T) {
			a := &Agent{Client: chatFunc(func(context.Context, string, []llm.Message, []llm.Tool) (llm.Message, error) {
				return llm.Message{Content: fmt.Sprintf(`{"ids":%s}`, ids)}, nil
			})}
			out, e := a.rerank(context.Background(), "test", "q", hits)
			if e != nil {
				t.Fatal(e)
			}
			if ids == "[2,1]" && out[0].ChunkID != 2 {
				t.Fatal("ranking ignored")
			}
			if ids != "[2,1]" && out[0].ChunkID != 1 {
				t.Fatal("invalid ranking accepted")
			}
		})
	}
}

func TestConversationFollowupUsesHistoryAndFreshSearch(t *testing.T) {
	search := &searchStub{hits: []storage.Hit{{ChunkID: 1, Filename: "vacation.txt", Text: "25 vacation days. Carry over 5 days."}}}
	requests := 0
	a := &Agent{RAG: search, K: 5}
	a.Client = chatFunc(func(_ context.Context, _ string, messages []llm.Message, _ []llm.Tool) (llm.Message, error) {
		requests++
		if requests == 1 {
			return llm.Message{ToolCalls: []llm.ToolCall{{Function: llm.FunctionCall{Name: "search_documents", Arguments: json.RawMessage(`{"query":"vacation allowance"}`)}}}}, nil
		}
		if requests == 3 {
			hasHistory := false
			for _, m := range messages {
				if m.Role == "user" && m.Content == "How much vacation?" {
					hasHistory = true
				}
				if m.Role == "tool" {
					t.Error("previous tool results retained")
				}
			}
			if !hasHistory {
				t.Error("followup lost conversation history")
			}
			return llm.Message{ToolCalls: []llm.ToolCall{{Function: llm.FunctionCall{Name: "search_documents", Arguments: json.RawMessage(`{"query":"Can unused vacation days carry over to next year?"}`)}}}}, nil
		}
		return llm.Message{Content: `{"mode":"documents","answer":"See policy.","citations":[{"chunk_id":1,"quote":"Carry over 5 days"}]}`}, nil
	})
	if _, e := a.Reply(context.Background(), 1, "test", "How much vacation?"); e != nil {
		t.Fatal(e)
	}
	if _, e := a.Reply(context.Background(), 1, "test", "And can I carry them over?"); e != nil {
		t.Fatal(e)
	}
	if requests != 4 || search.query != "Can unused vacation days carry over to next year?" {
		t.Fatalf("requests=%d query=%q", requests, search.query)
	}
}

func TestAgentRecordsUsage(t *testing.T) {
	store, err := usage.Open(filepath.Join(t.TempDir(), "usage.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	search := &searchStub{hits: []storage.Hit{
		{ChunkID: 1, Filename: "a.txt", Text: "alpha evidence here"},
		{ChunkID: 2, Filename: "b.txt", Text: "beta evidence here"},
	}}
	calls := 0
	inner := chatFunc(func(_ context.Context, _ string, m []llm.Message, _ []llm.Tool) (llm.Message, error) {
		calls++
		last := m[len(m)-1]
		if last.Role == "user" && strings.Contains(last.Content, `"candidates"`) {
			return llm.Message{Content: `{"ids":[2,1]}`}, nil
		}
		if calls == 1 {
			return llm.Message{ToolCalls: []llm.ToolCall{{Function: llm.FunctionCall{Name: "search_documents", Arguments: json.RawMessage(`{"query":"vacation"}`)}}}}, nil
		}
		return llm.Message{Content: `{"mode":"documents","answer":"beta.","citations":[{"chunk_id":2,"quote":"beta evidence here"}]}`}, nil
	})
	a := &Agent{Client: usage.WrapChat(inner, store, nil), RAG: search, Usage: store, K: 1, Rerank: true}
	if _, e := a.Reply(context.Background(), 9, "test", "How much vacation?"); e != nil {
		t.Fatal(e)
	}
	n, err := store.TaskCount(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("tasks=%d %v", n, err)
	}
	tl, err := store.Timeline(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(tl.Turns) < 1 || tl.Turns[0].Number != 1 || !tl.Turns[0].HasRerank {
		t.Fatalf("turns=%+v", tl.Turns)
	}
	if len(tl.Turns[0].Tools) != 1 || tl.Turns[0].Tools[0].Name != "search_documents" {
		t.Fatalf("tools=%+v", tl.Turns[0].Tools)
	}
	dump, err := store.Summary(context.Background(), nil)
	if err != nil || dump.Tasks != 1 {
		t.Fatalf("%+v %v", dump, err)
	}
}

func TestGeneralConversationDoesNotRequireRetrieval(t *testing.T) {
	a := &Agent{K: 5, Client: chatFunc(func(context.Context, string, []llm.Message, []llm.Tool) (llm.Message, error) {
		return llm.Message{Content: `{"mode":"general","answer":"Привет!","citations":[]}`}, nil
	})}
	result, e := a.Reply(context.Background(), 1, "test", "Привет")
	if e != nil || result != "Привет!" {
		t.Fatalf("%q %v", result, e)
	}
}
