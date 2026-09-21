package config

import "testing"

func TestRAGConfig(t *testing.T) {
	for _, name := range []string{"DOCUMENT_MAX_CHARS", "DOCUMENT_MAX_CHUNKS", "DOCUMENT_MAX_BYTES", "EMBEDDING_BATCH_SIZE", "RAG_TOP_K", "INDEX_WORKERS", "INDEX_TIMEOUT", "EMBEDDING_TIMEOUT", "RAG_HYBRID", "RAG_RERANK", "RAG_MAX_DISTANCE", "EMBEDDING_BASE_URL"} {
		t.Setenv(name, "")
	}
	c, e := LoadRAG()
	if e != nil || c.K != 5 || c.Dimensions != 768 || !c.Hybrid {
		t.Fatalf("%+v %v", c, e)
	}
	for _, tc := range [][2]string{{"RAG_TOP_K", "0"}, {"RAG_TOP_K", "21"}, {"RAG_MAX_DISTANCE", "NaN"}, {"DOCUMENT_MAX_BYTES", "-1"}, {"EMBEDDING_BASE_URL", "http://user:secret@host"}, {"INDEX_TIMEOUT", "0s"}, {"RAG_HYBRID", "maybe"}} {
		t.Run(tc[0]+tc[1], func(t *testing.T) {
			t.Setenv(tc[0], tc[1])
			if _, e := LoadRAG(); e == nil {
				t.Fatal("invalid setting accepted")
			}
		})
	}
}
