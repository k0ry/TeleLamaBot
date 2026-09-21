package usage

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

func TestOpenCreatesSchemaAndSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, table := range []string{"tasks", "llm_calls", "tool_calls"} {
		var name string
		if err := s.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name); err != nil {
			t.Fatalf("missing table %s: %v", table, err)
		}
	}
}

func TestRecordsOmitPayloadText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	secret := "UNIQUE_SECRET_PROMPT_WXYZ"
	ctx, task, err := s.StartTask(context.Background(), 7, "m", "generate")
	if err != nil {
		t.Fatal(err)
	}
	ctx = WithTurn(ctx, 1)
	ctx = WithPurpose(ctx, "generate")
	if err := s.RecordLLM(ctx, "m", 10, 2, 0, 0, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	payload := `{"hits":[{"text":"` + secret + `"}]}`
	if err := s.RecordTool(ctx, "search_documents", len(`{"query":"`+secret+`"}`), len(payload), ToolOutputTokens(payload), time.Millisecond); err != nil {
		t.Fatal(err)
	}
	task.Finish("done")
	dump := dumpDB(t, path)
	if strings.Contains(dump, secret) {
		t.Fatalf("secret leaked into usage db: %s", dump)
	}
}

func TestSummaryIsolatesUsersAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	seed := func(user int64, input, output, toolTokens int) {
		c, task, err := s.StartTask(ctx, user, "m", "generate")
		if err != nil {
			t.Fatal(err)
		}
		c = WithTurn(c, 1)
		c = WithPurpose(c, "generate")
		if err := s.RecordLLM(c, "m", input, output, 0, 0, time.Millisecond); err != nil {
			t.Fatal(err)
		}
		if toolTokens > 0 {
			if err := s.RecordTool(c, "search_documents", 8, toolTokens*4, toolTokens, time.Millisecond); err != nil {
				t.Fatal(err)
			}
		}
		task.Finish("done")
	}
	seed(1, 100, 10, 40)
	seed(2, 50, 5, 10)
	user1 := int64(1)
	personal, err := s.Summary(ctx, &user1)
	if err != nil {
		t.Fatal(err)
	}
	if personal.Tasks != 1 || personal.InputTokens != 100 || personal.OutputTokens != 10 {
		t.Fatalf("personal = %+v", personal)
	}
	if len(personal.Tools) != 1 || personal.Tools[0].Percent < 99 {
		t.Fatalf("personal tools = %+v", personal.Tools)
	}
	all, err := s.Summary(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if all.Tasks != 2 || all.InputTokens != 150 {
		t.Fatalf("all = %+v", all)
	}
	if s.Close() != nil {
		t.Fatal("close")
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	again, err := s.Summary(ctx, nil)
	if err != nil || again.Tasks != 2 {
		t.Fatalf("reopen summary = %+v %v", again, err)
	}
	tl, err := s.Timeline(ctx, 1)
	if err != nil || tl.UserID != 1 || len(tl.Turns) != 1 || tl.Turns[0].LLMTokens != 100 {
		t.Fatalf("timeline = %+v %v", tl, err)
	}
}

func dumpDB(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var b strings.Builder
	rows, err := db.Query(`SELECT sql FROM sqlite_master`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var sqlText string
		if err := rows.Scan(&sqlText); err != nil {
			t.Fatal(err)
		}
		b.WriteString(sqlText)
		b.WriteByte('\n')
	}
	rows.Close()
	tables, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table'`)
	if err != nil {
		t.Fatal(err)
	}
	defer tables.Close()
	var names []string
	for tables.Next() {
		var name string
		if err := tables.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	for _, name := range names {
		data, err := db.Query(`SELECT * FROM ` + name)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := data.Columns()
		raw := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		for data.Next() {
			if err := data.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			for _, v := range raw {
				switch x := v.(type) {
				case string:
					b.WriteString(x)
				case []byte:
					b.Write(x)
				}
				b.WriteByte(' ')
			}
		}
		data.Close()
	}
	return b.String()
}
