// Command eval runs real embeddings against a synthetic, non-sensitive corpus.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/k0ry/TeleLamaBot/internal/agent"
	"github.com/k0ry/TeleLamaBot/internal/config"
	"github.com/k0ry/TeleLamaBot/internal/documents"
	"github.com/k0ry/TeleLamaBot/internal/embeddings"
	"github.com/k0ry/TeleLamaBot/internal/llm"
	"github.com/k0ry/TeleLamaBot/internal/rag"
	"github.com/k0ry/TeleLamaBot/internal/storage"
	"github.com/k0ry/TeleLamaBot/internal/usage"
)

type question struct {
	Question       string `json:"question"`
	ExpectedSource string `json:"expected_source"`
	ExpectedText   string `json:"expected_text"`
	Unanswerable   bool   `json:"unanswerable"`
}
type result struct {
	Question       string   `json:"question"`
	ExpectedSource string   `json:"expected_source,omitempty"`
	Rank           int      `json:"rank,omitempty"`
	Returned       []string `json:"returned_sources"`
	RetrievalEmpty bool     `json:"retrieval_empty"`
	Answer         string   `json:"answer,omitempty"`
	AnswerPass     *bool    `json:"answer_pass,omitempty"`
}
type report struct {
	Model             string   `json:"embedding_model"`
	Dimensions        int      `json:"dimensions"`
	Hybrid            bool     `json:"hybrid"`
	Rerank            bool     `json:"rerank"`
	K                 int      `json:"k"`
	MaxDistance       float64  `json:"max_distance"`
	HitAtK            float64  `json:"hit_at_k"`
	MRR               float64  `json:"mrr"`
	PositiveQuestions int      `json:"positive_questions"`
	Results           []result `json:"results"`
	DurationMS        int64    `json:"duration_ms"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	cfg, err := config.LoadRAG()
	if err != nil {
		return err
	}
	corpus := flag.String("corpus", "eval/corpus", "directory containing synthetic documents")
	dataset := flag.String("dataset", "eval/questions.json", "evaluation questions")
	output := flag.String("output", "", "optional JSON report path")
	base := flag.String("embedding-url", cfg.EmbeddingURL, "Ollama embedding endpoint base URL")
	model := flag.String("embedding-model", cfg.EmbeddingModel, "embedding model (768 dimensions)")
	hybrid := flag.Bool("hybrid", cfg.Hybrid, "enable FTS5 + vector RRF")
	withLLM := flag.Bool("llm", false, "also evaluate actual agent answers and negative questions")
	rerank := flag.Bool("rerank", false, "rerank retrieval candidates using the chat model")
	chatURL := flag.String("chat-url", "http://127.0.0.1:11434", "chat endpoint base URL")
	chatModel := flag.String("chat-model", "qwen3:8b", "tool-capable chat model")
	provider := flag.String("provider", "ollama", "ollama or vllm")
	flag.Parse()
	raw, err := os.ReadFile(*dataset)
	if err != nil {
		return err
	}
	var questions []question
	if err = json.Unmarshal(raw, &questions); err != nil {
		return err
	}
	if len(questions) < 5 {
		return fmt.Errorf("evaluation requires at least five questions")
	}
	dir, err := os.MkdirTemp("", "telelama-eval-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	embedder := &embeddings.Client{BaseURL: *base, Model: *model, Dimensions: 768, HTTP: &http.Client{Timeout: cfg.EmbeddingTimeout}}
	discoveryCtx, discoveryCancel := context.WithTimeout(context.Background(), cfg.EmbeddingTimeout)
	identity, err := embedder.Identity(discoveryCtx)
	discoveryCancel()
	if err != nil {
		return err
	}
	embedder.ExpectedIdentity = identity
	db, err := storage.Open(filepath.Join(dir, "index.sqlite"), identity, 768)
	if err != nil {
		return err
	}
	defer db.Close()

	service := &rag.Service{Store: db, Embedder: embedder, Parser: documents.Parser{MaxBytes: cfg.MaxBytes, MaxChars: cfg.MaxChars}, MaxChunks: cfg.MaxChunks, BatchSize: cfg.BatchSize, K: cfg.K, Hybrid: *hybrid, MaxDistance: cfg.MaxDistance}
	client := &http.Client{Timeout: 90 * time.Second}
	var chat llm.ChatClient
	switch *provider {
	case "ollama":
		chat = llm.NewOllama(*chatURL, client)
	case "vllm":
		chat = llm.NewVLLM(*chatURL, os.Getenv("LLM_API_KEY"), client)
	default:
		return fmt.Errorf("unknown provider")
	}
	var usageStore *usage.Store
	if *withLLM {
		path := strings.TrimSpace(os.Getenv("USAGE_DB_PATH"))
		if path == "" {
			path = "data/usage.sqlite"
		}
		if store, e := usage.Open(path); e == nil {
			usageStore = store
			defer store.Close()
			chat = usage.WrapChat(chat, store, nil)
		}
	}
	a := &agent.Agent{Catalog: db, Client: chat, RAG: service, Usage: usageStore, K: cfg.K, Rerank: *rerank}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	started := time.Now()
	files, err := os.ReadDir(*corpus)
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.IsDir() || !documents.Supported(f.Name()) {
			continue
		}
		data, e := os.ReadFile(filepath.Join(*corpus, f.Name()))
		if e != nil {
			return e
		}
		if _, e = service.Index(ctx, 1, f.Name(), data, nil); e != nil {
			return fmt.Errorf("index %s: %w", f.Name(), e)
		}
	}
	report := report{Model: *model, Dimensions: 768, Hybrid: *hybrid, Rerank: *rerank, K: cfg.K, MaxDistance: cfg.MaxDistance}
	hitCount := 0
	reciprocal := 0.0
	answersOK := true
	for _, q := range questions {
		count := cfg.K
		if *rerank {
			count = 20
		}
		hits, e := service.Search(ctx, 1, q.Question, count)
		if e != nil {
			return e
		}
		if *rerank && len(hits) > cfg.K {
			hits, e = a.RerankHits(ctx, *chatModel, q.Question, hits)
			if e != nil {
				return e
			}
		}
		if len(hits) > cfg.K {
			hits = hits[:cfg.K]
		}
		r := result{Question: q.Question, ExpectedSource: q.ExpectedSource, RetrievalEmpty: len(hits) == 0}
		for i, h := range hits {
			r.Returned = append(r.Returned, h.Filename)
			if !q.Unanswerable && r.Rank == 0 && h.Filename == q.ExpectedSource && strings.Contains(h.Text, q.ExpectedText) {
				r.Rank = i + 1
			}
		}
		if !q.Unanswerable {
			report.PositiveQuestions++
			if r.Rank > 0 {
				hitCount++
				reciprocal += 1 / float64(r.Rank)
			}
		}
		if *withLLM {
			a.Reset(1)
			r.Answer, e = a.Reply(ctx, 1, *chatModel, q.Question)
			if e != nil {
				return e
			}
			pass := r.Answer == agent.NotFound
			if !q.Unanswerable {
				pass = strings.Contains(r.Answer, "Источник: "+q.ExpectedSource) && strings.Contains(r.Answer, q.ExpectedText)
			}
			r.AnswerPass = &pass
			answersOK = answersOK && pass
		}
		report.Results = append(report.Results, r)
	}
	if report.PositiveQuestions < 5 {
		return fmt.Errorf("need at least five positive questions")
	}
	report.HitAtK = float64(hitCount) / float64(report.PositiveQuestions)
	report.MRR = reciprocal / float64(report.PositiveQuestions)
	report.DurationMS = time.Since(started).Milliseconds()
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(data))
	if *output != "" {
		if err = os.WriteFile(*output, append(data, '\n'), 0600); err != nil {
			return err
		}
	}
	if hitCount != report.PositiveQuestions || !answersOK {
		return fmt.Errorf("evaluation acceptance criteria not met")
	}
	return nil
}
