package embeddings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

var ErrInputTooLong = errors.New("embedding input exceeds model context")

type statusError int

func (e statusError) Error() string { return fmt.Sprintf("embedding HTTP %d", int(e)) }

type Embedder interface {
	Embed(context.Context, []string) ([][]float32, error)
}
type Client struct {
	BaseURL, Model   string
	ExpectedIdentity string
	Dimensions       int
	HTTP             *http.Client
}

func (c *Client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if c.ExpectedIdentity != "" {
		identity, err := c.Identity(ctx)
		if err != nil {
			return nil, err
		}
		if identity != c.ExpectedIdentity {
			return nil, fmt.Errorf("embedding model changed; reindex required")
		}
	}
	if len(texts) == 0 {
		return nil, nil
	}
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		vectors, err := c.embedOnce(ctx, texts)
		if err == nil {
			return vectors, nil
		}
		last = err
		var status statusError
		if !errors.As(err, &status) || (status != 429 && status < 500) {
			return nil, err
		}
		if attempt < 2 {
			timer := time.NewTimer(time.Duration(attempt+1) * 200 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return nil, last
}
func (c *Client) embedOnce(ctx context.Context, texts []string) ([][]float32, error) {
	body, err := json.Marshal(map[string]any{"model": c.Model, "input": texts, "truncate": false})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(c.BaseURL, "/")+"/api/embed", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embedding request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if resp.StatusCode == 400 && (strings.Contains(string(raw), "context length") || strings.Contains(string(raw), "context window") || strings.Contains(string(raw), "input length")) {
			return nil, ErrInputTooLong
		}
		return nil, statusError(resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	var result struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	if err = json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("embedding response: %w", err)
	}
	if len(result.Embeddings) != len(texts) {
		return nil, fmt.Errorf("embedding count mismatch")
	}
	for _, v := range result.Embeddings {
		if err = Validate(v, c.Dimensions); err != nil {
			return nil, err
		}
	}
	return result.Embeddings, nil
}
func Validate(v []float32, dimensions int) error {
	if len(v) != dimensions {
		return fmt.Errorf("embedding dimension: got %d, need %d", len(v), dimensions)
	}
	var norm float64
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return fmt.Errorf("invalid embedding number")
		}
		norm += float64(x) * float64(x)
	}
	if norm == 0 {
		return fmt.Errorf("zero embedding")
	}
	return nil
}
func DocumentInput(filename, text string) string { return "title: " + filename + " | text: " + text }
func QueryInput(query string) string             { return "task: search result | query: " + query }

// Identity resolves the model tag to its server-reported digest. Persist this
// identity with the index so changing a tag cannot silently mix vector spaces.
func (c *Client) Identity(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(c.BaseURL, "/")+"/api/tags", nil)
	if err != nil {
		return "", err
	}
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("embedding model discovery: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("embedding model discovery HTTP %d", resp.StatusCode)
	}
	var result struct {
		Models []struct {
			Name   string `json:"name"`
			Model  string `json:"model"`
			Digest string `json:"digest"`
		} `json:"models"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&result); err != nil {
		return "", err
	}
	for _, m := range result.Models {
		if m.Name == c.Model || m.Model == c.Model || m.Name == c.Model+":latest" {
			if m.Digest == "" {
				return "", fmt.Errorf("embedding model has no digest")
			}
			return c.Model + "@" + m.Digest, nil
		}
	}
	return "", fmt.Errorf("embedding model %q not installed; run ollama pull", c.Model)
}
