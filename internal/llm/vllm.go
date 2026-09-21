package llm

import (
	"context"
	"net/http"
	"strings"
)

type VLLMClient struct {
	endpoint   string
	apiKey     string
	httpClient *http.Client
}

func NewVLLM(baseURL, apiKey string, httpClient *http.Client) *VLLMClient {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &VLLMClient{
		endpoint:   strings.TrimRight(baseURL, "/") + "/v1/chat/completions",
		apiKey:     apiKey,
		httpClient: httpClient,
	}
}

func (c *VLLMClient) Generate(ctx context.Context, model, prompt string) (string, Usage, error) {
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
		Choices []struct {
			Message chatMessage `json:"message"`
		} `json:"choices"`
		Usage openAIUsage `json:"usage"`
	}
	if err := postJSON(ctx, c.httpClient, c.endpoint, c.apiKey, payload, &response); err != nil {
		return "", Usage{}, err
	}
	if len(response.Choices) == 0 {
		return "", Usage{}, ErrEmptyResponse
	}
	content := strings.TrimSpace(response.Choices[0].Message.Content)
	if content == "" {
		return "", Usage{}, ErrEmptyResponse
	}
	return content, response.Usage.Usage(), nil
}
