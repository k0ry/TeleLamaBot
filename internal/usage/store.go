package usage

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type Store struct {
	db *sql.DB
}

type Task struct {
	store *Store
	ID    int64
}

type contextKey int

const (
	taskIDKey contextKey = iota
	turnKey
	purposeKey
)

func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create usage directory: %w", err)
		}
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err = s.init(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) init() error {
	_, err := s.db.Exec(`
PRAGMA foreign_keys=ON;
PRAGMA journal_mode=WAL;
PRAGMA busy_timeout=5000;
CREATE TABLE IF NOT EXISTS tasks(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL,
  agent_id TEXT NOT NULL,
  model TEXT NOT NULL,
  started_at TEXT NOT NULL,
  finished_at TEXT,
  status TEXT NOT NULL,
  turn_count INTEGER NOT NULL DEFAULT 0,
  tool_count INTEGER NOT NULL DEFAULT 0,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  cached_tokens INTEGER NOT NULL DEFAULT 0,
  reasoning_tokens INTEGER NOT NULL DEFAULT 0,
  estimated_cost_micros INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS tasks_owner ON tasks(user_id);
CREATE TABLE IF NOT EXISTS llm_calls(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id INTEGER NOT NULL,
  turn INTEGER NOT NULL,
  purpose TEXT NOT NULL,
  model TEXT NOT NULL,
  timestamp TEXT NOT NULL,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  cached_tokens INTEGER NOT NULL DEFAULT 0,
  reasoning_tokens INTEGER NOT NULL DEFAULT 0,
  latency_ms INTEGER NOT NULL,
  estimated_cost_micros INTEGER NOT NULL DEFAULT 0,
  FOREIGN KEY(task_id) REFERENCES tasks(id)
);
CREATE TABLE IF NOT EXISTS tool_calls(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id INTEGER NOT NULL,
  turn INTEGER NOT NULL,
  tool_name TEXT NOT NULL,
  input_size INTEGER NOT NULL,
  output_size INTEGER NOT NULL,
  output_tokens INTEGER NOT NULL,
  duration_ms INTEGER NOT NULL,
  FOREIGN KEY(task_id) REFERENCES tasks(id)
);
`)
	return err
}

func WithTurn(ctx context.Context, turn int) context.Context {
	return context.WithValue(ctx, turnKey, turn)
}

func WithPurpose(ctx context.Context, purpose string) context.Context {
	return context.WithValue(ctx, purposeKey, purpose)
}

func taskIDFrom(ctx context.Context) (int64, bool) {
	id, ok := ctx.Value(taskIDKey).(int64)
	return id, ok && id > 0
}

func turnFrom(ctx context.Context) int {
	n, _ := ctx.Value(turnKey).(int)
	if n < 1 {
		return 1
	}
	return n
}

func purposeFrom(ctx context.Context, fallback string) string {
	if p, ok := ctx.Value(purposeKey).(string); ok && p != "" {
		return p
	}
	if fallback != "" {
		return fallback
	}
	return "chat"
}

func (s *Store) StartTask(ctx context.Context, userID int64, model, agentID string) (context.Context, *Task, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO tasks(user_id, agent_id, model, started_at, status) VALUES(?,?,?,datetime('now'),'open')`, userID, agentID, model)
	if err != nil {
		return ctx, nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return ctx, nil, err
	}
	ctx = context.WithValue(ctx, taskIDKey, id)
	return ctx, &Task{store: s, ID: id}, nil
}

func (t *Task) Finish(status string) {
	if t == nil || t.store == nil {
		return
	}
	_ = t.store.finish(context.Background(), t.ID, status)
}

func (s *Store) finish(ctx context.Context, id int64, status string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE tasks SET
  finished_at=datetime('now'),
  status=?,
  turn_count=(SELECT COALESCE(MAX(turn),0) FROM llm_calls WHERE task_id=?),
  tool_count=(SELECT COUNT(*) FROM tool_calls WHERE task_id=?),
  input_tokens=(SELECT COALESCE(SUM(input_tokens),0) FROM llm_calls WHERE task_id=?),
  output_tokens=(SELECT COALESCE(SUM(output_tokens),0) FROM llm_calls WHERE task_id=?),
  cached_tokens=(SELECT COALESCE(SUM(cached_tokens),0) FROM llm_calls WHERE task_id=?),
  reasoning_tokens=(SELECT COALESCE(SUM(reasoning_tokens),0) FROM llm_calls WHERE task_id=?)
WHERE id=?`, status, id, id, id, id, id, id, id)
	return err
}

func (s *Store) RecordLLM(ctx context.Context, model string, input, output, cached, reasoning int, latency time.Duration) error {
	id, ok := taskIDFrom(ctx)
	if !ok {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO llm_calls(task_id, turn, purpose, model, timestamp, input_tokens, output_tokens, cached_tokens, reasoning_tokens, latency_ms, estimated_cost_micros)
VALUES(?,?,?,?,datetime('now'),?,?,?,?,?,0)`, id, turnFrom(ctx), purposeFrom(ctx, "chat"), model, input, output, cached, reasoning, latency.Milliseconds())
	return err
}

func (s *Store) RecordTool(ctx context.Context, name string, inputSize, outputSize, outputTokens int, duration time.Duration) error {
	id, ok := taskIDFrom(ctx)
	if !ok {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO tool_calls(task_id, turn, tool_name, input_size, output_size, output_tokens, duration_ms)
VALUES(?,?,?,?,?,?,?)`, id, turnFrom(ctx), name, inputSize, outputSize, outputTokens, duration.Milliseconds())
	return err
}

func ToolOutputTokens(payload string) int {
	return len([]rune(payload)) / 4
}
