package usage

import (
	"context"
	"database/sql"
	"errors"
)

var ErrNotFound = errors.New("usage task not found")

type Summary struct {
	Tasks               int
	InputTokens         int64
	OutputTokens        int64
	CachedTokens        int64
	EstimatedCostMicros int64
	AvgTokens           float64
	AvgTurns            float64
	AvgToolCalls        float64
	CacheHitRate        float64
	HasCached           bool
	HasCost             bool
	HasCacheHit         bool
	Tools               []ToolShare
}

type ToolShare struct {
	Name    string
	Percent float64
}

type Timeline struct {
	TaskID int64
	UserID int64
	Turns  []Turn
}

type Turn struct {
	Number       int
	LLMTokens    int64
	RerankTokens int64
	HasRerank    bool
	Tools        []ToolLine
}

type ToolLine struct {
	Name         string
	OutputTokens int64
}

func (s *Store) Summary(ctx context.Context, userID *int64) (Summary, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT COUNT(*),
       COALESCE(SUM(input_tokens),0),
       COALESCE(SUM(output_tokens),0),
       COALESCE(SUM(cached_tokens),0),
       COALESCE(SUM(estimated_cost_micros),0),
       COALESCE(AVG(input_tokens+output_tokens),0),
       COALESCE(AVG(turn_count),0),
       COALESCE(AVG(tool_count),0)
FROM tasks
WHERE status!='open' AND (? IS NULL OR user_id=?)`, userID, userID)
	var out Summary
	if err := row.Scan(&out.Tasks, &out.InputTokens, &out.OutputTokens, &out.CachedTokens, &out.EstimatedCostMicros, &out.AvgTokens, &out.AvgTurns, &out.AvgToolCalls); err != nil {
		return Summary{}, err
	}
	out.HasCached = out.CachedTokens > 0
	out.HasCost = out.EstimatedCostMicros > 0
	out.HasCacheHit = out.HasCached && out.InputTokens > 0
	if out.HasCacheHit {
		out.CacheHitRate = float64(out.CachedTokens) / float64(out.InputTokens)
	}
	toolRows, err := s.db.QueryContext(ctx, `
SELECT t.tool_name, COALESCE(SUM(t.output_tokens),0)
FROM tool_calls t
JOIN tasks k ON k.id=t.task_id
WHERE k.status!='open' AND (? IS NULL OR k.user_id=?)
GROUP BY t.tool_name
ORDER BY SUM(t.output_tokens) DESC, t.tool_name`, userID, userID)
	if err != nil {
		return Summary{}, err
	}
	defer toolRows.Close()
	var total int64
	var tools []ToolShare
	for toolRows.Next() {
		var item ToolShare
		var tokens int64
		if err := toolRows.Scan(&item.Name, &tokens); err != nil {
			return Summary{}, err
		}
		item.Percent = float64(tokens)
		total += tokens
		tools = append(tools, item)
	}
	if err := toolRows.Err(); err != nil {
		return Summary{}, err
	}
	if total > 0 {
		for i := range tools {
			tools[i].Percent = 100 * tools[i].Percent / float64(total)
		}
		out.Tools = tools
	}
	return out, nil
}

func (s *Store) Timeline(ctx context.Context, taskID int64) (Timeline, error) {
	var tl Timeline
	err := s.db.QueryRowContext(ctx, `SELECT id, user_id FROM tasks WHERE id=?`, taskID).Scan(&tl.TaskID, &tl.UserID)
	if errors.Is(err, sql.ErrNoRows) {
		return Timeline{}, ErrNotFound
	}
	if err != nil {
		return Timeline{}, err
	}
	llmRows, err := s.db.QueryContext(ctx, `SELECT turn, purpose, input_tokens, output_tokens FROM llm_calls WHERE task_id=? ORDER BY id`, taskID)
	if err != nil {
		return Timeline{}, err
	}
	defer llmRows.Close()
	turns := map[int]*Turn{}
	var order []int
	for llmRows.Next() {
		var turn int
		var purpose string
		var input, output int64
		if err := llmRows.Scan(&turn, &purpose, &input, &output); err != nil {
			return Timeline{}, err
		}
		item, ok := turns[turn]
		if !ok {
			item = &Turn{Number: turn}
			turns[turn] = item
			order = append(order, turn)
		}
		tokens := input
		if tokens == 0 {
			tokens = input + output
		}
		if purpose == "rerank" {
			item.RerankTokens = tokens
			item.HasRerank = true
			continue
		}
		item.LLMTokens = tokens
	}
	if err := llmRows.Err(); err != nil {
		return Timeline{}, err
	}
	toolRows, err := s.db.QueryContext(ctx, `SELECT turn, tool_name, output_tokens FROM tool_calls WHERE task_id=? ORDER BY id`, taskID)
	if err != nil {
		return Timeline{}, err
	}
	defer toolRows.Close()
	for toolRows.Next() {
		var turn int
		var line ToolLine
		if err := toolRows.Scan(&turn, &line.Name, &line.OutputTokens); err != nil {
			return Timeline{}, err
		}
		item, ok := turns[turn]
		if !ok {
			item = &Turn{Number: turn}
			turns[turn] = item
			order = append(order, turn)
		}
		item.Tools = append(item.Tools, line)
	}
	if err := toolRows.Err(); err != nil {
		return Timeline{}, err
	}
	tl.Turns = make([]Turn, 0, len(order))
	for _, n := range order {
		tl.Turns = append(tl.Turns, *turns[n])
	}
	return tl, nil
}

func (s *Store) TaskCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks`).Scan(&n)
	return n, err
}
