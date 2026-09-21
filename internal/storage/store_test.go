package storage

import (
	"context"
	"errors"
	"github.com/k0ry/TeleLamaBot/internal/chunking"
	"path/filepath"
	"testing"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, e := Open(filepath.Join(t.TempDir(), "db.sqlite"), "test-v1", 3)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func insert(t *testing.T, s *Store, user int64, name, text string, v []float32) int64 {
	t.Helper()
	id, e := s.Insert(context.Background(), user, name, ".txt", "hash", []chunking.Chunk{{Text: text}}, [][]float32{v})
	if e != nil {
		t.Fatal(e)
	}
	return id
}
func TestRetrievalIsolationAndHybrid(t *testing.T) {
	s := openTest(t)
	insert(t, s, 2, "secret.txt", "vacation SECRET", []float32{1, 0, 0})
	insert(t, s, 1, "public.txt", "vacation 25 days", []float32{.9, .1, 0})
	for _, hybrid := range []bool{false, true} {
		hits, e := s.Search(context.Background(), 1, []float32{1, 0, 0}, "vacation", 1, hybrid, 2)
		if e != nil || len(hits) != 1 || hits[0].Filename != "public.txt" {
			t.Fatalf("hybrid=%v hits=%+v err=%v", hybrid, hits, e)
		}
	}
	hits, e := s.Search(context.Background(), 3, []float32{1, 0, 0}, "vacation", 5, true, 2)
	if e != nil || len(hits) != 0 {
		t.Fatalf("%+v %v", hits, e)
	}
}
func TestDeleteAndRollback(t *testing.T) {
	s := openTest(t)
	id := insert(t, s, 1, "policy.txt", "vacation", []float32{1, 0, 0})
	if e := s.Delete(context.Background(), 2, "policy.txt"); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	if e := s.Delete(context.Background(), 1, "policy.txt"); e != nil {
		t.Fatal(e)
	}
	for _, table := range []string{"documents", "chunks", "chunk_vectors", "chunks_fts"} {
		var n int
		if e := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); e != nil || n != 0 {
			t.Fatalf("%s: %d %v doc=%d", table, n, e, id)
		}
	}
	// Duplicate chunk indices fail after the first vector insertion, testing rollback.
	_, e := s.Insert(context.Background(), 1, "bad.txt", ".txt", "h", []chunking.Chunk{{Index: 0, Text: "a"}, {Index: 0, Text: "b"}}, [][]float32{{1, 0, 0}, {1, 0, 0}})
	if e == nil {
		t.Fatal("expected rollback")
	}
	for _, table := range []string{"documents", "chunks", "chunk_vectors", "chunks_fts"} {
		var n int
		s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n)
		if n != 0 {
			t.Fatalf("partial data in %s", table)
		}
	}
}
func TestRestartAndModelMismatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db.sqlite")
	s, e := Open(path, "model", 3)
	if e != nil {
		t.Fatal(e)
	}
	insert(t, s, 1, "a.txt", "content", []float32{1, 0, 0})
	s.Close()
	s, e = Open(path, "model", 3)
	if e != nil {
		t.Fatal(e)
	}
	docs, e := s.List(context.Background(), 1)
	s.Close()
	if e != nil || len(docs) != 1 {
		t.Fatalf("%+v %v", docs, e)
	}
	if s, e = Open(path, "another-model", 3); e == nil {
		s.Close()
		t.Fatal("model mismatch accepted")
	}
}
func TestAmbiguousFilename(t *testing.T) {
	s := openTest(t)
	insert(t, s, 1, "a.txt", "a", []float32{1, 0, 0})
	insert(t, s, 1, "a.txt", "b", []float32{1, 0, 0})
	if e := s.Delete(context.Background(), 1, "a.txt"); !errors.Is(e, ErrAmbiguous) {
		t.Fatal(e)
	}
}
