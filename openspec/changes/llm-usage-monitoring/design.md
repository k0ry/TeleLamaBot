## Context

See proposal.md for motivation. Today `llm.Client.Generate` and `llm.ChatClient.Chat` decode only message text and drop provider usage. `cmd/bot` still answers via `Generate`. `Agent.Reply` (eval and tests) loops `Chat` plus `search_documents`, with an optional nested rerank `Chat`. `internal/storage` is the documents/sqlite-vec database and MUST stay out of this path. Telegram commands live in `internal/bot` and are Russian.

## Goals / Non-Goals

**Goals:**

- Add a dedicated usage SQLite file and a recorder that both `Generate` and `Chat` go through.
- Thread task/turn/purpose in `context.Context` so wrappers do not take extra parameters on every LLM call.
- Keep user isolation: personal queries filter by `message.from.id`; admin `all` is an explicit second path.
- Usage I/O failures must not fail the user-visible LLM reply.

**Non-Goals:**

- Changing how `Handler` chooses `Generate` vs `Agent.Reply`.
- sqlite-vec, FTS, or sharing the documents DSN.
- Price tables, a tokenizer library, or embedding-call metrics.

## Decisions

### 1. New package `internal/usage`, not `internal/storage`

`storage` owns documents, chunks, and sqlite-vec (CGO auto-extension). Usage has a different schema, lifetime, and enablement (bot without RAG still needs `/usage`).

**Alternative:** tables in `data/documents.sqlite` — rejected; RAG-off bots would still pull sqlite-vec, and a documents wipe would destroy metrics.

**Alternative:** JSONL — rejected; `/usage` aggregations and `/usage <id>` need indexed SQL.

Default path: `USAGE_DB_PATH` or `data/usage.sqlite`. Driver: existing `mattn/go-sqlite3` (CGO already required). Enable WAL and a short busy timeout. No vec0.

### 2. LLM interfaces return usage; wrappers record it

Change:

```text
Generate(ctx, model, prompt) (string, Usage, error)
Chat(ctx, model, messages, tools) (Message, Usage, error)
```

`Usage` holds input/output/cached/reasoning token ints (zero means absent). Wrappers in `internal/usage` time the call, read task/turn/purpose from context, and insert `llm_calls`. Ollama maps `prompt_eval_count` / `eval_count`. vLLM maps `usage.prompt_tokens` / `completion_tokens` and optional `prompt_tokens_details.cached_tokens` / `completion_tokens_details.reasoning_tokens`.

**Alternative:** parse usage only in a decorator that re-implements HTTP — rejected; duplicates Ollama/vLLM adapters.

**Alternative:** store last-usage on the client — rejected; concurrent requests race (`MaxConcurrentRequests` > 1).

Fakes in `agent`, `bot`, and `llm` tests update to the new signatures. A nil recorder is a no-op passthrough.

### 3. Context carries the open task

`usage.StartTask(ctx, userID, model, agentID) (context.Context, Task, error)` inserts a `tasks` row (global `INTEGER PRIMARY KEY AUTOINCREMENT`) and puts id/user/agent/turn in context. `WithTurn(ctx, n)` sets the turn. `WithPurpose(ctx, "rerank")` for the nested chat. `Finish` sets status and denormalized totals.

`Handler` starts a `generate` task around `Generate`. `Agent.Reply` starts a `documents` task, sets turn `i+1` at the start of each loop iteration, and records `search_documents` around `RAG.Search`. Rerank uses the current turn and purpose `rerank`.

`/usage*` MUST NOT call `StartTask`.

### 4. Schema

