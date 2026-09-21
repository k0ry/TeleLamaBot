package rag

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/k0ry/TeleLamaBot/internal/chunking"
	"github.com/k0ry/TeleLamaBot/internal/documents"
	"github.com/k0ry/TeleLamaBot/internal/embeddings"
	"github.com/k0ry/TeleLamaBot/internal/storage"
)

type Service struct {
	Store                   *storage.Store
	Embedder                embeddings.Embedder
	Parser                  documents.Parser
	MaxChunks, BatchSize, K int
	Hybrid                  bool
	MaxDistance             float64
}
type Progress func(string)

func (s *Service) Index(ctx context.Context, userID int64, name string, data []byte, progress Progress) (int64, error) {
	report := func(v string) {
		if progress != nil {
			progress(v)
		}
	}
	if !documents.Supported(name) {
		return 0, documents.ErrFormat
	}
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	if len([]rune(name)) > 200 {
		ext := documents.FileType(name)
		name = string([]rune(name)[:200-len([]rune(ext))]) + ext
	}
	report("⏳ Извлекаю текст...")
	pages, err := s.Parser.Parse(ctx, name, data)
	if err != nil {
		return 0, err
	}
	report("✅ Текст извлечён.\n⏳ Создаю фрагменты...")
	chunks, err := chunking.Split(pages, 1500, 250)
	if err != nil {
		return 0, err
	}
	if len(chunks) > s.MaxChunks {
		return 0, documents.ErrLarge
	}
	report(fmt.Sprintf("✅ Создано фрагментов: %d.\n⏳ Генерирую embeddings...", len(chunks)))
	batch := s.BatchSize
	if batch < 1 {
		batch = 16
	}
	var vectors [][]float32
	for start := 0; start < len(chunks); {
		end := start + batch
		if end > len(chunks) {
			end = len(chunks)
		}
		texts := make([]string, end-start)
		for i, c := range chunks[start:end] {
			texts[i] = embeddings.DocumentInput(name, c.Text)
		}
		vs, e := s.Embedder.Embed(ctx, texts)
		if errors.Is(e, embeddings.ErrInputTooLong) {
			var split []chunking.Chunk
			changed := false
			for _, c := range chunks[start:end] {
				rs := []rune(c.Text)
				if len(rs) <= 128 {
					split = append(split, c)
					continue
				}
				half := len(rs) / 2
				overlap := half / 6
				left, right := c, c
				left.Text = string(rs[:half+overlap])
				right.Text = string(rs[half:])
				split = append(split, left, right)
				changed = true
			}
			if !changed {
				return 0, fmt.Errorf("generate embeddings: %w", e)
			}
			if len(chunks)+len(split)-(end-start) > s.MaxChunks {
				return 0, documents.ErrLarge
			}
			replacement := append([]chunking.Chunk(nil), chunks[:start]...)
			replacement = append(replacement, split...)
			replacement = append(replacement, chunks[end:]...)
			chunks = replacement
			report(fmt.Sprintf("⏳ Уменьшаю фрагменты под контекст модели. Всего: %d", len(chunks)))
			continue
		}
		if e != nil {
			return 0, fmt.Errorf("generate embeddings: %w", e)
		}
		if len(vs) != len(texts) {
			return 0, fmt.Errorf("embedding count mismatch")
		}
		vectors = append(vectors, vs...)
		report(fmt.Sprintf("⏳ Embeddings: %d/%d", end, len(chunks)))
		start = end
	}
	report("✅ Embeddings готовы.\n⏳ Сохраняю документ...")
	for i := range chunks {
		chunks[i].Index = i
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	return s.Store.Insert(ctx, userID, name, documents.FileType(name), hash, chunks, vectors)
}
func (s *Service) Search(ctx context.Context, userID int64, query string, candidates int) ([]storage.Hit, error) {
	if strings.TrimSpace(query) == "" || len([]rune(query)) > 4000 {
		return nil, fmt.Errorf("invalid search query")
	}
	docs, err := s.Store.List(ctx, userID)
	if err != nil {
		return nil, err
	}
	if len(docs) == 0 {
		return nil, nil
	}
	vectors, err := s.Embedder.Embed(ctx, []string{embeddings.QueryInput(query)})
	if err != nil {
		return nil, err
	}
	if len(vectors) != 1 {
		return nil, fmt.Errorf("query embedding count mismatch")
	}
	if candidates == 0 {
		candidates = s.K
	}
	return s.Store.Search(ctx, userID, vectors[0], query, candidates, s.Hybrid, s.MaxDistance)
}
