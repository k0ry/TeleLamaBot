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

func (c *OllamaClient) Generate(ctx context.Context, model, prompt string) (string, error) {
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
		Message chatMessage `json:"message"`
	}
	if err := postJSON(ctx, c.httpClient, c.endpoint, "", payload, &response); err != nil {
		return "", err
	}
	content := strings.TrimSpace(response.Message.Content)
	if content == "" {
		return "", ErrEmptyResponse
	}
	return content, nil
}