```text
tasks(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL,
  agent_id TEXT NOT NULL,          -- generate | documents
  model TEXT NOT NULL,
  started_at TEXT NOT NULL,
  finished_at TEXT,
  status TEXT NOT NULL,            -- open | done | error
  turn_count INTEGER NOT NULL DEFAULT 0,
  tool_count INTEGER NOT NULL DEFAULT 0,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  cached_tokens INTEGER NOT NULL DEFAULT 0,
  reasoning_tokens INTEGER NOT NULL DEFAULT 0,
  estimated_cost_micros INTEGER NOT NULL DEFAULT 0
)

llm_calls(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id INTEGER NOT NULL,
  turn INTEGER NOT NULL,
  purpose TEXT NOT NULL,           -- generate | chat | rerank
  model TEXT NOT NULL,
  timestamp TEXT NOT NULL,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  cached_tokens INTEGER NOT NULL DEFAULT 0,
  reasoning_tokens INTEGER NOT NULL DEFAULT 0,
  latency_ms INTEGER NOT NULL,
  estimated_cost_micros INTEGER NOT NULL DEFAULT 0,
  FOREIGN KEY(task_id) REFERENCES tasks(id)
)

tool_calls(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id INTEGER NOT NULL,
  turn INTEGER NOT NULL,
  tool_name TEXT NOT NULL,
  input_size INTEGER NOT NULL,
  output_size INTEGER NOT NULL,
  output_tokens INTEGER NOT NULL,  -- runes(output)/4
  duration_ms INTEGER NOT NULL,
  FOREIGN KEY(task_id) REFERENCES tasks(id)
)
```

Never a TEXT column for prompts or payloads. Tool `output_tokens` is `len([]rune(payload))/4`, not a model tokenizer.

### 5. Command surface and ACL

Parse in `handleCommand` (after stripping `@bot`):

| input | action |
|---|---|
| `/usage`, `/usage show` | personal summary |
| `/usage all` | admin summary or denial |
| `/usage show <id>`, `/usage <id>` | timeline if owner or admin |
| `/usage` in a group | private-chat refusal (same policy as documents) |

`USAGE_ADMIN_IDS` is a comma-separated list of Telegram user ids in `internal/config` (bot config, not RAG config). Empty list ⇒ no admin. Compare to `message.from.id` only.

Timeline LLM line uses that turn's `chat`/`generate` input+output tokens (context-growth view: prefer `input_tokens` of the chat/generate row when present). Tool lines use approximate `output_tokens`. Rerank may be a third line on the same turn.

Render in Russian. Omit cached/cost/cache-hit rows when the matching sums are zero and no event ever set those columns. Split through existing `send` / `SplitMessage`.

### 6. Dependency direction

```text
config          (USAGE_DB_PATH, USAGE_ADMIN_IDS)
  ^
cmd/bot, cmd/eval
  |
  +--> usage.Store / Recorder
  |       ^
  |       +-- llm wrappers (after llm clients fill Usage)
  |       +-- agent.Reply (StartTask, Tool, turns)
  |       +-- bot.Handler (StartTask on Generate, /usage reads)
  |
  storage (documents)   -- no import of usage
  usage                 -- no import of bot, telegram, rag, agent
```

`usage` depends on `database/sql` only. `bot` and `agent` depend on `usage` interfaces (`Recorder`, `Query`). Tests use an in-memory or temp SQLite file, not live Telegram.

### 7. Failure policy

If `StartTask` or event insert fails: log at error with `user_id` / `task_id` / sqlite error, continue the LLM path. If the usage DB cannot be opened at process start: log and run with a no-op recorder so the bot still serves messages; `/usage` then replies that usage is unavailable.

## Risks / Trade-offs

- [CGO sqlite] → same driver as documents; usage DSN MUST NOT load sqlite-vec. Open with a plain `sqlite3` connector.
- [Interface signature change] → every `Chat`/`Generate` fake must compile; keep the churn in this change, no leftover two-method shims.
- [Approximate tool tokens] → `/usage` tool percentages are heuristic; spec calls them approximate so we do not pretend to tokenize.
- [Admin timeline reveals `user_id` and volume] → no prompt text; not-found for non-owners avoids id probing.
- [SQLite lock under `MaxConcurrentRequests`] → WAL + busy timeout; recording is small inserts.
- [Unbounded growth] → no retention in this change; file can be deleted to reset. Follow-up if the file becomes large.

## Migration Plan

- New env vars with defaults; existing `.env` keeps working.
- First boot creates `data/usage.sqlite`.
- Rollback: unset wiring / ignore the file; no documents-DB migration to reverse.
- Update `/start` copy, README command table, and `.env.example` in the same change.

## Open Questions

None that affect specs or this task breakdown. Retention and a price map can be later changes.
