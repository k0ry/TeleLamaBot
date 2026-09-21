package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"time"
)

type RAGConfig struct {
	DBPath, EmbeddingURL, EmbeddingModel                        string
	Dimensions, MaxChars, MaxChunks, BatchSize, K, IndexWorkers int
	MaxBytes                                                    int64
	IndexTimeout, EmbeddingTimeout                              time.Duration
	Hybrid, Rerank                                              bool
	MaxDistance                                                 float64
}

func LoadRAG() (RAGConfig, error) {
	c := RAGConfig{DBPath: envOrDefault("RAG_DB_PATH", "data/documents.sqlite"), EmbeddingURL: envOrDefault("EMBEDDING_BASE_URL", "http://127.0.0.1:11434"), EmbeddingModel: envOrDefault("EMBEDDING_MODEL", "embeddinggemma"), Dimensions: 768}
	var err error
	for _, x := range []struct {
		name     string
		dst      *int
		fallback int
	}{{"DOCUMENT_MAX_CHARS", &c.MaxChars, 2000000}, {"DOCUMENT_MAX_CHUNKS", &c.MaxChunks, 2000}, {"EMBEDDING_BATCH_SIZE", &c.BatchSize, 16}, {"RAG_TOP_K", &c.K, 5}, {"INDEX_WORKERS", &c.IndexWorkers, 2}} {
		*x.dst, err = intEnv(x.name, x.fallback)
		if err != nil {
			return c, err
		}
		if *x.dst < 1 {
			return c, fmt.Errorf("%s must be positive", x.name)
		}
	}
	maxBytes, err := intEnv("DOCUMENT_MAX_BYTES", 10<<20)
	if err != nil || maxBytes < 1 {
		return c, fmt.Errorf("DOCUMENT_MAX_BYTES must be positive")
	}
	c.MaxBytes = int64(maxBytes)
	c.IndexTimeout, err = durationEnv("INDEX_TIMEOUT", 10*time.Minute)
	if err != nil {
		return c, err
	}
	c.EmbeddingTimeout, err = durationEnv("EMBEDDING_TIMEOUT", 90*time.Second)
	if err != nil {
		return c, err
	}
	c.Hybrid, err = boolEnv("RAG_HYBRID", true)
	if err != nil {
		return c, err
	}
	c.Rerank, err = boolEnv("RAG_RERANK", false)
	if err != nil {
		return c, err
	}
	c.MaxDistance, err = strconv.ParseFloat(envOrDefault("RAG_MAX_DISTANCE", "0.65"), 64)
	if err != nil || !(c.MaxDistance >= 0 && c.MaxDistance <= 2) {
		return c, fmt.Errorf("RAG_MAX_DISTANCE must be between 0 and 2")
	}
	if c.K > 20 || c.BatchSize > 64 || c.IndexWorkers > 16 || c.MaxBytes > 20<<20 || c.MaxChars > 4000000 || c.MaxChunks > 4000 {
		return c, fmt.Errorf("RAG limits exceed supported bounds")
	}
	if c.IndexTimeout <= 0 || c.EmbeddingTimeout <= 0 {
		return c, fmt.Errorf("RAG timeouts must be positive")
	}
	u, err := url.Parse(c.EmbeddingURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return c, fmt.Errorf("invalid EMBEDDING_BASE_URL")
	}
	return c, nil
}
func boolEnv(name string, fallback bool) (bool, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	v, e := strconv.ParseBool(value)
	if e != nil {
		return false, fmt.Errorf("%s must be a boolean", name)
	}
	return v, nil
}
