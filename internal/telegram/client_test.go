package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestFileBaseURLFromBotAPI(t *testing.T) {
	client := New("TOKEN", nil)
	if client.baseURL != "https://api.telegram.org/botTOKEN" {
		t.Fatalf("baseURL = %q", client.baseURL)
	}
	if client.fileBaseURL != "https://api.telegram.org/file/botTOKEN" {
		t.Fatalf("fileBaseURL = %q", client.fileBaseURL)
	}

	testClient := NewWithBaseURL("http://127.0.0.1:12345", nil)
	if testClient.fileBaseURL != "http://127.0.0.1:12345" {
		t.Fatalf("test fileBaseURL = %q", testClient.fileBaseURL)
	}
}

func TestGetUpdates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/getUpdates" || r.Method != http.MethodPost {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		var request struct {
			Offset         int64    `json:"offset"`
			Timeout        int      `json:"timeout"`
			AllowedUpdates []string `json:"allowed_updates"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.Offset != 42 || request.Timeout != 30 || len(request.AllowedUpdates) != 1 || request.AllowedUpdates[0] != "message" {
			t.Errorf("unexpected request: %+v", request)
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":42,"message":{"from":{"id":7},"chat":{"id":8},"text":"hello"}}]}`))
	}))
	defer server.Close()

	updates, err := NewWithBaseURL(server.URL, server.Client()).GetUpdates(context.Background(), 42, 30*time.Second)
	if err != nil {
		t.Fatalf("GetUpdates() error = %v", err)
	}
	if len(updates) != 1 || updates[0].UpdateID != 42 || updates[0].Message.Text != "hello" {
		t.Fatalf("updates = %+v", updates)
	}
}

func TestSendMessageDoesNotSetParseMode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request["chat_id"] != float64(99) || request["text"] != "*plain text*" {
			t.Errorf("request = %#v", request)
		}
		if _, exists := request["parse_mode"]; exists {
			t.Error("parse_mode must not be sent")
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()

	if err := NewWithBaseURL(server.URL, server.Client()).SendMessage(context.Background(), 99, "*plain text*"); err != nil {
		t.Fatalf("SendMessage() error = %v", err)
	}
}

func TestSendMessageRetriesOnceAfterRateLimit(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"retry","parameters":{"retry_after":1}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer server.Close()

	client := NewWithBaseURL(server.URL, server.Client())
	client.sleep = func(_ context.Context, duration time.Duration) error {
		if duration != time.Second {
			t.Errorf("retry duration = %v", duration)
		}
		return nil
	}
	if err := client.SendMessage(context.Background(), 1, "hello"); err != nil {
		t.Fatalf("SendMessage() error = %v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests = %d", got)
	}
}
