package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const maxResponseSize = 10 * 1024 * 1024

type Client struct {
	httpClient  *http.Client
	baseURL     string
	fileBaseURL string
	sleep       func(context.Context, time.Duration) error
}

type APIError struct {
	Code        int
	Description string
	RetryAfter  int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram API error %d: %s", e.Code, e.Description)
}

type apiResponse[T any] struct {
	OK          bool                `json:"ok"`
	Result      T                   `json:"result"`
	Description string              `json:"description,omitempty"`
	ErrorCode   int                 `json:"error_code,omitempty"`
	Parameters  *ResponseParameters `json:"parameters,omitempty"`
}

func New(token string, httpClient *http.Client) *Client {
	return NewWithBaseURL("https://api.telegram.org/bot"+token, httpClient)
}

func NewWithBaseURL(baseURL string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	baseURL = strings.TrimRight(baseURL, "/")
	return &Client{
		httpClient:  httpClient,
		baseURL:     baseURL,
		fileBaseURL: fileBaseURLFromAPI(baseURL),
		sleep:       wait,
	}
}

// Telegram serves Bot API methods at .../bot<token> and file downloads at .../file/bot<token>.
// Test servers without /bot keep the same origin for both.
func fileBaseURLFromAPI(baseURL string) string {
	if i := strings.LastIndex(baseURL, "/bot"); i >= 0 {
		return baseURL[:i] + "/file" + baseURL[i:]
	}
	return baseURL
}

func (c *Client) GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]Update, error) {
	payload := struct {
		Offset         int64    `json:"offset"`
		Timeout        int      `json:"timeout"`
		AllowedUpdates []string `json:"allowed_updates"`
	}{
		Offset:         offset,
		Timeout:        int(timeout / time.Second),
		AllowedUpdates: []string{"message"},
	}
	return doJSON[[]Update](ctx, c, "/getUpdates", payload)
}

func (c *Client) SendMessage(ctx context.Context, chatID int64, message string) error {
	payload := struct {
		ChatID int64  `json:"chat_id"`
		Text   string `json:"text"`
	}{ChatID: chatID, Text: message}

	_, err := doJSON[json.RawMessage](ctx, c, "/sendMessage", payload)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != http.StatusTooManyRequests || apiErr.RetryAfter <= 0 {
		return err
	}

	if err := c.sleep(ctx, time.Duration(apiErr.RetryAfter)*time.Second); err != nil {
		return err
	}
	_, err = doJSON[json.RawMessage](ctx, c, "/sendMessage", payload)
	return err
}

func wait(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func doJSON[T any](ctx context.Context, client *Client, path string, payload any) (T, error) {
	var zero T
	body, err := json.Marshal(payload)
	if err != nil {
		return zero, fmt.Errorf("encode telegram request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, client.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return zero, fmt.Errorf("create telegram request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.httpClient.Do(req)
	if err != nil {
		return zero, fmt.Errorf("perform telegram request: %w", err)
	}
	defer resp.Body.Close()

	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return zero, fmt.Errorf("read telegram response: %w", err)
	}
	if len(responseBody) > maxResponseSize {
		return zero, fmt.Errorf("telegram response exceeds %d bytes", maxResponseSize)
	}

	var decoded apiResponse[T]
	if err := json.Unmarshal(responseBody, &decoded); err != nil {
		return zero, fmt.Errorf("decode telegram response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !decoded.OK {
		code := decoded.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		retryAfter := 0
		if decoded.Parameters != nil {
			retryAfter = decoded.Parameters.RetryAfter
		}
		return zero, &APIError{Code: code, Description: decoded.Description, RetryAfter: retryAfter}
	}
	return decoded.Result, nil
}
