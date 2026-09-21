package telegram

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDownloadLimitsAndPaths(t *testing.T) {
	for _, tc := range []struct {
		path, body string
		limit      int64
		ok         bool
	}{{"docs/file.txt", "hello", 10, true}, {"docs/file.txt", "too much", 2, false}, {"../secret", "hello", 10, false}} {
		t.Run(tc.path+fmt.Sprint(tc.limit), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/getFile" {
					fmt.Fprintf(w, `{"ok":true,"result":{"file_path":%q}}`, tc.path)
				} else {
					w.Write([]byte(tc.body))
				}
			}))
			defer server.Close()
			c := NewWithBaseURL(server.URL, server.Client())
			data, e := c.Download(context.Background(), "id", tc.limit)
			if tc.ok && (e != nil || string(data) != tc.body) {
				t.Fatalf("%q %v", data, e)
			}
			if !tc.ok && e == nil {
				t.Fatal("invalid download accepted")
			}
			if tc.limit == 2 && !errors.Is(e, ErrFileTooLarge) {
				t.Fatal(e)
			}
		})
	}
}
