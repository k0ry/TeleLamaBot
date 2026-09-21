// Package storage owns all SQL. Every public document operation requires an owner.
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	sqlitevec "github.com/asg017/sqlite-vec-go-bindings/cgo"
	"github.com/k0ry/TeleLamaBot/internal/chunking"
	"github.com/k0ry/TeleLamaBot/internal/embeddings"
	_ "github.com/mattn/go-sqlite3"
)

var register sync.Once
var ErrNotFound = errors.New("document not found")
var ErrAmbiguous = errors.New("multiple documents have this name; use ID")

type Store struct {
	db         *sql.DB
	dimensions int
}
type Document struct {
	ID                                    int64
	Filename, FileType, CreatedAt, Status string
}
type Hit struct {
	ChunkID    int64   `json:"chunk_id"`
	DocumentID int64   `json:"document_id"`
	Filename   string  `json:"filename"`
	Index      int     `json:"chunk_index"`
	Text       string  `json:"text"`
	PageStart  int     `json:"page_start,omitempty"`
	PageEnd    int     `json:"page_end,omitempty"`
	Distance   float64 `json:"distance"`
	Score      float64 `json:"score"`
}

func Open(path, model string, dimensions int) (*Store, error) {
	if dimensions < 1 || dimensions > 4096 {
		return nil, fmt.Errorf("invalid vector dimensions")
	}
	register.Do(func() { sqlitevec.Auto() })
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	// A single connection keeps connection-local pragmas consistent and bounds writes.
	db.SetMaxOpenConns(1)
	s := &Store{db: db, dimensions: dimensions}
	if err = s.init(model); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) init(model string) error {
	schema := fmt.Sprintf(`
 PRAGMA foreign_keys=ON;
 PRAGMA journal_mode=WAL;
 PRAGMA busy_timeout=5000;
 CREATE TABLE IF NOT EXISTS index_metadata(id INTEGER PRIMARY KEY CHECK(id=1),model TEXT NOT NULL,dimensions INTEGER NOT NULL,chunking_version TEXT NOT NULL,schema_version INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS documents(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER NOT NULL,filename TEXT NOT NULL,file_type TEXT NOT NULL,created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,content_hash TEXT NOT NULL,status TEXT NOT NULL DEFAULT 'ready');
 CREATE INDEX IF NOT EXISTS documents_owner ON documents(user_id);
 CREATE TABLE IF NOT EXISTS chunks(id INTEGER PRIMARY KEY AUTOINCREMENT,document_id INTEGER NOT NULL REFERENCES documents(id) ON DELETE CASCADE,chunk_index INTEGER NOT NULL,text TEXT NOT NULL,page_start INTEGER NOT NULL,page_end INTEGER NOT NULL,UNIQUE(document_id,chunk_index));
 CREATE VIRTUAL TABLE IF NOT EXISTS chunk_vectors USING vec0(chunk_id INTEGER PRIMARY KEY,user_id INTEGER PARTITION KEY,embedding float[%d] distance_metric=cosine);
 CREATE VIRTUAL TABLE IF NOT EXISTS chunks_fts USING fts5(text,user_id UNINDEXED,tokenize='unicode61');
 `, s.dimensions)
	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("initialize SQLite (build with -tags sqlite_fts5): %w", err)
	}
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO index_metadata VALUES(1,?,?,'unicode-1500-250-v1',1)`, model, s.dimensions); err != nil {
		return err
	}
	var stored, chunkVersion string
	var dim, version int
	if err := s.db.QueryRow(`SELECT model,dimensions,chunking_version,schema_version FROM index_metadata WHERE id=1`).Scan(&stored, &dim, &chunkVersion, &version); err != nil {
		return err
	}
	if stored != model || dim != s.dimensions || version != 1 || chunkVersion != "unicode-1500-250-v1" {
		return fmt.Errorf("index configuration changed; reindex into a new database")
	}
	return nil
}

func (s *Store) Insert(ctx context.Context, userID int64, filename, fileType, hash string, chunks []chunking.Chunk, vectors [][]float32) (int64, error) {
	if userID <= 0 || len(chunks) == 0 || len(chunks) != len(vectors) {
		return 0, fmt.Errorf("invalid document")
	}
	for _, v := range vectors {
		if err := embeddings.Validate(v, s.dimensions); err != nil {
			return 0, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO documents(user_id,filename,file_type,content_hash) VALUES(?,?,?,?)`, userID, filename, fileType, hash)
	if err != nil {
		return 0, err
	}
	docID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for i, c := range chunks {
		res, err = tx.ExecContext(ctx, `INSERT INTO chunks(document_id,chunk_index,text,page_start,page_end) VALUES(?,?,?,?,?)`, docID, c.Index, c.Text, c.PageStart, c.PageEnd)
		if err != nil {
			return 0, err
		}
		id, e := res.LastInsertId()
		if e != nil {
			return 0, e
		}
		v, e := sqlitevec.SerializeFloat32(vectors[i])
		if e != nil {
			return 0, e
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO chunk_vectors(chunk_id,user_id,embedding) VALUES(?,?,?)`, id, userID, v); err != nil {
			return 0, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO chunks_fts(rowid,text,user_id) VALUES(?,?,?)`, id, c.Text, userID); err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return docID, nil
}
func (s *Store) List(ctx context.Context, userID int64) ([]Document, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,filename,file_type,created_at,status FROM documents WHERE user_id=? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var docs []Document
	for rows.Next() {
		var d Document
		if err = rows.Scan(&d.ID, &d.Filename, &d.FileType, &d.CreatedAt, &d.Status); err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, rows.Err()
}
func (s *Store) Delete(ctx context.Context, userID int64, selector string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var ids []int64
	// A numeric selector denotes an ID; all other input is the exact filename.
	id, parseErr := strconv.ParseInt(selector, 10, 64)
	query := `SELECT id FROM documents WHERE user_id=? AND filename=?`
	var arg any = selector
	if parseErr == nil {
		query = `SELECT id FROM documents WHERE user_id=? AND id=?`
		arg = id
	}
	rows, err := tx.QueryContext(ctx, query, userID, arg)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return ErrNotFound
	}
	if len(ids) > 1 {
		return ErrAmbiguous
	}
	id = ids[0]
	if _, err = tx.ExecContext(ctx, `DELETE FROM chunk_vectors WHERE user_id=? AND chunk_id IN(SELECT id FROM chunks WHERE document_id=?)`, userID, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM chunks_fts WHERE rowid IN(SELECT id FROM chunks WHERE document_id=?)`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM documents WHERE id=? AND user_id=?`, id, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// Search uses owner-filtered vector KNN and optional owner-filtered FTS5, then RRF.
func (s *Store) Search(ctx context.Context, userID int64, vector []float32, query string, k int, hybrid bool, maxDistance float64) ([]Hit, error) {
	if k < 1 || k > 100 {
		return nil, fmt.Errorf("invalid k")
	}
	if err := embeddings.Validate(vector, s.dimensions); err != nil {
		return nil, err
	}
	blob, err := sqlitevec.SerializeFloat32(vector)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `WITH nearest AS (
 SELECT chunk_id,distance FROM chunk_vectors WHERE embedding MATCH ? AND user_id=? AND k=?
 ) SELECT c.id,c.document_id,d.filename,c.chunk_index,c.text,c.page_start,c.page_end,n.distance
 FROM nearest n JOIN chunks c ON c.id=n.chunk_id JOIN documents d ON d.id=c.document_id
 WHERE d.user_id=? AND d.status='ready' ORDER BY n.distance,c.id`, blob, userID, k, userID)
	if err != nil {
		return nil, err
	}
	hits, err := readHits(rows)
	if err != nil {
		return nil, err
	}
	merged := map[int64]Hit{}
	for rank, h := range hits {
		if h.Distance <= maxDistance {
			h.Score = 1 / float64(60+rank+1)
			merged[h.ChunkID] = h
		}
	}
	if hybrid {
		terms := ftsQuery(query)
		if terms != "" {
			rows, err = s.db.QueryContext(ctx, `SELECT c.id,c.document_id,d.filename,c.chunk_index,c.text,c.page_start,c.page_end,vec_distance_cosine(v.embedding,?)
 FROM chunks_fts f JOIN chunks c ON c.id=f.rowid JOIN documents d ON d.id=c.document_id JOIN chunk_vectors v ON v.chunk_id=c.id
 WHERE chunks_fts MATCH ? AND d.user_id=? AND f.user_id=? AND v.user_id=? AND d.status='ready'
 ORDER BY bm25(chunks_fts),c.id LIMIT ?`, blob, terms, userID, userID, userID, k)
			if err != nil {
				return nil, err
			}
			lexical, e := readHits(rows)
			if e != nil {
				return nil, e
			}
			for rank, h := range lexical {
				if h.Distance > maxDistance {
					continue
				}
				old, ok := merged[h.ChunkID]
				if ok {
					h = old
				}
				h.Score += 1 / float64(60+rank+1)
				merged[h.ChunkID] = h
			}
		}
	}
	out := make([]Hit, 0, len(merged))
	for _, h := range merged {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score == out[j].Score {
			return out[i].ChunkID < out[j].ChunkID
		}
		return out[i].Score > out[j].Score
	})
	if len(out) > k {
		out = out[:k]
	}
	return out, nil
}
func readHits(rows *sql.Rows) ([]Hit, error) {
	defer rows.Close()
	var out []Hit
	for rows.Next() {
		var h Hit
		if err := rows.Scan(&h.ChunkID, &h.DocumentID, &h.Filename, &h.Index, &h.Text, &h.PageStart, &h.PageEnd, &h.Distance); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
func ftsQuery(query string) string {
	words := strings.FieldsFunc(query, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(words) > 24 {
		words = words[:24]
	}
	for i, w := range words {
		words[i] = `"` + w + `"`
	}
	return strings.Join(words, " OR ")
}
