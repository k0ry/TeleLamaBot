package embeddings

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestEmbeddingBatchAndValidation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model    string
			Input    []string
			Truncate bool
		}
		if e := json.NewDecoder(r.Body).Decode(&request); e != nil {
			t.Error(e)
		}
		if r.URL.Path != "/api/embed" || len(request.Input) != 2 || request.Truncate {
			t.Errorf("bad payload: %+v", request)
		}
		w.Write([]byte(`{"embeddings":[[1,0,0],[0,1,0]]}`))
	}))
	defer server.Close()
	c := Client{BaseURL: server.URL, Model: "test", Dimensions: 3, HTTP: server.Client()}
	vectors, e := c.Embed(context.Background(), []string{"one", "two"})
	if e != nil || len(vectors) != 2 {
		t.Fatalf("%v %v", vectors, e)
	}
	for _, v := range [][]float32{{1, 0}, {0, 0, 0}, {float32(math.NaN()), 0, 1}} {
		if Validate(v, 3) == nil {
			t.Fatal("bad vector accepted")
		}
	}
}
func TestEmbeddingErrorsAndTimeout(t *testing.T) {
	for _, body := range []string{`{"embeddings":[]}`, `{"embeddings":[[0,0,0]]}`, `{"embeddings":[[1,2]]}`, `bad json`} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
			defer server.Close()
			c := Client{BaseURL: server.URL, Dimensions: 3, HTTP: server.Client()}
			if _, e := c.Embed(context.Background(), []string{"q"}); e == nil {
				t.Fatal("bad response accepted")
			}
		})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(100 * time.Millisecond):
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	c := Client{BaseURL: server.URL, Dimensions: 3, HTTP: server.Client()}
	if _, e := c.Embed(ctx, []string{"q"}); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
}

func TestModelIdentityAndRetry(t *testing.T) {
	digest := "abc"
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "embeddinggemma:latest", "digest": digest}}})
			return
		}
		attempts++
		if attempts == 1 {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte(`{"embeddings":[[1,0,0]]}`))
	}))
	defer server.Close()
	c := &Client{BaseURL: server.URL, Model: "embeddinggemma", Dimensions: 3, HTTP: server.Client()}
	id, e := c.Identity(context.Background())
	if e != nil || id != "embeddinggemma@abc" {
		t.Fatalf("%q %v", id, e)
	}
	c.ExpectedIdentity = id
	if _, e = c.Embed(context.Background(), []string{"query"}); e != nil || attempts != 2 {
		t.Fatalf("attempts=%d %v", attempts, e)
	}
	digest = "changed"
	if _, e = c.Embed(context.Background(), []string{"query"}); e == nil {
		t.Fatal("model changed without invalidation")
	}
	if attempts != 2 {
		t.Fatal("embedding requested after identity mismatch")
	}
}
