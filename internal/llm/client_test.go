package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOllamaGenerate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" || r.Method != http.MethodPost {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		var request struct {
			Model    string        `json:"model"`
			Messages []chatMessage `json:"messages"`
			Stream   bool          `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.Model != "llama3.2" || request.Stream || len(request.Messages) != 1 {
			t.Errorf("unexpected request: %+v", request)
		}
		if request.Messages[0].Role != "user" || request.Messages[0].Content != "hello" {
			t.Errorf("unexpected message: %+v", request.Messages[0])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"world"},"prompt_eval_count":11,"eval_count":3}`))
	}))
	defer server.Close()

	response, usage, err := NewOllama(server.URL, server.Client()).Generate(context.Background(), "llama3.2", "hello")
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if response != "world" {
		t.Fatalf("response = %q", response)
	}
	if usage.InputTokens != 11 || usage.OutputTokens != 3 || usage.CachedTokens != 0 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestVLLMGenerateWithAuthorization(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("Authorization = %q", got)
		}
		var request struct {
			Messages []chatMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if len(request.Messages) != 1 || request.Messages[0].Content != "hello" {
			t.Errorf("messages = %+v", request.Messages)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"answer"}}],"usage":{"prompt_tokens":20,"completion_tokens":4,"prompt_tokens_details":{"cached_tokens":7},"completion_tokens_details":{"reasoning_tokens":2}}}`))
	}))
	defer server.Close()

	response, usage, err := NewVLLM(server.URL, "secret", server.Client()).Generate(context.Background(), "model", "hello")
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if response != "answer" {
		t.Fatalf("response = %q", response)
	}
	if usage.InputTokens != 20 || usage.OutputTokens != 4 || usage.CachedTokens != 7 || usage.ReasoningTokens != 2 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestGenerateReturnsHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "model unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	_, _, err := NewOllama(server.URL, server.Client()).Generate(context.Background(), "model", "hello")
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("Generate() error = %v", err)
	}
}

func TestGenerateRejectsEmptyResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[]}`))
	}))
	defer server.Close()

	_, _, err := NewVLLM(server.URL, "", server.Client()).Generate(context.Background(), "model", "hello")
	if !errors.Is(err, ErrEmptyResponse) {
		t.Fatalf("Generate() error = %v", err)
	}
}
