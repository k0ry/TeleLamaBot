package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestToolCallingAdapters(t *testing.T) {
	for _, provider := range []string{"ollama", "vllm"} {
		t.Run(provider, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var payload struct {
					Messages []Message `json:"messages"`
					Tools    []Tool    `json:"tools"`
				}
				json.NewDecoder(r.Body).Decode(&payload)
				if calls == 1 {
					if len(payload.Tools) != 1 {
						t.Error("missing tool schema")
					}
					if provider == "ollama" {
						w.Write([]byte(`{"message":{"tool_calls":[{"function":{"name":"search_documents","arguments":{"query":"vacation"}}}]}}`))
					} else {
						w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"id":"call_1","type":"function","function":{"name":"search_documents","arguments":"{\"query\":\"vacation\"}"}}]}}]}`))
					}
					return
				}
				raw := payload.Messages[0].ToolCalls[0].Function.Arguments
				if provider == "vllm" && raw[0] != '"' {
					t.Error("vLLM needs string arguments")
				}
				if provider == "ollama" && raw[0] != '{' {
					t.Error("Ollama needs object arguments")
				}
				if provider == "vllm" {
					w.Write([]byte(`{"choices":[{"message":{"content":"answer"}}]}`))
				} else {
					w.Write([]byte(`{"message":{"content":"answer"}}`))
				}
			}))
			defer server.Close()
			var client ChatClient
			if provider == "vllm" {
				client = NewVLLM(server.URL, "", server.Client())
			} else {
				client = NewOllama(server.URL, server.Client())
			}
			msg, _, e := client.Chat(context.Background(), "test", []Message{{Role: "user", Content: "q"}}, []Tool{{Type: "function", Function: FunctionDefinition{Name: "search_documents"}}})
			if e != nil {
				t.Fatal(e)
			}
			if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Function.Arguments[0] != '{' {
				t.Fatalf("%+v", msg)
			}
			if _, _, e = client.Chat(context.Background(), "test", []Message{msg, {Role: "tool", Content: "evidence", ToolCallID: msg.ToolCalls[0].ID}}, nil); e != nil {
				t.Fatal(e)
			}
		})
	}
}
