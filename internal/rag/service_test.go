package rag

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/k0ry/TeleLamaBot/internal/documents"
	"github.com/k0ry/TeleLamaBot/internal/embeddings"
	"github.com/k0ry/TeleLamaBot/internal/storage"
)

type boundedEmbedder struct {
	fail bool
	max  int
}

func (e boundedEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	if e.fail {
		return nil, errors.New("embedding unavailable")
	}
	out := make([][]float32, len(texts))
	for i, text := range texts {
		if len([]rune(text)) > e.max {
			return nil, embeddings.ErrInputTooLong
		}
		out[i] = []float32{1, 0, 0}
	}
	return out, nil
}
func TestAdaptiveChunkingAndFailureAtomicity(t *testing.T) {
	db, e := storage.Open(filepath.Join(t.TempDir(), "db.sqlite"), "test", 3)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := &Service{Store: db, Embedder: boundedEmbedder{max: 500}, Parser: documents.Parser{MaxBytes: 10000, MaxChars: 10000}, MaxChunks: 100, BatchSize: 16, K: 20, MaxDistance: 2}
	text := strings.Repeat("абвгдежзий", 180)
	if _, e = s.Index(context.Background(), 1, "a.txt", []byte(text), nil); e != nil {
		t.Fatal(e)
	}
	hits, e := s.Search(context.Background(), 1, "q", 20)
	if e != nil || len(hits) < 5 {
		t.Fatalf("%d hits, %v", len(hits), e)
	}
	indices := map[int]bool{}
	for _, h := range hits {
		if len([]rune(h.Text)) > 500 {
			t.Fatal("oversized chunk stored")
		}
		indices[h.Index] = true
	}
	if len(indices) != len(hits) {
		t.Fatal("duplicate chunk indices")
	}
	s.Embedder = boundedEmbedder{fail: true}
	if _, e = s.Index(context.Background(), 2, "bad.txt", []byte("some document"), nil); e == nil {
		t.Fatal("failure ignored")
	}
	docs, e := db.List(context.Background(), 2)
	if e != nil || len(docs) != 0 {
		t.Fatalf("partial document: %+v %v", docs, e)
	}
}
