package llm

import (
	"context"
	"net/http"
	"strings"
)

type OllamaClient struct {
	endpoint   string
	httpClient *http.Client
}

func NewOllama(baseURL string, httpClient *http.Client) *OllamaClient {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &OllamaClient{
		endpoint:   strings.TrimRight(baseURL, "/") + "/api/chat",
		httpClient: httpClient,
	}
}

func (c *OllamaClient) Generate(ctx context.Context, model, prompt string) (string, Usage, error) {
	payload := struct {
		Model    string        `json:"model"`
		Messages []chatMessage `json:"messages"`
		Stream   bool          `json:"stream"`
	}{
		Model:    model,
		Messages: []chatMessage{{Role: "user", Content: prompt}},
		Stream:   false,
	}
	var response struct {
		Message         chatMessage `json:"message"`
		PromptEvalCount int         `json:"prompt_eval_count"`
		EvalCount       int         `json:"eval_count"`
	}
	if err := postJSON(ctx, c.httpClient, c.endpoint, "", payload, &response); err != nil {
		return "", Usage{}, err
	}
	content := strings.TrimSpace(response.Message.Content)
	if content == "" {
		return "", Usage{}, ErrEmptyResponse
	}
	return content, Usage{InputTokens: response.PromptEvalCount, OutputTokens: response.EvalCount}, nil
}
